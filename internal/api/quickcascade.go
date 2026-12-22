package api

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/core"
	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// Quick cascade: one request sets up the whole "entry → exit" scheme. Every
// entry node gets inbounds of different kinds (QUIC, TLS, plain HTTP), so
// when a provider blocks one kind or one entry the other keys still work.

type quickCascadeInput struct {
	EntryNodeIDs []int64 `json:"entry_node_ids"`
	ExitNodeID   int64   `json:"exit_node_id"`
	Name         string  `json:"name"` // shown in the client; empty = the exit node's name
	SNI          string  `json:"sni"`  // the site the connection poses as
	Hysteria2    bool    `json:"hysteria2"`
	Reality      bool    `json:"reality"`
	HTTP         bool    `json:"http"`
	GroupIDs     []int64 `json:"group_ids"` // empty = the first group
}

// quickCascadePort is a port the admin has to keep open on an entry node.
type quickCascadePort struct {
	Node    string `json:"node"`
	Address string `json:"address"`
	Tag     string `json:"tag"`
	Port    int    `json:"port"`
	Network string `json:"network"` // tcp or udp
}

type quickCascadeResult struct {
	Ports       []quickCascadePort `json:"ports"`
	ExitNode    string             `json:"exit_node"`
	ExitAddress string             `json:"exit_address"`
	BridgePort  int                `json:"bridge_port"` // TCP, on the exit node
}

// ports tried in order; the usual ones first, as others stand out. When all
// are taken (a cascade per country on one entry), quickSpare and up.
var (
	quickTLSPorts  = []int{443, 8443, 2053, 2083, 2087, 2096, 9443}
	quickHTTPPorts = []int{8080, 8880, 2052, 2082, 2086, 2095, 8000}
)

const (
	quickSpare      = 21000
	quickSpareCount = 1000
)

// quickPort picks the first port no inbound of the node holds for the same
// kind of socket. Sharing a listener is avoided too: the new inbound would
// take over the keys and the exit of the one already there.
func quickPort(node *model.Node, in *model.Inbound, all []*model.Inbound, ports []int) int {
	free := func(p int) bool {
		return node.Bridge.Port != p && !slices.ContainsFunc(all, func(o *model.Inbound) bool {
			return o.Port == p && core.Together(o, in) && core.UDP(o) == core.UDP(in)
		})
	}
	for _, p := range ports {
		if free(p) {
			return p
		}
	}
	for p := quickSpare; p < quickSpare+quickSpareCount; p++ {
		if free(p) {
			return p
		}
	}
	return 0
}

// quickInbounds makes the inbounds of one entry node, without ports.
func quickInbounds(in *quickCascadeInput, entry *model.Node) []*model.Inbound {
	exit, node := in.ExitNodeID, entry.ID
	add := func(kind, label string, p model.Protocol, s model.InboundSettings) *model.Inbound {
		s.ExitNodeID = &exit
		return &model.Inbound{
			Tag: fmt.Sprintf("cascade-%s-%d-%d", kind, entry.ID, exit), Protocol: p, Listen: "0.0.0.0",
			Remark: in.Name + " · " + label, CoreID: entry.CoreID, NodeID: &node, Enabled: true, Settings: s,
		}
	}
	var out []*model.Inbound
	if in.Hysteria2 {
		out = append(out, add("hy2", "Hysteria2", model.ProtoHysteria2, model.InboundSettings{SNI: in.SNI, ALPN: []string{"h3"}}))
	}
	if in.Reality {
		priv, pub := auth.X25519KeyPair(base64.RawURLEncoding)
		out = append(out, add("reality", "Reality", model.ProtoVLESS, model.InboundSettings{
			Network: "tcp", Security: "reality", Flow: "xtls-rprx-vision", Fingerprint: "chrome",
			RealityDest: in.SNI + ":443", RealityServerNames: []string{in.SNI},
			RealityPrivateKey: priv, RealityPublicKey: pub, RealityShortIDs: []string{auth.RandomHex(8)},
		}))
	}
	if in.HTTP {
		// looks like plain HTTP; VLESS Encryption keeps the content private
		dec, enc := vlessEncKeys()
		out = append(out, add("http", "HTTP", model.ProtoVLESS, model.InboundSettings{
			Network: "tcp", HeaderType: "http", Host: in.SNI, Path: "/", Security: "none",
			VLESSDecryption: dec, VLESSEncryption: enc,
		}))
	}
	return out
}

