package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/store"
	"github.com/k9032431-cmd/cloudrix/internal/sub"
)

func (s *Server) subURL(r *http.Request, u *model.User) string {
	return s.subBase(r) + "/" + u.SubToken
}

// subBase is the public address all subscription links start with.
func (s *Server) subBase(r *http.Request) string {
	base := s.cfg.SubPublicURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + s.cfg.SubPath
}

// endpoints resolves the inbounds a user can connect to; inactive users get none.
func (s *Server) endpoints(ctx context.Context, u *model.User) ([]sub.Endpoint, error) {
	if !u.Active() || s.suspendedAdmins(ctx)[u.AdminID] {
		return nil, nil
	}
	inbounds, err := s.store.ListInbounds(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.store.GroupMap(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*model.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	if s.branding().HideOffline {
		return sub.ResolveOnline(u, inbounds, groups, byID, s.cfg.DefaultHost, nodeDown), nil
	}
	return sub.Resolve(u, inbounds, groups, byID, s.cfg.DefaultHost), nil
}

// staleNodeMessage is the message of a node whose agent stopped calling in.
const staleNodeMessage = "no contact from the node agent"

// nodeDown reports a node that cannot serve clients as far as the panel
// knows: disabled, out of contact or never installed. Other node errors do
// not count: most of them concern a single inbound.
func nodeDown(n *model.Node) bool {
	switch n.Status {
	case model.NodeDisabled:
		return true
	case model.NodeError:
		return n.Message == staleNodeMessage
	case model.NodeConnecting:
		return n.LastSeen == nil
	}
	return false
}

// isHapp reports whether the request comes from the Happ client.
func isHapp(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.UserAgent()), "happ")
}

// isCloudrixApp reports whether the request comes from Cloudrix VPN, which
// hides keys and, like Happ, checks certificate pins.
func isCloudrixApp(r *http.Request) bool {
	return strings.HasPrefix(r.UserAgent(), "CloudrixVPN/")
}

// detectFormat picks the subscription format from ?format= or the client User-Agent.
func detectFormat(r *http.Request) string {
	if f := r.URL.Query().Get("format"); f != "" {
		return f
	}
	ua := strings.ToLower(r.UserAgent())
	switch {
	case strings.Contains(ua, "clash"), strings.Contains(ua, "mihomo"), strings.Contains(ua, "stash"), strings.Contains(ua, "flclash"):
		return "clash"
	case strings.Contains(ua, "sing-box"), strings.Contains(ua, "sfa/"), strings.Contains(ua, "sfi/"), strings.Contains(ua, "sfm/"), strings.Contains(ua, "karing"):
		return "singbox"
	case strings.Contains(ua, "mozilla") && strings.Contains(r.Header.Get("Accept"), "text/html"):
		return "page"
	}
	return "base64"
}

func (s *Server) subscriptionUser(w http.ResponseWriter, r *http.Request) (*model.User, bool) {
	token := chi.URLParam(r, "token")
	if len(token) < 16 || len(token) > 64 {
		http.NotFound(w, r)
		return nil, false
	}
	u, err := s.store.GetUserBySubToken(r.Context(), token)
	if err != nil {
		if err != store.ErrNotFound {
			s.log.Error("subscription lookup", "err", err)
		}
		http.NotFound(w, r)
		return nil, false
	}
	return u, true
}

