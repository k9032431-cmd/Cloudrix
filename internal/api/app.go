package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/jobs"
	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/store"
	"github.com/k9032431-cmd/cloudrix/internal/sub"
)

// The API of the Cloudrix VPN app. A phone makes a P-256 key in its secure
// storage and signs every request with it; the key is the phone's identity.
// Errors are short codes the app translates.

const (
	appClockSkew  = 10 * time.Minute
	appMoveEvery  = 30 * 24 * time.Hour // how often customers can move by themselves
	appMoveValid  = 24 * time.Hour
	appCopyPrefix = "CX1."
)

// Reasons a code cannot be used by this phone, sent as the error code.
var (
	errSellerBlocked = errors.New("bad_code")
	errOtherSeller   = errors.New("other_seller")
	errUserBlocked   = errors.New("blocked")
	errNoEnd         = errors.New("no_end_date")
)

type appRequest struct {
	Code     string `json:"code"`
	DeviceID string `json:"device_id"`
	Model    string `json:"model"`
	OS       string `json:"os"`
}

func appError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	// the time lets a phone with a wrong clock sign again
	writeJSON(w, status, map[string]any{"error": code, "time": time.Now().Unix()})
}

// appSigned checks the phone's signature over the action, time and body.
func (s *Server) appSigned(w http.ResponseWriter, r *http.Request, action string) (key string, req appRequest, ok bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		appError(w, http.StatusBadRequest, "bad_request")
		return "", req, false
	}
	key = r.Header.Get("X-App-Key")
	der, err1 := base64.StdEncoding.DecodeString(key)
	sig, err2 := base64.StdEncoding.DecodeString(r.Header.Get("X-App-Sign"))
	ts, err3 := strconv.ParseInt(r.Header.Get("X-App-Time"), 10, 64)
	parsed, err4 := x509.ParsePKIXPublicKey(der)
	pub, isEC := parsed.(*ecdsa.PublicKey)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || !isEC || pub.Curve != elliptic.P256() {
		appError(w, http.StatusBadRequest, "bad_request")
		return "", req, false
	}
	sum := sha256.Sum256(body)
	msg := sha256.Sum256([]byte("cloudrix-app\n" + action + "\n" + strconv.FormatInt(ts, 10) + "\n" + hex.EncodeToString(sum[:])))
	if !ecdsa.VerifyASN1(pub, msg[:], sig) {
		appError(w, http.StatusUnauthorized, "bad_signature")
		return "", req, false
	}
	if d := time.Since(time.Unix(ts, 0)); d > appClockSkew || d < -appClockSkew {
		appError(w, http.StatusUnauthorized, "clock")
		return "", req, false
	}
	if json.Unmarshal(body, &req) != nil {
		appError(w, http.StatusBadRequest, "bad_request")
		return "", req, false
	}
	// one spelling per key, whatever base64 the client sent
	der, _ = x509.MarshalPKIXPublicKey(pub)
	return base64.StdEncoding.EncodeToString(der), req, true
}

// appPhone authenticates a phone that has already used a code.
func (s *Server) appPhone(w http.ResponseWriter, r *http.Request, action string) (*store.AppPhone, *model.User, bool) {
	key, _, ok := s.appSigned(w, r, action)
	if !ok {
		return nil, nil, false
	}
	ph, err := s.store.PhoneByKey(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		appError(w, http.StatusUnauthorized, "not_activated") // moved to another phone, or deleted
		return nil, nil, false
	}
	if err == nil {
		var u *model.User
		if u, err = s.store.GetUser(r.Context(), ph.UserID); err == nil {
			return ph, u, true
		}
	}
	s.log.Error("app phone", "err", err)
	appError(w, http.StatusInternalServerError, "server")
	return nil, nil, false
}

func (s *Server) handleAppActivate(w http.ResponseWriter, r *http.Request) {
	ip := s.subClientIP(r)
	if !s.codeLimit.allow(ip) {
		appError(w, http.StatusTooManyRequests, "too_many")
		return
	}
	key, req, ok := s.appSigned(w, r, "activate")
	if !ok {
		return
	}
	ph := store.AppPhone{Key: key, DeviceID: req.DeviceID, Model: req.Model, OS: req.OS, IP: ip,
		DriveKey: base64.StdEncoding.EncodeToString(auth.RandomBytes(32))}
	res, err := s.store.RedeemAppCode(r.Context(), hashCode(req.Code), ph, applyCode)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotFound), errors.Is(err, errSellerBlocked):
		s.codeLimit.fail(ip)
		appError(w, http.StatusNotFound, "bad_code")
		return
	case errors.Is(err, store.ErrCodeUsed):
		s.codeLimit.fail(ip)
		appError(w, http.StatusConflict, "code_used")
		return
	case errors.Is(err, store.ErrCodeExpired):
		appError(w, http.StatusGone, "code_expired")
		return
	case errors.Is(err, store.ErrPhoneBusy):
		appError(w, http.StatusConflict, "phone_busy")
		return
	case errors.Is(err, errOtherSeller), errors.Is(err, errUserBlocked), errors.Is(err, errNoEnd):
		appError(w, http.StatusConflict, err.Error())
		return
	default:
		s.log.Error("use app code", "err", err)
		appError(w, http.StatusInternalServerError, "server")
		return
	}
	if !res.Repeat {
		s.usersChanged(res.User.ID)
	}
	if res.Bound {
		u := *res.User
		go s.newAppCopy(&u)
	}
	s.writeAppServers(w, r, res.User)
}

