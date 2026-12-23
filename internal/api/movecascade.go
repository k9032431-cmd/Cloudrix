package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/k9032431-cmd/cloudrix/internal/core"
	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// Moving a cascade gives it another entry node: the same keys, names, groups
// and exit, only clients dial the new node. For when an entry's IP is blocked
// or the entry is overloaded.

type moveCascadeInput struct {
	FromNodeID  int64   `json:"from_node_id"`
	ToNodeID    int64   `json:"to_node_id"`
	ExitNodeIDs []int64 `json:"exit_node_ids"` // empty = every cascade of the node
}

type moveCascadeResult struct {
	Ports []quickCascadePort `json:"ports"` // to keep open on the new entry
}

func (s *Server) handleMoveCascade(w http.ResponseWriter, r *http.Request) {
	var in moveCascadeInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	byID := map[int64]*model.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	from, to := byID[in.FromNodeID], byID[in.ToNodeID]
	switch {
	case from == nil || to == nil || to.Status == model.NodeDisabled:
		writeError(w, http.StatusBadRequest, "an entry node is missing or disabled")
		return
	case from == to:
		writeError(w, http.StatusBadRequest, "choose another node as the new entry")
		return
	}
	all, err := s.store.ListInbounds(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var moved, rest []*model.Inbound
	for _, ib := range all {
		ex := ib.Settings.ExitNodeID
		if ib.NodeID != nil && *ib.NodeID == from.ID && ex != nil && (len(in.ExitNodeIDs) == 0 || slices.Contains(in.ExitNodeIDs, *ex)) {
			moved = append(moved, ib)
		} else {
			rest = append(rest, ib)
		}
	}
	if len(moved) == 0 {
		writeError(w, http.StatusBadRequest, "node "+from.Name+" has no such cascade")
		return
	}

	// plan and check everything first, so a refusal changes nothing
	type socket struct {
		port int
		udp  bool
	}
	res := moveCascadeResult{Ports: []quickCascadePort{}}
	ports := map[socket]int{} // inbounds sharing a listener stay on one port
	renamed := map[string]string{}
	placed := slices.Clone(rest)
	for _, ib := range moved {
		if *ib.Settings.ExitNodeID == to.ID {
			writeError(w, http.StatusBadRequest, "node "+to.Name+" is the exit of one of these cascades: it cannot be their entry too")
			return
		}
		// quick cascades carry the entry's id in the tag
		tag := ib.Tag
		if head, exit, ok := cutLast(tag, fmt.Sprintf("-%d-", from.ID)); ok && strings.HasPrefix(tag, "cascade-") {
			tag = fmt.Sprintf("%s-%d-%s", head, to.ID, exit)
		}
		if tag != ib.Tag {
			if slices.ContainsFunc(rest, func(o *model.Inbound) bool { return o.Tag == tag }) {
				writeError(w, http.StatusConflict, "node "+to.Name+" already has this cascade (inbound "+tag+"): leave it out, or delete that inbound first")
				return
			}
			renamed[ib.Tag] = tag
			ib.Tag = tag
		}
		ib.NodeID, ib.CoreID = &to.ID, to.CoreID

		was := socket{ib.Port, core.UDP(ib)}
		port, network := ports[was], "tcp"
		if was.udp {
			network = "udp"
		}
		if port == 0 {
			usual := quickTLSPorts
			if ib.Settings.HeaderType == "http" {
				usual = quickHTTPPorts
			}
			if port = quickPort(to, ib, placed, append([]int{was.port}, usual...)); port == 0 {
				writeError(w, http.StatusConflict, "no free port left on node "+to.Name+" for "+ib.Tag)
				return
			}
			ports[was] = port
			res.Ports = append(res.Ports, quickCascadePort{Node: to.Name, Address: to.Address, Tag: ib.Tag, Port: port, Network: network})
		}
		ib.Port = port
		if strings.EqualFold(ib.Address, from.Address) {
			ib.Address = to.Address
		}
		// hosts that name the old entry or its port follow; others (a CDN, a
		// domain) stay as the admin set them
		for i := range ib.Hosts {
			h := &ib.Hosts[i]
			for j, a := range h.Address {
				if strings.EqualFold(a, from.Address) {
					h.Address[j] = to.Address
				}
			}
			if h.Port == was.port {
				h.Port = port
			}
		}
		placed = append(placed, ib)
	}

	if err := s.store.MoveInbounds(ctx, moved); err != nil {
		s.writeInboundError(w, err, "")
		return
	}
	// users with hand-picked inbounds keep them
	s.editUserInbounds(r, func(tags []string) ([]string, bool) {
		changed := false
		for i, t := range tags {
			if n := renamed[t]; n != "" {
				tags[i], changed = n, true
			}
		}
		return tags, changed
	})
	for _, ib := range moved {
		s.audit(r, "inbound.update", ib.Tag, "cascade entry "+from.Name+" → "+to.Name)
	}
	s.usersChanged()
	writeJSON(w, http.StatusOK, res)
}

// cutLast splits s around the last sep.
func cutLast(s, sep string) (before, after string, ok bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