func (s *Server) handleSubscription(w http.ResponseWriter, r *http.Request) {
	u, ok := s.subscriptionUser(w, r)
	if !ok {
		return
	}
	format := detectFormat(r)
	if format == "page" {
		s.serveSPA(w, r) // the web UI renders a subscription page for browsers
		return
	}

	if err := s.store.MarkSubscriptionFetched(r.Context(), u.ID, r.UserAgent()); err != nil {
		s.log.Warn("mark subscription fetched", "err", err)
	}

	eps, err := s.endpoints(r.Context(), u)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if isHapp(r) {
		eps = sub.ForHapp(eps)
	} else if !isCloudrixApp(r) {
		eps = sub.ForOther(eps)
	}

	// HWID device limit: clients such as Happ and v2RayTun send x-hwid.
	// A refused client gets one dummy key named after the reason, so any
	// app shows the user why instead of an empty list.
	var refused string
	if u.AppOnly {
		refused = msgAppOnly
	} else if hwid := r.Header.Get("x-hwid"); hwid != "" {
		allowed, err := s.store.TouchDevice(r.Context(), u.ID, store.Device{
			HWID: hwid, Platform: r.Header.Get("x-device-os"), OSVersion: r.Header.Get("x-ver-os"),
			DeviceModel: r.Header.Get("x-device-model"), UserAgent: r.UserAgent(), IP: s.subClientIP(r),
		}, u.DeviceLimit)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		if !allowed {
			refused = msgDeviceLimit
		}
	} else if u.DeviceLimit > 0 && s.branding().StrictHWID {
		// Without an HWID the limit cannot be enforced; refuse rather than leak.
		refused = msgNoHWID
	} else if d, ok := appDevice(r, s.subClientIP(r)); ok {
		// No device ID: list the app so the admin sees who uses what. It
		// never counts against the limit (the nodes still cap online IPs).
		if _, err := s.store.TouchDevice(r.Context(), u.ID, d, 0); err != nil {
			s.log.Warn("record app device", "err", err)
		}
	}

	// Protected mode: only Happ gets configs, and it is told to hide them.
	if refused == "" && s.branding().HappOnly && !isHapp(r) && !isCloudrixApp(r) {
		refused = msgHappOnly
	}
	if refused != "" {
		eps = nil
		w.Header().Set("Announce", b64Header(refused))
	}

	s.writeSubHeaders(r.Context(), w, u)
	switch format {
	case "clash":
		body, err := sub.Clash(u, eps)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "render failed")
			return
		}
		w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
		_, _ = w.Write(body)
	case "singbox":
		body, err := sub.SingBox(u, eps)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "render failed")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	case "links":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(strings.Join(withNotice(sub.Links(u, eps), refused), "\n")))
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		lines := withNotice(sub.Links(u, eps), refused)
		if isHapp(r) {
			// Happ also reads the provider ID from the body, which survives
			// proxies and CDNs that drop unknown response headers.
			lines = append(s.branding().happProviderComments(), lines...)
		}
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n")))))
	}
}

func (s *Server) writeSubHeaders(ctx context.Context, w http.ResponseWriter, u *model.User) {
	h := w.Header()
	b := s.brandingFor(ctx, u)
	var expire int64
	if u.ExpireAt != nil {
		expire = u.ExpireAt.Unix()
	}
	h.Set("Subscription-Userinfo", fmt.Sprintf("upload=0; download=%d; total=%d; expire=%d", u.UsedTraffic, u.DataLimit, expire))
	h.Set("Profile-Title", b64Header(b.Title))
	h.Set("Profile-Update-Interval", fmt.Sprint(b.UpdateHours))
	// A device-limit warning set earlier takes priority over the admin's announcement.
	if h.Get("Announce") == "" {
		if a := b.userAnnounce(u); a != "" {
			h.Set("Announce", b64Header(a))
		}
	}
	if b.SupportURL != "" {
		h.Set("Support-Url", b.SupportURL)
	}
	if b.WebPageURL != "" {
		h.Set("Profile-Web-Page-Url", b.WebPageURL)
	}
	for _, kv := range b.happProvider() {
		h.Set(kv[0], kv[1])
	}
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, u.Username))
	h.Set("Cache-Control", "no-store")
}

type subscriptionInfo struct {
	Username      string              `json:"username"`
	Status        model.UserStatus    `json:"status"`
	DataLimit     int64               `json:"data_limit"`
	UsedTraffic   int64               `json:"used_traffic"`
	ExpireAt      *time.Time          `json:"expire_at"`
	ResetStrategy model.ResetStrategy `json:"reset_strategy"`
	URL           string              `json:"url,omitempty"`
	HappLink      string              `json:"happ_link,omitempty"` // encrypted: Happ hides the keys inside
	Protected     bool                `json:"protected"`
	AppOnly       bool                `json:"app_only,omitempty"`
	DriveURL      string              `json:"gdrive_url,omitempty"` // backup link through googleapis.com
	Title         string              `json:"title"`
	Announce      string              `json:"announce,omitempty"`
	SupportURL    string              `json:"support_url,omitempty"`
	Links         []string            `json:"links"`
	WireGuard     []string            `json:"wireguard"` // inbound tags with downloadable .conf
}

