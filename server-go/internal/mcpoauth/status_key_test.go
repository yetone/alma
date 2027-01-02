package mcpoauth

import (
	"testing"
	"time"
)

// The native UI calls /api/mcp-servers/:id/oauth/status (and start/revoke)
// with the server's UUID, while connection-time OAuth stores tokens by name.
func TestStatusAndStoreResolveUUIDToServerName(t *testing.T) {
	m, db, _ := connRig(t)
	m.init()
	if _, err := db.Exec(`CREATE TABLE mcp_servers (id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO mcp_servers (id, name) VALUES ('uuid-1', 'remote-mcp')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()

	// Saving by UUID writes under the server name, so connect-time lookups see it.
	if err := m.store.save("uuid-1", []col{
		{"access_token", encrypt("tok")}, {"refresh_token", encrypt("ref")}, {"expires_at", now + 60},
	}); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRow(`SELECT server_id FROM mcp_oauth_tokens`).Scan(&stored); err != nil || stored != "remote-mcp" {
		t.Fatalf("server_id = %q %v, want remote-mcp", stored, err)
	}
	if name, ok := m.store.serverName("remote-mcp"); !ok || name != "remote-mcp" {
		t.Fatalf("serverName(name) = %q %v", name, ok)
	}

	// An expiring token with a refresh token is not asking for re-authorization.
	for _, id := range []string{"uuid-1", "remote-mcp"} {
		st, err := m.status(id)
		if err != nil {
			t.Fatal(err)
		}
		if st.Val("isAuthorized") != true || st.Val("needsReauth") != false {
			t.Fatalf("status(%q) = %v, want authorized without needsReauth", id, st)
		}
	}

	// No refresh token: needsReauth is true while expiring soon.
	if err := m.store.update("uuid-1", []col{{"refresh_token", nil}}); err != nil {
		t.Fatal(err)
	}
	st, err := m.status("uuid-1")
	if err != nil || st.Val("needsReauth") != true {
		t.Fatalf("expiring without refresh: %v %v", st, err)
	}

	// Expired token: needsReauth is true even with a refresh token.
	if err := m.store.update("uuid-1", []col{{"refresh_token", encrypt("ref")}, {"expires_at", now - 10}}); err != nil {
		t.Fatal(err)
	}
	st, err = m.status("uuid-1")
	if err != nil || st.Val("isAuthorized") != false || st.Val("needsReauth") != true {
		t.Fatalf("expired with refresh: %v %v", st, err)
	}

	// Revoking by UUID removes the row stored by name.
	if err := m.revoke("uuid-1"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM mcp_oauth_tokens`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rows after revoke = %d %v", count, err)
	}

	// A legacy row written under the UUID is still readable by connection name.
	if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, access_token, refresh_token, expires_at, created_at, updated_at) VALUES ('legacy', 'uuid-1', ?, ?, ?, 'x', 'x')`, encrypt("legacy-tok"), encrypt("ref"), now+600); err != nil {
		t.Fatal(err)
	}
	if r, ok := PrepareState(db, "remote-mcp", time.Now()); r != "valid" || !ok {
		t.Fatalf("legacy PrepareState = %q %v", r, ok)
	}
	if tk, ok := AccessToken(db, "remote-mcp"); tk != "legacy-tok" || !ok {
		t.Fatalf("legacy AccessToken = %q %v", tk, ok)
	}
}

func TestLegacyUUIDRowRevokedAndNotOrphaned(t *testing.T) {
	m, db, _ := connRig(t)
	m.init()
	if _, err := db.Exec(`CREATE TABLE mcp_servers (id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO mcp_servers (id, name) VALUES ('uuid-1', 'remote-mcp')`); err != nil {
		t.Fatal(err)
	}
	insertLegacy := func() {
		if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, access_token, refresh_token, expires_at, created_at, updated_at) VALUES ('legacy', 'uuid-1', ?, ?, ?, 'x', 'x')`, encrypt("old"), encrypt("ref"), time.Now().Unix()+600); err != nil {
			t.Fatal(err)
		}
	}

	// A DB holding only a legacy UUID row: revoke by UUID must really delete it.
	insertLegacy()
	if err := m.revoke("uuid-1"); err != nil {
		t.Fatal(err)
	}
	if r, ok := PrepareState(db, "remote-mcp", time.Now()); r != "no_token" || !ok {
		t.Fatalf("revoke legacy: PrepareState = %q %v, want no_token", r, ok)
	}

	// Saving by UUID while a legacy UUID row exists must not leave an orphan.
	insertLegacy()
	if err := m.store.save("uuid-1", []col{{"access_token", encrypt("new")}}); err != nil {
		t.Fatal(err)
	}
	var ids string
	if err := db.QueryRow(`SELECT group_concat(server_id) FROM mcp_oauth_tokens`).Scan(&ids); err != nil || ids != "remote-mcp" {
		t.Fatalf("server_ids after save = %q %v, want remote-mcp only", ids, err)
	}
	if err := m.revoke("uuid-1"); err != nil {
		t.Fatal(err)
	}
	if r, ok := PrepareState(db, "remote-mcp", time.Now()); r != "no_token" || !ok {
		t.Fatalf("revoke after save: PrepareState = %q %v, want no_token", r, ok)
	}
}
