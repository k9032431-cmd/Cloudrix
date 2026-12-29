package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/gdrive"
	"github.com/k9032431-cmd/cloudrix/internal/model"
)

// phone plays the Cloudrix VPN app.
type phone struct {
	e      *env
	key    *ecdsa.PrivateKey
	device string
	skew   time.Duration
}

func (e *env) phone(device string) *phone {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return &phone{e: e, key: k, device: device}
}

type appReply struct {
	appServers
	Error string `json:"error"`
	Code  string `json:"code"`
	Link  string `json:"link"`
}

func (p *phone) call(action, code string) (int, appReply) {
	body, _ := json.Marshal(appRequest{Code: code, DeviceID: p.device, Model: "Pixel", OS: "16"})
	sum := sha256.Sum256(body)
	ts := fmt.Sprint(time.Now().Add(p.skew).Unix())
	msg := sha256.Sum256([]byte("cloudrix-app\n" + action + "\n" + ts + "\n" + hex.EncodeToString(sum[:])))
	sig, _ := ecdsa.SignASN1(rand.Reader, p.key, msg[:])
	der, _ := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	req, _ := http.NewRequest("POST", p.e.srv.URL+"/sub/app/v1/"+action, bytes.NewReader(body))
	req.Header.Set("X-App-Key", base64.StdEncoding.EncodeToString(der))
	req.Header.Set("X-App-Time", ts)
	req.Header.Set("X-App-Sign", base64.StdEncoding.EncodeToString(sig))
	req.Header.Set("User-Agent", "CloudrixVPN/0.2 Android")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.e.t.Error(err)
		return 0, appReply{}
	}
	defer res.Body.Close()
	var out appReply
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (p *phone) want(action, code string, status int, errCode string) appReply {
	p.e.t.Helper()
	got, out := p.call(action, code)
	if got != status || out.Error != errCode {
		p.e.t.Fatalf("%s: got %d %q, want %d %q", action, got, out.Error, status, errCode)
	}
	return out
}

type codesReply struct {
	Codes []struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	} `json:"codes"`
	Total int `json:"total"`
}

func (e *env) codes(token string, in codesInput) []string {
	e.t.Helper()
	var out codesReply
	if r := e.do("POST", "/api/app/codes", token, in, &out); r.StatusCode != 201 {
		e.t.Fatalf("create codes: %d", r.StatusCode)
	}
	var codes []string
	for _, c := range out.Codes {
		codes = append(codes, c.Code)
	}
	return codes
}

func appEnv(t *testing.T) (*env, string) {
	e := newEnv(t)
	root := e.login("root", "supersecret")
	wg := auth.NewCredentials() // any WireGuard key pair
	for _, in := range []model.Inbound{
		{Tag: "tr", Protocol: model.ProtoTrojan, Port: 443, NodeID: e.node, Enabled: true, Settings: model.InboundSettings{Security: "tls"}},
		{Tag: "wg", Protocol: model.ProtoWireGuard, Port: 51820, NodeID: e.node, Enabled: true,
			Settings: model.InboundSettings{WGPrivateKey: wg.WGPrivateKey, WGPublicKey: wg.WGPublicKey, WGNetwork: "10.8.0.0/24"}},
	} {
		if r := e.do("POST", "/api/inbounds", root, in, nil); r.StatusCode != 201 {
			t.Fatalf("inbound %s: %d", in.Tag, r.StatusCode)
		}
	}
	return e, root
}

func (e *env) onlyUser() *model.User {
	e.t.Helper()
	users, err := e.st.AllUsers(context.Background())
	if err != nil || len(users) != 1 {
		e.t.Fatalf("want one user, got %d (%v)", len(users), err)
	}
	return users[0]
}

