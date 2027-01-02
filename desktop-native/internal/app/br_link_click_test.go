package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A click on a web link goes where Settings says (chat.openLinksInApp),
// wherever the link is: a herdr chat's text, its tools' arguments and
// output, an Alma chat's command output. They all opened the system
// browser whatever the setting was. Cmd/Ctrl+click opens the system browser
// either way.
func TestLinkClickFollowsTheSetting(t *testing.T) {
	const u = "http://10.0.0.111:8788/"
	tool := func(tl *herdr.ToolCall) func(*App, *ui.Context, *theme.Palette) {
		return func(a *App, c *ui.Context, p *theme.Palette) { a.hdcToolDetail(c, p, tl) }
	}
	// The chat's folder is still being looked up.
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-done:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })
	out, _ := json.Marshal(map[string]any{"stdout": "Serving at " + u + " now"})
	for _, sf := range []struct {
		name string
		alma bool
		find string
		draw func(*App, *ui.Context, *theme.Palette)
	}{
		{"herdr text", false, "\ufffcthe page", func(a *App, c *ui.Context, p *theme.Palette) {
			markdown.View(c, "See [the page]("+u+") first.", &a.hdcMarkdown(p).reply)
		}},
		{"herdr code", false, u, func(a *App, c *ui.Context, p *theme.Palette) {
			markdown.View(c, "See `"+u+"` first.", &a.hdcMarkdown(p).reply)
		}},
		{"herdr output", false, u, tool(&herdr.ToolCall{ID: "t1", Name: "Bash", Done: true,
			Input: map[string]any{"command": "serve"}, Result: "Serving at " + u + " now"})},
		{"herdr argument", false, u, tool(&herdr.ToolCall{ID: "t2", Name: "Open", Done: true,
			Input: map[string]any{"target": "at " + u + " now"}})},
		{"Alma command output", true, u, func(a *App, c *ui.Context, p *theme.Palette) {
			a.msgBashBare(c, p, &api.Part{Type: "tool-Bash", State: "output-available", Input: []byte(`{"command":"serve"}`), Output: out})
		}},
		{"Alma background output", true, u, func(a *App, c *ui.Context, p *theme.Palette) {
			a.msgBashOutputBare(c, p, &api.Part{Type: "tool-BashOutput", State: "output-available",
				Output: []byte(`{"running":true,"stdout":"Serving at ` + u + ` now","stderr":""}`)})
		}},
	} {
		for _, inApp := range []any{nil, false, true} {
			for _, mods := range []ui.Modifiers{0, ui.Super, ui.Ctrl} {
				t.Run(fmt.Sprintf("%s/setting=%v/mods=%d", sf.name, inApp, mods), func(t *testing.T) {
					t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
					opened, _ := brLinkHooks(t)
					a := artConvApp(t)
					a.post = func(func()) {} // no answer comes
					t.Cleanup(a.Close)
					a.client = api.NewClient(srv.URL)
					a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": inApp}}
					if sf.alma {
						a.current = "t1"
					} else {
						a.current, a.cv.page = "", "/agents"
						sel := &hdcSel{HostID: herdr.LocalHostID, Pane: herdr.ChatPane{ID: "p1", Cwd: "/repo/alma"}}
						hdcTestSelect = func(*App) *hdcSel { return sel }
						t.Cleanup(func() { hdcTestSelect = nil })
					}
					p := theme.Light()
					tt := ui.NewTester(func(c *ui.Context) {
						ui.Column(c).Padding(20).Children(func() { sf.draw(a, c, p) })
					}, 600, 400)
					tt.Frame()
					r, ok := tt.Find(sf.find)
					if !ok {
						t.Fatalf("no %q in %q", sf.find, tt.Texts())
					}
					tt.ClickAtWith(mods, r.X+r.W/2, r.Y+r.H/2)
					inDock := inApp == true && mods == 0
					var want []string
					if !inDock {
						want = []string{u}
					}
					s := a.artS()
					if !slices.Equal(*opened, want) || s.open != inDock || inDock && s.tab != artTabPreview {
						t.Fatalf("system browser %q, dock open %v on %q", *opened, s.open, s.tab)
					}
				})
			}
		}
	}
}

// Only a web page is the dock's to open.
func TestHdcMailLinkStaysTheSystems(t *testing.T) {
	opened, _ := brLinkHooks(t)
	a := artConvApp(t)
	t.Cleanup(a.Close)
	a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
	a.hdcMarkdown(theme.Light()).reply.OnLinkClick("mailto:x@y.test", 0)
	if !slices.Equal(*opened, []string{"mailto:x@y.test"}) || a.artS().open {
		t.Fatalf("opened %q, dock %v", *opened, a.artS().open)
	}
}
