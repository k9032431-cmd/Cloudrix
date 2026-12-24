package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/store"
)

// Deleting a node takes along everything that only worked through it: the
// inbounds pinned to it, the cascades that enter or leave there, a core no
// other node runs, and the hosts that point at its address. Inbounds other
// nodes share stay.

// nodeRemoval names what goes with the nodes, for the admin to confirm.
type nodeRemoval struct {
	Nodes    []string `json:"nodes"`
	Inbounds []string `json:"inbounds"`
	Hosts    []string `json:"hosts"`
	Cores    []string `json:"cores"`
}

func (s *Server) planNodeRemoval(ctx context.Context, ids []int64) (nodeRemoval, store.NodeRemoval, error) {
	names := nodeRemoval{Nodes: []string{}, Inbounds: []string{}, Hosts: []string{}, Cores: []string{}}
	var plan store.NodeRemoval
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return names, plan, err
	}
	cores, err := s.store.ListCores(ctx)
	if err != nil {
		return names, plan, err
	}
	inbounds, err := s.store.ListInbounds(ctx)
	if err != nil {
		return names, plan, err
	}

	dead := map[string]bool{} // addresses no remaining node has
	ran := map[int64]bool{}   // cores of the deleted nodes
	for _, n := range nodes {
		if slices.Contains(ids, n.ID) {
			names.Nodes = append(names.Nodes, n.Name)
			plan.Nodes = append(plan.Nodes, n.ID)
			dead[strings.ToLower(n.Address)] = true
			ran[n.CoreID] = true
		}
	}
	for _, n := range nodes {
		if !slices.Contains(ids, n.ID) {
			delete(dead, strings.ToLower(n.Address))
			delete(ran, n.CoreID)
		}
	}
	for _, c := range cores {
		if ran[c.ID] && !c.Default {
			names.Cores = append(names.Cores, c.Name)
			plan.Cores = append(plan.Cores, c.ID)
		}
	}

	gone := func(id *int64) bool { return id != nil && slices.Contains(plan.Nodes, *id) }
	hostName := func(h *model.Host, in *model.Inbound) string {
		if h.Remark != "" {
			return h.Remark
		}
		return in.Tag
	}
	for _, in := range inbounds {
		if gone(in.NodeID) || gone(in.Settings.ExitNodeID) || slices.Contains(plan.Cores, in.CoreID) {
			names.Inbounds = append(names.Inbounds, in.Tag)
			plan.Inbounds = append(plan.Inbounds, in.ID)
			for i := range in.Hosts {
				names.Hosts = append(names.Hosts, hostName(&in.Hosts[i], in))
			}
			continue
		}
		for i := range in.Hosts {
			h := &in.Hosts[i]
			left := slices.DeleteFunc(slices.Clone(h.Address), func(a string) bool { return dead[strings.ToLower(a)] })
			switch {
			case len(left) == len(h.Address):
			case len(left) == 0:
				// without an address the host would mean every node of the core
				names.Hosts = append(names.Hosts, hostName(h, in))
				plan.Hosts = append(plan.Hosts, h.ID)
			default:
				h.Address = left
				plan.EditHosts = append(plan.EditHosts, h)
			}
		}
	}
	return names, plan, nil
}

// handleNodeRemoval previews a delete: ?ids=1,2.
func (s *Server) handleNodeRemoval(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, v := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		ids = append(ids, id)
	}
	names, _, err := s.planNodeRemoval(r.Context(), ids)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, names)
}

// removeNodes deletes the nodes with all that depends on them and returns
// how many there were; ids that do not exist are skipped.
func (s *Server) removeNodes(r *http.Request, ids []int64) (int, error) {
	names, plan, err := s.planNodeRemoval(r.Context(), ids)
	if err != nil || len(plan.Nodes) == 0 {
		return 0, err
	}
	if err := s.store.RemoveNodes(r.Context(), plan); err != nil {
		return 0, err
	}
	s.dropUserInbounds(r, names.Inbounds)
	for _, n := range names.Nodes {
		s.audit(r, "node.delete", n, "")
	}
	for _, c := range names.Cores {
		s.audit(r, "core.delete", c, "with its node")
	}
	for _, tag := range names.Inbounds {
		s.audit(r, "inbound.delete", tag, "with its node")
	}
	s.usersChanged()
	return len(plan.Nodes), nil
}
