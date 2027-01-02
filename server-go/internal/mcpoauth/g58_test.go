package mcpoauth

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	appstore "github.com/yetone/alma/server-go/internal/store"
)

func TestG58PrepareState(t *testing.T) {
	db, err := appstore.Open(filepath.Join(t.TempDir(), appstore.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE mcp_oauth_tokens (id TEXT PRIMARY KEY, server_id TEXT NOT NULL, access_token TEXT, refresh_token TEXT, expires_at INTEGER, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	add := func(id string, at, rt, exp any) {
		if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, access_token, refresh_token, expires_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 'x', 'x')`, "r-"+id, id, at, rt, exp); err != nil {
			t.Fatal(err)
		}
	}
	tok := encrypt("tok-1")
	add("empty", "", nil, nil)
	add("null", nil, encrypt("r"), 1)
	add("forever", tok, nil, nil)
	add("zero", tok, nil, 0)
	add("later", tok, nil, now.Unix()+301)
	add("soon-refresh", tok, encrypt("r"), now.Unix()+300)
	add("soon-none", tok, "", now.Unix()+10)
	add("gone-none", tok, nil, now.Unix()-100)
	add("text-exp", tok, nil, "tomorrow")
	add("blob-token", []byte(tok), nil, nil)
	for _, c := range []struct {
		id, want string
		ok       bool
		token    string
		tokOK    bool
	}{
		{"missing", "no_token", true, "", true},
		{"empty", "no_token", true, "", true},
		{"null", "no_token", true, "", true},
		{"forever", "valid", true, "tok-1", true},
		{"zero", "valid", true, "tok-1", true},
		{"later", "valid", true, "tok-1", true},
		{"soon-refresh", "refresh", true, "tok-1", true}, // Manager.Refresh (G163)
		{"soon-none", "needs_reauth", true, "tok-1", true},
		{"gone-none", "needs_reauth", true, "tok-1", true},
		{"text-exp", "", false, "", false},
		{"blob-token", "", false, "", false},
	} {
		got, ok := PrepareState(db, c.id, now)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: PrepareState = %q %v, want %q %v", c.id, got, ok, c.want, c.ok)
		}
		tk, ok := AccessToken(db, c.id)
		if tk != c.token || ok != c.tokOK {
			t.Errorf("%s: AccessToken = %q %v, want %q %v", c.id, tk, ok, c.token, c.tokOK)
		}
	}
	if has, ok := HasRow(db, "forever"); !has || !ok {
		t.Error("HasRow forever")
	}
	if has, ok := HasRow(db, "pending:https://x.test/"); has || !ok {
		t.Error("HasRow none")
	}
	db.Exec(`DROP TABLE mcp_oauth_tokens`)
	if _, ok := HasRow(db, "forever"); ok {
		t.Error("HasRow: no table")
	}
	if _, ok := PrepareState(db, "forever", now); ok {
		t.Error("no table: Node's")
	}
	if _, ok := AccessToken(db, "forever"); ok {
		t.Error("no table: Node's")
	}
}

func isoAt(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("2006-01-02T15:04:05.000Z")
}

func TestShortLivedOAuthLead(t *testing.T) {
	if got := refreshLead(1288, 1000, true); got != 144 {
		t.Fatalf("288s ttl lead = %v, want 144", got)
	}
	if got := refreshLead(4600, 1000, true); got != 300 {
		t.Fatalf("3600s ttl lead = %v, want 300", got)
	}
	if got := refreshLead(1288, 0, false); got != 300 {
		t.Fatalf("unknown ttl lead = %v, want 300", got)
	}

	db, err := appstore.Open(filepath.Join(t.TempDir(), appstore.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE mcp_oauth_tokens (id TEXT PRIMARY KEY, server_id TEXT NOT NULL, client_id TEXT, client_secret TEXT, access_token TEXT, refresh_token TEXT, scope TEXT, code_verifier TEXT, last_error TEXT, expires_at INTEGER, last_refresh_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	issued := isoAt(now.Unix())
	tok, rt := encrypt("tok-1"), encrypt("r")
	add := func(id string, exp int64, refresh any, issuedAt string) {
		if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, access_token, refresh_token, expires_at, last_refresh_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			"r-"+id, id, tok, refresh, exp, issuedAt, issuedAt, issuedAt); err != nil {
			t.Fatal(err)
		}
	}
	add("short-fresh", now.Unix()+288, rt, issued)
	add("short-mid", now.Unix()+145, rt, isoAt(now.Unix()-(288-145)))
	add("short-lead", now.Unix()+144, rt, isoAt(now.Unix()-(288-144)))
	add("short-lead-none", now.Unix()+100, nil, isoAt(now.Unix()-(288-100)))
	add("long-fresh", now.Unix()+3600, rt, issued)
	add("long-301", now.Unix()+301, rt, isoAt(now.Unix()-(3600-301)))
	add("long-300", now.Unix()+300, rt, isoAt(now.Unix()-(3600-300)))
	add("long-soon-none", now.Unix()+10, nil, isoAt(now.Unix()-(3600-10)))

	for _, c := range []struct{ id, want string }{
		{"short-fresh", "valid"},
		{"short-mid", "valid"},
		{"short-lead", "refresh"},
		{"short-lead-none", "needs_reauth"},
		{"long-fresh", "valid"},
		{"long-301", "valid"},
		{"long-300", "refresh"},
		{"long-soon-none", "needs_reauth"},
	} {
		got, ok := PrepareState(db, c.id, now)
		if got != c.want || !ok {
			t.Errorf("%s: PrepareState = %q %v, want %q true", c.id, got, ok, c.want)
		}
	}

	live := time.Now().Unix()
	liveIssued := isoAt(live)
	add("short-live", live+288, rt, liveIssued)
	add("long-live", live+3600, rt, liveIssued)
	m := &Manager{DB: func() *sql.DB { return db }}
	m.init()
	st, err := m.status("short-live")
	if err != nil {
		t.Fatal(err)
	}
	if st.Val("isAuthorized") != true || st.Val("needsReauth") != false {
		t.Fatalf("short-live status isAuthorized=%v needsReauth=%v", st.Val("isAuthorized"), st.Val("needsReauth"))
	}
	st, err = m.status("long-live")
	if err != nil {
		t.Fatal(err)
	}
	if st.Val("isAuthorized") != true || st.Val("needsReauth") != false {
		t.Fatalf("long-live status isAuthorized=%v needsReauth=%v", st.Val("isAuthorized"), st.Val("needsReauth"))
	}
}
