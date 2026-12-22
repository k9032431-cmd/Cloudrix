package sub

import (
	"net/url"
	"strings"
	"testing"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// Hysteria2 without a domain: the node's self-signed certificate, a host
// that sets SNI www.google.com; the link pins the certificate.
func TestHysteriaWithGoogleSNI(t *testing.T) {
	pin := strings.Repeat("cd", 32)
	in := &model.Inbound{ID: 1, Tag: "hy2", Protocol: model.ProtoHysteria2, Port: 855, CoreID: 1, Enabled: true,
		Settings: model.InboundSettings{Masquerade: "https://www.google.com"},
		Hosts: []model.Host{{ID: 1, Enabled: true, HostSettings: model.HostSettings{
			Remark: "DE", Address: []string{"5.75.180.135"}, SNI: []string{"www.google.com"}}}}}
	nodes := map[int64]*model.Node{1: {ID: 1, CoreID: 1, Address: "5.75.180.135", CertSHA256: pin}}
	eps := Resolve(testUser(), []*model.Inbound{in}, nil, nodes, "h")
	if len(eps) != 1 {
		t.Fatalf("endpoints: %d", len(eps))
	}
	l := Link(testUser(), eps[0])
	for _, want := range []string{"@5.75.180.135:855", "sni=www.google.com", "pinSHA256=" + pin} {
		if !strings.Contains(l, want) {
			t.Errorf("link lacks %s: %s", want, l)
		}
	}
	if strings.Contains(l, "insecure") {
		t.Errorf("Happ cannot connect with insecure: %s", l)
	}
	if o := Link(testUser(), ForOther(eps)[0]); strings.Contains(o, "pinSHA256") || !strings.Contains(o, "insecure=1") {
		t.Errorf("link for other apps: %s", o)
	}
}

// Salamander goes in "obfs" only: Happ on iPhone fails with an "fm" copy.
func TestHysteriaSalamanderLink(t *testing.T) {
	in := &model.Inbound{ID: 1, Tag: "hy2", Protocol: model.ProtoHysteria2, Port: 50010, CoreID: 1, Enabled: true,
		Settings: model.InboundSettings{Obfs: "salamander", ObfsPassword: "p4ss"},
		Hosts: []model.Host{{ID: 1, Enabled: true, HostSettings: model.HostSettings{
			Remark: "DE", Address: []string{"5.75.180.135"}, SNI: []string{"www.bing.com"}}}}}
	nodes := map[int64]*model.Node{1: {ID: 1, CoreID: 1, Address: "5.75.180.135", CertSHA256: strings.Repeat("ab", 32)}}
	eps := Resolve(testUser(), []*model.Inbound{in}, nil, nodes, "h")
	l := Link(testUser(), eps[0])
	u, err := url.Parse(l)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("security") != "tls" || q.Get("sni") != "www.bing.com" || q.Get("obfs") != "salamander" || q.Get("obfs-password") != "p4ss" {
		t.Fatalf("link: %s", l)
	}
	if q.Has("fm") || q.Has("insecure") || q.Get("pinSHA256") != strings.Repeat("ab", 32) {
		t.Fatalf("link: %s", l)
	}
	// no SNI on the host: the default
	in.Hosts[0].SNI = nil
	if q := mustQuery(t, Link(testUser(), Resolve(testUser(), []*model.Inbound{in}, nil, nodes, "h")[0])); q.Get("sni") != DefaultHysteriaSNI {
		t.Fatalf("sni = %q", q.Get("sni"))
	}
}

func mustQuery(t *testing.T, link string) url.Values {
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}
