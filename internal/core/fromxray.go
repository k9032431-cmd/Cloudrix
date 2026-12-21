package core

import (
	"crypto/mlkem"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/curve25519"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// ImportedInbound is one inbound read from an Xray config, in the shape of
// an inbound template: the panel adds it as a new inbound. Clients are not
// taken: the panel puts its own users on every inbound.
type ImportedInbound struct {
	Tag      string                `json:"tag"`
	Protocol model.Protocol        `json:"protocol"`
	Listen   string                `json:"listen"`
	Port     int                   `json:"port"`
	Enabled  bool                  `json:"enabled"`
	Remark   string                `json:"remark"`
	Settings model.InboundSettings `json:"settings"`
	Warnings []string              `json:"warnings,omitempty"`
}

var badTagChars = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// Generate marks a secret the importing panel must make anew, as in an
// inbound template.
const Generate = "GENERATE"

// FromXray reads Xray inbounds: one inbound object, an array of them, or a
// whole config with an "inbounds" list. Inbounds the panel does not serve
// (api, socks, dokodemo-door, …) are left out and named in skipped.
func FromXray(data []byte) (out []ImportedInbound, skipped []string, err error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("not valid JSON: %w", err)
	}
	var list []any
	switch v := raw.(type) {
	case []any:
		list = v
	case map[string]any:
		if ibs, ok := v["inbounds"].([]any); ok {
			list = ibs
		} else {
			list = []any{v}
		}
	default:
		return nil, nil, fmt.Errorf("expected an inbound object, a list of inbounds or a config with \"inbounds\"")
	}
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("inbound %d is not an object", i+1)
		}
		ib, why := fromXrayInbound(m)
		if why != "" {
			name := str(m, "tag")
			if name == "" {
				name = fmt.Sprintf("#%d", i+1)
			}
			skipped = append(skipped, name+": "+why)
			continue
		}
		out = append(out, ib)
	}
	if len(out) == 0 && len(skipped) == 0 {
		return nil, nil, fmt.Errorf("no inbounds found")
	}
	return out, skipped, nil
}

func fromXrayInbound(m map[string]any) (ImportedInbound, string) {
	ib := ImportedInbound{Tag: str(m, "tag"), Listen: str(m, "listen"), Enabled: true}
	ib.Port, _ = intOf(m["port"])
	if ib.Port <= 0 || ib.Port > 65535 {
		return ib, "needs a single port number (1-65535)"
	}
	set := obj(m, "settings")
	s := &ib.Settings
	warn := func(f string, a ...any) { ib.Warnings = append(ib.Warnings, fmt.Sprintf(f, a...)) }

	proto := strings.ToLower(str(m, "protocol"))
	switch proto {
	case "vless":
		ib.Protocol = model.ProtoVLESS
		if d := str(set, "decryption"); d != "" && d != "none" {
			enc, err := vlessClientEncryption(d)
			if err != nil {
				warn("VLESS Encryption left off: %v", err)
			} else {
				s.VLESSDecryption, s.VLESSEncryption = d, enc
			}
		}
		if f := firstClientFlow(set); f != "" {
			s.Flow = f
		}
		s.Fallbacks = fallbacks(set)
	case "vmess":
		ib.Protocol = model.ProtoVMess
	case "trojan":
		ib.Protocol = model.ProtoTrojan
		s.Fallbacks = fallbacks(set)
	case "shadowsocks":
		ib.Protocol = model.ProtoShadowsocks
		s.SSMethod = str(set, "method")
		if s.SSMethod == "" {
			// the old style puts the method on each client
			if cs, ok := set["clients"].([]any); ok && len(cs) > 0 {
				if c, ok := cs[0].(map[string]any); ok {
					s.SSMethod = str(c, "method")
				}
			}
		}
		if strings.HasPrefix(s.SSMethod, "2022-") {
			s.SSServerKey = str(set, "password")
			if s.SSServerKey == "" {
				s.SSServerKey = Generate
			}
		}
		if n := str(set, "network"); n != "" && n != "tcp,udp" {
			s.SSNetwork = n
		}
	case "hysteria", "hysteria2":
		ib.Protocol = model.ProtoHysteria2
	default:
		return ib, fmt.Sprintf("protocol %q is not one the panel serves", proto)
	}

	st := obj(m, "streamSettings")
	if ib.Protocol == model.ProtoHysteria2 {
		hysteriaFromXray(st, s)
	} else if ib.Protocol != model.ProtoShadowsocks {
		if why := streamFromXray(st, s, warn); why != "" {
			return ib, why
		}
	}
	if so := obj(st, "sockopt"); so != nil {
		s.AcceptProxyProtocol = boolOf(so["acceptProxyProtocol"])
		s.TCPFastOpen = boolOf(so["tcpFastOpen"])
		s.TCPCongestion = str(so, "tcpcongestion")
		s.TCPKeepAliveInterval, _ = intOf(so["tcpKeepAliveInterval"])
	}
	if sn := obj(m, "sniffing"); sn != nil {
		s.Sniffing = &model.Sniffing{
			Enabled:      boolOf(sn["enabled"]),
			DestOverride: strs(sn["destOverride"]),
			MetadataOnly: boolOf(sn["metadataOnly"]),
			RouteOnly:    boolOf(sn["routeOnly"]),
		}
	}
	// the panel takes tags of letters, digits, _ . - only
	ib.Tag = strings.Trim(badTagChars.ReplaceAllString(ib.Tag, "-"), "-")
	if len(ib.Tag) > 64 {
		ib.Tag = ib.Tag[:64]
	}
	if ib.Tag == "" {
		ib.Tag = fmt.Sprintf("%s-%d", ib.Protocol, ib.Port)
	}
	return ib, ""
}

