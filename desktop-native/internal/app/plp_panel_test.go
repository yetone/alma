package app

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const plpTestSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect x="2" y="2" width="20" height="20" fill="currentColor"/></svg>`

func plpEvent(typ string, data any) api.Event {
	raw, _ := json.Marshal(data)
	return api.Event{Type: typ, Data: raw}
}

func plpPanels(ps ...api.BrPlPanel) api.Event {
	return plpEvent("plugin_panels_update", map[string]any{"panels": ps})
}

func plpSettle(tt *ui.Tester) {
	for range 4 {
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	tt.Frame()
}

var plpNotes = api.BrPlPanel{ID: "p:notes", PluginID: "p", Title: "Field notes", Icon: plpTestSVG, HTML: "<p>1</p>", Instance: "i1"}

// A panel opens the dock on a tab of its own, and takes the dock with it
// when it closes, as nothing else was open there.
func TestPlpPanelOpensAndClosesTheDock(t *testing.T) {
	a, tt := dockAnimApp(t)
	s := a.artS()
	a.f2PlHandle(a.ctx, &brPlChannel{shown: map[string]bool{}}, plpPanels(plpNotes))
	plpSettle(tt)
	if tt.HasText("Field notes") || s.open {
		t.Fatal("a panel that was never shown has a tab")
	}
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if !s.open || s.tab != "plugin:p:notes" || !tt.HasText("Field notes") {
		t.Fatalf("not shown: open %v, tab %q, texts %q", s.open, s.tab, tt.Texts())
	}
	if len(a.plp.webs) != 1 {
		t.Fatalf("%d pages", len(a.plp.webs))
	}
	pw := a.plp.webs["p:notes"]

	// Shown again: it stays. Toggled: it closes, and its tab with it.
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if !s.open {
		t.Fatal("a second show closed it")
	}
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes", "toggle": true}))
	tt.Frame()
	if s.open || s.tab != "plugin:p:notes" {
		t.Fatalf("open %v, tab %q: the dock should slide away with the panel on it", s.open, s.tab)
	}
	plpSettle(tt)
	if s.tab != artTabOutputs || len(s.pluginTabs) != 0 {
		t.Fatalf("tab %q, plugin tabs %v after it closed", s.tab, s.pluginTabs)
	}
	if a.plp.webs["p:notes"] != pw || pw.w.gone {
		t.Fatal("closing the tab dropped the page")
	}
}

// With the dock open on something else, closing a panel goes back to that.
func TestPlpPanelGoesBackToTheTabBefore(t *testing.T) {
	a, tt := dockAnimApp(t)
	s := a.artS()
	a.artOpen(artTabOutputs)
	plpSettle(tt)
	a.plpHandle(plpPanels(plpNotes))
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if s.tab != "plugin:p:notes" {
		t.Fatalf("tab %q", s.tab)
	}
	a.plpHandle(plpEvent("plugin_panel_hide", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if !s.open || s.tab != artTabOutputs || tt.HasText("Field notes") {
		t.Fatalf("open %v, tab %q", s.open, s.tab)
	}

	// A right click, where the tabs are icons.
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if err := tt.RightClick("Field notes"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Close tab"); err != nil {
		t.Fatalf("%v; menu %q", err, tt.Menu())
	}
	plpSettle(tt)
	if !s.open || s.tab != artTabOutputs {
		t.Fatalf("after the menu: open %v, tab %q", s.open, s.tab)
	}

	// The close button, where the tabs have names.
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	tt.SetSize(2200, 900)
	s.width = 1200
	plpSettle(tt)
	if err := tt.Click("Close tab"); err != nil {
		t.Fatalf("%v; texts %q", err, tt.Texts())
	}
	plpSettle(tt)
	if !s.open || s.tab != artTabOutputs {
		t.Fatalf("after the close button: open %v, tab %q", s.open, s.tab)
	}
}

// The new-chat page has no dock: a toast says so, and the panel is there
// once a conversation is.
func TestPlpPanelWithoutAConversation(t *testing.T) {
	a, tt := dockAnimApp(t)
	a.current = ""
	plpSettle(tt)
	a.plpHandle(plpPanels(plpNotes))
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	tt.Frame()
	if a.artS().open {
		t.Fatal("the dock opened with no conversation")
	}
	found := false
	for _, s := range tt.Texts() {
		found = found || strings.Contains(s, "Field notes")
	}
	if !found {
		t.Fatalf("no word of it: %q", tt.Texts())
	}
}

// A hello after the socket dropped brings the same list: the page stays. A
// panel made anew or with another page loads, and one that is gone goes.
func TestPlpPanelReconcile(t *testing.T) {
	a, tt := dockAnimApp(t)
	s := a.artS()
	show := func() {
		a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
		plpSettle(tt)
	}
	a.plpHandle(plpPanels(plpNotes))
	show()
	pw := a.plp.webs["p:notes"]
	if pw.gen != 1 {
		t.Fatalf("loaded %d times", pw.gen)
	}
	a.f2PlClosed(&brPlChannel{})
	a.plpHandle(plpPanels(plpNotes))
	plpSettle(tt)
	if pw.gen != 1 || s.tab != "plugin:p:notes" {
		t.Fatalf("the same panel: gen %d, tab %q", pw.gen, s.tab)
	}
	next := plpNotes
	next.Title = "Renamed"
	a.plpHandle(plpPanels(next))
	plpSettle(tt)
	if pw.gen != 1 || !tt.HasText("Renamed") {
		t.Fatalf("a new title: gen %d, texts %q", pw.gen, tt.Texts())
	}
	next.HTML = "<p>2</p>"
	a.plpHandle(plpPanels(next))
	next.Instance = "i2"
	a.plpHandle(plpPanels(next))
	if pw.gen != 3 || !strings.Contains(pw.w.src, "<p>2</p>") {
		t.Fatalf("a new page and a new panel: gen %d", pw.gen)
	}
	a.plpHandle(plpPanels())
	plpSettle(tt)
	if !pw.w.gone || len(a.plp.webs) != 0 || len(a.plp.tabs) != 0 || s.tab == "plugin:p:notes" || s.open {
		t.Fatalf("gone: page %v, webs %d, tabs %v, tab %q, open %v", pw.w.gone, len(a.plp.webs), a.plp.tabs, s.tab, s.open)
	}
}

// Messages wait for a page to be there and to answer, in order, and those
// for a document replaced since are dropped with it.
func TestPlpPanelMessagesWait(t *testing.T) {
	a, tt := dockAnimApp(t)
	msg := func(v any) {
		a.plpHandle(plpEvent("plugin_panel_message", map[string]any{"id": "p:notes", "message": v}))
	}
	a.plpHandle(plpPanels(plpNotes))
	for i := range plpWaitMax + 5 {
		msg(i)
	}
	msg(nil)
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	pw := a.plp.webs["p:notes"]
	if len(pw.wait) != plpWaitMax || string(pw.wait[0]) != "6" || string(pw.wait[plpWaitMax-1]) != "null" || len(a.plp.wait) != 0 {
		t.Fatalf("%d waiting, first %s, last %s, left %d", len(pw.wait), pw.wait[0], pw.wait[len(pw.wait)-1], len(a.plp.wait))
	}
	if pw.answered(7) || pw.ready {
		t.Fatal("another document answered for this one")
	}
	if !pw.answered(1) || !pw.ready || len(pw.wait) != 0 || len(pw.out) != plpWaitMax {
		t.Fatalf("ready %v, %d waiting, %d on their way", pw.ready, len(pw.wait), len(pw.out))
	}
	msg("x")
	if len(pw.out) != plpWaitMax+1 {
		t.Fatalf("%d on their way", len(pw.out))
	}
	next := plpNotes
	next.HTML = "<p>2</p>"
	a.plpHandle(plpPanels(next))
	msg("y")
	if pw.ready || len(pw.out) != 0 || len(pw.wait) != 1 {
		t.Fatalf("after a new page: ready %v, %d on their way, %d waiting", pw.ready, len(pw.out), len(pw.wait))
	}
}

// A prompt app's window has a channel of its own, and no dock.
func TestPlpPanelNotInAPromptApp(t *testing.T) {
	a, _ := liveApp()
	a.plp.off = true
	a.plpHandle(plpPanels(plpNotes))
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	if len(a.plp.panels) != 0 || a.artS().open {
		t.Fatal("it took the panel")
	}
}

// A dock whose saved tab is a panel that isn't there shows a tab that is.
func TestPlpPanelTabRememberedFromBefore(t *testing.T) {
	a, tt := dockAnimApp(t)
	s := a.artS()
	s.tab = "plugin:p:gone"
	a.artSetOpen(true)
	plpSettle(tt)
	if s.tab != artTabFiles && s.tab != artTabOutputs {
		t.Fatalf("tab %q", s.tab)
	}
}

// The dock's session from before the relaunch comes back once the workspace
// is bound: behind a panel already on screen, not in its place.
func TestPlpPanelStaysThroughTheSessionResume(t *testing.T) {
	a, tt := dockAnimApp(t)
	s := a.artS()
	was := c1ArtReadSessions()
	defer artPrefSet(c1ArtSessionsKey, was)
	artPrefSet(c1ArtSessionsKey, map[string]c1ArtDockSession{a.current: {WorkspaceID: "ws1", ActiveTab: artTabTerminal}})
	delete(a.c1Art().touched, a.current)

	a.plpHandle(plpPanels(plpNotes))
	a.plpHandle(plpEvent("plugin_panel_show", map[string]any{"id": "p:notes"}))
	a.c1ArtResume(a.current, "ws1")
	plpSettle(tt)
	if !s.open || s.tab != "plugin:p:notes" {
		t.Fatalf("open %v, tab %q: the resume took the panel's place", s.open, s.tab)
	}
	a.plpHandle(plpEvent("plugin_panel_hide", map[string]any{"id": "p:notes"}))
	plpSettle(tt)
	if !s.open || s.tab != artTabTerminal {
		t.Fatalf("open %v, tab %q, want the session's terminal", s.open, s.tab)
	}
}

func TestPlpDoc(t *testing.T) {
	for _, tc := range []struct{ name, html, before, after string }{
		{"fragment", "<p>hi</p>", "<body>\n", "\n</body>"},
		{"document", "<!DOCTYPE html><html><head lang=x><script>alma.postMessage(1)</script></head><body></body></html>", "<!DOCTYPE html><html><head lang=x>\n", "<script>alma.postMessage(1)</script></head>"},
		{"no head", "<html dir=rtl><body>x</body></html>", "<html dir=rtl>\n", "<body>x</body></html>"},
		{"doctype", "<!doctype html>\n<p>x", "<!doctype html>\n", "\n<p>x"},
		{"header", "<header>top</header>", "<body>\n", "\n</body>"},
	} {
		doc := plpDoc(tc.html, ":root{}", 3)
		bridge := strings.Index(doc, "window.alma = {")
		if bridge < 0 || strings.Count(doc, "<head") > 1+strings.Count(tc.html, "<header") || !strings.Contains(doc, "gen = 3") {
			t.Errorf("%s: %s", tc.name, doc)
		}
		if !strings.Contains(doc, tc.before) || !strings.Contains(doc, tc.after) {
			t.Errorf("%s: %q or %q not in %s", tc.name, tc.before, tc.after, doc)
		}
		if own := strings.Index(doc, "alma.postMessage(1)"); own >= 0 && own < bridge {
			t.Errorf("%s: the page's script runs before window.alma is there", tc.name)
		}
	}
}

// A toolbar button is its icon in the composer's row, on whatever the
// conversation, and stays when text items hide.
func TestPlpToolbarButton(t *testing.T) {
	a, tt := dockAnimApp(t)
	t.Cleanup(func() { qwPlSetStatusBar(nil) })
	a.brPlHandle(a.ctx, &brPlChannel{shown: map[string]bool{}}, plpEvent("plugin_statusbar_update", map[string]any{"items": []map[string]any{
		{"id": "p:button:open", "pluginId": "p", "text": "", "tooltip": "Open my panel", "command": "open#click", "alignment": "left", "visible": true, "kind": "button", "icon": plpTestSVG},
		{"id": "p:cost", "pluginId": "p", "text": "12 notes", "alignment": "left", "visible": true, "icon": plpTestSVG},
	}}))
	plpSettle(tt)
	r, ok := tt.Find("Open my panel")
	if !ok || r.W < 20 || r.W > 40 {
		t.Fatalf("button %v %v; texts %q", r, ok, tt.Texts())
	}
	tx, ok := tt.Find("12 notes")
	if !ok || tx.X < r.X+r.W {
		t.Fatalf("text item %v after the button %v", tx, r)
	}
	// Both icons are drawn, in the row's colour.
	img := tt.Image()
	if !plpInk(img, r) {
		t.Error("the button has no icon")
	}
	if !plpInk(img, ui.Rect{X: tx.X - 15, Y: tx.Y, W: 11, H: tx.H}) {
		t.Error("the text item has no icon")
	}
}

func TestPlpBrowserStatusBarSocket(t *testing.T) {
	var host api.BrPlHost
	if err := json.Unmarshal([]byte(`{"version":2,"socket":"/ws/plugins","statusBar":{"items":[]}}`), &host); err != nil {
		t.Fatal(err)
	}
	if host.SocketPath(true) != "" || host.SocketPath(false) != "/ws/plugins" {
		t.Fatal("a browser must not use the desktop socket on an older server")
	}
	if err := json.Unmarshal([]byte(`{"statusBar":{"socket":"/ws/plugins?statusBarOnly=1"}}`), &host); err != nil {
		t.Fatal(err)
	}
	if host.SocketPath(true) != "/ws/plugins?statusBarOnly=1" || host.SocketPath(false) != "/ws/plugins" {
		t.Fatal("expected separate browser and desktop sockets")
	}
}

func TestPlpBrowserStatusBarReconnect(t *testing.T) {
	a, _ := dockAnimApp(t)
	ch := &brPlChannel{statusOnly: true}
	st := a.w8()
	st.actCur, st.actIDs = "t1", []string{"t1"}
	a.brPlConnected(ch)
	if st.actCur != "t1" {
		t.Fatal("the initial connection triggered a second activation")
	}
	a.brPlConnected(ch)
	if st.actCur != "" || len(st.actIDs) != 0 {
		t.Fatal("a reconnect must reactivate the open threads")
	}
	t.Cleanup(func() { qwPlSetStatusBar(nil) })
	a.brPlHandle(a.ctx, ch, plpEvent("plugin_statusbar_update", map[string]any{"items": []map[string]any{
		{"id": "p:button", "kind": "button", "visible": true, "command": "p:open"},
		{"id": "p:speed", "text": "161.7 tok/s", "visible": true, "command": "p:stats", "color": "#abc"},
	}}))
	if len(qwPlItems) != 1 || qwPlItems[0].Command != "" || qwPlItems[0].Color != ui.Hex("#abc") {
		t.Fatalf("expected read-only status text: %+v", qwPlItems)
	}
}

func TestPlpStatusBarTextColor(t *testing.T) {
	a, tt := dockAnimApp(t)
	t.Cleanup(func() { qwPlSetStatusBar(nil) })
	ch := &brPlChannel{shown: map[string]bool{}}
	item := map[string]any{"id": "p:speed", "pluginId": "p", "text": "161.7 tok/s", "visible": true, "icon": plpTestSVG}
	show := func() *image.RGBA {
		a.brPlHandle(a.ctx, ch, plpEvent("plugin_statusbar_update", map[string]any{"items": []any{item}}))
		plpSettle(tt)
		return tt.Image()
	}
	plain := show()
	tx, ok := tt.Find("161.7 tok/s")
	if !ok {
		t.Fatal("missing status text")
	}
	item["color"] = "#00FF41"
	colored := show()
	if !rectPixelsDiffer(plain, colored, tx, 1) {
		t.Fatal("setting the status text color did not change the text")
	}
	icon := ui.Rect{X: tx.X - 15, Y: tx.Y, W: 11, H: tx.H}
	if rectPixelsDiffer(plain, colored, icon, 1) {
		t.Fatal("the text color changed the icon")
	}
	item["color"] = "#zzzzzz"
	if rectPixelsDiffer(plain, show(), tx, 1) {
		t.Fatal("invalid color did not restore the theme")
	}
}

func plpInk(img *image.RGBA, r ui.Rect) bool {
	bg := img.RGBAAt(int(r.X)+1, int(r.Y)+1)
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if img.RGBAAt(x, y) != bg {
				n++
			}
		}
	}
	return n > 40
}

func TestPlpSVG(t *testing.T) {
	if plpSVG("") != hdciPuzzle || plpSVG("not an svg") != hdciPuzzle {
		t.Error("no fallback")
	}
	if v := plpSVG(plpTestSVG); v == hdciPuzzle || v != plpSVG(plpTestSVG) {
		t.Error("parsed again")
	}
}

func TestPlpThemeCSS(t *testing.T) {
	l, d := theme.Light(), theme.Dark()
	if css := plpThemeCSS(l); !strings.Contains(css, "color-scheme: light;") || strings.Count(css, "--alma-") != 10 {
		t.Error(css)
	}
	if css := plpThemeCSS(d); !strings.Contains(css, "color-scheme: dark;") {
		t.Error(css)
	}
}
