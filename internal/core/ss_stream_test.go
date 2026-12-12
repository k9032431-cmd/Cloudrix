package core

import (
	"encoding/json"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// An inbound switched to Shadowsocks from another protocol keeps hidden
// transport and TLS settings; the server must ignore them, as ss:// links do.
func TestShadowsocksIgnoresLeftoverStream(t *testing.T) {
	in := &model.Inbound{ID: 1, Tag: "ss", Protocol: model.ProtoShadowsocks, Port: 11024, Enabled: true, Settings: model.InboundSettings{
		SSMethod: "chacha20-ietf-poly1305", Network: "ws", Path: "/x", Security: "tls"}}
	users := []*model.User{{ID: 1, Username: "a", Status: model.StatusActive, Credentials: model.Credentials{Password: "p"}}}
	x, err := Xray([]*model.Inbound{in}, users, nil, Cascade{})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Inbounds []struct {
			Tag            string         `json:"tag"`
			StreamSettings map[string]any `json:"streamSettings"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(x, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, ib := range cfg.Inbounds {
		if ib.Tag != "ss" {
			continue
		}
		if ib.StreamSettings["network"] != "tcp" || ib.StreamSettings["security"] != "none" {
			t.Fatalf("shadowsocks stream = %v, want plain tcp", ib.StreamSettings)
		}
		return
	}
	t.Fatal("no ss inbound")
}
