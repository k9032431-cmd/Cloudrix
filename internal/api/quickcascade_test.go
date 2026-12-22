package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

func (e *env) links(t *testing.T, u *model.User) []string {
	t.Helper()
	resp, err := http.Get(e.srv.URL + "/sub/" + u.SubToken)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	raw, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil {
		t.Fatalf("subscription: %v", err)
	}
	return strings.Fields(strings.TrimSpace(string(raw)))
}

func TestQuickCascade(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.login("root", "supersecret")
	var exit, entry2 model.Node
	// all three nodes run the default core: no separate cores are needed
	e.do("POST", "/api/nodes", root, nodeInput{Name: "Sweden", Address: "se.example.com"}, &exit)
	e.do("POST", "/api/nodes", root, nodeInput{Name: "Germany 2", Address: "de2.example.com"}, &entry2)
	entry := *e.node

	// the first entry already serves TCP 443: Reality has to move on
	old := model.Inbound{Tag: "old", Protocol: model.ProtoTrojan, Port: 443, NodeID: &entry, Enabled: true, Settings: model.InboundSettings{Security: "tls"}}
	if r := e.do("POST", "/api/inbounds", root, old, nil); r.StatusCode != 201 {
		t.Fatalf("old inbound: %d", r.StatusCode)
	}

	req := quickCascadeInput{EntryNodeIDs: []int64{entry, entry2.ID}, ExitNodeID: exit.ID, Hysteria2: true, Reality: true, HTTP: true}
	for name, bad := range map[string]quickCascadeInput{
		"exit as entry": {EntryNodeIDs: []int64{exit.ID}, ExitNodeID: exit.ID, Reality: true},
		"no kinds":      {EntryNodeIDs: []int64{entry}, ExitNodeID: exit.ID},
		"no entries":    {ExitNodeID: exit.ID, Reality: true},
		"bad site":      {EntryNodeIDs: []int64{entry}, ExitNodeID: exit.ID, Reality: true, SNI: "https://x"},
		"bad group":     {EntryNodeIDs: []int64{entry}, ExitNodeID: exit.ID, Reality: true, GroupIDs: []int64{999}},
	} {
		if r := e.do("POST", "/api/cascades/quick", root, bad, nil); r.StatusCode != 400 {
			t.Fatalf("%s: %d", name, r.StatusCode)
		}
	}
	var res quickCascadeResult
	if r := e.do("POST", "/api/cascades/quick", root, req, &res); r.StatusCode != 201 {
		t.Fatalf("quick cascade: %d", r.StatusCode)
	}
	if len(res.Ports) != 6 || res.BridgePort == 0 {
		t.Fatalf("result: %+v", res)
	}
	want := map[string]string{
		fmt.Sprintf("cascade-hy2-%d-%d", entry, exit.ID):         "443/udp",
		fmt.Sprintf("cascade-reality-%d-%d", entry, exit.ID):     "8443/tcp",
		fmt.Sprintf("cascade-http-%d-%d", entry, exit.ID):        "8080/tcp",
		fmt.Sprintf("cascade-reality-%d-%d", entry2.ID, exit.ID): "443/tcp",
	}
	for _, p := range res.Ports {
		if w := want[p.Tag]; w != "" && w != fmt.Sprintf("%d/%s", p.Port, p.Network) {
			t.Errorf("%s: got %d/%s, want %s", p.Tag, p.Port, p.Network, w)
		}
	}
	// a second run changes nothing
	if r := e.do("POST", "/api/cascades/quick", root, req, nil); r.StatusCode != 409 {
		t.Fatalf("repeated: %d", r.StatusCode)
	}
	if all, _ := e.st.ListInbounds(ctx); len(all) != 7 {
		t.Fatalf("inbounds: %d", len(all))
	}

	// every new inbound, hysteria2 too, leaves through the exit node
	x, _, _, _, err := e.api.nodeConfigs(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Routing struct {
			Rules []struct {
				InboundTag  []string `json:"inboundTag"`
				OutboundTag string   `json:"outboundTag"`
			} `json:"rules"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(x, &cfg); err != nil {
		t.Fatal(err)
	}
	var routed []string
	for _, r := range cfg.Routing.Rules {
		if r.OutboundTag == fmt.Sprintf("exit-%d", exit.ID) {
			routed = append(routed, r.InboundTag...)
		}
	}
	if len(routed) != 3 || !strings.Contains(strings.Join(routed, " "), "cascade-hy2-") {
		t.Fatalf("routed through the exit: %v", routed)
	}
	x, _, _, _, err = e.api.nodeConfigs(ctx, exit.ID)
	if err != nil || !strings.Contains(string(x), `"cascade-in"`) || strings.Contains(string(x), "cascade-hy2-") {
		t.Fatalf("exit node config (err %v): %s", err, x)
	}

	// the user of the first group gets a key per kind and entry
	groups, _ := e.st.ListGroups(ctx)
	e.do("POST", "/api/users", root, userInput{Username: "alice", GroupIDs: []int64{groups[0].ID}}, nil)
	u, err := e.st.GetUserByUsername(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if n := countCascade(e.links(t, u)); n != 6 {
		t.Fatalf("keys: %d", n)
	}

	// hiding keys of nodes without contact
	setStatus := func(id int64, st model.NodeStatus, msg string) {
		n, err := e.st.GetNode(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		n.Status, n.Message = st, msg
		if err := e.st.UpdateNode(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	b := e.api.branding()
	b.HideOffline = true
	if r := e.do("PUT", "/api/settings/subscription", root, b, nil); r.StatusCode != 200 {
		t.Fatalf("settings: %d", r.StatusCode)
	}
	// no node has ever been in touch: the subscription is not left empty
	if n := countCascade(e.links(t, u)); n != 6 {
		t.Fatalf("all nodes down: %d keys", n)
	}
	setStatus(entry, model.NodeConnected, "")
	setStatus(exit.ID, model.NodeConnected, "")
	setStatus(entry2.ID, model.NodeError, staleNodeMessage)
	if l := e.links(t, u); countCascade(l) != 3 || strings.Contains(strings.Join(l, " "), "de2.example.com") {
		t.Fatalf("one entry down: %v", l)
	}
}

func countCascade(links []string) int {
	n := 0
	for _, l := range links {
		if strings.Contains(l, "Sweden") {
			n++
		}
	}
	return n
}

func TestNodeDown(t *testing.T) {
	for _, c := range []struct {
		n    model.Node
		down bool
	}{
		{model.Node{Status: model.NodeConnected}, false},
		{model.Node{Status: model.NodeDisabled}, true},
		{model.Node{Status: model.NodeConnecting}, true}, // never installed
		{model.Node{Status: model.NodeError, Message: staleNodeMessage}, true},
		{model.Node{Status: model.NodeError, Message: "cascade: exit node is unreachable"}, false},
	} {
		if nodeDown(&c.n) != c.down {
			t.Errorf("%+v: down should be %v", c.n, c.down)
		}
	}
}

// One entry with a cascade per country runs out of the usual ports.
func TestQuickPortSpare(t *testing.T) {
	node := &model.Node{ID: 1, CoreID: 1}
	in := &model.Inbound{Protocol: model.ProtoVLESS, CoreID: 1, NodeID: &node.ID}
	var all []*model.Inbound
	for i := range 10 {
		p := quickPort(node, in, all, quickTLSPorts)
		want := quickSpare + i - len(quickTLSPorts)
		if i < len(quickTLSPorts) {
			want = quickTLSPorts[i]
		}
		if p != want {
			t.Fatalf("port %d: got %d, want %d", i, p, want)
		}
		all = append(all, &model.Inbound{Protocol: model.ProtoVLESS, CoreID: 1, Port: p})
	}
}
