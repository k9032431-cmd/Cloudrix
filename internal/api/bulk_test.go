package api

import (
	"context"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// Several hosts and nodes are changed or deleted in one request.
func TestBulkHostsAndNodes(t *testing.T) {
	e := newEnv(t)
	root := e.login("root", "supersecret")
	var ib model.Inbound
	e.do("POST", "/api/inbounds", root, model.Inbound{Tag: "v", Protocol: model.ProtoVLESS, Port: 8443, NodeID: e.node, Enabled: true}, &ib)
	var ids []int64
	for _, name := range []string{"a", "b", "c"} {
		var h model.Host
		if r := e.do("POST", "/api/hosts", root, model.Host{InboundID: ib.ID, Enabled: true, HostSettings: model.HostSettings{Remark: name, Address: []string{"1.1.1.1"}}}, &h); r.StatusCode != 201 {
			t.Fatalf("create host: %d", r.StatusCode)
		}
		ids = append(ids, h.ID)
	}
	var res map[string]int
	if r := e.do("POST", "/api/hosts/bulk", root, map[string]any{"ids": ids[:2], "action": "disable"}, &res); r.StatusCode != 200 || res["affected"] != 2 {
		t.Fatalf("disable: %d %v", r.StatusCode, res)
	}
	e.do("POST", "/api/hosts/bulk", root, map[string]any{"ids": ids[1:], "action": "no_number"}, nil)
	for i, id := range ids {
		h, err := e.api.store.GetHost(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if h.Enabled != (i == 2) || h.NoNumber != (i > 0) {
			t.Fatalf("host %d: enabled %v no_number %v", i, h.Enabled, h.NoNumber)
		}
	}
	if r := e.do("POST", "/api/hosts/bulk", root, map[string]any{"ids": ids, "action": "explode"}, nil); r.StatusCode != 400 {
		t.Fatalf("unknown action: %d", r.StatusCode)
	}
	if r := e.do("POST", "/api/hosts/bulk", root, map[string]any{"ids": ids, "action": "delete"}, &res); r.StatusCode != 200 || res["affected"] != 3 {
		t.Fatalf("delete: %d %v", r.StatusCode, res)
	}

	var n2 model.Node
	if r := e.do("POST", "/api/nodes", root, map[string]any{"name": "n2", "address": "2.2.2.2", "api_port": 62050, "usage_coefficient": 1}, &n2); r.StatusCode != 201 {
		t.Fatalf("create node: %d", r.StatusCode)
	}
	nodes := []int64{*e.node, n2.ID}
	e.do("POST", "/api/nodes/bulk", root, map[string]any{"ids": nodes, "action": "disable"}, nil)
	for _, id := range nodes {
		if n, _ := e.api.store.GetNode(context.Background(), id); n.Status != model.NodeDisabled {
			t.Fatalf("node %d: %s", id, n.Status)
		}
	}
	e.do("POST", "/api/nodes/bulk", root, map[string]any{"ids": nodes, "action": "enable"}, nil)
	if n, _ := e.api.store.GetNode(context.Background(), n2.ID); n.Status == model.NodeDisabled {
		t.Fatal("node still disabled")
	}
	if r := e.do("POST", "/api/nodes/bulk", root, map[string]any{"ids": []int64{n2.ID}, "action": "delete"}, &res); r.StatusCode != 200 || res["affected"] != 1 {
		t.Fatalf("delete nodes: %d %v", r.StatusCode, res)
	}
	if _, err := e.api.store.GetNode(context.Background(), n2.ID); err == nil {
		t.Fatal("node not deleted")
	}
}