// streamFromXray reads the transport and security of a vless / vmess /
// trojan inbound.
func streamFromXray(st map[string]any, s *model.InboundSettings, warn func(string, ...any)) string {
	network := strings.ToLower(str(st, "network"))
	switch network {
	case "", "raw", "tcp":
		network = "tcp"
	case "splithttp":
		network = "xhttp"
	case "mkcp":
		network = "kcp"
	case "ws", "xhttp", "grpc", "httpupgrade", "kcp":
	default:
		return fmt.Sprintf("transport %q is not supported (use tcp, ws, xhttp, grpc, httpupgrade or kcp)", network)
	}
	s.Network = network
	switch network {
	case "ws":
		ws := obj(st, "wsSettings")
		s.Path = str(ws, "path")
		s.Host = str(ws, "host")
		if s.Host == "" {
			s.Host = str(obj(ws, "headers"), "Host")
		}
		s.WSHeartbeat, _ = intOf(ws["heartbeatPeriod"])
	case "httpupgrade":
		hu := obj(st, "httpupgradeSettings")
		s.Path, s.Host = str(hu, "path"), str(hu, "host")
	case "grpc":
		s.ServiceName = str(obj(st, "grpcSettings"), "serviceName")
	case "xhttp":
		x := obj(st, "xhttpSettings")
		if x == nil {
			x = obj(st, "splithttpSettings")
		}
		s.Path, s.Host = str(x, "path"), str(x, "host")
		if mode := str(x, "mode"); mode != "auto" {
			s.XHTTPMode = mode
		}
		// the extra fields sit in "extra", or right in xhttpSettings in
		// older configs
		for _, e := range []map[string]any{x, obj(x, "extra")} {
			if e == nil {
				continue
			}
			if v := rangeOf(e["xPaddingBytes"]); v != "" {
				s.XPaddingBytes = v
			}
			if v := rangeOf(e["scMaxEachPostBytes"]); v != "" {
				s.XScMaxEachPostBytes = v
			}
			if v := rangeOf(e["scStreamUpServerSecs"]); v != "" {
				s.XScStreamUpServerSec = v
			}
			if v, ok := intOf(e["scMaxBufferedPosts"]); ok {
				s.XScMaxBufferedPosts = v
			}
			s.XNoSSEHeader = s.XNoSSEHeader || boolOf(e["noSSEHeader"])
			s.XNoGRPCHeader = s.XNoGRPCHeader || boolOf(e["noGRPCHeader"])
			xmuxFrom(obj(e, "xmux"), s)
		}
	case "kcp":
		k := obj(st, "kcpSettings")
		s.KCPMTU, _ = intOf(k["mtu"])
		s.KCPTTI, _ = intOf(k["tti"])
		s.KCPUplink, _ = intOf(k["uplinkCapacity"])
		s.KCPDownlink, _ = intOf(k["downlinkCapacity"])
		s.KCPReadBuffer, _ = intOf(k["readBufferSize"])
		s.KCPWriteBuffer, _ = intOf(k["writeBufferSize"])
		s.KCPCongestion = boolOf(k["congestion"])
		if h := str(obj(k, "header"), "type"); h != "" && h != "none" {
			s.KCPHeader = h
		}
		s.KCPSeed = str(k, "seed")
	case "tcp":
		h := obj(obj(st, "tcpSettings"), "header")
		if h == nil {
			h = obj(obj(st, "rawSettings"), "header")
		}
		if str(h, "type") == "http" {
			s.HeaderType = "http"
			req := obj(h, "request")
			if p := strs(req["path"]); len(p) > 0 {
				s.Path = p[0]
			}
			s.Host = strings.Join(strs(obj(req, "headers")["Host"]), ",")
		}
	}

	switch str(st, "security") {
	case "tls":
		s.Security = "tls"
		t := obj(st, "tlsSettings")
		s.SNI = str(t, "serverName")
		s.ALPN = strs(t["alpn"])
		s.TLSMinVersion, s.TLSMaxVersion = str(t, "minVersion"), str(t, "maxVersion")
		s.TLSCipherSuites = str(t, "cipherSuites")
		s.TLSRejectUnknownSNI = boolOf(t["rejectUnknownSni"])
		if cs, ok := t["certificates"].([]any); ok && len(cs) > 0 {
			if c, ok := cs[0].(map[string]any); ok {
				s.CertFile, s.KeyFile = str(c, "certificateFile"), str(c, "keyFile")
				if s.CertFile == "" {
					warn("TLS certificate given inline: the node's self-signed one is used; set cert and key files to use your own")
				}
			}
		}
	case "reality":
		s.Security = "reality"
		r := obj(st, "realitySettings")
		s.RealityDest = str(r, "target")
		if s.RealityDest == "" {
			s.RealityDest = rangeOf(r["dest"])
		}
		s.RealityServerNames = strs(r["serverNames"])
		if len(s.RealityServerNames) > 0 {
			s.SNI = s.RealityServerNames[0]
		}
		s.RealityShortIDs = strs(r["shortIds"])
		s.RealityShow = boolOf(r["show"])
		s.RealityXver, _ = intOf(r["xver"])
		s.RealityMinClientVer, s.RealityMaxClientVer = str(r, "minClientVer"), str(r, "maxClientVer")
		s.RealityMaxTimeDiff, _ = intOf(r["maxTimeDiff"])
		s.RealityPrivateKey = str(r, "privateKey")
		if pub, err := x25519Public(s.RealityPrivateKey); err == nil {
			s.RealityPublicKey = pub
		} else {
			if s.RealityPrivateKey != "" {
				warn("REALITY private key unreadable: a new key pair is made")
			}
			s.RealityPrivateKey, s.RealityPublicKey = Generate, Generate
		}
		if len(s.RealityShortIDs) == 0 {
			s.RealityShortIDs = []string{Generate}
		}
		if str(r, "mldsa65Seed") != "" {
			warn("REALITY mldsa65Seed left out: set it again in the editor if you need it")
		}
	case "", "none":
		s.Security = "none"
	default:
		return fmt.Sprintf("security %q is not supported", str(st, "security"))
	}
	return ""
}

