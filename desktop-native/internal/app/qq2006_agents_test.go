package app

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// qqFakeAgents is a computer with agents in every state, as the theme's
// friend list shows them.
type qqFakeAgent struct{ id, ws, agent, status, title, cwd string }

var qqFakeAgents = []qqFakeAgent{
	{"p1", "w1", "claude", "blocked", "修复侧边栏开关动画", "/Users/me/code/alma"},
	{"p2", "w1", "codex", "working", "watch discord (sh)", "/Users/me/code/alma"},
	{"p3", "w2", "claude", "done", "写 1.9 的发布说明", "/Users/me/code/herdr"},
	{"p4", "w2", "gemini", "idle", "Review pull request #412", "/Users/me/code/herdr"},
	{"p5", "w3", "pi", "idle", "整理博客草稿", "/Users/me/notes"},
	{"p6", "w1", "grok", "working", "安全问题巡检", "/Users/me/code/alma"},
}

func qqFakeSnapshot(status func(a qqFakeAgent) string) map[string]any {
	ws := []any{
		map[string]any{"workspace_id": "w1", "label": "alma", "tab_count": 3},
		map[string]any{"workspace_id": "w2", "label": "herdr", "tab_count": 2},
		map[string]any{"workspace_id": "w3", "label": "学习笔记", "tab_count": 1},
	}
	var tabs, panes []any
	for i, a := range qqFakeAgents {
		tabs = append(tabs, map[string]any{"tab_id": "t" + a.id, "workspace_id": a.ws, "number": i + 1, "label": ""})
		panes = append(panes, map[string]any{"pane_id": a.id, "tab_id": "t" + a.id, "workspace_id": a.ws, "cwd": a.cwd,
			"agent": a.agent, "agent_status": status(a), "terminal_title_stripped": a.title, "turn_title": "",
			"agent_session": map[string]any{"agent": a.agent, "kind": "id", "value": "s-" + a.id}})
	}
	return map[string]any{"version": "1", "workspaces": ws, "tabs": tabs, "panes": panes}
}

type qqAgentsRig struct {
	t    *testing.T
	a    *App
	tt   *ui.Tester
	ch   chan func()
	snap chan map[string]any
}

