package core

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/sub"
)

func TestFromXrayWebSocket(t *testing.T) {
	in := `{ "tag": "WEBSOCKET", "port": 8033, "protocol": "vless",
	  "settings": { "clients": [], "decryption": "none", "encryption": "none" },
	  "streamSettings": { "network": "ws", "security": "none", "wsSettings": { "path": "/" } },
	  "sniffing": { "enabled": true, "destOverride": [ "http", "tls" ] } }`
	ibs, skipped, err := FromXray([]byte(in))
	if err != nil || len(ibs) != 1 || len(skipped) != 0 {
		t.Fatalf("got %v %v %v", ibs, skipped, err)
	}
	ib := ibs[0]
	s := ib.Settings
	if ib.Tag != "WEBSOCKET" || ib.Port != 8033 || ib.Protocol != model.ProtoVLESS || s.Network != "ws" || s.Path != "/" ||
		s.Security != "none" || s.VLESSDecryption != "" || s.Sniffing == nil || len(s.Sniffing.DestOverride) != 2 {
		t.Fatalf("wrong inbound: %+v", ib)
	}
	// and the panel turns it back into a working Xray inbound
	m, err := xrayInbound(&model.Inbound{Tag: ib.Tag, Protocol: ib.Protocol, Port: ib.Port, Enabled: true, Settings: s}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := m["streamSettings"].(map[string]any)
	if st["network"] != "ws" || st["wsSettings"].(map[string]any)["path"] != "/" {
		t.Fatalf("stream %v", st)
	}
}

func TestFromXrayConfigRealityXHTTP(t *testing.T) {
	priv, pub := auth.X25519KeyPair(base64.RawURLEncoding)
	encPriv, encPub := auth.X25519KeyPair(base64.RawURLEncoding)
	cfg := map[string]any{"inbounds": []any{
		map[string]any{"tag": "api", "port": 10085, "protocol": "dokodemo-door"},
		map[string]any{
			"tag": "MEGA SPEED", "port": 443, "protocol": "vless",
			"settings": map[string]any{"decryption": "mlkem768x25519plus.native.600s." + encPriv,
				"clients": []any{map[string]any{"id": "x", "flow": ""}}},
			"streamSettings": map[string]any{
				"network": "xhttp", "security": "reality",
				"xhttpSettings": map[string]any{"path": "/139t", "mode": "packet-up", "extra": map[string]any{
					"xPaddingBytes": "100-1000", "scMaxEachPostBytes": 1000000,
					"xmux": map[string]any{"maxConcurrency": "16-32", "hKeepAlivePeriod": 30},
				}},
				"realitySettings": map[string]any{"target": "www.example.com:443", "serverNames": []any{"www.example.com"},
					"privateKey": priv, "shortIds": []any{"ab12"}},
			},
		},
	}}
	data, _ := json.Marshal(cfg)
	ibs, skipped, err := FromXray(data)
	if err != nil || len(ibs) != 1 || len(skipped) != 1 {
		t.Fatalf("got %v %v %v", ibs, skipped, err)
	}
	s := ibs[0].Settings
	if ibs[0].Tag != "MEGA-SPEED" {
		t.Errorf("tag %q", ibs[0].Tag)
	}
	if s.RealityPublicKey != pub || s.SNI != "www.example.com" || s.RealityDest != "www.example.com:443" {
		t.Errorf("reality %+v", s)
	}
	if s.VLESSEncryption != "mlkem768x25519plus.native.0rtt."+encPub {
		t.Errorf("encryption %q", s.VLESSEncryption)
	}
	if s.XHTTPMode != "packet-up" || s.XScMaxEachPostBytes != "1000000" || s.XMuxMaxConcurrency != "16-32" || s.XMuxHKeepAlivePeriod != "30" {
		t.Errorf("xhttp %+v", s)
	}
	// the client link carries xmux in extra
	q := url.Values{}
	link := sub.Link(&model.User{Credentials: model.Credentials{UUID: "u"}}, sub.Endpoint{
		Inbound: &model.Inbound{Protocol: model.ProtoVLESS, Port: 443, Settings: s}, Host: "1.2.3.4",
	})
	if u, err := url.Parse(link); err == nil {
		q = u.Query()
	}
	if extra := q.Get("extra"); !strings.Contains(extra, `"xmux":{"hKeepAlivePeriod":30,"maxConcurrency":"16-32"}`) {
		t.Errorf("extra %q in %s", extra, link)
	}
}

func TestFromXrayBad(t *testing.T) {
	for _, in := range []string{`nope`, `{"protocol":"vless"}`, `{"protocol":"vless","port":1,"streamSettings":{"network":"h2"}}`} {
		ibs, skipped, err := FromXray([]byte(in))
		if err == nil && len(skipped) == 0 {
			t.Errorf("%s: no error, got %v", in, ibs)
		}
	}
}
