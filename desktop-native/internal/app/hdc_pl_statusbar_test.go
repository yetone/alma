package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Herdr chat composers render plugin toolbar buttons and status bar items in
// their tools row just like Alma's own composer: visible items follow
// alignment/priority ordering, invisible items stay hidden, and clicking
// executes their command via POST /api/plugins/statusbar/execute without
// leaking an unrelated Alma threadId (yetone/alma#1684).
func TestHdcComposerPluginStatusBar(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	type execReq struct {
		PluginID string `json:"pluginId"`
		Command  string `json:"command"`
		ThreadID string `json:"threadId"`
	}
	execCh := make(chan execReq, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/plugins/statusbar/execute" && r.Method == http.MethodPost {
			var body execReq
			_ = json.NewDecoder(r.Body).Decode(&body)
			execCh <- body
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	a.current = "stale-alma-thread"
	t.Cleanup(func() {
		qwPlSetStatusBar(nil)
		brPlMu.Lock()
		delete(brPlChannels, a)
		brPlMu.Unlock()
	})

	ch := &brPlChannel{client: api.NewClient(srv.URL), shown: map[string]bool{}}
	brPlMu.Lock()
	brPlChannels[a] = ch
	brPlMu.Unlock()

	a.brPlHandle(a.ctx, ch, plpEvent("plugin_statusbar_update", map[string]any{"items": []map[string]any{
		{"id": "devdock:status", "pluginId": "devdock", "text": "DevDock 0/10", "tooltip": "DevDock：0 个运行中 / 共 10 个", "command": "devdock.toggle", "alignment": "right", "priority": 10, "visible": true},
		{"id": "devdock:button:open", "pluginId": "devdock", "text": "", "tooltip": "DevDock 服务", "icon": plpTestSVG, "kind": "button", "command": "devdock:button:open#click", "alignment": "left", "priority": 0, "visible": true},
		{"id": "other:left", "pluginId": "other", "text": "Left high", "alignment": "left", "priority": 20, "visible": true},
		{"id": "other:hidden", "pluginId": "other", "text": "Hidden status", "alignment": "left", "priority": 30, "visible": false},
		{"id": "other:button:hidden", "pluginId": "other", "text": "", "tooltip": "Hidden btn", "icon": plpTestSVG, "kind": "button", "command": "other.hidden", "alignment": "left", "priority": 30, "visible": false},
	}}))

	st := herdr.ChatState{Settings: &herdr.AgentSettings{Model: "claude-sonnet-4-6", Effort: "high", ContextTokens: 48210}}
	pane := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/w", AgentStatus: "idle"}
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane}}

	for _, dark := range []bool{false, true} {
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
				a.hdcComposer(c, p, s, ps, st)
			})
		}, 672, 150)
		tt.Frame()
		tt.Frame()

		ctxR, ok := tt.Find("48k")
		if !ok {
			t.Fatalf("dark=%v: missing context meter in %q", dark, tt.Texts())
		}
		leftR, ok := tt.Find("Left high")
		if !ok {
			t.Fatalf("dark=%v: missing left status item in %q", dark, tt.Texts())
		}
		btnR, ok := tt.Find("DevDock 服务")
		if !ok {
			t.Fatalf("dark=%v: missing toolbar button in %q", dark, tt.Texts())
		}
		if btnR.W < 20 || btnR.W > 26 || btnR.H < 20 || btnR.H > 26 {
			t.Errorf("dark=%v: toolbar button rect %v does not match Herdr 22.75px row geometry", dark, btnR)
		}
		statusR, ok := tt.Find("DevDock 0/10")
		if !ok {
			t.Fatalf("dark=%v: missing right status item in %q", dark, tt.Texts())
		}
		// Order after context meter: left(priority 20) -> left(priority 0 button) -> right(priority 10).
		if !(ctxR.X < leftR.X && leftR.X < btnR.X && btnR.X < statusR.X) {
			t.Errorf("dark=%v: unexpected order ctx=%.1f left=%.1f btn=%.1f status=%.1f", dark, ctxR.X, leftR.X, btnR.X, statusR.X)
		}
		if !plpInk(tt.Image(), btnR) {
			t.Errorf("dark=%v: toolbar button icon has no drawn ink", dark)
		}
		if _, found := tt.Find("Hidden status"); found {
			t.Errorf("dark=%v: hidden status item rendered", dark)
		}
		if _, found := tt.Find("Hidden btn"); found {
			t.Errorf("dark=%v: hidden toolbar button rendered", dark)
		}

		if !dark {
			if err := tt.Click("DevDock 服务"); err != nil {
				t.Fatalf("click toolbar button: %v", err)
			}
			tt.Frame()
			select {
			case got := <-execCh:
				if got.PluginID != "devdock" || got.Command != "devdock:button:open#click" || got.ThreadID != "" {
					t.Fatalf("button click payload = %+v, want devdock / devdock:button:open#click / empty threadId", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for toolbar button command execution")
			}

			if err := tt.Click("DevDock 0/10"); err != nil {
				t.Fatalf("click status bar item: %v", err)
			}
			tt.Frame()
			select {
			case got := <-execCh:
				if got.PluginID != "devdock" || got.Command != "devdock.toggle" || got.ThreadID != "" {
					t.Fatalf("status click payload = %+v, want devdock / devdock.toggle / empty threadId", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for status bar command execution")
			}

			// Hiding both items removes them on the next frame.
			a.brPlHandle(a.ctx, ch, plpEvent("plugin_statusbar_update", map[string]any{"items": []map[string]any{
				{"id": "devdock:status", "pluginId": "devdock", "text": "DevDock 0/10", "command": "devdock.toggle", "alignment": "right", "priority": 10, "visible": false},
				{"id": "devdock:button:open", "pluginId": "devdock", "text": "", "tooltip": "DevDock 服务", "icon": plpTestSVG, "kind": "button", "command": "devdock:button:open#click", "alignment": "left", "priority": 0, "visible": false},
			}}))
			tt.Frame()
			if _, found := tt.Find("DevDock 0/10"); found {
				t.Error("status item remained visible after visible=false update")
			}
			if _, found := tt.Find("DevDock 服务"); found {
				t.Error("toolbar button remained visible after visible=false update")
			}
			// Restore for dark pass.
			a.brPlHandle(a.ctx, ch, plpEvent("plugin_statusbar_update", map[string]any{"items": []map[string]any{
				{"id": "devdock:status", "pluginId": "devdock", "text": "DevDock 0/10", "tooltip": "DevDock：0 个运行中 / 共 10 个", "command": "devdock.toggle", "alignment": "right", "priority": 10, "visible": true},
				{"id": "devdock:button:open", "pluginId": "devdock", "text": "", "tooltip": "DevDock 服务", "icon": plpTestSVG, "kind": "button", "command": "devdock:button:open#click", "alignment": "left", "priority": 0, "visible": true},
				{"id": "other:left", "pluginId": "other", "text": "Left high", "alignment": "left", "priority": 20, "visible": true},
			}}))
		}
	}

	t.Run("narrow_width_preserves_send", func(t *testing.T) {
		qwPlSetStatusBar([]qwPlStatusItem{
			{ID: "devdock:button:open", PluginID: "devdock", Tooltip: "DevDock 服务", Icon: plpTestSVG, Button: true, Command: "devdock:button:open#click", Alignment: "left", Visible: true},
			{ID: "devdock:long", PluginID: "devdock", Text: "DevDock very long status bar summary text that overflows a narrow split pane", Command: "devdock.toggle", Alignment: "right", Visible: true},
		})
		const paneW = 340
		p := theme.Light()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(paneW).Padding(8).Background(p.Background).Children(func() {
				a.hdcComposer(c, p, s, ps, st)
			})
		}, paneW, 150)
		tt.Frame()
		tt.Frame()

		sendR, ok := tt.Find("Send")
		if !ok {
			t.Fatalf("narrow composer missing Send button: %q", tt.Texts())
		}
		if sendR.W < 20 || sendR.X < 0 || sendR.X+sendR.W > paneW {
			t.Errorf("narrow composer Send button out of bounds: rect=%v paneW=%d", sendR, paneW)
		}
		// Adjacent context meter still stands left of Send and keeps its hit target.
		ctxR, ok := tt.Find("48k")
		if !ok {
			t.Fatalf("narrow composer missing context meter: %q", tt.Texts())
		}
		if ctxR.X+ctxR.W > sendR.X {
			t.Errorf("narrow composer context meter %v overlaps Send %v", ctxR, sendR)
		}
	})
}