// sql edits the database behind the panel's back.
func (e *env) sql(q string, args ...any) {
	e.t.Helper()
	db, err := sql.Open("sqlite", e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func daysFromNow(u *model.User) float64 { return time.Until(*u.ExpireAt).Hours() / 24 }

func TestAppCodeNewUserAndRenewal(t *testing.T) {
	e, root := appEnv(t)
	codes := e.codes(root, codesInput{Plan: "1 month", Days: 30, Count: 2, Note: "Ali"})
	p := e.phone("dev-1")
	// typed by hand: lower case, no dashes, O for 0
	out := p.want("activate", strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(codes[0], "-", " "), "0", "O")), 200, "")
	if len(out.Servers) == 0 || out.Status != model.StatusActive || len(out.Panels) != 1 || !strings.HasSuffix(out.Panels[0], "/sub/app/v1") {
		t.Fatalf("activation: %+v", out)
	}
	u := e.onlyUser()
	if !u.AppOnly || u.DeviceLimit != 1 || u.Note != "Ali" || daysFromNow(u) < 29.9 || daysFromNow(u) > 30.1 {
		t.Fatalf("new user: %+v", u)
	}

	// the answer got lost: the same phone repeats and nothing is added
	p.want("activate", codes[0], 200, "")
	if again := e.onlyUser(); !again.ExpireAt.Equal(*u.ExpireAt) || again.Credentials != u.Credentials {
		t.Fatal("repeating a code changed the user")
	}
	e.phone("dev-2").want("activate", codes[0], 409, "code_used")
	e.phone("").want("activate", codes[0], 409, "code_used")

	// a second code on an active phone adds its days and keeps the keys
	p.want("activate", codes[1], 200, "")
	if r := e.onlyUser(); daysFromNow(r) < 59.9 || r.Credentials != u.Credentials {
		t.Fatalf("renewal: %.1f days", daysFromNow(r))
	}

	// reinstalled: a new key on the same device gets the subscription back,
	// and the old key is out
	re := e.phone("dev-1")
	re.want("servers", "", 401, "not_activated")
	re.want("activate", codes[1], 200, "")
	re.want("servers", "", 200, "")
	p.want("servers", "", 401, "not_activated")

	// used codes keep only their last characters
	var list codesReply
	e.do("GET", "/api/app/codes?used=1", root, nil, &list)
	if list.Total != 2 || list.Codes[0].Code != "" {
		t.Fatalf("used codes: %+v", list)
	}
}

