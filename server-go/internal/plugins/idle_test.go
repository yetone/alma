package plugins

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// TestIdleEntries: the host Go stands in for while Node is idle answers
// "state" with the entries an eager Node's loadPlugins would hold, while
// the disk is the boot scan's and every plugin is disabled.
func TestIdleEntries(t *testing.T) {
	ctx := context.Background()
	db := routetest.DB(t, schemaSQL)
	dir := filepath.Join(t.TempDir(), "plugins")
	writePlugin(t, dir, "a", "1.0.0", `,"permissions":["network","fs"]`)
	writePlugin(t, dir, "@scope/b", "1.0.0", "")
	if _, err := db.Exec(`INSERT INTO plugins (id,name,version,description,author,source,source_path,manifest,enabled,settings,installed_at,updated_at)
		VALUES ('a','A','1.0.0','d','Ann','global','x','{}',0,'{"k":1}','2026-01-01T00:00:00.000Z','2026-01-02T00:00:00.000Z'),
		       ('@scope/b','B','1.0.0','d','Ann','global','x','{}',0,'','2026-01-01T00:00:00.000Z','2026-01-03T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	// A denied record (grantedAt null) before the one the boot scan grants.
	if _, err := db.Exec(`INSERT INTO plugin_permissions VALUES ('p1','a','fs','denied',NULL,'t','t')`); err != nil {
		t.Fatal(err)
	}
	snap := IdleBoot(ctx, db, dir)
	if !snap.ok {
		t.Fatal("boot scan failed")
	}
	host := newFakeHost(t, db, dir)
	host.load()
	st, err := host.Host(ctx, "state", jsonx.NewObject())
	if err != nil {
		t.Fatal(err)
	}
	want := jsonx.MarshalString(st.Val("plugins"))
	same := func(when string) {
		t.Helper()
		got, ok := IdleEntries(ctx, db, dir, snap)
		if !ok || jsonx.MarshalString(got) != want {
			t.Fatalf("%s: %v %s\nwant %s", when, ok, jsonx.MarshalString(got), want)
		}
	}
	refused := func(when string) {
		t.Helper()
		if got, ok := IdleEntries(ctx, db, dir, snap); ok {
			t.Fatalf("%s: answered %s", when, jsonx.MarshalString(got))
		}
	}
	same("boot")
	if n := len(st.Val("plugins").([]any)); n != 2 {
		t.Fatalf("host holds %d", n)
	}

	// The database changes Node reads through its cache-less getters would
	// show on its objects only after a write route, which wakes it: the
	// entries follow the database as Node's loadPlugins did at boot.
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE plugins SET enabled = 1 WHERE id = 'a'`)
	refused("an enabled plugin")
	exec(`UPDATE plugins SET enabled = 0 WHERE id = 'a'`)
	same("disabled again")
	exec(`DELETE FROM plugin_permissions WHERE plugin_id = 'a' AND permission = 'network'`)
	refused("a manifest permission with no record")
	exec(`INSERT INTO plugin_permissions VALUES ('p9','a','network','granted','2026-01-01T00:00:00.000Z','t','t')`)
	exec(`DELETE FROM plugins WHERE id = '@scope/b'`)
	refused("no row")

	// The disk is no longer the boot scan's.
	db2 := routetest.DB(t, schemaSQL)
	dir2 := filepath.Join(t.TempDir(), "plugins")
	writePlugin(t, dir2, "a", "1.0.0", "")
	exec2 := func(q string) {
		t.Helper()
		if _, err := db2.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec2(`INSERT INTO plugins (id,name,version,description,author,source,source_path,manifest,enabled,settings,installed_at,updated_at)
		VALUES ('a','A','1.0.0','d','Ann','global','x','{}',0,'{}','t','t')`)
	exec2(`UPDATE plugins SET install_url = 'https://github.com/o/a' WHERE id = 'a'`)
	snap2 := IdleBoot(ctx, db2, dir2)
	entries, ok := IdleEntries(ctx, db2, dir2, snap2)
	if !ok || len(entries) != 1 {
		t.Fatal("second boot")
	}
	if rt, ok := parseRuntime(entries[0]); !ok || rt.InstallURL != "https://github.com/o/a" {
		t.Fatal("missing GitHub install URL after boot")
	}
	writePlugin(t, dir2, "a", "1.0.1", "")
	if _, ok := IdleEntries(ctx, db2, dir2, snap2); ok {
		t.Fatal("a changed manifest answered")
	}
	writePlugin(t, dir2, "a", "1.0.0", "")
	writePlugin(t, dir2, "c", "1.0.0", "")
	if _, ok := IdleEntries(ctx, db2, dir2, snap2); ok {
		t.Fatal("a new plugin answered")
	}
	if err := os.RemoveAll(filepath.Join(dir2, "c")); err != nil {
		t.Fatal(err)
	}
	if _, ok := IdleEntries(ctx, db2, dir2, snap2); !ok {
		t.Fatal("back to the boot scan")
	}
	if _, ok := IdleEntries(ctx, db2, dir2, Snapshot{}); ok {
		t.Fatal("no boot scan answered")
	}

	// No plugin on disk: an empty host.
	empty := filepath.Join(t.TempDir(), "none")
	s0 := IdleBoot(ctx, nil, empty)
	if got, ok := IdleEntries(ctx, nil, empty, s0); !ok || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, ok)
	}
}

// TestForRead: the routes that only read ask the host with ForRead; the
// routes that write do not, so an idle Node's stand-in never answers them.
func TestForRead(t *testing.T) {
	e := newEnv(t, "a")
	var reads []bool
	host := e.svc.Host
	e.svc.Host = func(ctx context.Context, op string, args *jsonx.Object) (*jsonx.Object, error) {
		if op == "state" {
			reads = append(reads, IsRead(ctx))
		}
		return host(ctx, op, args)
	}
	e.reg = router.New("")
	Register(e.reg, e.svc)
	check := func(method, target, body string, status int, read bool) {
		t.Helper()
		reads = nil
		e.want(method, target, body, status)
		if len(reads) == 0 {
			t.Fatalf("%s %s: no state op", method, target)
		}
		for _, r := range reads {
			if r != read {
				t.Fatalf("%s %s: ForRead %v, want %v", method, target, r, read)
			}
		}
	}
	for _, p := range []string{"/api/plugins", "/api/plugins/a", "/api/plugins/a/settings", "/api/plugins/a/permissions", "/api/plugins/updates/known"} {
		check("GET", p, "", 200, true)
	}
	check("PUT", "/api/plugins/a/settings", `{"settings":{"x":1}}`, 200, false)
	check("POST", "/api/plugins/a/disable", "", 200, false)
	check("PUT", "/api/plugins/a/permissions", `{"permission":"network","status":"denied"}`, 200, false)
}
