package personal

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

// Companion persona off: a message sent while the main conversation is busy
// is answered without the texting voice too, as its other turns are (#345).
func TestSideReplyCompanionOff(t *testing.T) {
	for _, k := range []string{"ALMA_NODE_GEN_PERSONAL_HOST", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Setenv(k, "")
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	system, node := "", any(nil)
	h := &NodeHost{
		DB: func() *sql.DB { return db },
		GenSmallText: func(_ context.Context, sys, _, _ string) (string, bool, bool) {
			system = sys
			return "CHAT\nok", true, true
		},
		Call: func(_ context.Context, body any, _ bool) (any, error) {
			if body.(*jsonx.Object).Val("op") == "companionOff" {
				return node, nil
			}
			return nil, nil
		},
	}
	a := New(t.TempDir(), h)
	check := func(what string, off bool) {
		t.Helper()
		system = ""
		if r, ok := a.SideReplyTo(context.Background(), "hi", ""); !ok || r.Reply != "ok" {
			t.Fatalf("%s: reply %+v %v", what, r, ok)
		}
		if got := !strings.Contains(system, "[How to talk here]"); got != off {
			t.Errorf("%s: texting voice left out = %v, want %v", what, got, off)
		}
		for _, keep := range []string{"Reply in the language the user writes in.", "[Right now]", "CHAT, WORK or SAME"} {
			if !strings.Contains(system, keep) {
				t.Errorf("%s: prompt lost %q", what, keep)
			}
		}
	}
	check("no settings", false)
	for raw, off := range map[string]bool{
		`{"chat":{"companionEnabled":false}}`:   true,
		`{"chat":{"companionEnabled":true}}`:    false,
		`{"chat":{}}`:                           false,
		`{"chat":{"companionEnabled":"false"}}`: false,
		`{`:                                     false,
	} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings VALUES ('default', ?)`, raw); err != nil {
			t.Fatal(err)
		}
		check(raw, off)
	}
	h.DB = nil // Go can't read the settings here: Node is asked
	node = true
	check("Node says off", true)
	node = nil
	check("Node has no answer", false)
}
