package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

func testUser() *model.User {
	exp := time.Now().Add(48 * time.Hour)
	return &model.User{
		ID: 7, Username: "alice", Status: model.StatusActive, DataLimit: 10 << 30, UsedTraffic: 1 << 30, ExpireAt: &exp,
		Credentials: model.Credentials{UUID: "11111111-2222-4333-8444-555555555555", Password: "s3cret", WGPrivateKey: "cHJpdg==", WGPublicKey: "cHVi"},
	}
}

func allInbounds() []*model.Inbound {
	node := int64(1)
	list := []*model.Inbound{
		{Tag: "vless-reality", Protocol: model.ProtoVLESS, Port: 443, Enabled: true, Remark: "{USERNAME} {DATA_LEFT}", Settings: model.InboundSettings{
			Security: "reality", Flow: "xtls-rprx-vision", RealityPublicKey: "PBK", RealityShortIDs: []string{"abcd"}, RealityServerNames: []string{"www.example.com"}, RealityDest: "www.example.com:443", RealityPrivateKey: "PK"}},
		{Tag: "vmess-ws", Protocol: model.ProtoVMess, Port: 8080, Enabled: true, Settings: model.InboundSettings{Network: "ws", Path: "/ws", Host: "cdn.example.com", Security: "tls", SNI: "cdn.example.com"}},
		{Tag: "trojan-grpc", Protocol: model.ProtoTrojan, Port: 2083, Enabled: true, Settings: model.InboundSettings{Network: "grpc", ServiceName: "tg", Security: "tls"}},
		{Tag: "ss", Protocol: model.ProtoShadowsocks, Port: 8388, Enabled: true, Settings: model.InboundSettings{SSMethod: "2022-blake3-aes-128-gcm", SSServerKey: "c2VydmVya2V5c2VydmVyaw=="}},
		{Tag: "hy2", Protocol: model.ProtoHysteria2, Port: 8443, Enabled: true, Settings: model.InboundSettings{SNI: "hy.example.com", Obfs: "salamander", ObfsPassword: "ob"}},
		{Tag: "tuic", Protocol: model.ProtoTUIC, Port: 8444, Enabled: true, Settings: model.InboundSettings{SNI: "tuic.example.com"}},
		{Tag: "wg", Protocol: model.ProtoWireGuard, Port: 51820, Enabled: true, Settings: model.InboundSettings{WGPublicKey: "U0VSVkVS", WGNetwork: "10.9.0.0/24"}},
		{Tag: "disabled", Protocol: model.ProtoVLESS, Port: 1, Enabled: false},
	}
	for _, in := range list {
		in.CoreID = 1
	}
	_ = node
	return list
}

// oneNode is a node running core 1 with no address of its own, so links
// take the default host.
func oneNode() map[int64]*model.Node {
	return map[int64]*model.Node{1: {ID: 1, CoreID: 1}}
}

