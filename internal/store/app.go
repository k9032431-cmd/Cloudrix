package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

var (
	ErrCodeUsed    = errors.New("code already used")
	ErrCodeExpired = errors.New("code expired")
	ErrPhoneBusy   = errors.New("phone has another subscription")
	ErrMoveLimit   = errors.New("moved less than a month ago")
)

// Kinds of app codes.
const (
	CodeNew  = "new"  // makes a new subscription, or adds its days to the phone's current one
	CodeUser = "user" // brings an existing user into the app, or to another phone
)

// AppCode is a one-time code for the Cloudrix VPN app.
type AppCode struct {
	ID        int64      `json:"id"`
	Code      string     `json:"code,omitempty"` // forgotten once used
	Hash      string     `json:"-"`
	Last4     string     `json:"last4"`
	Kind      string     `json:"kind"`
	Plan      string     `json:"plan"`
	Days      int        `json:"days"`
	DataLimit int64      `json:"data_limit"`
	GroupIDs  []int64    `json:"group_ids"`
	Note      string     `json:"note"`
	UserID    *int64     `json:"user_id"` // the user it is for, or who used it
	Username  string     `json:"username,omitempty"`
	ByPhone   bool       `json:"by_phone"` // made by the user's phone to move
	AdminID   int64      `json:"admin_id"`
	AdminName string     `json:"admin_name,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	usedKey   string
}

// AppPhone is the phone an app-only user is tied to.
type AppPhone struct {
	UserID    int64      `json:"-"`
	Key       string     `json:"-"` // public key; the private one never leaves the phone
	DeviceID  string     `json:"-"` // survives reinstalling the app, unlike the key
	Model     string     `json:"model"`
	OS        string     `json:"os"`
	IP        string     `json:"ip"`
	DriveKey  string     `json:"-"` // encrypts the user's Google Drive copy
	CreatedAt time.Time  `json:"created_at"`
	LastSeen  time.Time  `json:"last_seen"`
	MovedAt   *time.Time `json:"moved_at"` // last move the customer made without help
}

const codeCols = `c.id, c.code, c.hash, c.last4, c.kind, c.plan, c.days, c.data_limit, c.group_ids, c.note, c.user_id,
	COALESCE((SELECT username FROM users WHERE id = c.user_id), ''), c.by_phone, c.admin_id,
	COALESCE((SELECT username FROM admins WHERE id = c.admin_id), ''), c.created_at, c.expires_at, c.used_at, c.used_key`

func scanCode(row interface{ Scan(...any) error }) (*AppCode, error) {
	var c AppCode
	var groups string
	var user, expires, used sql.NullInt64
	var created int64
	err := row.Scan(&c.ID, &c.Code, &c.Hash, &c.Last4, &c.Kind, &c.Plan, &c.Days, &c.DataLimit, &groups, &c.Note, &user,
		&c.Username, &c.ByPhone, &c.AdminID, &c.AdminName, &created, &expires, &used, &c.usedKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(groups), &c.GroupIDs); err != nil {
		return nil, err
	}
	if user.Valid {
		c.UserID = &user.Int64
	}
	c.CreatedAt, c.ExpiresAt, c.UsedAt = fromUnix(created), ptrUnix(expires), ptrUnix(used)
	return &c, nil
}

func insertCode(ctx context.Context, db execer, c *AppCode) error {
	c.CreatedAt = time.Now().UTC()
	if c.GroupIDs == nil {
		c.GroupIDs = []int64{}
	}
	groups, _ := json.Marshal(c.GroupIDs)
	res, err := db.ExecContext(ctx, `INSERT INTO app_codes (hash, code, last4, kind, plan, days, data_limit, group_ids, note, user_id, by_phone, admin_id, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.Hash, c.Code, c.Last4, c.Kind, c.Plan, c.Days, c.DataLimit, string(groups), c.Note,
		nullID(c.UserID), c.ByPhone, c.AdminID, unix(c.CreatedAt), nullUnix(c.ExpiresAt))
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	return err
}

// unusedCodes is the condition for "new" codes that still can make a user.
const unusedCodes = `kind = 'new' AND used_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`

