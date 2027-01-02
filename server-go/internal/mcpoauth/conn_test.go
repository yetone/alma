package mcpoauth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mcpclient"
	appstore "github.com/yetone/alma/server-go/internal/store"
)

// fakeAS is an MCP server's protected-resource metadata and its
// authorization server, in one httptest server.
type fakeAS struct {
	srv   *httptest.Server
	mu    sync.Mutex
	token func(form url.Values) (int, string) // the token endpoint's answer
	seen  []*http.Request
	forms []url.Values
}

func newFakeAS(t *testing.T) *fakeAS {
	f := &fakeAS{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		f.seen = append(f.seen, r)
		tok := f.token
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		base := f.srv.URL
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp", "/prm-alt":
			w.Write([]byte(`{"resource":"` + base + `/mcp","authorization_servers":["` + base + `"],"scopes_supported":["read"]}`))
		case "/.well-known/oauth-authorization-server":
			w.Write([]byte(`{"issuer":"` + base + `","authorization_endpoint":"` + base + `/authorize","token_endpoint":"` + base + `/token","response_types_supported":["code"]}`))
		case "/token":
			f.mu.Lock()
			f.forms = append(f.forms, r.PostForm)
			f.mu.Unlock()
			status, body := tok(r.PostForm)
			w.WriteHeader(status)
			w.Write([]byte(body))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAS) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.seen {
		out = append(out, r.URL.Path)
	}
	return out
}

