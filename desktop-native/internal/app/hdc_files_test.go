package app

import (
	"encoding/json"
	"fmt"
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

// "@" in an agent's composer finds the files of the chat's folder (GitHub:
// #1765): Return and a click put the path in, at the caret too, and a
// message that only has an "@" in it goes on the first Return.
func TestHdcAtFindsFiles(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	files := []string{"docs/", "src/", "README.md", "src/app.go", "src/my notes.md", "src/web/index.tsx"}
	var mu sync.Mutex
	asked := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/herdr/files/search":
			q := strings.ToLower(r.URL.Query().Get("q"))
			mu.Lock()
			asked = append(asked, r.URL.Query().Get("pane")+" "+q)
			mu.Unlock()
			out := []any{}
			for _, f := range files {
				p := strings.TrimSuffix(f, "/")
				if q == "" && !strings.Contains(p, "/") || q != "" && strings.Contains(strings.ToLower(f), q) {
					out = append(out, map[string]any{"path": p, "dir": p != f})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": out})
		case "/api/herdr/commands":
			_, _ = w.Write([]byte(`{"commands":[{"name":"app-reviewer","description":"Reviews the app","source":"agent"}]}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"Route not found"}`))
		}
	}))
	defer srv.Close()

	type rig struct {
		tt *ui.Tester
		d  *hdcDraft
	}
	opened := 0
	open := func(agent string, p *theme.Palette) rig {
		a := New()
		t.Cleanup(a.Close)
		// A draft is kept with its pane: a new one each time.
		opened++
		id := fmt.Sprintf("p%d", opened)
		pane := herdr.ChatPane{ID: id, Agent: agent, Cwd: "/w", AgentStatus: "idle"}
		s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
		ps := &hdcPaneSt{key: "local:" + id, sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", srv.URL), Pane: pane}}
		d := s.draft(ps.key)
		d.focus = true
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Size(672, 460).Padding(16).Justify(ui.End).Background(p.Background).Children(func() {
				a.hdcComposer(c, p, s, ps, herdr.ChatState{})
			})
		}, 672, 460)
		tt.SetScale(2)
		tt.SetDark(p.Dark)
		tt.Frame()
		tt.Frame()
		return rig{tt, d}
	}
	wait := func(r rig, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			r.tt.Frame()
			if ok() {
				r.tt.Advance(400 * time.Millisecond)
				r.tt.Frame()
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: never; shown %q, draft %q", what, r.tt.Texts(), r.d.text)
			}
		}
	}
	settled := func(r rig, q string) func() bool {
		return func() bool { return r.d.files.known && !r.d.files.asking && r.d.files.query == q }
	}

	// Codex has "$" for its skills; "@" finds files all the same.
	r := open("codex", theme.Light())
	r.tt.Type("看看@")
	wait(r, "the top of the folder", func() bool { return r.tt.HasText("README.md") && r.tt.HasText("docs") })
	if !r.tt.HasText("Files") || r.tt.HasText("Subagents") || r.tt.HasText("app.go") {
		t.Errorf("the bare @: %q", r.tt.Texts())
	}
	r.tt.Type("app")
	wait(r, "app.go", settled(r, "app"))
	if !r.tt.HasText("app.go") || !r.tt.HasText("src") || r.tt.HasText("README.md") {
		t.Errorf("@app: %q", r.tt.Texts())
	}
	r.tt.Key(0, ui.KeyEnter)
	r.tt.Frame()
	if want := "看看 @src/app.go "; r.d.text != want {
		t.Errorf("picked: %q, want %q", r.d.text, want)
	}
	r.tt.Type("和@docs")
	wait(r, "docs", settled(r, "docs"))
	r.tt.Click("docs")
	r.tt.Frame()
	if want := "看看 @src/app.go 和 @docs/ "; r.d.text != want {
		t.Errorf("a folder: %q, want %q", r.d.text, want)
	}

	// In the middle of what is written, the rest stays behind it; a name
	// with a space goes in quotes.
	r = open("grok", theme.Light())
	r.tt.Type("读 一下再改")
	for range 4 {
		r.tt.Key(0, ui.KeyLeft)
	}
	r.tt.Frame()
	r.tt.Type("@notes")
	wait(r, "notes at the caret", settled(r, "notes"))
	r.tt.Key(0, ui.KeyEnter)
	r.tt.Frame()
	r.tt.Type("，")
	r.tt.Frame()
	if want := `读 @"src/my notes.md" ，一下再改`; r.d.text != want {
		t.Errorf("at the caret: %q, want %q", r.d.text, want)
	}

	// No file by that name, a mail address, a path written out: no list, so
	// Return sends. Escape shuts one that is open.
	for _, c := range []struct{ text, q string }{{"问问 @bob", "bob"}, {"mail me@src", ""}, {"读 @src/app.go", "src/app.go"}} {
		r = open("pi", theme.Light())
		r.tt.Type(c.text)
		if c.q != "" {
			wait(r, c.text, settled(r, c.q))
		}
		r.tt.Advance(300 * time.Millisecond)
		if r.tt.Frame(); r.d.pop.open || r.tt.HasText("Files") {
			t.Errorf("%q opened a list: %q", c.text, r.tt.Texts())
		}
	}
	r = open("pi", theme.Light())
	r.tt.Type("@src")
	wait(r, "src", func() bool { return r.tt.HasText("Files") })
	r.tt.Key(0, ui.KeyEscape)
	r.tt.Advance(400 * time.Millisecond)
	if r.tt.Frame(); r.tt.HasText("Files") || r.d.text != "@src" {
		t.Errorf("Escape: %q, draft %q", r.tt.Texts(), r.d.text)
	}

	// Claude Code's subagents stand over the files.
	for _, p := range []*theme.Palette{theme.Light(), theme.Dark()} {
		r = open("claude", p)
		r.tt.Type("让 @app")
		wait(r, "both", func() bool { return r.tt.HasText("Subagents") && r.tt.HasText("app.go") && settled(r, "app")() })
		sub, _ := r.tt.Find("Subagents")
		fl, ok := r.tt.Find("Files")
		if !ok || fl.Y <= sub.Y || abs32f(fl.X+6.5-sub.X-9.75) > 0.1 {
			t.Errorf("dark=%v: Files at %v, Subagents at %v", p.Dark, fl, sub)
		}
		name := "at-files-light"
		if p.Dark {
			name = "at-files-dark"
		}
		permShot(t, r.tt, name)
		r.tt.Key(0, ui.KeyDown)
		r.tt.Frame()
		r.tt.Key(0, ui.KeyEnter)
		r.tt.Frame()
		if want := "让 @src/app.go "; r.d.text != want {
			t.Errorf("the second row: %q, want %q", r.d.text, want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) == 0 || !strings.HasPrefix(asked[0], "p1 ") {
		t.Errorf("asked %q", asked)
	}
}