// CreateAppCodes adds codes for new subscriptions, all or none. With a user
// limit, the admin's users and unused codes together must stay within it.
func (s *Store) CreateAppCodes(ctx context.Context, adminID int64, userLimit int, codes []*AppCode) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if userLimit > 0 {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM users WHERE admin_id = ?) + (SELECT COUNT(*) FROM app_codes WHERE admin_id = ? AND `+unusedCodes+`)`,
				adminID, adminID, unix(time.Now())).Scan(&n); err != nil {
				return err
			}
			if n+len(codes) > userLimit {
				return ErrConflict
			}
		}
		for _, c := range codes {
			if err := insertCode(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	})
}

// CountUnusedCodes counts the admin's codes that can still make a user.
func (s *Store) CountUnusedCodes(ctx context.Context, adminID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_codes WHERE admin_id = ? AND `+unusedCodes, adminID, unix(time.Now())).Scan(&n)
	return n, err
}

// ReplaceUserCode gives a user a fresh code and drops the unused ones before
// it. A code the phone asked for is refused within moveEvery of the last move.
func (s *Store) ReplaceUserCode(ctx context.Context, c *AppCode, moveEvery time.Duration) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if c.ByPhone {
			var moved sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT moved_at FROM app_phones WHERE user_id = ?`, *c.UserID).Scan(&moved)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if moved.Valid && time.Since(fromUnix(moved.Int64)) < moveEvery {
				return ErrMoveLimit
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_codes WHERE user_id = ? AND kind = 'user' AND used_at IS NULL`, *c.UserID); err != nil {
			return err
		}
		return insertCode(ctx, tx, c)
	})
}

// ListAppCodes returns codes, newest first, of one admin or of all.
func (s *Store) ListAppCodes(ctx context.Context, adminID *int64, used bool, limit, offset int) ([]*AppCode, int, error) {
	cond, args := ` WHERE c.used_at IS NULL`, []any{}
	order := ` ORDER BY c.id DESC`
	if used {
		cond, order = ` WHERE c.used_at IS NOT NULL`, ` ORDER BY c.used_at DESC, c.id DESC`
	}
	if adminID != nil {
		cond += ` AND c.admin_id = ?`
		args = append(args, *adminID)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_codes c`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+codeCols+` FROM app_codes c`+cond+order+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*AppCode{}
	for rows.Next() {
		c, err := scanCode(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// CancelAppCode deletes an unused code, of one admin or of anyone.
func (s *Store) CancelAppCode(ctx context.Context, id int64, adminID *int64) error {
	q, args := `DELETE FROM app_codes WHERE id = ? AND used_at IS NULL`, []any{id}
	if adminID != nil {
		q += ` AND admin_id = ?`
		args = append(args, *adminID)
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	return affected(res, err)
}

const phoneCols = `user_id, key, device_id, model, os, ip, drive_key, created_at, last_seen, moved_at`

func scanPhone(row interface{ Scan(...any) error }) (*AppPhone, error) {
	var p AppPhone
	var created, seen int64
	var moved sql.NullInt64
	err := row.Scan(&p.UserID, &p.Key, &p.DeviceID, &p.Model, &p.OS, &p.IP, &p.DriveKey, &created, &seen, &moved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.CreatedAt, p.LastSeen, p.MovedAt = fromUnix(created), fromUnix(seen), ptrUnix(moved)
	return &p, nil
}

func (s *Store) PhoneOfUser(ctx context.Context, userID int64) (*AppPhone, error) {
	return scanPhone(s.db.QueryRowContext(ctx, `SELECT `+phoneCols+` FROM app_phones WHERE user_id = ?`, userID))
}

func (s *Store) PhoneByKey(ctx context.Context, key string) (*AppPhone, error) {
	return scanPhone(s.db.QueryRowContext(ctx, `SELECT `+phoneCols+` FROM app_phones WHERE key = ?`, key))
}

// TouchPhone records that the phone fetched its servers.
func (s *Store) TouchPhone(ctx context.Context, userID int64, ip, userAgent string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := unix(time.Now())
		if _, err := tx.ExecContext(ctx, `UPDATE app_phones SET last_seen = ?, ip = ? WHERE user_id = ?`, now, trunc(ip), userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE users SET sub_updated_at = ?, sub_user_agent = ? WHERE id = ?`, now, trunc(userAgent), userID)
		return err
	})
}

// Redemption is what using a code did.
type Redemption struct {
	User   *model.User
	Bound  bool // the user came to this phone now: old links and keys are dead
	Repeat bool // the same phone asked again; nothing changed
}