func (s *Server) handleQuickCascade(w http.ResponseWriter, r *http.Request) {
	var in quickCascadeInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Name = strings.TrimSpace(in.Name)
	in.SNI = strings.ToLower(strings.TrimSpace(in.SNI))
	if in.SNI == "" {
		in.SNI = core.BridgeSNI
	}
	switch {
	case !in.Hysteria2 && !in.Reality && !in.HTTP:
		writeError(w, http.StatusBadRequest, "choose at least one kind of key")
		return
	case len(in.EntryNodeIDs) == 0:
		writeError(w, http.StatusBadRequest, "choose at least one entry node")
		return
	case !hostRe.MatchString(in.SNI) || !strings.Contains(in.SNI, "."):
		writeError(w, http.StatusBadRequest, "the site must be a domain name such as www.microsoft.com")
		return
	case len(in.Name) > 200:
		writeError(w, http.StatusBadRequest, "the name is too long")
		return
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	byID := map[int64]*model.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	exit := byID[in.ExitNodeID]
	if exit == nil || exit.Status == model.NodeDisabled {
		writeError(w, http.StatusBadRequest, "the exit node is missing or disabled")
		return
	}
	if in.Name == "" {
		in.Name = exit.Name
	}
	all, err := s.store.ListInbounds(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	groups, err := s.store.ListGroups(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, id := range in.GroupIDs {
		if !slices.ContainsFunc(groups, func(g *model.Group) bool { return g.ID == id }) {
			writeError(w, http.StatusBadRequest, "group not found")
			return
		}
	}
	if len(in.GroupIDs) == 0 && len(groups) > 0 {
		in.GroupIDs = []int64{groups[0].ID}
	}

	// plan and check everything first, so a refusal changes nothing
	taken := slices.Clone(all)
	var plan []*model.Inbound
	res := quickCascadeResult{ExitNode: exit.Name, ExitAddress: exit.Address}
	seen := map[int64]bool{}
	for _, id := range in.EntryNodeIDs {
		entry := byID[id]
		switch {
		case seen[id]:
			continue
		case entry == nil || entry.Status == model.NodeDisabled:
			writeError(w, http.StatusBadRequest, "an entry node is missing or disabled")
			return
		case id == exit.ID:
			writeError(w, http.StatusBadRequest, "the entry and the exit must be different nodes")
			return
		}
		seen[id] = true
		for _, ib := range quickInbounds(&in, entry) {
			if slices.ContainsFunc(all, func(o *model.Inbound) bool { return o.Tag == ib.Tag }) {
				writeError(w, http.StatusConflict, "this cascade is already set up on node "+entry.Name+" (inbound "+ib.Tag+"): delete that inbound first to make it anew")
				return
			}
			ports, network := quickTLSPorts, "tcp"
			if ib.Settings.HeaderType == "http" {
				ports = quickHTTPPorts
			}
			if core.UDP(ib) {
				network = "udp"
			}
			if ib.Port = quickPort(entry, ib, taken, ports); ib.Port == 0 {
				writeError(w, http.StatusConflict, "no free port left on node "+entry.Name+" for "+ib.Tag)
				return
			}
			if err := validateInbound(ib); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			taken, plan = append(taken, ib), append(plan, ib)
			res.Ports = append(res.Ports, quickCascadePort{Node: entry.Name, Address: entry.Address, Tag: ib.Tag, Port: ib.Port, Network: network})
		}
	}

	var made []int64
	undo := func(err error, tag string) {
		for _, id := range made {
			if derr := s.store.DeleteInbound(ctx, id); derr != nil {
				s.log.Warn("undo quick cascade", "inbound", id, "err", derr)
			}
		}
		s.writeInboundError(w, err, tag)
	}
	for _, ib := range plan {
		if err := s.store.CreateInbound(ctx, ib); err != nil {
			undo(err, ib.Tag)
			return
		}
		made = append(made, ib.ID)
		if err := s.store.SetInboundGroups(ctx, ib.ID, in.GroupIDs); err != nil {
			undo(err, ib.Tag)
			return
		}
	}
	// the bridge port now, so the admin knows what to open on the exit node
	if err := s.ensureBridge(ctx, exit, taken); err != nil {
		undo(err, "")
		return
	}
	res.BridgePort = exit.Bridge.Port
	for _, ib := range plan {
		s.audit(r, "inbound.create", ib.Tag, "quick cascade to "+exit.Name)
	}
	s.usersChanged()
	writeJSON(w, http.StatusCreated, res)
}