// applyCode works out what a code does to its user (nil: a new one).
func applyCode(c *store.AppCode, seller *model.Admin, u *model.User) (*model.User, error) {
	now := time.Now().UTC().Truncate(time.Second) // as the database keeps it
	if seller.Disabled || seller.Suspended(now) != "" {
		return nil, errSellerBlocked
	}
	if u != nil && u.Status == model.StatusDisabled {
		return nil, errUserBlocked
	}
	switch {
	case u == nil:
		exp := now.AddDate(0, 0, c.Days)
		u = &model.User{
			Username: "app-" + auth.RandomHex(5), SubToken: auth.RandomToken(24), Credentials: auth.NewCredentials(),
			Status: model.StatusActive, DataLimit: c.DataLimit, ExpireAt: &exp, ResetStrategy: model.ResetNone,
			DeviceLimit: 1, GroupIDs: c.GroupIDs, Note: c.Note, AdminID: c.AdminID,
		}
	case c.Kind == store.CodeUser:
		// the days and the traffic stay; every old link and key dies
		u.SubToken, u.Credentials, u.DeviceLimit = auth.RandomToken(24), auth.NewCredentials(), 1
	default:
		if err := renew(c, seller, u, now); err != nil {
			return nil, err
		}
	}
	jobs.Apply(u, now)
	return u, nil
}

// renew adds a code's days and traffic to the phone's subscription.
func renew(c *store.AppCode, seller *model.Admin, u *model.User, now time.Time) error {
	if seller.ID != u.AdminID && seller.Role != model.RoleSudo {
		return errOtherSeller // it would count against the other seller's limits
	}
	switch {
	case u.Status == model.StatusOnHold:
		u.OnHoldDuration += int64(c.Days) * 86400
	case u.ExpireAt == nil:
		return errNoEnd
	default:
		base := *u.ExpireAt
		if base.Before(now) {
			base = now
		}
		exp := base.AddDate(0, 0, c.Days)
		u.ExpireAt = &exp
	}
	switch {
	case c.DataLimit == 0:
		u.DataLimit = 0
	case u.DataLimit == 0:
		u.DataLimit = u.UsedTraffic + c.DataLimit
	default:
		u.DataLimit = max(u.DataLimit, u.UsedTraffic) + c.DataLimit
	}
	return nil
}

func (s *Server) handleAppServers(w http.ResponseWriter, r *http.Request) {
	ph, u, ok := s.appPhone(w, r, "servers")
	if !ok {
		return
	}
	if err := s.store.TouchPhone(r.Context(), ph.UserID, s.subClientIP(r), r.UserAgent()); err != nil {
		s.log.Warn("touch app phone", "err", err)
	}
	s.writeAppServers(w, r, u)
}

func (s *Server) handleAppMove(w http.ResponseWriter, r *http.Request) {
	ph, u, ok := s.appPhone(w, r, "move")
	if !ok {
		return
	}
	if u.Status == model.StatusDisabled {
		appError(w, http.StatusConflict, "blocked")
		return
	}
	exp := time.Now().UTC().Add(appMoveValid)
	c := newCode(store.CodeUser, u.AdminID)
	c.UserID, c.ByPhone, c.ExpiresAt = &u.ID, true, &exp
	err := s.store.ReplaceUserCode(r.Context(), c, appMoveEvery)
	if errors.Is(err, store.ErrMoveLimit) {
		next := time.Now()
		if ph.MovedAt != nil {
			next = ph.MovedAt.Add(appMoveEvery)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusConflict, map[string]any{"error": "move_limit", "time": time.Now().Unix(), "next": next})
		return
	}
	if err != nil {
		s.log.Error("app move code", "err", err)
		appError(w, http.StatusInternalServerError, "server")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"code": c.Code, "link": s.appLinkBase(r) + c.Code, "expires_at": c.ExpiresAt})
}