// hysteriaFromXray reads Xray's hysteria (v2) stream.
func hysteriaFromXray(st map[string]any, s *model.InboundSettings) {
	hy := obj(st, "hysteriaSettings")
	s.UpMbps = mbps(hy["up"])
	s.DownMbps = mbps(hy["down"])
	if ms := obj(hy, "masquerade"); ms != nil {
		if str(ms, "type") == "file" {
			s.Masquerade = "file://" + str(ms, "dir")
		} else {
			s.Masquerade = str(ms, "url")
		}
	}
	if t := obj(st, "tlsSettings"); t != nil {
		s.ALPN = strs(t["alpn"])
	}
	if udp, ok := obj(st, "finalmask")["udp"].([]any); ok {
		for _, u := range udp {
			if m, ok := u.(map[string]any); ok && str(m, "type") == "salamander" {
				s.Obfs, s.ObfsPassword = "salamander", str(obj(m, "settings"), "password")
				if s.ObfsPassword == "" {
					s.ObfsPassword = Generate
				}
			}
		}
	}
}

// xmuxFrom copies xhttp's connection reuse settings.
func xmuxFrom(x map[string]any, s *model.InboundSettings) {
	if x == nil {
		return
	}
	for k, dst := range map[string]*string{
		"maxConcurrency": &s.XMuxMaxConcurrency, "maxConnections": &s.XMuxMaxConnections,
		"cMaxReuseTimes": &s.XMuxCMaxReuseTimes, "hMaxRequestTimes": &s.XMuxHMaxRequestTimes,
		"hMaxReusableSecs": &s.XMuxHMaxReusableSecs, "hKeepAlivePeriod": &s.XMuxHKeepAlivePeriod,
	} {
		if v := rangeOf(x[k]); v != "" {
			*dst = v
		}
	}
}

