package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// A deleted node takes its cascades, inbounds, hosts and own core along;
// what other nodes use stays.
func TestRemoveNode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.login("root", "supersecret")
	node := func(name string, core int64) model.Node {
		t.Helper()
		var n model.Node
		if r := e.do("POST", "/api/nodes", root, map[string]any{"name": name, "address": name + ".example.com", "usage_coefficient": 1, "core_id": core}, &n); r.StatusCode != 201 {
			t.Fatalf("node %s: %d", name, r.StatusCode)
		}
		return n
	}
	var own model.Core
	e.do("POST", "/api/cores", root, map[string]string{"name": "own"}, &own)
	fr, it, entry2, solo := node("france", 0), node("italy", 0), node("entry2", 0), node("solo", own.ID)
	entry := *e.node
	for _, exit := range []int64{fr.ID, it.ID} {
		in := quickCascadeInput{EntryNodeIDs: []int64{entry, entry2.ID}, ExitNodeID: exit, Hysteria2: true, Reality: true, HTTP: true}
		if r := e.do("POST", "/api/cascades/quick", root, in, nil); r.StatusCode != 201 {
			t.Fatalf("quick cascade: %d", r.StatusCode)
		}
	}
	inbound := func(in model.Inbound) model.Inbound {
		t.Helper()
		in.Protocol, in.Enabled, in.Settings.Security = model.ProtoTrojan, true, "tls"
		var out model.Inbound
		if r := e.do("POST", "/api/inbounds", root, in, &out); r.StatusCode != 201 {
			t.Fatalf("inbound %s: %d", in.Tag, r.StatusCode)
		}
		return out
	}
	shared := inbound(model.Inbound{Tag: "shared", Port: 9001})
	inbound(model.Inbound{Tag: "pinned", Port: 9002, NodeID: &fr.ID})
	inbound(model.Inbound{Tag: "solo-in", Port: 9003, CoreID: own.ID})
	for name, addr := range map[string][]string{
		"only france": {"France.example.com"},
		"both":        {"france.example.com", "italy.example.com"},
		"cdn":         {"cdn.example.com"},
	} {
		h := model.Host{InboundID: shared.ID, Enabled: true, HostSettings: model.HostSettings{Remark: name, Address: addr}}
		if r := e.do("POST", "/api/hosts", root, h, nil); r.StatusCode != 201 {
			t.Fatalf("host: %d", r.StatusCode)
		}
	}
	for name, tags := range map[string][]string{"alice": {"pinned", "shared"}, "bob": {"pinned"}} {
		if r := e.do("POST", "/api/users", root, userInput{Username: name, Inbounds: tags}, nil); r.StatusCode != 201 {
			t.Fatalf("user: %d", r.StatusCode)
		}
	}
	tags := func() string {
		t.Helper()
		all, err := e.st.ListInbounds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, in := range all {
			out = append(out, in.Tag)
		}
		return strings.Join(out, " ")
	}

	// the preview lists it all and changes nothing
	before := tags()
	var plan nodeRemoval
	if r := e.do("GET", fmt.Sprintf("/api/nodes/removal?ids=%d", fr.ID), root, nil, &plan); r.StatusCode != 200 {
		t.Fatalf("preview: %d", r.StatusCode)
	}
	if len(plan.Inbounds) != 7 || !slices.Contains(plan.Inbounds, "pinned") || !slices.Contains(plan.Hosts, "only france") ||
		slices.Contains(plan.Hosts, "both") || slices.Contains(plan.Hosts, "cdn") || len(plan.Cores) != 0 {
		t.Fatalf("preview: %+v", plan)
	}
	if tags() != before {
		t.Fatal("the preview deleted something")
	}
	if r := e.do("GET", "/api/nodes/removal?ids=x", root, nil, nil); r.StatusCode != 400 {
		t.Fatalf("bad ids: %d", r.StatusCode)
	}

	// an exit node
	if r := e.do("DELETE", fmt.Sprintf("/api/nodes/%d", fr.ID), root, nil, nil); r.StatusCode != 204 {
		t.Fatalf("delete exit: %d", r.StatusCode)
	}
	for _, tag := range plan.Inbounds {
		if slices.Contains(strings.Fields(tags()), tag) {
			t.Errorf("%s is left", tag)
		}
	}
	hosts, _ := e.st.ListHosts(ctx)
	names := map[string][]string{}
	for _, h := range hosts {
		names[h.Remark] = h.Address
		if slices.ContainsFunc(h.Address, func(a string) bool { return strings.EqualFold(a, fr.Address) }) {
			t.Errorf("host %q still points at the node", h.Remark)
		}
	}
	if _, ok := names["only france"]; ok || len(names["both"]) != 1 || len(names["cdn"]) != 1 {
		t.Errorf("hosts: %v", names)
	}
	for name, want := range map[string]string{"alice": "shared", "bob": "pinned"} { // bob must not get every inbound
		if u, err := e.st.GetUserByUsername(ctx, name); err != nil || strings.Join(u.Inbounds, " ") != want {
			t.Errorf("%s: %v %v", name, u.Inbounds, err)
		}
	}
	x, _, _, _, err := e.api.nodeConfigs(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(x), fmt.Sprintf(`"exit-%d"`, fr.ID)) || !strings.Contains(string(x), fmt.Sprintf(`"exit-%d"`, it.ID)) {
		t.Error("the entry's exits are wrong")
	}

	// an entry node and the only node of a core, together; unknown ids are skipped
	var res map[string]int
	if r := e.do("POST", "/api/nodes/bulk", root, map[string]any{"ids": []int64{entry2.ID, solo.ID, 999}, "action": "delete"}, &res); r.StatusCode != 200 || res["affected"] != 2 {
		t.Fatalf("bulk: %d %v", r.StatusCode, res)
	}
	want := []string{"shared"}
	for _, k := range []string{"hy2", "reality", "http"} {
		want = append(want, fmt.Sprintf("cascade-%s-%d-%d", k, entry, it.ID))
	}
	got := strings.Fields(tags())
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("inbounds: %v, want %v", got, want)
	}
	if _, err := e.st.GetCore(ctx, own.ID); err == nil {
		t.Error("the node's own core is left")
	}
	if cores, _ := e.st.ListCores(ctx); len(cores) == 0 {
		t.Error("the default core is gone")
	}
	if r := e.do("DELETE", fmt.Sprintf("/api/nodes/%d", fr.ID), root, nil, nil); r.StatusCode != 404 {
		t.Errorf("deleted twice: %d", r.StatusCode)
	}
}
