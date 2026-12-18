package core

import (
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/sub"
)

func TestVLESSEncryption(t *testing.T) {
	dec := "mlkem768x25519plus.native.600s.4CFzf5fySHOz0XbrpvZS4tjyF9xLa4XQXiVvATcvd3s"
	enc := "mlkem768x25519plus.native.0rtt.vS25GlNUyuKQaBlr8UDTTra_hwLp6JzOOMlL4aR3gnE"
	in := &model.Inbound{ID: 1, Tag: "pq", Protocol: model.ProtoVLESS, Port: 8443, Enabled: true, Settings: model.InboundSettings{
		Security: "reality", RealityDest: "www.ya.ru:443", RealityServerNames: []string{"www.ya.ru"},
		RealityPrivateKey: "SMR3hYd5-3QCzkUUkrHqHmBHO6ZWuQuDH7LlBybV8EU", VLESSDecryption: dec, VLESSEncryption: enc}}
	users := []*model.User{{ID: 1, Username: "a", Status: model.StatusActive, Credentials: model.Credentials{UUID: "11111111-1111-1111-1111-111111111111"}}}
	x, err := Xray([]*model.Inbound{in}, users, nil, Cascade{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(x), `"decryption": "`+dec+`"`) {
		t.Errorf("server config lacks the decryption:\n%s", x)
	}
	if strings.Contains(string(x), enc) {
		t.Error("the client encryption leaked into the server config")
	}
	link := sub.Link(users[0], sub.Endpoint{Inbound: in, Host: "1.2.3.4", Remark: "pq"})
	if !strings.Contains(link, "encryption=mlkem768x25519plus.native.0rtt.") {
		t.Errorf("link lacks the encryption: %s", link)
	}
}
