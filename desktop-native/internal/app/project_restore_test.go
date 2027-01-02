package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// projServer is a server with the project "notes": archived once deleted,
// or, with no chats in it, gone.
type projServer struct {
	mu       sync.Mutex
	chats    int
	archived bool
	gone     bool
	calls    []string
}

func (s *projServer) serve(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/workspaces") {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row := func() map[string]any {
		m := map[string]any{"id": "p1", "path": "/Users/me/notes", "name": "Notes", "showInList": true, "threadCount": s.chats}
		if s.archived {
			m["archivedAt"] = "2026-12-31T13:45:22.051Z"
		}
		return m
	}
	if r.Method != http.MethodGet {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		s.calls = append(s.calls, r.Method+" "+r.URL.Path+" "+string(b))
	}
	switch {
	case r.Method == http.MethodDelete:
		s.archived, s.gone = s.chats > 0, s.chats == 0
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && s.gone:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Workspace not found"}`))
	case r.Method == http.MethodPut, r.Method == http.MethodPost:
		s.archived, s.gone = false, false
		_ = json.NewEncoder(w).Encode(row())
	case r.URL.Path == "/api/workspaces":
		out := []any{}
		if !s.gone && (!s.archived || r.URL.Query().Get("includeArchived") == "true") {
			out = append(out, row())
		}
		_ = json.NewEncoder(w).Encode(out)
	default:
		_, _ = w.Write([]byte(`{}`))
	}
	return true
}

func (s *projServer) took() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.calls, "\n")
}

// Deleting a project from the sidebar says so and can be undone, with chats
// in it (archived) or without (gone, so it is made again).
func TestProjectDeleteUndo(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	for _, chats := range []int{3, 0} {
		ps := &projServer{chats: chats}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !ps.serve(w, r) {
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer srv.Close()
		a, _ := liveApp()
		posted := make(chan func(), 64)
		a.post = func(fn func()) { posted <- fn }
		a.client = api.NewClient(srv.URL)
		a.sidebarShown, a.sidebarMode = true, "project"
		a.sb.workspaces = []api.Workspace{{ID: "p1", Path: "/Users/me/notes", Name: "Notes", ShowInList: true}}
		a.sbTouch()
		tt := ui.NewTester(a.View, 1100, 760)
		wait := func(what string, done func() bool) {
			t.Helper()
			for deadline := time.After(8 * time.Second); !done(); {
				select {
				case fn := <-posted:
					fn()
				case <-time.After(10 * time.Millisecond):
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
				case <-deadline:
					t.Fatalf("%d chats, %s: %q, calls %s", chats, what, tt.Texts(), ps.took())
				}
			}
		}
		a.sbDeleteWorkspace("p1")
		wait("the toast", func() bool { return tt.HasText("Project deleted") && tt.HasText("Undo") })
		for range 30 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		permShot(t, tt, "project-undo")
		if err := tt.Click("Undo"); err != nil {
			t.Fatal(err)
		}
		wait("the project back", func() bool {
			ps.mu.Lock()
			defer ps.mu.Unlock()
			return !ps.archived && !ps.gone && len(ps.calls) > 1
		})
		calls := ps.took()
		if !strings.Contains(calls, `PUT /api/workspaces/p1 {"archivedAt":null,"showInList":true}`) {
			t.Fatalf("%d chats: not restored:\n%s", chats, calls)
		}
		if made := strings.Contains(calls, `POST /api/workspaces {"name":"Notes","path":"/Users/me/notes"}`); made != (chats == 0) {
			t.Fatalf("%d chats: made again = %v:\n%s", chats, made, calls)
		}
	}
}

// Settings → Projects lists the archived projects, folded, and brings one
// back.
func TestSettingsArchivedProjects(t *testing.T) {
	prevOpen := sAdvOpen
	sAdvOpen = map[string]bool{}
	t.Cleanup(func() { sAdvOpen = prevOpen })
	ps := &projServer{chats: 2019, archived: true}
	sh := newSettingsHarnessWith(t, "workspace", 900, ps.serve)
	sh.until(t, "the fold", func() bool { return sh.tt.HasText("Archived projects") })
	if sh.tt.HasText("Restore") {
		t.Fatal("the fold starts open")
	}
	sh.click(t, "Archived projects")
	sh.until(t, "its projects", func() bool { return sh.tt.HasText("Restore") && sh.tt.HasText("2019 conversations") })
	sh.frames(40)
	permShot(t, sh.tt, "projects-archived")
	sh.click(t, "Restore")
	sh.until(t, "the project back", func() bool {
		return !sh.tt.HasText("Archived projects") && sh.tt.HasText("/Users/me/notes")
	})
	if calls := ps.took(); calls != `PUT /api/workspaces/p1 {"archivedAt":null,"showInList":true}` {
		t.Fatal(calls)
	}
}