func connRig(t *testing.T) (*Manager, *sql.DB, *fakeAS) {
	db, err := appstore.Open(filepath.Join(t.TempDir(), appstore.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE mcp_oauth_tokens (id TEXT PRIMARY KEY, server_id TEXT NOT NULL, authorization_server_url TEXT, resource_url TEXT, client_id TEXT, client_secret TEXT, client_id_issued_at INTEGER, client_secret_expires_at INTEGER, access_token TEXT, refresh_token TEXT, token_type TEXT, expires_at INTEGER, scope TEXT, code_verifier TEXT, last_refresh_at TEXT, last_error_at TEXT, last_error TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	f := newFakeAS(t)
	m := &Manager{DB: func() *sql.DB { return db }, HTTP: f.srv.Client(), Port: 1}
	return m, db, f
}

func addToken(t *testing.T, db *sql.DB, id string, rt any) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, client_id, access_token, refresh_token, token_type, expires_at, last_error, created_at, updated_at) VALUES (?, ?, 'cid', ?, ?, 'Bearer', ?, 'old error', 'x', 'x')`, "r-"+id, id, encrypt("old"), rt, time.Now().Unix()+10); err != nil {
		t.Fatal(err)
	}
}

type tokenCols struct {
	at, rt, verifier, lastErr sql.NullString
	exp                       sql.NullInt64
}

func readToken(t *testing.T, db *sql.DB, id string) tokenCols {
	t.Helper()
	var c tokenCols
	if err := db.QueryRow(`SELECT access_token, refresh_token, code_verifier, last_error, expires_at FROM mcp_oauth_tokens WHERE server_id = ?`, id).Scan(&c.at, &c.rt, &c.verifier, &c.lastErr, &c.exp); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestG163Refresh(t *testing.T) {
	m, db, f := connRig(t)
	ctx := context.Background()
	addToken(t, db, "s", encrypt("r1"))
	f.mu.Lock()
	f.token = func(form url.Values) (int, string) {
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "r1" || form.Get("client_id") != "cid" {
			return 400, `{"error":"invalid_request"}`
		}
		return 200, `{"access_token":"new","token_type":"Bearer","expires_in":3600}`
	}
	f.mu.Unlock()
	if r, ok := PrepareState(db, "s", time.Now()); r != "refresh" || !ok {
		t.Fatalf("PrepareState %q %v", r, ok)
	}
	if r, ok := m.Refresh(ctx, "s", f.srv.URL+"/mcp"); r != "refreshed" || !ok {
		t.Fatalf("Refresh %q %v (asked %v)", r, ok, f.paths())
	}
	c := readToken(t, db, "s")
	if decrypt(c.at.String) != "new" || decrypt(c.rt.String) != "r1" || c.lastErr.Valid {
		t.Fatalf("row %+v", c)
	}
	if left := c.exp.Int64 - time.Now().Unix(); left < 3500 || left > 3600 {
		t.Fatalf("expires in %d", left)
	}
	if r, _ := PrepareState(db, "s", time.Now()); r != "valid" {
		t.Fatalf("after refresh %q", r)
	}

	// A refresh token the server refuses: the SDK drops the tokens and
	// starts over, which needs the browser: not here (Node's 'valid').
	addToken(t, db, "g", encrypt("r2"))
	f.mu.Lock()
	f.token = func(url.Values) (int, string) { return 400, `{"error":"invalid_grant","error_description":"expired"}` }
	f.mu.Unlock()
	if r, ok := m.Refresh(ctx, "g", f.srv.URL+"/mcp"); r != "valid" || !ok {
		t.Fatalf("invalid_grant: %q %v", r, ok)
	}
	c = readToken(t, db, "g")
	if c.at.Valid || c.rt.Valid || !c.verifier.Valid {
		t.Fatalf("invalid_grant row %+v", c)
	}
	m.mu.Lock()
	pend := len(m.pending)
	m.mu.Unlock()
	if pend != 0 {
		t.Fatal("a connection's auth registered a callback")
	}

	// A server error at the token endpoint: no browser either.
	addToken(t, db, "e", encrypt("r3"))
	f.mu.Lock()
	f.token = func(url.Values) (int, string) { return 500, `{"error":"server_error"}` }
	f.mu.Unlock()
	if r, _ := m.Refresh(ctx, "e", f.srv.URL+"/mcp"); r != "valid" {
		t.Fatalf("server_error: %q", r)
	}

	// Another OAuth error from the metadata: recorded, needs_reauth.
	addToken(t, db, "c", encrypt("r4"))
	f.mu.Lock()
	f.token = func(url.Values) (int, string) {
		return 400, `{"error":"invalid_scope","error_description":"no such scope"}`
	}
	f.mu.Unlock()
	if r, _ := m.Refresh(ctx, "c", f.srv.URL+"/mcp"); r != "needs_reauth" {
		t.Fatalf("invalid_scope: %q", r)
	}
	if c := readToken(t, db, "c"); c.lastErr.String != "no such scope" {
		t.Fatalf("recorded %+v", c)
	}

	if _, ok := m.Refresh(ctx, "s", "ftp://x.invalid/"); ok {
		t.Fatal("unsupported URL: Node's")
	}
}

func TestG163ConnAuth(t *testing.T) {
	m, db, f := connRig(t)
	ctx := context.Background()
	addToken(t, db, "s", encrypt("r1"))
	f.mu.Lock()
	f.token = func(url.Values) (int, string) {
		return 200, `{"access_token":"new","token_type":"Bearer","expires_in":60,"refresh_token":"r9"}`
	}
	f.mu.Unlock()
	h := jsonx.NewObject()
	h.Set("X-Team", "t1")
	h.Set("Accept", "text/x")
	res, ok, err := m.ConnAuth(ctx, "s", f.srv.URL+"/mcp", h, f.srv.URL+"/prm-alt", "write")
	if res != "AUTHORIZED" || !ok || err != nil {
		t.Fatalf("ConnAuth %q %v %v", res, ok, err)
	}
	if got := strings.Join(f.paths(), " "); got != "/prm-alt /.well-known/oauth-authorization-server /token" {
		t.Fatalf("asked %s", got)
	}
	f.mu.Lock()
	for _, r := range f.seen {
		if r.Header.Get("X-Team") != "t1" {
			t.Errorf("%s without the connection's header", r.URL.Path)
		}
	}
	as := f.seen[1].Header.Get("Accept")
	f.mu.Unlock()
	if as != "text/x, application/json" {
		t.Fatalf("Accept %q", as)
	}
	if c := readToken(t, db, "s"); decrypt(c.at.String) != "new" || decrypt(c.rt.String) != "r9" {
		t.Fatalf("row %+v", c)
	}

	// No token to refresh: the SDK would open the browser; a connection
	// never does.
	if _, err := db.Exec(`INSERT INTO mcp_oauth_tokens (id, server_id, client_id, created_at, updated_at) VALUES ('r-none', 'none', 'cid', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	_, ok, err = m.ConnAuth(ctx, "none", f.srv.URL+"/mcp", nil, "", "")
	if !ok || !errors.Is(err, mcpclient.ErrAuthRequired) {
		t.Fatalf("no token: %v %v", ok, err)
	}
	if _, ok, _ := m.ConnAuth(ctx, "s", "ftp://x.invalid/", nil, "", ""); ok {
		t.Fatal("unsupported URL: Node's")
	}
	if _, ok, _ := m.ConnAuth(ctx, "s", f.srv.URL+"/mcp", nil, "ftp://x.invalid/", ""); ok {
		t.Fatal("unsupported metadata URL: Node's")
	}
	// A revoke resets the connection's provider too.
	m.connProvider("s")
	if err := m.revoke("s"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	_, kept := m.conn["s"]
	m.mu.Unlock()
	if kept {
		t.Fatal("revoke kept the connection's provider")
	}
}