func TestLinksCoverEveryProtocol(t *testing.T) {
	u := testUser()
	eps := Resolve(u, allInbounds(), nil, oneNode(), "vpn.example.com")
	if len(eps) != 7 {
		t.Fatalf("expected 7 endpoints (disabled skipped), got %d", len(eps))
	}
	links := Links(u, eps)
	if len(links) != 7 {
		t.Fatalf("expected 7 links, got %d: %v", len(links), links)
	}
	want := []string{"vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "tuic://", "wireguard://"}
	for i, prefix := range want {
		if !strings.HasPrefix(links[i], prefix) {
			t.Errorf("link %d: want prefix %s, got %s", i, prefix, links[i])
		}
	}

	vless, _ := url.Parse(links[0])
	q := vless.Query()
	if q.Get("security") != "reality" || q.Get("pbk") != "PBK" || q.Get("sid") != "abcd" || q.Get("flow") != "xtls-rprx-vision" || q.Get("sni") != "www.example.com" {
		t.Errorf("unexpected vless query: %s", vless.RawQuery)
	}
	if vless.Fragment != "alice 9.0 GB" {
		t.Errorf("remark template not rendered: %q", vless.Fragment)
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(links[1], "vmess://"))
	if err != nil {
		t.Fatal(err)
	}
	var vm map[string]string
	if err := json.Unmarshal(raw, &vm); err != nil {
		t.Fatal(err)
	}
	if vm["net"] != "ws" || vm["path"] != "/ws" || vm["tls"] != "tls" || vm["add"] != "vpn.example.com" {
		t.Errorf("unexpected vmess json: %v", vm)
	}

	ss, _ := url.Parse(links[3])
	userinfo, _ := base64.RawURLEncoding.DecodeString(ss.User.Username())
	if !strings.HasPrefix(string(userinfo), "2022-blake3-aes-128-gcm:c2VydmVya2V5c2VydmVyaw==:") {
		t.Errorf("ss 2022 password must be server:user key, got %s", userinfo)
	}

	wg, _ := url.Parse(links[6])
	if wg.Query().Get("address") != "10.9.0.8/32" {
		t.Errorf("wireguard address = %s, want 10.9.0.8/32", wg.Query().Get("address"))
	}
}

func TestUserInboundFilter(t *testing.T) {
	u := testUser()
	u.Inbounds = []string{"hy2"}
	eps := Resolve(u, allInbounds(), nil, oneNode(), "h")
	if len(eps) != 1 || eps[0].Inbound.Tag != "hy2" {
		t.Fatalf("expected only hy2, got %v", eps)
	}
}

func TestClashAndSingBoxRender(t *testing.T) {
	u := testUser()
	eps := Resolve(u, allInbounds(), nil, oneNode(), "vpn.example.com")

	body, err := Clash(u, eps)
	if err != nil {
		t.Fatal(err)
	}
	var clash struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &clash); err != nil {
		t.Fatal(err)
	}
	if len(clash.Proxies) != 7 {
		t.Errorf("clash: expected 7 proxies, got %d", len(clash.Proxies))
	}

	body, err = SingBox(u, eps)
	if err != nil {
		t.Fatal(err)
	}
	var sb struct {
		Outbounds []map[string]any `json:"outbounds"`
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal(body, &sb); err != nil {
		t.Fatal(err)
	}
	// 6 proxies + selector + urltest + direct; wireguard goes to endpoints
	if len(sb.Outbounds) != 9 || len(sb.Endpoints) != 1 {
		t.Errorf("sing-box: got %d outbounds, %d endpoints", len(sb.Outbounds), len(sb.Endpoints))
	}
}

func TestWGAddress(t *testing.T) {
	cases := []struct {
		network string
		id      int64
		want    string
		err     bool
	}{
		{"10.8.0.0/24", 1, "10.8.0.2/32", false},
		{"10.8.0.0/24", 253, "10.8.0.254/32", false},
		{"10.8.0.0/24", 254, "", true},
		{"10.8.0.0/16", 300, "10.8.1.45/32", false},
	}
	for _, c := range cases {
		got, err := WGAddress(c.network, c.id)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("WGAddress(%s, %d) = %q, %v", c.network, c.id, got, err)
		}
	}
}

func TestSelfSignedPin(t *testing.T) {
	pin := strings.Repeat("ab", 32)
	nodes := map[int64]*model.Node{1: {ID: 1, CoreID: 1, Address: "fi.example.com", CertSHA256: pin}}
	eps := Resolve(testUser(), allInbounds(), nil, nodes, "h")
	links := map[string]string{}
	for _, ep := range eps {
		links[ep.Inbound.Tag] = Link(testUser(), ep)
	}
	tr := links["trojan-grpc"] // tls without a certificate: the node's own, pinned
	if !strings.Contains(tr, "pcs="+pin) || strings.Contains(tr, "allowInsecure") || !strings.Contains(tr, "@fi.example.com:") {
		t.Fatalf("trojan link: %s", tr)
	}
	if hy := links["hy2"]; !strings.Contains(hy, "pinSHA256="+pin) || strings.Contains(hy, "insecure") {
		t.Fatalf("hysteria2 link: %s", hy)
	}
	if r := links["vless-reality"]; strings.Contains(r, "pcs=") {
		t.Fatalf("reality must not pin: %s", r)
	}
	// without a known fingerprint (old agent) links fall back to allowInsecure
	eps = Resolve(testUser(), allInbounds(), nil, oneNode(), "h")
	for _, ep := range eps {
		if ep.Inbound.Tag == "trojan-grpc" && !strings.Contains(Link(testUser(), ep), "allowInsecure=1") {
			t.Fatalf("fallback: %s", Link(testUser(), ep))
		}
	}
}

