package sub

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// Links renders one share link per endpoint.
func Links(u *model.User, eps []Endpoint) []string {
	var out []string
	for _, ep := range eps {
		if l := Link(u, ep); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Base64Links is the classic v2ray subscription body.
func Base64Links(u *model.User, eps []Endpoint) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(Links(u, eps), "\n")))
}

// happName keeps a link name readable for Happ, escaping only what would
// end it early or be read as an escape.
var happName = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F", "\n", "", "\r", "")

// pinCert makes TLS links pin the node's self-signed certificate: Xray 26
// dropped allowInsecure, so such links would not import otherwise.
func pinCert(q url.Values, ep Endpoint) {
	if ep.CertPin == "" || q.Get("security") != "tls" {
		return
	}
	q.Del("allowInsecure")
	q.Set("pcs", ep.CertPin)
}

func Link(u *model.User, ep Endpoint) string {
	in, s := ep.Inbound, ep.Inbound.Settings
	hostPort := net.JoinHostPort(ep.Host, strconv.Itoa(in.Port))
	frag := "#" + url.PathEscape(ep.Remark)
	if ep.Happ && ep.Description != "" {
		// Happ: "#name?serverDescription=<base64>"; it finds the
		// description only when the name is written as is, not
		// percent-encoded
		frag = "#" + happName.Replace(ep.Remark) + "?serverDescription=" + base64.StdEncoding.EncodeToString([]byte(ep.Description))
	}
	c := u.Credentials

	switch in.Protocol {
	case model.ProtoVLESS:
		q := transportQuery(s)
		pinCert(q, ep)
		q.Set("encryption", orDefault(s.VLESSEncryption, "none"))
		if s.Flow != "" && network(s) == "tcp" && s.Security != "none" && s.Security != "" {
			q.Set("flow", s.Flow)
		}
		return "vless://" + c.UUID + "@" + hostPort + "?" + q.Encode() + frag

	case model.ProtoTrojan:
		q := transportQuery(s)
		pinCert(q, ep)
		return "trojan://" + url.PathEscape(c.Password) + "@" + hostPort + "?" + q.Encode() + frag

	case model.ProtoVMess:
		v := map[string]string{
			"v": "2", "ps": ep.Remark, "add": ep.Host, "port": strconv.Itoa(in.Port), "id": c.UUID,
			"aid": "0", "scy": "auto", "net": network(s), "type": headerType(s), "host": s.Host,
			"path": pathOrService(s), "tls": tlsField(s), "sni": s.SNI, "alpn": strings.Join(s.ALPN, ","), "fp": s.Fingerprint,
		}
		if ep.Happ && ep.Description != "" {
			v["serverDescription"] = ep.Description
		}
		b, _ := json.Marshal(v)
		return "vmess://" + base64.StdEncoding.EncodeToString(b)

	case model.ProtoShadowsocks:
		userinfo := base64.RawURLEncoding.EncodeToString([]byte(SSMethod(s) + ":" + SSClientPassword(s, c.Password)))
		return "ss://" + userinfo + "@" + hostPort + frag

	case model.ProtoHysteria2:
		// sni always set, salamander only in "obfs" (an "fm" copy made Happ on
		// iPhone fail). The node's self-signed certificate is pinned, and never
		// together with insecure=1: Xray 26 dropped allowInsecure, so Happ
		// cannot connect with it. sing-box apps ignore the pin and need it.
		q := url.Values{}
		q.Set("security", "tls")
		q.Set("sni", orDefault(s.SNI, DefaultHysteriaSNI))
		if s.Obfs != "" {
			q.Set("obfs", s.Obfs)
			q.Set("obfs-password", s.ObfsPassword)
		}
		switch {
		case ep.CertPin != "" && !ep.SkipVerify:
			q.Set("pinSHA256", ep.CertPin)
		case s.AllowInsecure || ep.CertPin != "":
			q.Set("insecure", "1")
		}
		return "hysteria2://" + url.PathEscape(c.Password) + "@" + hostPort + "/?" + q.Encode() + frag

	case model.ProtoTUIC:
		q := url.Values{}
		q.Set("congestion_control", orDefault(s.CongestionCtrl, "bbr"))
		q.Set("udp_relay_mode", "native")
		q.Set("alpn", strings.Join(orDefaultSlice(s.ALPN, []string{"h3"}), ","))
		setNonEmpty(q, "sni", s.SNI)
		if s.AllowInsecure {
			q.Set("allow_insecure", "1")
		}
		return "tuic://" + c.UUID + ":" + url.PathEscape(c.Password) + "@" + hostPort + "?" + q.Encode() + frag

	case model.ProtoWireGuard:
		addr, err := WGAddress(s.WGNetwork, u.ID)
		if err != nil {
			return ""
		}
		q := url.Values{}
		q.Set("publickey", s.WGPublicKey)
		q.Set("address", addr)
		if s.MTU > 0 {
			q.Set("mtu", strconv.Itoa(s.MTU))
		}
		return "wireguard://" + url.PathEscape(c.WGPrivateKey) + "@" + hostPort + "?" + q.Encode() + frag
	}
	return ""
}