// In a Herdr split layout, toolbar buttons show in both primary and secondary
// panes while status bar text items show only in the primary routed pane with
// zero duplication (even if an item's ThreadID happens to equal the secondary
// pane's ID).
func TestHdcComposerPluginStatusBarSplitPane(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	t.Cleanup(func() {
		qwPlSetStatusBar(nil)
		a.hdg().over = nil
	})

	qwPlSetStatusBar([]qwPlStatusItem{
		{ID: "devdock:button:open", PluginID: "devdock", Tooltip: "DevDock 服务", Icon: plpTestSVG, Button: true, Command: "devdock:button:open#click", Alignment: "left", Visible: true},
		{ID: "devdock:status", PluginID: "devdock", Text: "DevDock 0/10", Command: "devdock.toggle", Alignment: "right", Visible: true},
		{ID: "pane:status", PluginID: "pane", Text: "Thread p2 status", ThreadID: "p2", Alignment: "right", Visible: true},
	})

	backend := herdr.NewChatBackend("local", "http://127.0.0.1:1")
	pane1 := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/w", AgentStatus: "idle"}
	pane2 := herdr.ChatPane{ID: "p2", Agent: "claude", Cwd: "/w", AgentStatus: "idle"}
	sel1 := &hdcSel{HostID: "local", Backend: backend, Pane: pane1}
	sel2 := &hdcSel{HostID: "local", Backend: backend, Pane: pane2}
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps1 := &hdcPaneSt{key: "local:p1", sel: sel1}
	ps2 := &hdcPaneSt{key: "local:p2", sel: sel2}

	p := theme.Light()
	const paneW = 480

	// Primary routed pane (a.hdg().over == nil): toolbar button + both status items show.
	a.hdg().over = nil
	ttPrimary := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(paneW).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps1, herdr.ChatState{})
		})
	}, paneW+32, 150)
	ttPrimary.Frame()
	ttPrimary.Frame()

	for _, want := range []string{"DevDock 服务", "DevDock 0/10", "Thread p2 status"} {
		if _, ok := ttPrimary.Find(want); !ok {
			t.Errorf("primary routed pane missing %q: %q", want, ttPrimary.Texts())
		}
	}

	// Secondary split pane (a.hdg().over != nil): toolbar button shows, status text items do not duplicate.
	a.hdg().over = sel2
	ttSecondary := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(paneW).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps2, herdr.ChatState{})
		})
	}, paneW+32, 150)
	ttSecondary.Frame()
	ttSecondary.Frame()

	if _, ok := ttSecondary.Find("DevDock 服务"); !ok {
		t.Fatalf("toolbar button missing in secondary Herdr split pane: %q", ttSecondary.Texts())
	}
	if _, ok := ttSecondary.Find("DevDock 0/10"); ok {
		t.Errorf("global status bar text item duplicated in secondary Herdr split pane")
	}
	if _, ok := ttSecondary.Find("Thread p2 status"); ok {
		t.Errorf("status bar text item with matching ThreadID duplicated in secondary Herdr split pane")
	}
}

