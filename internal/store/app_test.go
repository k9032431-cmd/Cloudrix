package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// A panel that has users already gets the app tables, and its users stay as
// they were.
func TestAppMigrationKeepsUsers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	all := migrations
	migrations = all[:len(all)-1]
	st, err := Open(path)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, _ := sql.Open("sqlite", path)
	for _, q := range []string{
		`INSERT INTO admins (id, username, password_hash, role, created_at) VALUES (1, 'root', 'x', 'sudo', 1)`,
		`INSERT INTO users (username, sub_token, status, last_reset_at, admin_id, credentials, created_at) VALUES ('ali', 'token', 'active', 1, 1, '{"uuid":"u1"}', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.GetUserByUsername(context.Background(), "ali")
	if err != nil || u.AppOnly || u.SubToken != "token" || u.Credentials.UUID != "u1" {
		t.Fatalf("user after the update: %+v %v", u, err)
	}
	if err := st.UpdateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
}
