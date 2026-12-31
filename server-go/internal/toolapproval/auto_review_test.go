package toolapproval

import (
	"database/sql"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestAutoReviewGate(t *testing.T) {
	t.Setenv("ALMA_TOOL_APPROVAL", "auto_review")
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT)`,
		`CREATE TABLE tool_approval_grants (policy_key TEXT PRIMARY KEY, created_at TEXT)`,
		`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, metadata TEXT, workspace_id TEXT)`,
		`CREATE TABLE workspaces (id TEXT PRIMARY KEY, path TEXT)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	d := &Dispatcher{DB: func() *sql.DB { return db }}

	bashInput := func(cmd string) Input {
		meta := jsonx.NewObject()
		meta.Set("command", cmd)
		o := jsonx.NewObject()
		o.Set("threadId", "t1")
		o.Set("source", "bash")
		o.Set("metadata", meta)
		return Input{fields: o}
	}

	if dec, ok := d.Decide(bashInput("ls -la /tmp")); !ok || !dec.Approved {
		t.Fatalf("expected ls auto-approved, got dec=%+v ok=%v", dec, ok)
	}
	if _, ok := d.Decide(bashInput("rm -rf /tmp/old")); ok {
		t.Fatalf("expected rm command to require approval")
	}
	if _, ok := d.Decide(bashInput("python3 ~/.alimail/alimail.py send --to a@b.com")); ok {
		t.Fatalf("expected email send command to require approval")
	}
	_, _ = db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', '{"ui":{"autoReview":{"enabled":false,"rules":[]}}}')`)
	if dec, ok := d.Decide(bashInput("rm -rf /tmp/old")); !ok || !dec.Approved {
		t.Fatalf("expected disabled auto-review to approve, got dec=%+v ok=%v", dec, ok)
	}
}