// A newly opened lazy Herdr chat tab also renders plugin toolbar buttons and
// status bar items immediately before the first message is sent.
func TestHdsLazyComposerPluginStatusBar(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	t.Cleanup(func() { qwPlSetStatusBar(nil) })

	qwPlSetStatusBar([]qwPlStatusItem{
		{ID: "devdock:button:open", PluginID: "devdock", Tooltip: "DevDock 服务", Icon: plpTestSVG, Button: true, Command: "devdock:button:open#click", Alignment: "left", Visible: true},
		{ID: "devdock:status", PluginID: "devdock", Text: "DevDock 0/10", Command: "devdock.toggle", Alignment: "right", Visible: true},
		{ID: "devdock:hidden", PluginID: "devdock", Text: "Hidden", Alignment: "right", Visible: false},
	})

	pane := herdr.ChatPane{ID: "", Agent: "claude", Cwd: "/w"}
	cr := &hdsCreating{
		id:    "creating:test",
		host:  "local",
		agent: herdr.AgentKind("claude"),
		cwd:   "/w",
		lazy:  true,
		draft: &hdcDraft{caret: -1, hov: -1},
	}
	ps := &hdcPaneSt{
		key:      "local:creating:test",
		modeFade: 1,
		sel:      &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane},
	}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdsLazyComposer(c, p, hdsSel{}, cr, ps, pane)
		})
	}, 672, 150)
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("DevDock 服务"); !ok {
		t.Fatalf("toolbar button missing in lazy Herdr composer: %q", tt.Texts())
	}
	if _, ok := tt.Find("DevDock 0/10"); !ok {
		t.Fatalf("status bar item missing in lazy Herdr composer: %q", tt.Texts())
	}
	if _, ok := tt.Find("Hidden"); ok {
		t.Errorf("hidden item rendered in lazy Herdr composer")
	}
}