// handleSubscriptionInfo powers the public subscription page.
func (s *Server) handleSubscriptionInfo(w http.ResponseWriter, r *http.Request) {
	u, ok := s.subscriptionUser(w, r)
	if !ok {
		return
	}
	eps, err := s.endpoints(r.Context(), u)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	info := subscriptionInfo{
		Username: u.Username, Status: u.Status, DataLimit: u.DataLimit, UsedTraffic: u.UsedTraffic,
		ExpireAt: u.ExpireAt, ResetStrategy: u.ResetStrategy, URL: s.subURL(r, u), Links: []string{}, WireGuard: []string{},
	}
	if s.viaMirror(r) {
		info.URL = s.mirrorURL(u) // the page was opened through the mirror: offer that link
	}
	b := s.brandingFor(r.Context(), u)
	info.Title, info.Announce, info.SupportURL = b.Title, b.userAnnounce(u), b.SupportURL
	if u.AppOnly {
		info.AppOnly, info.Protected, info.URL = true, true, ""
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, info)
		return
	}
	if link, err := s.happ.Link(r.Context(), info.URL); err == nil {
		info.HappLink = link
	} else {
		s.log.Warn("happ link", "err", err)
	}
	if b.HappOnly {
		// Keys stay hidden: no plain address, no Drive copy, no raw links.
		info.Protected, info.URL = true, ""
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, info)
		return
	}
	if d := s.userDrive(r.Context(), u); d.URL != "" {
		info.DriveURL = d.URL
	}
	// With a device limit, links would bypass HWID checks, so only the URL is shown.
	if u.DeviceLimit == 0 {
		info.Links = append(info.Links, sub.Links(u, eps)...)
		for _, ep := range eps {
			if ep.Inbound.Protocol == model.ProtoWireGuard {
				info.WireGuard = append(info.WireGuard, ep.Inbound.Tag)
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleWireGuardConf(w http.ResponseWriter, r *http.Request) {
	u, ok := s.subscriptionUser(w, r)
	if !ok {
		return
	}
	if u.DeviceLimit > 0 || u.AppOnly || s.branding().HappOnly {
		http.NotFound(w, r)
		return
	}
	eps, err := s.endpoints(r.Context(), u)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	tag := strings.TrimSuffix(chi.URLParam(r, "tag"), ".conf")
	for _, ep := range eps {
		if ep.Inbound.Tag == tag && ep.Inbound.Protocol == model.ProtoWireGuard {
			conf, err := sub.WireGuardConf(u, ep)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.conf"`, u.Username, tag))
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(conf))
			return
		}
	}
	http.NotFound(w, r)
}

// Why a subscription came without keys, shown as the name of a dummy key
// and as the app's announcement.
const (
	msgDeviceLimit = "⛔ Лимит устройств: ключ уже используется на другом устройстве"
	msgNoHWID      = "⛔ Приложение не передаёт Device ID. Используйте Happ"
	msgHappOnly    = "⛔ Откройте эту подписку в приложении Happ"
	msgAppOnly     = "⛔ Подписка работает только в приложении Cloudrix VPN"
)

// withNotice replaces the links with one key that cannot connect and is
// named after the reason, when the subscription was refused.
func withNotice(links []string, reason string) []string {
	if reason == "" {
		return links
	}
	return []string{"vless://00000000-0000-0000-0000-000000000000@127.0.0.1:1?type=tcp&security=none#" + url.PathEscape(reason)}
}

// appDevice stands in for a device that sends no ID (V2Box, Hiddify, …):
// it is keyed by the app's User-Agent, so each app (and version) on the
// user's devices is one entry. Store.AppDevicePrefix marks such entries.
func appDevice(r *http.Request, ip string) (store.Device, bool) {
	ua := strings.TrimSpace(r.UserAgent())
	if ua == "" || strings.Contains(strings.ToLower(ua), "mozilla") {
		return store.Device{}, false // browsers open the page, not the keys
	}
	sum := sha256.Sum256([]byte(ua))
	return store.Device{
		HWID:      store.AppDevicePrefix + hex.EncodeToString(sum[:8]),
		Platform:  platformFromUA(ua),
		UserAgent: ua,
		IP:        ip,
	}, true
}

// platformFromUA guesses the OS from an app's User-Agent.
func platformFromUA(ua string) string {
	l := strings.ToLower(ua)
	for _, p := range []struct{ key, name string }{
		{"android", "Android"}, {"iphone", "iOS"}, {"ipad", "iPadOS"}, {"ios", "iOS"},
		{"windows", "Windows"}, {"mac", "macOS"}, {"darwin", "macOS"}, {"linux", "Linux"},
	} {
		if strings.Contains(l, p.key) {
			return p.name
		}
	}
	return ""
}