// appServers is what the phone keeps: its servers and subscription.
type appServers struct {
	Title      string           `json:"title"`
	Announce   string           `json:"announce,omitempty"`
	SupportURL string           `json:"support_url,omitempty"`
	Status     model.UserStatus `json:"status"`
	ExpireAt   *time.Time       `json:"expire_at"`
	DataLimit  int64            `json:"data_limit"`
	Used       int64            `json:"used_traffic"`
	Servers    []string         `json:"servers"`
	// Where to ask next time: panel addresses, then the encrypted Drive copy.
	Panels   []string `json:"panels,omitempty"`
	DriveURL string   `json:"drive_url,omitempty"`
	DriveKey string   `json:"drive_key,omitempty"`
}

func (s *Server) appServersOf(ctx context.Context, u *model.User) (*appServers, error) {
	eps, err := s.endpoints(ctx, u)
	if err != nil {
		return nil, err
	}
	b := s.brandingFor(ctx, u)
	out := &appServers{Title: b.Title, Announce: b.userAnnounce(u), SupportURL: b.SupportURL,
		Status: u.Status, ExpireAt: u.ExpireAt, DataLimit: u.DataLimit, Servers: sub.Links(u, eps)}
	if out.Servers == nil {
		out.Servers = []string{}
	}
	return out, nil
}

func (s *Server) writeAppServers(w http.ResponseWriter, r *http.Request, u *model.User) {
	out, err := s.appServersOf(r.Context(), u)
	var ph *store.AppPhone
	if err == nil {
		ph, err = s.store.PhoneOfUser(r.Context(), u.ID)
	}
	if err != nil {
		s.log.Error("app servers", "err", err)
		appError(w, http.StatusInternalServerError, "server")
		return
	}
	out.Used = u.UsedTraffic
	if s.viaMirror(r) && s.cfg.SubPublicURL == "" {
		out.Panels = []string{s.mirrorBase() + "/app/v1"} // the panel's own address is not known here
	} else {
		out.Panels = []string{s.subBase(r) + "/app/v1"}
		if m := s.mirrorBase(); m != "" {
			out.Panels = append(out.Panels, m+"/app/v1")
		}
	}
	out.DriveURL, out.DriveKey = s.userDrive(r.Context(), u).URL, ph.DriveKey
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// renderAppCopy is the Drive file of an app-only user: the same servers,
// encrypted with the key only its phone has.
func (s *Server) renderAppCopy(ctx context.Context, u *model.User) ([]byte, error) {
	ph, err := s.store.PhoneOfUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(ph.DriveKey)
	if err != nil {
		return nil, err
	}
	data, err := s.appServersOf(ctx, u)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return sealAppCopy(key, plain)
}

// sealAppCopy encrypts with AES-256-GCM. The nonce comes from the content, so
// an unchanged subscription gives the same file and is not uploaded again.
func sealAppCopy(key, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("cloudrix-drive-nonce"))
	mac.Write(plain)
	nonce := mac.Sum(nil)[:gcm.NonceSize()]
	sealed := gcm.Seal(nonce, nonce, plain, []byte(appCopyPrefix))
	return []byte(appCopyPrefix + base64.StdEncoding.EncodeToString(sealed)), nil
}

// newAppCopy replaces the user's Drive file after a phone took over: the old
// link dies and the new phone gets a file of its own.
func (s *Server) newAppCopy(u *model.User) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err := s.drive.rotate(ctx, u)
	if err == nil && s.drive.ready() {
		_, err = s.drive.syncUser(ctx, u, true)
	}
	if err != nil {
		s.log.Warn("app drive copy", "user", u.Username, "err", err)
	}
}

// appLinkBase starts activation links. The code follows after "#", which
// browsers do not send, so it stays out of server logs.
func (s *Server) appLinkBase(r *http.Request) string {
	if m := s.mirrorBase(); m != "" {
		return m + "/app#"
	}
	return s.subBase(r) + "/app#"
}

const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // no I, L, O, U: easy to read out

// newCode makes a code of 12 random characters, shown as XXXX-XXXX-XXXX.
func newCode(kind string, adminID int64) *store.AppCode {
	raw := auth.RandomBytes(12)
	for i, b := range raw {
		raw[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}
	c := string(raw)
	return &store.AppCode{Code: c[:4] + "-" + c[4:8] + "-" + c[8:], Hash: hashCode(c), Last4: c[8:], Kind: kind, AdminID: adminID}
}

// hashCode forgives case, dashes, spaces and look-alike letters.
func hashCode(code string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r == 'O':
			return '0'
		case r == 'I' || r == 'L':
			return '1'
		case strings.ContainsRune(codeAlphabet, r):
			return r
		}
		return -1
	}, strings.ToUpper(code))
	sum := sha256.Sum256([]byte("cloudrix-app-code:" + clean))
	return hex.EncodeToString(sum[:])
}
