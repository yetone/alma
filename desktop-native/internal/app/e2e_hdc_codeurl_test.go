//go:build e2e

package app

// Code in an agent's reply that is wholly an address is a link, still
// code (codeurl.go): `http://10.0.0.111:8788/`, `my.local:8788` and
// `localhost:3000` open in the browser; `curl http://x` and a path stay
// code. A Bash call's output links its addresses the same way.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const hdcCodeURLReply = "已切换到局域网监听（`0.0.0.0:8788`），现在同一局域网下的电脑或手机直接打开即可查看：\n\n" +
	"- **局域网访问地址**：`http://10.0.0.111:8788/`（同一局域网 Apple 设备也可用 `http://my.local:8788/`）\n" +
	"- 简写也能点：`my.local:8788`、`localhost:3000`、`10.36.64.187:9090`\n" +
	"- 保持原样：`curl http://x`、`~/path/to/file`、`*:8788`、`app.py:3`"

func hdcCodeURLFixture(fx *hdcFixture) {
	items := []any{
		map[string]any{"id": "u1", "kind": "user", "text": "开到局域网，我手机上看", "time": "2026-11-29T09:00:00Z"},
		map[string]any{"id": "t1", "kind": "tool", "time": "2026-11-29T09:00:20Z", "tool": map[string]any{
			"id": "t1", "name": "Bash", "summary": "python3 yield-observability-server.py --host 0.0.0.0", "done": true,
			"input":  map[string]any{"command": "python3 yield-observability-server.py --host 0.0.0.0 --port 8788"},
			"result": "Serving on 0.0.0.0:8788\nLocal:   http://localhost:8788/\nLAN:     http://10.0.0.111:8788/ (my.local:8788)\nlog: ~/logs/yield.log"}},
		map[string]any{"id": "a1", "kind": "assistant", "text": hdcCodeURLReply, "time": "2026-11-29T09:01:00Z"},
	}
	var chat map[string]any
	json.Unmarshal(fx.Chats["p2"], &chat)
	chat["page"] = map[string]any{"start": 0, "end": len(items), "items": items}
	fx.Chats["p2"], _ = json.Marshal(chat)
}

func TestE2EHdcCodeURL(t *testing.T) {
	for _, dark := range []bool{false, true} {
		scheme := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(scheme, func(t *testing.T) {
			var opened []string
			prev := brLinkOpen
			brLinkOpen = func(u string) { opened = append(opened, u) }
			t.Cleanup(func() { brLinkOpen = prev })
			hdcE2EFixture = hdcCodeURLFixture
			t.Cleanup(func() { hdcE2EFixture = nil })
			e := hdcE2ESetup(t, dark)
			e.cur = "p2"
			tt := e.tt
			tt.Frame()
			e.until(t, "the reply", func() bool { return tt.HasText("保持原样") })
			tt.Move(640, 5)
			e.idle(600 * time.Millisecond)
			shot(t, tt, "hdc-codeurl-"+scheme)

			click := func(s string) {
				r, ok := tt.Find(s)
				if !ok {
					t.Fatalf("no %q in %q", s, tt.Texts())
				}
				tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
				e.idle(200 * time.Millisecond)
			}
			for code, want := range map[string]string{
				"http://10.0.0.111:8788/": "http://10.0.0.111:8788/",
				"http://my.local:8788/":   "http://my.local:8788/",
				"my.local:8788":           "http://my.local:8788",
				"localhost:3000":          "http://localhost:3000",
			} {
				opened = nil
				click(code)
				if len(opened) != 1 || opened[0] != want {
					t.Errorf("click %q opened %q, want %q", code, opened, want)
				}
			}
			// The rest stays in its paragraph's text: no link of its own.
			for _, code := range []string{"curl http://x", "~/path/to/file", "*:8788", "0.0.0.0:8788", "app.py:3"} {
				if _, ok := tt.Find(code); ok {
					t.Errorf("%q is a link of its own", code)
				}
			}
			r, _ := tt.Find("my.local:8788")
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			e.idle(300 * time.Millisecond)
			shot(t, tt, "hdc-codeurl-hover-"+scheme)

			// The Bash call's output.
			click("Ran 1 command")
			e.idle(400 * time.Millisecond)
			if !tt.HasText("Serving on") {
				click("python3 yield-observability-server.py --host 0.0.0.0")
				e.idle(400 * time.Millisecond)
			}
			e.until(t, "the output", func() bool { return tt.HasText("Serving on") })
			// The output comes before the reply: its showing is the top one.
			rs := tt.FindAll("my.local:8788")
			if len(rs) < 2 {
				t.Fatalf("output's my.local:8788 not a link: %d showings", len(rs))
			}
			o := rs[0]
			for _, x := range rs {
				if x.Y < o.Y {
					o = x
				}
			}
			opened = nil
			tt.Move(o.X+o.W/2, o.Y+o.H/2)
			e.idle(300 * time.Millisecond)
			shot(t, tt, "hdc-codeurl-output-"+scheme)
			tt.ClickAt(o.X+o.W/2, o.Y+o.H/2)
			e.idle(200 * time.Millisecond)
			if len(opened) != 1 || opened[0] != "http://my.local:8788" {
				t.Errorf("output click opened %q", opened)
			}
		})
	}
}

