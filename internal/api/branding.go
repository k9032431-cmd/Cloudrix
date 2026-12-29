package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/store"
	"github.com/k9032431-cmd/cloudrix/internal/sub"
)

const brandingKey = "subscription"

// branding is what client apps (Happ, v2RayTun, Streisand, …) show for the
// subscription: its title, an announcement and links. Admins edit it in Settings.
type branding struct {
	Title       string `json:"title"`
	Announce    string `json:"announce"` // supports user variables, see sub.RenderTemplate
	UpdateHours int    `json:"update_hours"`
	SupportURL  string `json:"support_url"`
	WebPageURL  string `json:"web_page_url"`

	// Key protection. HappOnly serves configs to Happ only and keeps the
	// public subscription page from showing keys or the plain address.
	HappOnly bool `json:"happ_only"`
	// StrictHWID refuses apps that send no device ID (V2Box, Hiddify, …)
	// to users with a device limit. Off, they get keys and are listed by
	// app name; only Happ-style devices count against the limit.
	StrictHWID bool `json:"strict_hwid"`
	// HideOffline leaves out keys whose node (or cascade exit node) has no
	// contact with the panel, unless that would leave the user with none.
	HideOffline bool `json:"hide_offline"`
	// MirrorURL is a proxy on another domain (e.g. on a node) that
	// forwards subscription requests here with their headers, so device
	// IDs work where the panel's domain is blocked. The proxy proves itself
	// with MirrorSecret to pass on the user's real IP.
	MirrorURL    string `json:"mirror_url,omitempty"`
	MirrorSecret string `json:"mirror_secret,omitempty"`
	// Happ provider features (need a Provider ID from happ-proxy.com):
	// hide server settings in the app and keep HWID reporting on.
	ProviderID   string `json:"provider_id"`
	HideSettings bool   `json:"hide_settings"`
	AlwaysHWID   bool   `json:"always_hwid"`
	// How Happ measures ping (also a provider feature): proxy, proxy-head,
	// tcp or icmp; the proxy mode (default, double, keepalive: only the
	// already open connection is timed); the URL fetched through the proxy.
	PingType string `json:"ping_type,omitempty"`
	PingMode string `json:"ping_mode,omitempty"`
	PingURL  string `json:"ping_url,omitempty"`
}

// happProvider lists the Happ provider settings (header name, value); Happ
// accepts them only together with the provider ID, which comes first.
func (b branding) happProvider() [][2]string {
	if b.ProviderID == "" {
		return nil
	}
	out := [][2]string{{"providerid", b.ProviderID}}
	if b.HideSettings {
		out = append(out, [2]string{"hide-settings", "1"})
	}
	if b.AlwaysHWID {
		out = append(out, [2]string{"subscription-always-hwid-enable", "1"})
	}
	for _, kv := range [][2]string{{"ping-type", b.PingType}, {"proxy-ping-mode", b.PingMode}, {"check-url-via-proxy", b.PingURL}} {
		if kv[1] != "" {
			out = append(out, kv)
		}
	}
	return out
}

// happProviderComments puts the provider settings in a subscription body,
// for when headers do not reach Happ (a Drive copy, a proxy that drops
// them): "#providerid <id>" as Happ documents it, the rest as "#name: value".
func (b branding) happProviderComments() []string {
	var out []string
	for i, kv := range b.happProvider() {
		if i == 0 {
			out = append(out, "#providerid "+kv[1])
		} else {
			out = append(out, "#"+kv[0]+": "+kv[1])
		}
	}
	return out
}

var providerIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)

func (s *Server) defaultBranding() branding {
	return branding{Title: s.cfg.SubTitle, UpdateHours: s.cfg.SubUpdateHours}
}

func (s *Server) loadBranding(ctx context.Context) error {
	b := s.defaultBranding()
	raw, err := s.store.GetSetting(ctx, brandingKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			return err
		}
	}
	s.brandMu.Lock()
	s.brand = b
	s.brandMu.Unlock()
	return nil
}

func (s *Server) branding() branding {
	s.brandMu.RLock()
	defer s.brandMu.RUnlock()
	return s.brand
}

// userAnnounce renders the announcement for one user.
func (b branding) userAnnounce(u *model.User) string {
	return strings.TrimSpace(sub.RenderTemplate(b.Announce, u))
}

func b64Header(v string) string {
	return "base64:" + base64.StdEncoding.EncodeToString([]byte(v))
}

func validLink(v string) bool {
	if v == "" {
		return true
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" && u.Opaque == "" {
		return false
	}
	switch u.Scheme {
	case "https", "http", "tg":
		return true
	}
	return false
}

func (s *Server) handleGetBranding(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.branding())
}