func TestAppCodeUsedTwiceAtOnce(t *testing.T) {
	e, root := appEnv(t)
	code := e.codes(root, codesInput{Days: 7, Count: 1})[0]
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := range 8 {
		p := e.phone(fmt.Sprint("dev-", i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, _ := p.call("activate", code); st == 200 {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d phones used one code", won)
	}
	e.onlyUser()
}

func TestAppExistingUserLeavesOldFormats(t *testing.T) {
	e, root := appEnv(t)
	exp := time.Now().Add(50 * 24 * time.Hour).UTC().Truncate(time.Second)
	var u model.User
	e.do("POST", "/api/users", root, userInput{Username: "ali", ExpireAt: &exp, DataLimit: 1 << 40}, &u)
	fetch := func(path, ua string) string {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		req.Header.Set("User-Agent", ua)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if dec, err := base64.StdEncoding.DecodeString(string(b)); err == nil {
			b = dec
		}
		return res.Status + "\n" + string(b)
	}
	secrets := func(u *model.User) []string {
		return []string{u.Credentials.Password, u.Credentials.UUID, u.Credentials.WGPrivateKey}
	}
	leaks := func(u *model.User) (out []string) {
		sub := "/sub/" + u.SubToken
		for _, path := range []string{sub, sub + "?format=links", sub + "?format=clash", sub + "?format=singbox", sub + "/info", sub + "/wireguard/wg.conf"} {
			for _, ua := range []string{"Happ/3", "v2rayNG/1", "CloudrixVPN/0.2 Android"} {
				body := fetch(path, ua)
				for _, s := range secrets(u) {
					if strings.Contains(body, s) {
						out = append(out, path+" "+ua)
					}
				}
			}
		}
		return out
	}
	var code appReply
	if r := e.do("POST", fmt.Sprintf("/api/users/%d/app/code", u.ID), root, nil, &code); r.StatusCode != 201 {
		t.Fatalf("user code: %d", r.StatusCode)
	}
	// nothing changes before the code is used
	if len(leaks(&u)) == 0 {
		t.Fatal("the normal subscription should still work")
	}
	p := e.phone("dev-1")
	p.want("activate", code.Code, 200, "")
	now, _ := e.st.GetUser(context.Background(), u.ID)
	if !now.AppOnly || !now.ExpireAt.Equal(exp) || now.DataLimit != 1<<40 || now.Credentials == u.Credentials || now.SubToken == u.SubToken {
		t.Fatalf("existing user in the app: %+v", now)
	}
	if got := leaks(now); len(got) > 0 {
		t.Fatalf("keys of an app-only user leak through %v", got)
	}
	if body := fetch("/sub/"+u.SubToken, "Happ/3"); !strings.HasPrefix(body, "404") {
		t.Fatalf("old link still answers: %s", body)
	}
	var links struct {
		Links []string `json:"links"`
		URL   string   `json:"url"`
	}
	e.do("GET", fmt.Sprintf("/api/users/%d/subscription", u.ID), root, nil, &links)
	if len(links.Links) > 0 || links.URL != "" {
		t.Fatalf("panel shows keys: %+v", links)
	}
	if r := e.do("GET", fmt.Sprintf("/api/users/%d/happ-link", u.ID), root, nil, nil); r.StatusCode != 400 {
		t.Fatalf("happ link: %d", r.StatusCode)
	}
	// an edit in the panel must not open the user up again
	e.do("PUT", fmt.Sprintf("/api/users/%d", u.ID), root, userInput{Username: "ali", ExpireAt: &exp, DeviceLimit: 1}, nil)
	if now, _ = e.st.GetUser(context.Background(), u.ID); !now.AppOnly {
		t.Fatal("editing the user dropped app-only")
	}

	// back to a normal subscription
	if r := e.do("DELETE", fmt.Sprintf("/api/users/%d/app", u.ID), root, nil, nil); r.StatusCode != 200 {
		t.Fatalf("release: %d", r.StatusCode)
	}
	p.want("servers", "", 401, "not_activated")
	free, _ := e.st.GetUser(context.Background(), u.ID)
	if free.AppOnly || free.Credentials == now.Credentials || !strings.Contains(fetch("/sub/"+free.SubToken+"?format=links", "v2rayNG/1"), free.Credentials.Password) {
		t.Fatal("released user has no normal subscription")
	}
}

func TestAppMove(t *testing.T) {
	e, root := appEnv(t)
	old := e.phone("dev-1")
	first := e.codes(root, codesInput{Days: 30, Count: 1})[0]
	old.want("activate", first, 200, "")
	before := e.onlyUser()
	stale := old.want("move", "", 200, "").Code
	code := old.want("move", "", 200, "")
	if !strings.HasSuffix(code.Link, "/sub/app#"+code.Code) {
		t.Fatalf("move link: %s", code.Link)
	}
	next := e.phone("dev-2")
	next.want("activate", stale, 404, "bad_code") // only the latest one works
	old.want("servers", "", 200, "")              // until the new phone uses it
	old.want("activate", code.Code, 409, "phone_busy")
	next.want("activate", code.Code, 200, "")
	after := e.onlyUser()
	if after.Credentials == before.Credentials || !after.ExpireAt.Equal(*before.ExpireAt) {
		t.Fatal("a move must change the keys and keep the days")
	}
	old.want("servers", "", 401, "not_activated")
	old.want("activate", first, 409, "code_used") // the first code does not bring it back
	next.want("move", "", 409, "move_limit")

	// the admin can still move it, for a lost phone
	var c appReply
	e.do("POST", fmt.Sprintf("/api/users/%d/app/code", after.ID), root, nil, &c)
	third := e.phone("dev-3")
	third.want("activate", c.Code, 200, "")
	third.want("move", "", 409, "move_limit") // and it does not reset the month
}

func TestAppCodeLimits(t *testing.T) {
	e, root := appEnv(t)
	for _, name := range []string{"shop", "other"} {
		e.do("POST", "/api/admins", root, adminInput{Username: name, Password: "shop-secret", Role: model.RoleReseller, UserLimit: 3}, nil)
	}
	shop, other := e.login("shop", "shop-secret"), e.login("other", "shop-secret")
	codes := e.codes(shop, codesInput{Days: 30, Count: 2})
	if r := e.do("POST", "/api/app/codes", shop, codesInput{Days: 30, Count: 2}, nil); r.StatusCode != 403 {
		t.Fatalf("codes over the user limit: %d", r.StatusCode)
	}
	if r := e.do("POST", "/api/users", shop, userInput{Username: "one"}, nil); r.StatusCode != 201 {
		t.Fatalf("user within the limit: %d", r.StatusCode)
	}
	if r := e.do("POST", "/api/users", shop, userInput{Username: "two"}, nil); r.StatusCode != 403 {
		t.Fatalf("unused codes must hold places: %d", r.StatusCode)
	}
	if r := e.do("PUT", "/api/app/plans", shop, []appPlan{{Name: "x", Days: 1}}, nil); r.StatusCode != 403 {
		t.Fatalf("reseller edits plans: %d", r.StatusCode)
	}

	var mine, theirs codesReply
	e.do("GET", "/api/app/codes", shop, nil, &mine)
	e.do("GET", "/api/app/codes", other, nil, &theirs)
	if mine.Total != 2 || theirs.Total != 0 {
		t.Fatalf("codes seen: %d, by another reseller: %d", mine.Total, theirs.Total)
	}
	del := fmt.Sprintf("/api/app/codes/%d", mine.Codes[0].ID)
	if r := e.do("DELETE", del, other, nil, nil); r.StatusCode != 404 {
		t.Fatalf("cancelled someone else's code: %d", r.StatusCode)
	}
	if r := e.do("DELETE", del, shop, nil, nil); r.StatusCode != 204 {
		t.Fatalf("cancel: %d", r.StatusCode)
	}
	p := e.phone("dev-1")
	p.want("activate", mine.Codes[0].Code, 404, "bad_code")
	for _, c := range codes {
		if c != mine.Codes[0].Code {
			p.want("activate", c, 200, "")
		}
	}
	// a renewal from another reseller would use up the wrong limits
	p.want("activate", e.codes(other, codesInput{Days: 30, Count: 1})[0], 409, "other_seller")
	p.want("activate", e.codes(root, codesInput{Days: 30, Count: 1})[0], 200, "")

	// expired codes and codes of a disabled seller do not work
	late := e.codes(root, codesInput{Days: 30, Count: 1, ValidDays: 1})[0]
	e.sql("UPDATE app_codes SET expires_at = 1 WHERE hash = ?", hashCode(late))
	e.phone("dev-2").want("activate", late, 410, "code_expired")
	c := e.codes(other, codesInput{Days: 30, Count: 1})[0]
	a, _ := e.st.GetAdminByUsername(context.Background(), "other")
	a.Disabled = true
	_ = e.st.UpdateAdmin(context.Background(), a)
	e.phone("dev-3").want("activate", c, 404, "bad_code")

	// a blocked user cannot renew, and keeps the code
	for _, u := range func() []*model.User { l, _ := e.st.AllUsers(context.Background()); return l }() {
		if u.AppOnly {
			u.Status = model.StatusDisabled
			_ = e.st.UpdateUser(context.Background(), u)
		}
	}
	more := e.codes(root, codesInput{Days: 30, Count: 1})[0]
	p.want("activate", more, 409, "blocked")
	if out := p.want("servers", "", 200, ""); len(out.Servers) != 0 || out.Status != model.StatusDisabled {
		t.Fatalf("blocked user gets servers: %+v", out)
	}
	e.phone("dev-4").want("activate", more, 200, "")
}

func TestAppRequestsAreSigned(t *testing.T) {
	e, root := appEnv(t)
	code := e.codes(root, codesInput{Days: 30, Count: 1})[0]
	p := e.phone("dev-1")
	p.skew = time.Hour
	p.want("activate", code, 401, "clock")
	p.skew = 0
	p.want("activate", code, 200, "")

	// someone who knows the public key but not the private one
	der, _ := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	req, _ := http.NewRequest("POST", e.srv.URL+"/sub/app/v1/servers", strings.NewReader("{}"))
	req.Header.Set("X-App-Key", base64.StdEncoding.EncodeToString(der))
	req.Header.Set("X-App-Time", fmt.Sprint(time.Now().Unix()))
	req.Header.Set("X-App-Sign", base64.StdEncoding.EncodeToString([]byte("nonsense")))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("forged request: %d", res.StatusCode)
	}

	guess := e.phone("dev-2")
	for range 30 {
		guess.want("activate", "AAAA-AAAA-AAAA", 404, "bad_code")
	}
	guess.want("activate", "AAAA-AAAA-AAAA", 429, "too_many")
}

func TestAppDriveCopyIsEncrypted(t *testing.T) {
	e, root := appEnv(t)
	g, srv := newFakeGoogle()
	defer srv.Close()
	ctx := context.Background()
	e.api.drive.client = gdrive.New(gdrive.Endpoints{OAuth: srv.URL + "/oauth", Drive: srv.URL + "/drive/v3", Upload: srv.URL + "/upload/drive/v3"})
	if err := e.api.drive.update(ctx, func(s *driveSettings) {
		s.Enabled, s.APIKey, s.ClientID, s.ClientSecret, s.RefreshToken = true, g.apiKey, "id", "secret", "refresh-1"
	}); err != nil {
		t.Fatal(err)
	}
	p := e.phone("dev-1")
	p.want("activate", e.codes(root, codesInput{Days: 30, Count: 1})[0], 200, "")
	var out appReply
	for i := 0; out.DriveURL == "" && i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
		out = p.want("servers", "", 200, "")
	}
	u := e.onlyUser()
	rec, err := e.st.GetDriveFile(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	file := g.files[rec.FileID]
	g.mu.Unlock()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(file, appCopyPrefix))
	if err != nil || !strings.HasPrefix(file, appCopyPrefix) || bytes.Contains(raw, []byte(u.Credentials.Password)) {
		t.Fatalf("drive file is not encrypted: %.80s", file)
	}
	key, _ := base64.StdEncoding.DecodeString(out.DriveKey)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, raw[:12], raw[12:], []byte(appCopyPrefix))
	if err != nil {
		t.Fatal(err)
	}
	var got appServers
	if json.Unmarshal(plain, &got) != nil || len(got.Servers) != len(out.Servers) || got.DriveKey != "" {
		t.Fatalf("drive copy: %s", plain)
	}
	if _, up, err := e.api.drive.syncUserStat(ctx, u, false); err != nil || up {
		t.Fatalf("unchanged copy uploaded again: %v %v", up, err)
	}
}

// The app's AppApiTest opens this same text: keep both in step.
func TestAppCopyFormat(t *testing.T) {
	got, err := sealAppCopy(bytes.Repeat([]byte{7}, 32), []byte(`{"title":"Cloudrix","servers":["trojan://x@nl.example.com:443#NL"]}`))
	if err != nil {
		t.Fatal(err)
	}
	const want = "CX1.8KEj+CePwod8wTN+nd3nnF0mjiysHIMC9u9eZnq8sw2s3ijBrK+gYZi0YCQS+989RamoA28JxF8jYw+U916JFrBGj+WYUHnpLgvC2lIKAoGW71+sXl6st06hP5fEPvs="
	if string(got) != want {
		t.Fatalf("copy format changed: %s", got)
	}
}