func TestCleanNameKeepsFlagFirst(t *testing.T) {
	fr := "\U0001F1EB\U0001F1F7"
	for in, want := range map[string]string{
		"\u200b" + fr + " France":                fr + " France",
		" \ufeff" + fr + " France ":              fr + " France",
		"\u200e" + fr + " France\u200b":          fr + " France",
		"\ufe0f" + fr + " France":                fr + " France",
		"\U0001F3F3\ufe0f\u200d\U0001F308 Pride": "\U0001F3F3\ufe0f\u200d\U0001F308 Pride", // joiners inside an emoji stay
		"\U0001F1E8\U0001F1F5 SHADOWSOCKS":       fr + " SHADOWSOCKS",                      // Clipperton looks like France
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKCPLinkCarriesMask(t *testing.T) {
	in := &model.Inbound{Tag: "kcp", Protocol: model.ProtoVLESS, Port: 2000, CoreID: 1, Enabled: true,
		Settings: model.InboundSettings{Network: "kcp", KCPHeader: "wechat", KCPSeed: "s3cret"}}
	eps := Resolve(testUser(), []*model.Inbound{in}, nil, oneNode(), "h")
	l := Link(testUser(), eps[0])
	u, err := url.Parse(l)
	if err != nil {
		t.Fatal(err)
	}
	fm := u.Query().Get("fm")
	if u.Query().Get("type") != "kcp" || u.Query().Has("headerType") || !strings.Contains(fm, `"mkcp-legacy"`) ||
		!strings.Contains(fm, `"header":"wechat"`) || !strings.Contains(fm, `"value":"s3cret"`) {
		t.Fatalf("kcp link: %s", l)
	}
}

// A CDN host (Fastly-style): TLS, SNI and Host of the CDN, xhttp extra and
// TLS fragmentation all reach the link.
func TestCDNHostLink(t *testing.T) {
	in := &model.Inbound{Tag: "xh", Protocol: model.ProtoVLESS, Port: 8443, Enabled: true, Settings: model.InboundSettings{
		Network: "xhttp", Path: "/", XHTTPMode: "auto", XPaddingBytes: "100-1000", XScMaxEachPostBytes: "1000000", XNoSSEHeader: true}}
	c := withHost(in, model.HostSettings{Remark: "EU", Port: 443, Security: "tls", SNI: []string{"apps.apple.com"},
		Host: []string{"me.global.ssl.fastly.net"}, ALPN: []string{"h3"}, Fingerprint: "chrome",
		Fragment: &model.Fragment{Packets: "tlshello", Length: "3-3", Interval: "0-1"}})
	l, err := url.Parse(Link(testUser(), Endpoint{Inbound: c, Host: "151.101.3.6", Remark: "EU"}))
	if err != nil {
		t.Fatal(err)
	}
	q := l.Query()
	want := map[string]string{"type": "xhttp", "security": "tls", "sni": "apps.apple.com", "host": "me.global.ssl.fastly.net",
		"alpn": "h3", "fp": "chrome", "mode": "auto", "path": "/", "fragment": "3-3,0-1,tlshello",
		"extra": `{"scMaxEachPostBytes":"1000000","xPaddingBytes":"100-1000"}`,
		"fm":    `{"tcp":[{"settings":{"delay":"0-1","length":"3-3","packets":"tlshello"},"type":"fragment"}]}`}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	if l.Host != "151.101.3.6:443" {
		t.Errorf("host %s", l.Host)
	}
}

// Happ shows a host's description under the link name; other apps get the
// plain name.
func TestHappDescription(t *testing.T) {
	in := &model.Inbound{Tag: "v", Protocol: model.ProtoVLESS, Port: 443, Enabled: true, CoreID: 1,
		Hosts: []model.Host{{Enabled: true, HostSettings: model.HostSettings{Remark: "Germany", Address: []string{"1.2.3.4"},
			Description: "For {USERNAME} — YouTube without ads, very fast"}}}}
	vm := &model.Inbound{Tag: "m", Protocol: model.ProtoVMess, Port: 80, Enabled: true, CoreID: 1,
		Hosts: []model.Host{{Enabled: true, HostSettings: model.HostSettings{Remark: "NL", Address: []string{"1.2.3.4"}, Description: "Happ the best"}}}}
	u := testUser()
	eps := Resolve(u, []*model.Inbound{in, vm}, nil, oneNode(), "x")
	if len(eps) != 2 {
		t.Fatalf("%d endpoints", len(eps))
	}
	if l := Link(u, eps[0]); strings.Contains(l, "serverDescription") || !strings.HasSuffix(l, "#Germany") {
		t.Errorf("plain link: %s", l)
	}
	happ := ForHapp(eps)
	l := Link(u, happ[0])
	want := "For alice — YouTube without ad" // cut to 30 characters
	if !strings.HasSuffix(l, "#Germany?serverDescription="+base64.StdEncoding.EncodeToString([]byte(want))) {
		t.Errorf("happ link: %s", l)
	}
	// Happ reads the name as is: emoji and spaces stay, "?" is escaped
	in.Hosts[0].Remark = "🇭🇰 UDP SPEED🚀 ?"
	l = Link(u, ForHapp(Resolve(u, []*model.Inbound{in}, nil, oneNode(), "x"))[0])
	if !strings.Contains(l, "#🇭🇰 UDP SPEED🚀 %3F?serverDescription=") {
		t.Errorf("happ link: %s", l)
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(Link(u, happ[1]), "vmess://"))
	var v map[string]string
	if err := json.Unmarshal(raw, &v); err != nil || v["serverDescription"] != "Happ the best" || v["ps"] != "NL" {
		t.Errorf("vmess: %s", raw)
	}
}

// Keys with the same name get #1, #2… top to bottom; a disabled host does
// not keep its number, and a name used once is left alone.
func TestSameNamesNumbered(t *testing.T) {
	host := func(id int64, name, addr string, enabled bool) model.Host {
		return model.Host{ID: id, Priority: int(id), Enabled: enabled, HostSettings: model.HostSettings{Remark: name, Address: []string{addr}}}
	}
	in := &model.Inbound{Tag: "v", Protocol: model.ProtoVLESS, Port: 443, Enabled: true, CoreID: 1,
		Hosts: []model.Host{host(1, "France", "1.1.1.1", true), host(2, "Germany", "2.2.2.2", true), host(3, "France", "3.3.3.3", true), host(4, "France", "4.4.4.4", true)}}
	names := func() []string {
		var out []string
		for _, ep := range Resolve(testUser(), []*model.Inbound{in}, nil, oneNode(), "x") {
			out = append(out, ep.Host+" "+ep.Remark)
		}
		return out
	}
	want := []string{"1.1.1.1 France #1", "2.2.2.2 Germany", "3.3.3.3 France #2", "4.4.4.4 France #3"}
	if got := names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v", got)
	}
	in.Hosts[0].Enabled = false
	want = []string{"2.2.2.2 Germany", "3.3.3.3 France #1", "4.4.4.4 France #2"}
	if got := names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("after disabling the first: %v", got)
	}
	in.Hosts[2].Enabled = false
	want = []string{"2.2.2.2 Germany", "4.4.4.4 France"}
	if got := names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("one left: %v", got)
	}
	// a host can keep its name: it is neither numbered nor counted
	in.Hosts[0].Enabled, in.Hosts[2].Enabled = true, true
	in.Hosts[2].NoNumber = true
	want = []string{"1.1.1.1 France #1", "2.2.2.2 Germany", "3.3.3.3 France", "4.4.4.4 France #2"}
	if got := names(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("one kept as is: %v", got)
	}
}