// WireGuardConf renders a classic wg-quick config for one endpoint.
func WireGuardConf(u *model.User, ep Endpoint) (string, error) {
	s := ep.Inbound.Settings
	addr, err := WGAddress(s.WGNetwork, u.ID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = " + u.Credentials.WGPrivateKey + "\n")
	b.WriteString("Address = " + addr + "\n")
	b.WriteString("DNS = " + orDefault(s.WGDNS, "1.1.1.1") + "\n")
	if s.MTU > 0 {
		b.WriteString("MTU = " + strconv.Itoa(s.MTU) + "\n")
	}
	b.WriteString("\n[Peer]\n")
	b.WriteString("PublicKey = " + s.WGPublicKey + "\n")
	b.WriteString("AllowedIPs = 0.0.0.0/0, ::/0\n")
	b.WriteString("Endpoint = " + net.JoinHostPort(ep.Host, strconv.Itoa(ep.Inbound.Port)) + "\n")
	b.WriteString("PersistentKeepalive = 25\n")
	return b.String(), nil
}

func network(s model.InboundSettings) string {
	return orDefault(s.Network, "tcp")
}

func headerType(s model.InboundSettings) string {
	return orDefault(s.HeaderType, "none")
}

func pathOrService(s model.InboundSettings) string {
	switch network(s) {
	case "grpc":
		return s.ServiceName
	}
	return s.Path
}

func tlsField(s model.InboundSettings) string {
	if s.Security == "tls" {
		return "tls"
	}
	return ""
}

// transportQuery renders the shared v2ray URI scheme parameters.
func transportQuery(s model.InboundSettings) url.Values {
	q := url.Values{}
	q.Set("type", network(s))
	switch network(s) {
	case "ws", "httpupgrade":
		setNonEmpty(q, "path", s.Path)
		setNonEmpty(q, "host", s.Host)
	case "xhttp":
		setNonEmpty(q, "path", s.Path)
		setNonEmpty(q, "host", s.Host)
		setNonEmpty(q, "mode", s.XHTTPMode)
		// the client half of xhttp's extra settings
		extra := map[string]any{}
		if s.XPaddingBytes != "" {
			extra["xPaddingBytes"] = s.XPaddingBytes
		}
		if s.XScMaxEachPostBytes != "" {
			extra["scMaxEachPostBytes"] = s.XScMaxEachPostBytes
		}
		if s.XNoGRPCHeader {
			extra["noGRPCHeader"] = true
		}
		if x := XMux(s); x != nil {
			extra["xmux"] = x
		}
		if len(extra) > 0 {
			if b, err := json.Marshal(extra); err == nil {
				q.Set("extra", string(b))
			}
		}
	case "grpc":
		setNonEmpty(q, "serviceName", s.ServiceName)
		q.Set("mode", "gun")
	case "kcp":
		// Xray 26 clients take the mKCP masking from "fm"; no headerType or
		// seed: Xray 26 refuses a config that still carries them
		if fm, err := json.Marshal(KCPMask(s)); err == nil {
			q.Set("fm", string(fm))
		}
	case "tcp":
		if s.HeaderType == "http" {
			q.Set("headerType", "http")
			setNonEmpty(q, "path", s.Path)
			setNonEmpty(q, "host", s.Host)
		}
	}
	security := orDefault(s.Security, "none")
	q.Set("security", security)
	if f := s.Fragment; f != nil && security == "tls" && network(s) != "kcp" {
		// "fragment" for Happ / v2rayN, "fm" (finalmask) for Xray 26 clients
		packets := orDefault(f.Packets, "tlshello")
		q.Set("fragment", strings.Join([]string{f.Length, orDefault(f.Interval, "0"), packets}, ","))
		fm := map[string]any{"tcp": []map[string]any{{"type": "fragment", "settings": map[string]any{
			"packets": packets, "length": f.Length, "delay": orDefault(f.Interval, "0")}}}}
		if b, err := json.Marshal(fm); err == nil {
			q.Set("fm", string(b))
		}
	}
	switch security {
	case "tls":
		setNonEmpty(q, "sni", s.SNI)
		setNonEmpty(q, "fp", s.Fingerprint)
		if len(s.ALPN) > 0 {
			q.Set("alpn", strings.Join(s.ALPN, ","))
		}
		if s.AllowInsecure {
			q.Set("allowInsecure", "1")
		}
	case "reality":
		sni := s.SNI
		if sni == "" && len(s.RealityServerNames) > 0 {
			sni = s.RealityServerNames[0]
		}
		setNonEmpty(q, "sni", sni)
		q.Set("fp", orDefault(s.Fingerprint, "chrome"))
		setNonEmpty(q, "pbk", s.RealityPublicKey)
		setNonEmpty(q, "pqv", s.RealityMldsa65Verify)
		if len(s.RealityShortIDs) > 0 {
			q.Set("sid", s.RealityShortIDs[0])
		}
		setNonEmpty(q, "spx", s.RealitySpiderX)
	}
	return q
}

func setNonEmpty(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func orDefaultSlice(v, def []string) []string {
	if len(v) == 0 {
		return def
	}
	return v
}

// KCPMask is the Xray 26 finalmask of an mKCP inbound; clients use the same
// one (links carry it in "fm").
func KCPMask(s model.InboundSettings) map[string]any {
	// one mkcp-legacy mask per layer, as Xray 26.6+ names them: the header
	// disguise, then the password (none of them = the plain XOR mask)
	var udp []map[string]any
	if s.KCPHeader != "" {
		h := map[string]any{"header": s.KCPHeader}
		if s.KCPHeader == "dns" {
			h["value"] = orDefault(s.KCPHeaderDomain, "www.google.com")
		}
		udp = append(udp, map[string]any{"type": "mkcp-legacy", "settings": h})
	}
	if s.KCPSeed != "" {
		udp = append(udp, map[string]any{"type": "mkcp-legacy", "settings": map[string]any{"value": s.KCPSeed}})
	}
	if len(udp) == 0 {
		udp = append(udp, map[string]any{"type": "mkcp-legacy"})
	}
	return map[string]any{"udp": udp}
}

// DefaultHysteriaSNI is the SNI of a hysteria2 link whose host sets none.
const DefaultHysteriaSNI = "www.bing.com"

// XMux is xhttp's client connection reuse, or nil when none is set. A plain
// number goes out as a number, a range such as 16-32 as a string.
func XMux(s model.InboundSettings) map[string]any {
	x := map[string]any{}
	for k, v := range map[string]string{
		"maxConcurrency": s.XMuxMaxConcurrency, "maxConnections": s.XMuxMaxConnections,
		"cMaxReuseTimes": s.XMuxCMaxReuseTimes, "hMaxRequestTimes": s.XMuxHMaxRequestTimes,
		"hMaxReusableSecs": s.XMuxHMaxReusableSecs, "hKeepAlivePeriod": s.XMuxHKeepAlivePeriod,
	} {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if n, err := strconv.Atoi(v); err == nil {
			x[k] = n
		} else {
			x[k] = v
		}
	}
	if len(x) == 0 {
		return nil
	}
	return x
}