// RedeemAppCode uses up a code for a phone, in one transaction. apply gets
// the code and the user it changes (nil: make a new one) and returns the user
// to save; its error cancels everything and leaves the code unused.
func (s *Store) RedeemAppCode(ctx context.Context, hash string, ph AppPhone, apply func(*AppCode, *model.Admin, *model.User) (*model.User, error)) (*Redemption, error) {
	var out Redemption
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		c, err := scanCode(tx.QueryRowContext(ctx, `SELECT `+codeCols+` FROM app_codes c WHERE c.hash = ?`, hash))
		if err != nil {
			return err
		}
		user := func(id int64) (*model.User, error) {
			return scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
		}
		mine, err := scanPhone(tx.QueryRowContext(ctx, `SELECT `+phoneCols+` FROM app_phones WHERE key = ?`, ph.Key))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}

		if c.UsedAt != nil {
			if c.UserID == nil {
				return ErrCodeUsed
			}
			// The answer got lost and the phone repeats the code.
			if mine != nil && mine.UserID == *c.UserID && c.usedKey == ph.Key {
				out.Repeat = true
				out.User, err = user(*c.UserID)
				return err
			}
			// The app was reinstalled on the same phone: its key is gone, the
			// device ID is not.
			cur, err := scanPhone(tx.QueryRowContext(ctx, `SELECT `+phoneCols+` FROM app_phones WHERE user_id = ?`, *c.UserID))
			if errors.Is(err, ErrNotFound) {
				return ErrCodeUsed
			}
			if err != nil {
				return err
			}
			if mine != nil || ph.DeviceID == "" || cur.DeviceID != ph.DeviceID || cur.Key != c.usedKey {
				return ErrCodeUsed
			}
			if _, err := tx.ExecContext(ctx, `UPDATE app_codes SET used_key = ? WHERE used_key = ?`, ph.Key, cur.Key); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE app_phones SET key = ?, last_seen = ? WHERE user_id = ?`, ph.Key, unix(now), cur.UserID); err != nil {
				return err
			}
			out.Repeat = true
			out.User, err = user(cur.UserID)
			return err
		}
		if c.ExpiresAt != nil && !now.Before(*c.ExpiresAt) {
			return ErrCodeExpired
		}

		admin, err := scanAdmin(tx.QueryRowContext(ctx, `SELECT `+adminCols+` FROM admins WHERE id = ?`, c.AdminID))
		if err != nil {
			return err
		}
		var u *model.User
		switch {
		case c.Kind == CodeUser:
			if mine != nil {
				return ErrPhoneBusy // also when it is this very user: keep the code
			}
			if u, err = user(*c.UserID); err != nil {
				return err
			}
		case mine != nil: // renewal
			if u, err = user(mine.UserID); err != nil {
				return err
			}
		}
		isNew := u == nil
		if u, err = apply(c, admin, u); err != nil {
			return err
		}
		if isNew {
			u.AppOnly = true
			err = createUser(ctx, tx, u)
		} else {
			err = updateUser(ctx, tx, u)
		}
		if err != nil {
			return err
		}
		if mine == nil {
			var moved sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT moved_at FROM app_phones WHERE user_id = ?`, u.ID).Scan(&moved)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if c.ByPhone {
				moved = sql.NullInt64{Int64: unix(now), Valid: true}
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO app_phones (`+phoneCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				u.ID, ph.Key, trunc(ph.DeviceID), trunc(ph.Model), trunc(ph.OS), trunc(ph.IP), ph.DriveKey, unix(now), unix(now), moved); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET app_only = 1 WHERE id = ?`, u.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM user_devices WHERE user_id = ?`, u.ID); err != nil {
				return err
			}
			u.AppOnly, out.Bound = true, true
		}
		out.User = u
		_, err = tx.ExecContext(ctx, `UPDATE app_codes SET code = '', used_at = ?, used_key = ?, user_id = ? WHERE id = ?`, unix(now), ph.Key, u.ID, c.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ReleaseApp saves u (with new keys) as a normal user again: the phone and
// the unused codes for it are forgotten.
func (s *Store) ReleaseApp(ctx context.Context, u *model.User) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := updateUser(ctx, tx, u); err != nil {
			return err
		}
		for _, q := range []string{
			`UPDATE users SET app_only = 0 WHERE id = ?`,
			`DELETE FROM app_phones WHERE user_id = ?`,
			`DELETE FROM app_codes WHERE user_id = ? AND used_at IS NULL`,
		} {
			if _, err := tx.ExecContext(ctx, q, u.ID); err != nil {
				return err
			}
		}
		u.AppOnly = false
		return nil
	})
}