func (s *Server) handleUpdateBranding(w http.ResponseWriter, r *http.Request) {
	var in branding
	if !decode(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Announce = strings.TrimSpace(strings.ReplaceAll(in.Announce, "\r\n", "\n"))
	in.SupportURL, in.WebPageURL = strings.TrimSpace(in.SupportURL), strings.TrimSpace(in.WebPageURL)
	in.ProviderID = strings.TrimSpace(in.ProviderID)
	in.PingURL = strings.TrimSpace(in.PingURL)
	in.MirrorURL = strings.TrimRight(strings.TrimSpace(in.MirrorURL), "/")
	in.MirrorSecret = strings.TrimSpace(in.MirrorSecret)
	if in.MirrorURL != "" && in.MirrorSecret == "" {
		if in.MirrorSecret = s.branding().MirrorSecret; in.MirrorSecret == "" {
			in.MirrorSecret = randomHex(24)
		}
	}
	switch {
	case in.Title == "" || utf8.RuneCountInString(in.Title) > 64:
		writeError(w, http.StatusBadRequest, "title must be 1-64 characters")
		return
	case utf8.RuneCountInString(in.Announce) > 1000:
		writeError(w, http.StatusBadRequest, "announcement is too long (max 1000 characters)")
		return
	case in.UpdateHours < 1 || in.UpdateHours > 168:
		writeError(w, http.StatusBadRequest, "update interval must be 1-168 hours")
		return
	case !validLink(in.SupportURL) || !validLink(in.WebPageURL):
		writeError(w, http.StatusBadRequest, "links must start with https://, http:// or tg://")
		return
	case !providerIDRe.MatchString(in.ProviderID):
		writeError(w, http.StatusBadRequest, "provider ID: letters, digits, _ and - only")
		return
	case !slices.Contains([]string{"", "proxy", "proxy-head", "tcp", "icmp"}, in.PingType) ||
		!slices.Contains([]string{"", "default", "double", "keepalive"}, in.PingMode):
		writeError(w, http.StatusBadRequest, "unknown ping type or mode")
		return
	case in.PingURL != "" && !strings.HasPrefix(in.PingURL, "https://") && !strings.HasPrefix(in.PingURL, "http://"):
		writeError(w, http.StatusBadRequest, "ping URL must start with https:// or http://")
		return
	case in.MirrorURL != "" && !strings.HasPrefix(in.MirrorURL, "https://"):
		writeError(w, http.StatusBadRequest, "mirror URL must start with https://")
		return
	case in.MirrorSecret != "" && len(in.MirrorSecret) < 16:
		writeError(w, http.StatusBadRequest, "mirror secret must be at least 16 characters")
		return
	case (in.HideSettings || in.AlwaysHWID || in.PingType != "" || in.PingMode != "") && in.ProviderID == "":
		writeError(w, http.StatusBadRequest, "hiding settings and forced HWID need a Happ provider ID")
		return
	}
	raw, _ := json.Marshal(in)
	if err := s.store.SetSetting(r.Context(), brandingKey, string(raw)); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.brandMu.Lock()
	s.brand = in
	s.brandMu.Unlock()
	s.audit(r, "settings.subscription", "", "")
	s.drive.Trigger() // Drive copies carry the title and announcement too
	writeJSON(w, http.StatusOK, in)
}

// brandingFor is the branding a user's subscription shows: the panel's,
// with the title of the admin (dealer) who owns the user when they set one.
func (s *Server) brandingFor(ctx context.Context, u *model.User) branding {
	b := s.branding()
	if u.AdminID == 0 {
		return b
	}
	if a, err := s.store.GetAdmin(ctx, u.AdminID); err == nil && a.SubTitle != "" {
		b.Title = a.SubTitle
	}
	return b
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Headers a subscription mirror sets: its secret, and the IP of the client
// it forwards.
const (
	mirrorSecretHeader = "X-Cloudrix-Mirror"
	mirrorIPHeader     = "X-Cloudrix-Client-Ip"
)

// subClientIP is the IP of whoever fetched the subscription: the mirror's
// client when the request came through the mirror, else the peer.
func (s *Server) subClientIP(r *http.Request) string {
	if s.viaMirror(r) {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(mirrorIPHeader))); ip != nil {
			return ip.String()
		}
	}
	return clientIP(r)
}

// viaMirror reports whether the request came through the subscription
// mirror, proven by its secret.
func (s *Server) viaMirror(r *http.Request) bool {
	secret := s.branding().MirrorSecret
	got := r.Header.Get(mirrorSecretHeader)
	return secret != "" && got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
}

// mirrorURL is the user's subscription through the mirror, if one is set.
func (s *Server) mirrorURL(u *model.User) string {
	base := s.mirrorBase()
	if base == "" {
		return ""
	}
	return base + "/" + u.SubToken
}

// mirrorBase is subBase through the mirror, empty without one.
func (s *Server) mirrorBase() string {
	base := s.branding().MirrorURL
	if base == "" {
		return ""
	}
	return base + s.cfg.SubPath
}