func qqAgentsSetup(t *testing.T, skin string) *qqAgentsRig {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	r := &qqAgentsRig{t: t, ch: make(chan func(), 4096), snap: make(chan map[string]any, 8)}
	now := time.Now()
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/", func(w http.ResponseWriter, q *http.Request) {
		switch {
		case strings.HasSuffix(q.URL.Path, "/info"):
			js(w, map[string]any{"online": true})
		case strings.HasSuffix(q.URL.Path, "/chat"):
			at := now.Add(-3 * time.Minute).UTC().Format(time.RFC3339Nano)
			js(w, map[string]any{"page": map[string]any{"start": 0, "end": 2, "items": []any{
				map[string]any{"id": "u-" + q.URL.Query().Get("pane"), "kind": "user", "text": "给 QQ 2006 主题加上全部音效，再对照原版改一遍界面。", "time": at},
				map[string]any{"id": "a-" + q.URL.Query().Get("pane"), "kind": "assistant", "text": "好的，先看侧边栏。\n\n- 头像、职业图标和状态点\n- 抽屉标题和 `[24/29]`\n\n```go\nfmt.Println(\"滴滴滴滴\")\n```", "time": at},
			}}, "queued": []any{}, "settings": map[string]any{"model": "claude-opus-5-6", "cwd": "/Users/me/code/alma", "gitBranch": "main"}, "home": "/Users/me"})
		default:
			js(w, map[string]any{})
		}
	})
	mux.HandleFunc("/ws/herdr", func(w http.ResponseWriter, q *http.Request) {
		c, err := websocket.Accept(w, q, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(q.Context(), websocket.MessageText, b)
		}
		send(map[string]any{"type": "herdr", "online": true})
		// The one that is done is seen working first, or it is no news.
		send(map[string]any{"type": "snapshot", "snapshot": qqFakeSnapshot(func(a qqFakeAgent) string {
			if a.status == "done" {
				return "working"
			}
			return a.status
		})})
		for {
			select {
			case s := <-r.snap:
				send(map[string]any{"type": "snapshot", "snapshot": s})
			case <-q.Context().Done():
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	a, _ := liveApp()
	a.post = func(fn func()) { r.ch <- fn }
	scheme := "light"
	if strings.HasSuffix(skin, "-dark") {
		scheme = "dark"
	}
	a.themeSetting = scheme
	a.settingsTree = map[string]any{
		"general":     map[string]any{"theme": scheme},
		"themeConfig": map[string]any{scheme + "Theme": skin},
	}
	r.a = a
	r.tt = ui.NewTester(a.View, 1280, 820)
	if os.Getenv("ALMA_E2E_SHOTS") != "" {
		r.tt.SetScale(2)
	}
	t.Cleanup(a.Close)
	a.hdsConnect(srv.URL)
	r.until("the agents", func() bool {
		return a.hds.reg != nil && a.hdsSelected().Store != nil && len(a.hdsSelected().State.Snapshot.Panes) == len(qqFakeAgents)
	})
	a.hdsReplace(herdr.PaneRoute(a.hdsSelected().Host.ID, "p2"))
	r.idle(1200 * time.Millisecond)
	r.snap <- qqFakeSnapshot(func(a qqFakeAgent) string { return a.status })
	r.until("the finished agent", func() bool {
		for _, p := range a.hdsSelected().State.Snapshot.Panes {
			if p.ID == "p3" {
				return p.AgentStatus == "done"
			}
		}
		return false
	})
	r.idle(1200 * time.Millisecond)
	return r
}

// inList is whether the friend list itself, not the chat, has s.
func (r *qqAgentsRig) inList(s string) bool {
	for _, b := range r.tt.FindAll(s) {
		if b.X < 260 {
			return true
		}
	}
	return false
}

// inkContrast is how far apart the darkest and the lightest pixels of b are.
func inkContrast(img image.Image, b ui.Rect, scale float32) float64 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for y := int(b.Y * scale); y < int((b.Y+b.H)*scale); y++ {
		for x := int(b.X * scale); x < int((b.X+b.W)*scale); x++ {
			l := lgLum(img, x, y)
			lo, hi = math.Min(lo, l), math.Max(hi, l)
		}
	}
	return (hi + .05) / (lo + .05)
}

// The new-tab menu opens from the sidebar's pen, which is on a blue band
// under these themes: its words were the band's white, on the menu's paper.
func TestRetroNewTabMenuReadable(t *testing.T) {
	prevPlay := qq2006SoundPlay
	qq2006SoundPlay = func(string) {}
	defer func() { qq2006SoundPlay = prevPlay }()
	defer func() { w3Cur = w3State{} }()
	for _, skin := range []string{"win98", "winxp", "longhorn", "longhorn-dark", "qq2006"} {
		t.Run(skin, func(t *testing.T) {
			w3Cur = w3State{}
			r := qqAgentsSetup(t, skin)
			if w3Cur.name != skin {
				t.Fatalf("the theme is %q", w3Cur.name)
			}
			before := map[string]bool{}
			for _, s := range r.tt.Texts() {
				before[s] = true
			}
			r.a.hds.newTabMenu = true
			r.idle(600 * time.Millisecond)
			r.shot("newtab-" + skin)
			scale, img, seen := float32(1), r.tt.Image(), 0
			if os.Getenv("ALMA_E2E_SHOTS") != "" {
				scale = 2
			}
			for _, s := range r.tt.Texts() {
				if before[s] || utf8.RuneCountInString(strings.TrimSpace(s)) < 2 {
					continue // a lone letter is a workspace's picture, its name is beside it
				}
				b, ok := r.tt.Find(s)
				if !ok || b.W < 4 {
					continue
				}
				seen++
				if k := inkContrast(img, b, scale); k < 3 {
					t.Errorf("%q in the menu has contrast %.2f", s, k)
				}
			}
			if seen < 3 {
				t.Errorf("the menu shows %d words; texts: %s", seen, strings.Join(r.tt.Texts(), " | "))
			}
		})
	}
}

// What opens beside the selected chat's row, the card of a rest over it and
// the Snooze menu, is on its own paper: the row's white words stay in the row.
func TestRetroSelectedRowOpensReadable(t *testing.T) {
	defer func() { w3Cur = w3State{} }()
	for _, skin := range []string{"win98", "winxp", "longhorn", "longhorn-dark", "qq2006"} {
		t.Run(skin, func(t *testing.T) {
			w3Cur = w3State{}
			t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
			a, ts := liveApp()
			t.Cleanup(a.Close)
			a.threads[0].Title, a.threads[0].Model = "Selected thread", "acme:wolf-9"
			ts.data.Thread = a.threads[0]
			a.goneThreads = map[string]bool{}
			scheme := "light"
			if strings.HasSuffix(skin, "-dark") {
				scheme = "dark"
			}
			a.themeSetting = scheme
			a.settingsTree = map[string]any{
				"general":     map[string]any{"theme": scheme},
				"themeConfig": map[string]any{scheme + "Theme": skin},
			}
			tt, scale := ui.NewTester(a.View, 1100, 760), float32(1)
			if os.Getenv("ALMA_E2E_SHOTS") != "" {
				scale = 2
				tt.SetScale(2)
			}
			frames := func() {
				for i := 0; i < 60; i++ { // a card waits for .6s of rest
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
				}
			}
			frames()
			if w3Cur.name != skin {
				t.Fatalf("the theme is %q", w3Cur.name)
			}
			// The topmost of each word: the model is in the composer as well.
			read := func(what string, words ...string) {
				t.Helper()
				(&qqAgentsRig{t: t, tt: tt}).shot("row-" + what + "-" + skin)
				for _, s := range words {
					b := ui.Rect{Y: 400}
					for _, o := range tt.FindAll(s) {
						if o.Y < b.Y {
							b = o
						}
					}
					if b.W == 0 {
						t.Errorf("the %s has no %q; texts: %s", what, s, strings.Join(tt.Texts(), " | "))
						continue
					}
					if k := inkContrast(tt.Image(), b, scale); k < 3 {
						t.Errorf("%q in the %s has contrast %.2f", s, what, k)
					}
				}
			}
			var row ui.Rect
			for _, b := range tt.FindAll("Selected thread") {
				if b.X < 260 && b.Y > row.Y {
					row = b
				}
			}
			if row.W == 0 {
				t.Fatalf("no row; texts: %s", strings.Join(tt.Texts(), " | "))
			}
			tt.Move(row.X+row.W/2, row.Y+row.H/2)
			frames()
			read("card", "wolf-9")
			if err := tt.Click("Snooze"); err != nil {
				t.Fatalf("the clock: %v", err)
			}
			frames()
			read("menu", "In 1 hour", "In 3 hours", "Tomorrow")
		})
	}
}

func (r *qqAgentsRig) drain() {
	for {
		select {
		case fn := <-r.ch:
			fn()
			r.tt.Invalidate()
		default:
			return
		}
	}
}

func (r *qqAgentsRig) idle(d time.Duration) {
	r.tt.Invalidate()
	for el := time.Duration(0); el < d; el += 32 * time.Millisecond {
		r.drain()
		r.tt.Advance(32 * time.Millisecond)
	}
	r.drain()
	r.tt.Frame()
}

func (r *qqAgentsRig) until(what string, cond func() bool) {
	r.t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); time.Sleep(8 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("timed out waiting for %s; texts: %s", what, strings.Join(r.tt.Texts(), " | "))
		}
		r.drain()
		r.tt.Advance(8 * time.Millisecond)
	}
}

