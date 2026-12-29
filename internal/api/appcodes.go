package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/store"
)

const plansKey = "app_plans"

// appPlan is a ready-made choice for new codes. Codes copy its values, so
// editing a plan never changes codes already made.
type appPlan struct {
	Name      string `json:"name"`
	Days      int    `json:"days"`
	DataLimit int64  `json:"data_limit"` // bytes, 0 = unlimited
	Price     string `json:"price"`      // shown to admins only
}

var defaultPlans = []appPlan{
	{Name: "1 week", Days: 7, Price: "$1.99"},
	{Name: "1 month", Days: 30, Price: "$4.99"},
	{Name: "3 months", Days: 90, Price: "$12.99"},
	{Name: "6 months", Days: 180, Price: "$24.99"},
	{Name: "1 year", Days: 365, Price: "$44.99"},
}

func (s *Server) plans(ctx context.Context) ([]appPlan, error) {
	raw, err := s.store.GetSetting(ctx, plansKey)
	if errors.Is(err, store.ErrNotFound) {
		return defaultPlans, nil
	}
	if err != nil {
		return nil, err
	}
	var out []appPlan
	return out, json.Unmarshal([]byte(raw), &out)
}

func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	p, err := s.plans(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUpdatePlans(w http.ResponseWriter, r *http.Request) {
	in := []appPlan{}
	if !decode(w, r, &in) {
		return
	}
	if len(in) == 0 || len(in) > 20 {
		writeError(w, http.StatusBadRequest, "there must be 1-20 plans")
		return
	}
	for i := range in {
		p := &in[i]
		p.Name, p.Price = strings.TrimSpace(p.Name), strings.TrimSpace(p.Price)
		if n := utf8.RuneCountInString(p.Name); n == 0 || n > 40 || utf8.RuneCountInString(p.Price) > 20 || !validDays(p.Days) || p.DataLimit < 0 {
			writeError(w, http.StatusBadRequest, "a plan needs a name, 1-3650 days and a traffic limit of 0 or more")
			return
		}
	}
	raw, _ := json.Marshal(in)
	if err := s.store.SetSetting(r.Context(), plansKey, string(raw)); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.audit(r, "app.plans", "", "")
	writeJSON(w, http.StatusOK, in)
}

func validDays(n int) bool { return n >= 1 && n <= 3650 }

type codesInput struct {
	Plan      string  `json:"plan"`
	Days      int     `json:"days"`
	DataLimit int64   `json:"data_limit"`
	GroupIDs  []int64 `json:"group_ids"`
	Count     int     `json:"count"`
	ValidDays int     `json:"valid_days"` // unused codes stop working after this, 0 = never
	Note      string  `json:"note"`       // copied to the user
}

func (s *Server) handleCreateCodes(w http.ResponseWriter, r *http.Request) {
	var in codesInput
	if !decode(w, r, &in) {
		return
	}
	if in.Count < 1 || in.Count > 100 || !validDays(in.Days) || in.ValidDays < 0 || in.ValidDays > 3650 || utf8.RuneCountInString(in.Plan) > 40 {
		writeError(w, http.StatusBadRequest, "1-100 codes of 1-3650 days at a time")
		return
	}
	// the same rules as for a user this admin would make by hand
	u := userInput{Username: "app-code", DataLimit: in.DataLimit, DeviceLimit: 1, GroupIDs: in.GroupIDs, Note: in.Note}
	if err := s.validateUserInput(r.Context(), &u); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a := adminFrom(r.Context())
	limit := a.UserLimit
	if a.Role == model.RoleSudo {
		limit = 0
	}
	codes := make([]*store.AppCode, in.Count)
	for i := range codes {
		c := newCode(store.CodeNew, a.ID)
		c.Plan, c.Days, c.DataLimit, c.GroupIDs, c.Note = in.Plan, in.Days, in.DataLimit, u.GroupIDs, in.Note
		if in.ValidDays > 0 {
			exp := time.Now().UTC().AddDate(0, 0, in.ValidDays)
			c.ExpiresAt = &exp
		}
		codes[i] = c
	}
	err := s.store.CreateAppCodes(r.Context(), a.ID, limit, codes)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusForbidden, fmt.Sprintf("user limit reached (%d): unused codes count too", limit))
		return
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.audit(r, "app.codes.create", in.Plan, fmt.Sprintf("%d codes, %d days", in.Count, in.Days))
	writeJSON(w, http.StatusCreated, map[string]any{"codes": codes, "link_base": s.appLinkBase(r)})
}

func (s *Server) handleListCodes(w http.ResponseWriter, r *http.Request) {
	limit := min(max(queryInt(r, "limit", 50), 1), 200)
	codes, total, err := s.store.ListAppCodes(r.Context(), ownerFilter(adminFrom(r.Context())), r.URL.Query().Get("used") == "1", limit, max(queryInt(r, "offset", 0), 0))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, c := range codes {
		if c.ByPhone {
			c.Code = "" // the customer's own; nobody else needs it
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes, "total": total, "link_base": s.appLinkBase(r)})
}

func (s *Server) handleCancelCode(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	if err := s.store.CancelAppCode(r.Context(), id, ownerFilter(adminFrom(r.Context()))); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.audit(r, "app.codes.delete", fmt.Sprint(id), "")
	w.WriteHeader(http.StatusNoContent)
}

// handleUserApp shows the phone an app-only user is tied to.
func (s *Server) handleUserApp(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	ph, err := s.store.PhoneOfUser(r.Context(), u.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_only": u.AppOnly, "phone": ph})
}

// handleUserAppCode makes a code that brings the user into the app, or moves
// an app user to another phone. Nothing changes until the code is used.
func (s *Server) handleUserAppCode(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	c := newCode(store.CodeUser, adminFrom(r.Context()).ID)
	exp := time.Now().UTC().AddDate(0, 0, 7)
	c.UserID, c.ExpiresAt = &u.ID, &exp
	if err := s.store.ReplaceUserCode(r.Context(), c, 0); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.audit(r, "app.user.code", u.Username, "")
	writeJSON(w, http.StatusCreated, map[string]any{"code": c.Code, "link": s.appLinkBase(r) + c.Code, "expires_at": c.ExpiresAt})
}

// handleReleaseApp turns an app-only user back into a normal one, with new
// keys and links; the app stops working on the phone.
func (s *Server) handleReleaseApp(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	if !u.AppOnly {
		writeError(w, http.StatusBadRequest, "this user is not in the app")
		return
	}
	u.SubToken, u.Credentials = auth.RandomToken(24), auth.NewCredentials()
	if err := s.store.ReleaseApp(r.Context(), u); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.drive.rotate(r.Context(), u); err != nil {
		s.log.Warn("rotate drive link", "user", u.Username, "err", err)
	}
	s.audit(r, "app.user.release", u.Username, "")
	s.usersChanged(u.ID)
	writeJSON(w, http.StatusOK, u)
}