// vlessClientEncryption works out the client "encryption" that matches a
// server "decryption": the public half of its last key.
func vlessClientEncryption(dec string) (string, error) {
	parts := strings.Split(dec, ".")
	if len(parts) < 4 || parts[0] != "mlkem768x25519plus" {
		return "", fmt.Errorf("decryption must look like mlkem768x25519plus.native.600s.<key>")
	}
	key, err := base64.RawURLEncoding.DecodeString(parts[len(parts)-1])
	if err != nil {
		return "", fmt.Errorf("key is not base64")
	}
	var pub []byte
	switch len(key) {
	case 32: // X25519 private key
		pub, err = curve25519.X25519(key, curve25519.Basepoint)
	case 64: // ML-KEM-768 seed
		var dk *mlkem.DecapsulationKey768
		if dk, err = mlkem.NewDecapsulationKey768(key); err == nil {
			pub = dk.EncapsulationKey().Bytes()
		}
	default:
		err = fmt.Errorf("key has %d bytes, expected 32 or 64", len(key))
	}
	if err != nil {
		return "", err
	}
	return "mlkem768x25519plus." + parts[1] + ".0rtt." + base64.RawURLEncoding.EncodeToString(pub), nil
}

func x25519Public(priv string) (string, error) {
	k, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(priv, "="))
	if err != nil || len(k) != 32 {
		return "", fmt.Errorf("bad key")
	}
	p, err := curve25519.X25519(k, curve25519.Basepoint)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(p), nil
}

func firstClientFlow(set map[string]any) string {
	cs, _ := set["clients"].([]any)
	for _, c := range cs {
		if m, ok := c.(map[string]any); ok {
			if f := str(m, "flow"); f != "" {
				return f
			}
		}
	}
	return ""
}

func fallbacks(set map[string]any) []model.Fallback {
	fs, _ := set["fallbacks"].([]any)
	var out []model.Fallback
	for _, f := range fs {
		m, ok := f.(map[string]any)
		if !ok {
			continue
		}
		fb := model.Fallback{Name: str(m, "name"), ALPN: str(m, "alpn"), Path: str(m, "path"), Dest: rangeOf(m["dest"])}
		fb.Xver, _ = intOf(m["xver"])
		if fb.Dest != "" {
			out = append(out, fb)
		}
	}
	return out
}

// small readers for decoded JSON

func obj(m map[string]any, k string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[k].(map[string]any)
	return v
}

func str(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	v, _ := m[k].(string)
	return strings.TrimSpace(v)
}

func strs(v any) []string {
	switch t := v.(type) {
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func intOf(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		return n, err == nil
	}
	return 0, false
}

func boolOf(v any) bool {
	b, _ := v.(bool)
	return b
}

// rangeOf reads a value Xray takes as a number or a "from-to" string.
func rangeOf(v any) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case string:
		return strings.TrimSpace(t)
	case map[string]any: // {"from": 100, "to": 1000}
		from, ok1 := intOf(t["from"])
		to, ok2 := intOf(t["to"])
		if ok1 && ok2 {
			return fmt.Sprintf("%d-%d", from, to)
		}
	}
	return ""
}

// mbps reads "100 mbps" or a plain number.
func mbps(v any) int {
	if n, ok := intOf(v); ok {
		return n
	}
	s, _ := v.(string)
	f := strings.Fields(strings.ToLower(s))
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(f[0])
	if len(f) > 1 && strings.HasPrefix(f[1], "g") {
		n *= 1000
	}
	return n
}