func (r *qqAgentsRig) shot(name string) {
	r.t.Helper()
	out := os.Getenv("ALMA_E2E_SHOTS")
	if out == "" {
		return
	}
	_ = os.MkdirAll(out, 0o755)
	f, err := os.Create(filepath.Join(out, name+".png"))
	if err != nil {
		r.t.Error(err)
		return
	}
	defer f.Close()
	_ = png.Encode(f, r.tt.Image())
}

// The herdr side under QQ 2006: friends with faces over two lines, their
// news in brackets, and the new-tab menu in the page's own inks.
func TestQQ2006Agents(t *testing.T) {
	prevLang := i18n.Language()
	i18n.SetLanguage("zh-CN")
	defer i18n.SetLanguage(prevLang)
	prevPlay := qq2006SoundPlay
	qq2006SoundPlay = func(string) {}
	defer func() { qq2006SoundPlay = prevPlay }()
	defer func() { w3Cur = w3State{} }()

	r := qqAgentsSetup(t, "qq2006")
	r.tt.Move(900, 700)
	r.idle(300 * time.Millisecond)
	if !qq2006On() {
		t.Fatal("the theme is off")
	}
	r.shot("agents")
	for _, want := range []string{"[等你回复]", "[新消息!]", "[输入中...]", "学习笔记"} {
		if !r.inList(want) {
			t.Errorf("no %q in the friend list:\n%s", want, strings.Join(r.tt.Texts(), "\n"))
		}
	}
	r.a.hds.newTabMenu = true
	r.idle(500 * time.Millisecond)
	r.shot("agents-newtab")
}
