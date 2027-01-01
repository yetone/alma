package turns

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"
)

func TestSubagentWorkspaceContextAppendedToSystemPrompt(t *testing.T) {
	wsDir := t.TempDir()
	sibDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsDir, "AGENTS.md"), []byte("# Rules\n- Always run unit tests before finishing."), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(t.TempDir(), "workspace.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`CREATE TABLE workspaces (id TEXT PRIMARY KEY, name TEXT, path TEXT, additional_paths TEXT, project_card TEXT)`, nil},
		{`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, workspace_id TEXT)`, nil},
		{`INSERT INTO workspaces VALUES ('ws1', 'Acme API', ?, ?, '{"brief":"Core billing service","focus":"Preserve idempotency"}')`, []any{wsDir, fmt.Sprintf("[%q]", sibDir)}},
		{`INSERT INTO workspaces VALUES ('ws-def', 'Default', '/tmp/alma/workspaces/default', '[]', '{}')`, nil},
		{`INSERT INTO chat_threads VALUES ('th1', 'ws1')`, nil},
		{`INSERT INTO chat_threads VALUES ('th-def', 'ws-def')`, nil},
	} {
		if _, err := db.Exec(stmt.q, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	runner := &Runner{DB: func() *sql.DB { return db }}

	got := runner.appendSubagentWorkspaceContext(context.Background(), "th1", "Base subagent prompt.")
	for _, want := range []string{
		"<workspace_context>",
		"Acme API",
		wsDir,
		sibDir,
		"Core billing service",
		"Preserve idempotency",
		"Always run unit tests before finishing.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in system prompt:\n%s", want, got)
		}
	}

	// Idempotent if already appended.
	if twice := runner.appendSubagentWorkspaceContext(context.Background(), "th1", got); twice != got {
		t.Fatalf("expected idempotent append, got:\n%s", twice)
	}

	// Default workspace is left untouched.
	if def := runner.appendSubagentWorkspaceContext(context.Background(), "th-def", "Base subagent prompt."); def != "Base subagent prompt." {
		t.Fatalf("expected default workspace prompt to stay unchanged, got:\n%s", def)
	}
}