// With chat.openLinksInApp on, a click in a herdr chat opens the page in the
// dock's browser; Cmd/Ctrl+click still opens the system browser, and the
// output's addresses go the same ways.
func TestE2EHdcLinkInDock(t *testing.T) {
	t.Setenv("ALMA_E2E_URL", "") // its own server says which workspace the folder is
	var opened []string
	prev := brLinkOpen
	brLinkOpen = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { brLinkOpen = prev })
	hdcE2EFixture, hdcE2EDock = hdcCodeURLFixture, true
	t.Cleanup(func() { hdcE2EFixture, hdcE2EDock = nil, false })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/workspaces/resolve-path" {
			_, _ = w.Write([]byte(`{"id":"ws-link","path":"/repo/link"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	e := hdcE2ESetup(t, false)
	a, tt := e.a, e.tt
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
	e.cur = "p2"
	tt.Frame()
	e.until(t, "the reply", func() bool { return tt.HasText("保持原样") })
	click := func(mods ui.Modifiers, s string) {
		t.Helper()
		r := e.find(t, s)
		tt.ClickAtWith(mods, r.X+r.W/2, r.Y+r.H/2)
		e.idle(200 * time.Millisecond)
	}
	s := a.artS()
	click(ui.Super, "localhost:3000")
	if s.open || !slices.Equal(opened, []string{"http://localhost:3000"}) {
		t.Fatalf("Cmd+click: dock %v, system browser %q", s.open, opened)
	}
	opened = nil
	a.artOpen(artTabFiles)
	e.until(t, "the dock's workspace", a.artReady)
	click(0, "localhost:3000")
	urls := func() (out []string) {
		if w := a.bpS().ws["ws-link"]; w != nil {
			for _, x := range w.tabs {
				out = append(out, x.url)
			}
		}
		return out
	}
	e.until(t, "the page in the dock", func() bool { return slices.Equal(urls(), []string{"http://localhost:3000"}) })
	tt.Move(640, 5)
	e.idle(600 * time.Millisecond)
	shot(t, tt, "hdc-link-in-dock")
	if !s.open || s.tab != artTabPreview || len(a.bpS().ws) != 1 || !tt.HasText("localhost") {
		t.Fatalf("dock open=%v on %q, %d strips; texts %q", s.open, s.tab, len(a.bpS().ws), tt.Texts())
	}
	// The Bash call's output, the dock open now.
	click(0, "Ran 1 command")
	e.idle(400 * time.Millisecond)
	if !tt.HasText("Serving on") {
		click(0, "python3 yield-observability-server.py --host 0.0.0.0")
		e.idle(400 * time.Millisecond)
	}
	e.until(t, "the output", func() bool { return tt.HasText("Serving on") })
	click(0, "http://localhost:8788/") // only the output has it
	if got, want := urls(), []string{"http://localhost:3000", "http://localhost:8788/"}; !slices.Equal(got, want) || len(opened) != 0 {
		t.Fatalf("tabs %q, want %q; system browser %q", got, want, opened)
	}
}
