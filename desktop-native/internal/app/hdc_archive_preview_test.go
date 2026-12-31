package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdsArchiveReadOnlyPreview(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))

	var (
		mu          sync.Mutex
		reopenCalls []string
		chatCalls   []string
	)
	now := time.Now().UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/herdr/archive":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"settings": map[string]any{"enabled": false, "sleep_enabled": true},
				"chats": []any{
					map[string]any{
						"id":           "arch-review",
						"archived_at":  now - 30*60_000,
						"reason":       "manual",
						"workspace_id": "w1",
						"workspace":    "alma",
						"title":        "Auth middleware code review",
						"agent":        "claude",
						"session":      "sess-review",
						"cwd":          "/tmp/alma",
					},
					map[string]any{
						"id":           "arch-missing",
						"archived_at":  now - 90*60_000,
						"reason":       "manual",
						"workspace_id": "w1",
						"workspace":    "alma",
						"title":        "Missing transcript chat",
						"agent":        "claude",
						"session":      "sess-missing",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/herdr/archive/chat":
			mu.Lock()
			chatCalls = append(chatCalls, r.URL.RequestURI())
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			id := r.URL.Query().Get("id")
			if id == "arch-missing" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"code": "transcript_not_found", "message": "no chat transcript for this archived chat"},
				})
				return
			}
			if r.URL.Query().Get("before") == "100" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"session_id": "sess-review",
					"home":       "/Users/dev",
					"page": map[string]any{
						"start": 0,
						"end":   100,
						"items": []any{
							map[string]any{"id": "u0", "kind": "user", "text": "Earlier setup question", "timestamp": "2026-12-01T09:50:00Z"},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sess-review",
				"home":       "/Users/dev",
				"settings":   map[string]any{"cwd": "/tmp/alma", "gitBranch": "main"},
				"page": map[string]any{
					"start": 100,
					"end":   320,
					"items": []any{
						map[string]any{"id": "u1", "kind": "user", "text": "Please review the auth token expiry check", "timestamp": "2026-12-01T10:00:00Z"},
						map[string]any{
							"id":        "t1",
							"kind":      "tool",
							"timestamp": "2026-12-01T10:00:03Z",
							"tool": map[string]any{
								"id":      "toolu_1",
								"name":    "Bash",
								"summary": "git diff auth.go",
								"input":   map[string]any{"command": "git diff auth.go"},
								"result":  "UNIQUE_TOOL_OUTPUT_SENTINEL",
								"done":    true,
							},
						},
						map[string]any{"id": "a1", "kind": "assistant", "text": "Review conclusion: token expiry check handles clock skew safely.", "timestamp": "2026-12-01T10:00:12Z"},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/herdr/archive/reopen":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id, _ := body["id"].(string)
			mu.Lock()
			reopenCalls = append(reopenCalls, id)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": id, "pane_id": "p-reopened"})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	a := New()
	t.Cleanup(a.Close)
	updates := make(chan func(), 64)
	a.post = func(fn func()) { updates <- fn }
	drain := func() {
		for {
			select {
			case fn := <-updates:
				fn()
			default:
				return
			}
		}
	}
	// Even with tool auto-expand set to "always", archived preview must fold
	// tool outputs by default (Discord: jujuxia).
	a.settingsTree = map[string]any{"chat": map[string]any{"toolExpandMode": "always"}}

	reg := herdr.NewRegistry(srv.URL, nil, nil)
	reg.Refresh()
	t.Cleanup(reg.Close)
	a.hds.reg, a.hds.watched = reg, map[string]bool{}

	// Seed a prior live pane route so Close returns to it.
	a.hds.fresh = herdr.Pane{ID: "p-live", Cwd: "/tmp/alma", Agent: "claude"}
	a.hds.freshHost = herdr.LocalHostID
	a.hds.freshUntil = time.Now().Add(time.Minute)
	a.navigate(herdr.PaneRoute(herdr.LocalHostID, "p-live"))
	a.hdsFollowRoute()
	a.hdg().lastPane[herdr.LocalHostID] = "p-live"

	view := func(c *ui.Context) {
		p := theme.Light()
		sel := a.hdsSelected()
		ui.Box(c).Fill().Background(p.Background).Children(func() {
			a.hdsPage(c, p)
			a.hdsArchiveDialog(c, p, sel)
		})
		a.hdcFindFrame()
	}
	tt := ui.NewTester(view, 1100, 760)
	step := func() {
		drain()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		drain()
	}
	settle := func() {
		for i := 0; i < 20; i++ {
			step()
		}
	}
	waitFor := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			step()
			if fn() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
	}

	// 1. Open Past chats dialog and wait for items to load.
	a.hdsOpenArchive(a.hdsSelected())
	waitFor("archived list loaded", func() bool { return tt.HasText("Auth middleware code review") })

	// 2. Click the chat title (NOT Reopen) -> opens read-only preview.
	if err := tt.Click("Auth middleware code review"); err != nil {
		t.Fatalf("click archived title: %v", err)
	}
	waitFor("read-only preview loaded", func() bool {
		return tt.HasText("Review conclusion: token expiry check handles clock skew safely.")
	})
	settle() // let Past chats dialog close transition finish

	// Must have navigated to ArchiveRoute without starting a CLI or reopening.
	wantRoute := herdr.ArchiveRoute(herdr.LocalHostID, "arch-review")
	if got := a.cvRoute(); got != wantRoute {
		t.Fatalf("route = %q, want %q", got, wantRoute)
	}
	mu.Lock()
	reopened := len(reopenCalls)
	mu.Unlock()
	if reopened != 0 {
		t.Fatalf("clicking title called reopen %d times", reopened)
	}
	if a.hds.arch.open {
		t.Fatal("Past chats dialog stayed open after opening preview")
	}
	if len(a.hds.arch.list) != 2 {
		t.Fatalf("archived list mutated by preview: len=%d", len(a.hds.arch.list))
	}

	// Header shows read-only badge & Reopen button; NO composer.
	if !tt.HasText("Archived · Read-only") {
		t.Fatalf("missing read-only badge; texts=%v", tt.Texts())
	}
	if !tt.HasText("Reopen") {
		t.Fatalf("missing Reopen button in preview header; texts=%v", tt.Texts())
	}
	if !tt.HasText("Please review the auth token expiry check") {
		t.Fatalf("missing user prompt; texts=%v", tt.Texts())
	}
	if tt.HasText("Message Claude") {
		t.Fatalf("composer rendered inside read-only preview")
	}

	// 3. Tool output is collapsed by default (even with toolExpandMode="always"),
	//    and expands when the user clicks the collapsed step line + tool row.
	if tt.HasText("UNIQUE_TOOL_OUTPUT_SENTINEL") {
		t.Fatalf("tool output should be collapsed by default; texts=%v", tt.Texts())
	}
	if err := tt.Click("Ran 1 command"); err != nil {
		t.Fatalf("click collapsed steps summary: %v (texts=%v)", err, tt.Texts())
	}
	waitFor("tool row shown after expanding step group", func() bool { return tt.HasText("git diff auth.go") })
	settle() // finish reveal height transition
	if tt.HasText("UNIQUE_TOOL_OUTPUT_SENTINEL") {
		t.Fatalf("individual tool output should stay collapsed until clicked")
	}
	if err := tt.Click("git diff auth.go"); err != nil {
		t.Fatalf("click tool row: %v", err)
	}
	waitFor("tool output expanded", func() bool { return tt.HasText("UNIQUE_TOOL_OUTPUT_SENTINEL") })

	// 4. Cmd+F / Find works in the read-only preview across user & assistant text,
	//    even when a previous live chat left a stale a.find.thread behind.
	a.find.thread = "hdc:local:p-live"
	if err := tt.Click("Find in chat"); err != nil {
		t.Fatalf("click Find in chat header button: %v", err)
	}
	step()
	if !a.find.open {
		t.Fatal("header Find button did not open find bar with stale thread")
	}
	a.find.query = "token expiry"
	step()
	step()
	if got := len(a.find.hits); got != 2 {
		t.Fatalf("find hits = %d, want 2 (user prompt + assistant reply)", got)
	}
	a.findClose()
	step()

	// Cmd+F shortcut also opens find bar on the first press.
	if !a.findKey(false) || !a.find.open {
		t.Fatal("findKey did not open find bar in read-only preview")
	}
	a.findClose()
	step()

	// File link resolution uses the read-only preview's workspace cwd.
	if fsel := a.hdcFileSelection(); fsel == nil || fsel.Pane.Cwd != "/tmp/alma" {
		t.Fatalf("hdcFileSelection = %+v, want cwd /tmp/alma", fsel)
	}

	// Clicking the header Back button reopens Past chats without altering archive state.
	if err := tt.Click("Past chats"); err != nil {
		t.Fatalf("click Back to Past chats button: %v", err)
	}
	waitFor("Past chats dialog reopened", func() bool { return a.hds.arch.open })
	a.hds.arch.open = false
	settle()

	// 5. Pagination: this one fits its pane, so the page before=100 comes by
	//    itself, with nothing to press.
	waitFor("earlier message loaded", func() bool { return tt.HasText("Earlier setup question") })
	mu.Lock()
	gotBefore := false
	for _, u := range chatCalls {
		if strings.Contains(u, "before=100") {
			gotBefore = true
		}
	}
	mu.Unlock()
	if !gotBefore {
		t.Fatalf("expected before=100 request, got %v", chatCalls)
	}

	// 6. Unavailable transcript renders clean empty state without crashing.
	a.navigate(herdr.ArchiveRoute(herdr.LocalHostID, "arch-missing"))
	waitFor("unavailable state", func() bool {
		return tt.HasText("This chat's transcript is no longer on disk.")
	})

	// 7. Close returns to the previous live pane (skipping intermediate archive routes).
	a.hdsArchiveClosePreview(herdr.LocalHostID)
	step()
	if got, want := a.cvRoute(), herdr.PaneRoute(herdr.LocalHostID, "p-live"); got != want {
		t.Fatalf("after Close, route = %q, want %q", got, want)
	}

	// 8. Reopen from the preview header invokes /api/herdr/archive/reopen and
	//    replaces the archive route with the newly reopened live pane.
	a.navigate(herdr.ArchiveRoute(herdr.LocalHostID, "arch-review"))
	waitFor("preview ready for reopen", func() bool { return tt.HasText("Reopen") })
	if err := tt.Click("Reopen"); err != nil {
		t.Fatalf("click Reopen in preview header: %v", err)
	}
	waitFor("reopened live pane route", func() bool {
		return a.cvRoute() == herdr.PaneRoute(herdr.LocalHostID, "p-reopened")
	})
	mu.Lock()
	if len(reopenCalls) != 1 || reopenCalls[0] != "arch-review" {
		t.Fatalf("reopenCalls = %v, want [arch-review]", reopenCalls)
	}
	mu.Unlock()
	if len(a.hds.arch.list) != 1 || a.hds.arch.list[0].ID != "arch-missing" {
		t.Fatalf("archived list after reopen = %+v", a.hds.arch.list)
	}
}
