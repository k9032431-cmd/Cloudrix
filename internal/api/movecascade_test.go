package api

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

func TestMoveCascade(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.login("root", "supersecret")
	var fr, it, entry2 model.Node
	e.do("POST", "/api/nodes", root, nodeInput{Name: "France", Address: "fr.example.com"}, &fr)
	e.do("POST", "/api/nodes", root, nodeInput{Name: "Italy", Address: "it.example.com"}, &it)
	e.do("POST", "/api/nodes", root, nodeInput{Name: "entry2", Address: "entry2.example.com"}, &entry2)
	entry := *e.node
	for _, exit := range []int64{fr.ID, it.ID} {
		if r := e.do("POST", "/api/cascades/quick", root, quickCascadeInput{EntryNodeIDs: []int64{entry}, ExitNodeID: exit, Hysteria2: true, Reality: true, HTTP: true}, nil); r.StatusCode != 201 {
			t.Fatalf("quick cascade: %d", r.StatusCode)
		}
	}
	// the new entry already serves the port France's Reality has
	old := model.Inbound{Tag: "old", Protocol: model.ProtoTrojan, Port: 443, NodeID: &entry2.ID, Enabled: true, Settings: model.InboundSettings{Security: "tls"}}
	if r := e.do("POST", "/api/inbounds", root, old, nil); r.StatusCode != 201 {
		t.Fatalf("old inbound: %d", r.StatusCode)
	}
	groups, _ := e.st.ListGroups(ctx)
	e.do("POST", "/api/users", root, userInput{Username: "alice", GroupIDs: []int64{groups[0].ID}}, nil)
	u, err := e.st.GetUserByUsername(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	// key name -> link, cascades only
	keys := func() map[string]*url.URL {
		out := map[string]*url.URL{}
		for _, l := range e.links(t, u) {
			p, err := url.Parse(l)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(p.Fragment, "France") || strings.HasPrefix(p.Fragment, "Italy") {
				out[p.Fragment] = p
			}
		}
		return out
	}
	before := keys()
	if len(before) != 6 {
		t.Fatalf("keys before: %v", before)
	}

	for name, bad := range map[string]moveCascadeInput{
		"same node":  {FromNodeID: entry, ToNodeID: entry},
		"no node":    {FromNodeID: entry, ToNodeID: 999},
		"to an exit": {FromNodeID: entry, ToNodeID: fr.ID},
		"no cascade": {FromNodeID: entry2.ID, ToNodeID: entry},
	} {
		if r := e.do("POST", "/api/cascades/move", root, bad, nil); r.StatusCode != 400 {
			t.Fatalf("%s: %d", name, r.StatusCode)
		}
	}
	var res moveCascadeResult
	req := moveCascadeInput{FromNodeID: entry, ToNodeID: entry2.ID, ExitNodeIDs: []int64{fr.ID}}
	if r := e.do("POST", "/api/cascades/move", root, req, &res); r.StatusCode != 200 || len(res.Ports) != 3 {
		t.Fatalf("move: %d %+v", r.StatusCode, res)
	}
	for _, p := range res.Ports {
		if p.Address != "entry2.example.com" || (p.Network == "tcp" && p.Port == 443) {
			t.Errorf("port: %+v", p)
		}
	}

	// the same keys, France on the new entry and Italy where it was
	after := keys()
	if len(after) != 6 {
		t.Fatalf("keys after: %v", after)
	}
	for name, a := range after {
		b := before[name]
		if b == nil || a.User.String() != b.User.String() || a.Query().Get("pbk") != b.Query().Get("pbk") || a.Query().Get("encryption") != b.Query().Get("encryption") {
			t.Errorf("%s: the key changed: %v -> %v", name, b, a)
			continue
		}
		if france := strings.HasPrefix(name, "France"); france != (a.Hostname() == "entry2.example.com") || (!france && a.Host != b.Host) {
			t.Errorf("%s: host %s", name, a.Host)
		}
	}

	// each entry sends out only its own cascades
	for node, want := range map[int64][2]bool{entry: {false, true}, entry2.ID: {true, false}} {
		x, _, _, _, err := e.api.nodeConfigs(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		for i, exit := range []int64{fr.ID, it.ID} {
			if got := strings.Contains(string(x), fmt.Sprintf(`"exit-%d"`, exit)); got != want[i] {
				t.Errorf("node %d, exit %d: %v", node, exit, got)
			}
		}
	}

	// a cascade the new entry already has is refused and nothing moves
	if r := e.do("POST", "/api/cascades/quick", root, quickCascadeInput{EntryNodeIDs: []int64{entry}, ExitNodeID: fr.ID, HTTP: true}, nil); r.StatusCode != 201 {
		t.Fatalf("cascade anew: %d", r.StatusCode)
	}
	if r := e.do("POST", "/api/cascades/move", root, moveCascadeInput{FromNodeID: entry, ToNodeID: entry2.ID}, nil); r.StatusCode != 409 {
		t.Fatalf("duplicate: %d", r.StatusCode)
	}
	if in, err := e.st.ListInbounds(ctx); err != nil || len(in) != 8 {
		t.Fatalf("inbounds: %d %v", len(in), err)
	}
	if a := keys()["Italy · Reality"]; a == nil || a.Host != before["Italy · Reality"].Host {
		t.Fatalf("moved despite the refusal: %v", a)
	}
}