// A host may give a key per address, and keys of nodes that are down can be
// left out, never all of them.
func TestAllAddressesAndOnline(t *testing.T) {
	exit := int64(3)
	in := &model.Inbound{Tag: "v", Protocol: model.ProtoVLESS, Port: 443, Enabled: true, CoreID: 1, Hosts: []model.Host{
		{ID: 1, Enabled: true, HostSettings: model.HostSettings{Remark: "DE", Address: []string{"1.1.1.1", "2.2.2.2"}}},
	}}
	nodes := map[int64]*model.Node{
		1: {ID: 1, CoreID: 1, Address: "1.1.1.1"}, 2: {ID: 2, CoreID: 1, Address: "2.2.2.2"}, 3: {ID: 3, CoreID: 2, Address: "3.3.3.3"},
	}
	off := map[int64]bool{}
	keys := func() string {
		var out []string
		for _, ep := range ResolveOnline(testUser(), []*model.Inbound{in}, nil, nodes, "x", func(n *model.Node) bool { return off[n.ID] }) {
			out = append(out, ep.Host+" "+ep.Remark)
		}
		return strings.Join(out, "|")
	}
	if n := len(Resolve(testUser(), []*model.Inbound{in}, nil, nodes, "x")); n != 1 {
		t.Fatalf("one address by default, got %d", n)
	}
	in.Hosts[0].AllAddresses = true
	both := "1.1.1.1 DE #1|2.2.2.2 DE #2"
	if got := keys(); got != both {
		t.Fatalf("all addresses: %s", got)
	}
	off[1] = true
	if got := keys(); got != "2.2.2.2 DE" {
		t.Fatalf("first node down: %s", got)
	}
	off[2] = true
	if got := keys(); got != both {
		t.Fatalf("all nodes down: %s", got)
	}
	// a domain of its own works while any node behind it does
	in.Hosts[0].Address = []string{"cdn.example.com"}
	off[2] = false
	other := &model.Inbound{Tag: "w", Protocol: model.ProtoVLESS, Port: 444, Enabled: true, CoreID: 1, Hosts: []model.Host{
		{ID: 2, Enabled: true, HostSettings: model.HostSettings{Remark: "exit", Address: []string{"2.2.2.2"}}},
	}, Settings: model.InboundSettings{ExitNodeID: &exit}}
	off[3] = true
	eps := ResolveOnline(testUser(), []*model.Inbound{in, other}, nil, nodes, "x", func(n *model.Node) bool { return off[n.ID] })
	if len(eps) != 1 || eps[0].Host != "cdn.example.com" {
		t.Fatalf("exit node down: %+v", eps)
	}
}
