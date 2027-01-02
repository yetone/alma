package server

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mcpclient"
	"github.com/yetone/alma/server-go/internal/store"
)

type g58Node struct {
	prepares, tokens, auths int
	authErr                 error
}

func (n *g58Node) Prepare(context.Context, string, string) { n.prepares++ }
func (n *g58Node) AccessToken(context.Context, string, string) (string, error) {
	n.tokens++
	return "from-node", nil
}
func (n *g58Node) Auth(context.Context, string, string, *jsonx.Object, string, string) (string, error) {
	n.auths++
	if n.authErr != nil {
		return "", n.authErr
	}
	return "AUTHORIZED", nil
}

func TestG58MCPOAuthRows(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE mcp_oauth_tokens (id TEXT PRIMARY KEY, server_id TEXT NOT NULL, access_token TEXT, refresh_token TEXT, expires_at INTEGER, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	db.Exec(`INSERT INTO mcp_oauth_tokens VALUES ('1', 'valid', 'dG9r', NULL, NULL, 'x', 'x'), ('2', 'refresh', 'dG9r', 'cg==', ?, 'x', 'x')`, now.Unix())
	ctx := context.Background()
	n := &g58Node{}
	o := mcpOAuthRows{node: n, db: func() *sql.DB { return db }, now: func() time.Time { return now }}
	o.Prepare(ctx, "magpie", "https://mcp.test/") // no token: answered in Go
	o.Prepare(ctx, "valid", "https://mcp.test/")
	if tk, _ := o.AccessToken(ctx, "valid", "https://mcp.test/"); tk != "tok" {
		t.Fatalf("token %q", tk)
	}
	if tk, _ := o.AccessToken(ctx, "magpie", "https://mcp.test/"); tk != "" {
		t.Fatalf("no token %q", tk)
	}
	if n.prepares != 0 || n.tokens != 0 {
		t.Fatalf("asked Node: %+v", *n)
	}
	o.Prepare(ctx, "refresh", "https://mcp.test/") // no manager: a refresh is Node's
	o.Auth(ctx, "valid", "https://mcp.test/", nil, "", "")
	if n.prepares != 1 || n.auths != 1 {
		t.Fatalf("refresh / auth not Node's: %+v", *n)
	}

	n.authErr = errors.New("node: OAuth authorization required - user must click Authorize")
	if _, err := o.Auth(ctx, "valid", "https://mcp.test/", nil, "", ""); !errors.Is(err, mcpclient.ErrAuthRequired) {
		t.Fatalf("Node's sign-in error: %v", err)
	}
	n.authErr = nil

	migrated := 0
	mig := o.migrateOAuth(func(context.Context, string, string) error { migrated++; return nil })
	mig(ctx, "pending:https://none.test/", "x") // no row: nothing to move
	mig(ctx, "valid", "y")
	if migrated != 1 {
		t.Fatalf("migrate asked Node %d times", migrated)
	}

	t.Setenv("ALMA_NODE_GEN_LAZY_MCPOAUTH", "1")
	mig(ctx, "pending:https://none.test/", "x")
	if migrated != 2 {
		t.Fatal("kill switch: migrate not Node's")
	}
	o.Prepare(ctx, "valid", "https://mcp.test/")
	if tk, _ := o.AccessToken(ctx, "valid", "https://mcp.test/"); tk != "from-node" || n.prepares != 2 {
		t.Fatalf("kill switch: %q %+v", tk, *n)
	}
	t.Setenv("ALMA_NODE_GEN_LAZY_MCPOAUTH", "")
	none := mcpOAuthRows{node: n, db: func() *sql.DB { return nil }, now: time.Now}
	none.Prepare(ctx, "valid", "https://mcp.test/")
	if tk, _ := none.AccessToken(ctx, "valid", "https://mcp.test/"); tk != "from-node" || n.prepares != 3 {
		t.Fatalf("no database: %q %+v", tk, *n)
	}
}
