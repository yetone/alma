package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func bgdCall(t *testing.T, cmd string, output any, errText string) api.Part {
	m := map[string]any{"type": "tool-Bash", "toolCallId": "c-" + cmd, "state": "output-available", "input": map[string]any{"command": cmd}}
	if output != nil {
		m["output"] = output
	}
	if errText != "" {
		m["state"], m["errorText"] = "output-error", errText
	}
	return narrowPart(t, m)
}

func bgdMsg(id, role string, parts ...api.Part) api.Message {
	return api.Message{ID: id, ThreadID: "t1", Message: api.UIMessage{ID: id, Role: role, Parts: parts}}
}

func TestBrowserGuideNeed(t *testing.T) {
	missing := bgdInstall + ": Alma's browser extension isn't in the user's browser yet, so nothing was done.\nThis chat now shows…"
	sh := func(out, err string) map[string]any {
		return map[string]any{"stdout": out, "stderr": err, "exitCode": 1}
	}
	user := bgdMsg("u1", "user", narrowPart(t, map[string]any{"type": "text", "text": "check my orders"}))
	for _, tc := range []struct {
		name string
		msgs []api.Message
		code string
	}{
		{"stderr", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser open https://x.com", sh("", missing), ""))}, bgdInstall},
		{"a string", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", "Exit code 1\n"+bgdAway+": …", ""))}, bgdAway},
		{"an error", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", nil, bgdOutdated+": …"))}, bgdOutdated},
		{"an agent's blocks", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs",
			[]any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": missing}}}, ""))}, bgdInstall},
		{"it got through after all", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", sh("", missing), ""),
			bgdCall(t, "alma browser tabs --all", sh("t1 X", ""), ""))}, ""},
		{"the chat went on", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", sh("", missing), "")), bgdMsg("u2", "user")}, ""},
		{"another command prints it", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "cat bin/alma", sh(missing, ""), ""))}, ""},
		{"in the middle of a line", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser read 1", sh("the code "+bgdInstall+": is", ""), ""))}, ""},
		{"still running", []api.Message{user, bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", nil, ""))}, ""},
		{"nothing", []api.Message{user}, ""},
	} {
		code, id := bgdNeed(tc.msgs, nil)
		if code != tc.code || (code != "" && id != "a1") {
			t.Errorf("%s: %q in %q, want %q", tc.name, code, id, tc.code)
		}
	}
	relay := narrowPart(t, map[string]any{"type": "tool-ChromeRelayListTabs", "toolCallId": "c9", "state": "output-error", "input": map[string]any{}, "errorText": "Chrome extension is not connected"})
	if code, _ := bgdNeed([]api.Message{user, bgdMsg("a1", "assistant", relay)}, nil); code != bgdInstall {
		t.Errorf("the relay's own tool: %q", code)
	}
}

func TestBrowserGuideState(t *testing.T) {
	for _, tc := range []struct {
		code  string
		st    *api.ChromeRelayStatus
		again bool
		want  string
	}{
		{bgdInstall, nil, false, bgdInstall},
		{bgdAway, nil, false, bgdAway},
		{bgdAway, &api.ChromeRelayStatus{}, false, bgdInstall},
		{bgdInstall, &api.ChromeRelayStatus{Seen: true}, false, bgdAway},
		{bgdInstall, &api.ChromeRelayStatus{Seen: true}, true, bgdInstall},
		{bgdInstall, &api.ChromeRelayStatus{Connected: true}, true, bgdReady},
		{bgdInstall, &api.ChromeRelayStatus{Connected: true, Outdated: true}, false, bgdOutdated},
	} {
		if got := bgdNow(tc.code, tc.st, tc.again); got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
	}
}

// bgdApp is the window on a chat whose turn needed the browser; status is
// what the server says of the extension.
func bgdApp(t *testing.T, w int, status *atomic.Value) (*App, *ui.Tester) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/chrome-relay/status" {
			json.NewEncoder(w).Encode(status.Load())
			return
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	find, pages := bgdFind, bgdOpensPages
	bgdFind = func() []bgdBrowser {
		return []bgdBrowser{{ID: "chrome", Name: "Chrome", Page: "chrome://extensions"}, {ID: "edge", Name: "Edge", Page: "edge://extensions"}}
	}
	bgdOpensPages = func() bool { return true }
	t.Cleanup(func() { bgdFind, bgdOpensPages = find, pages })
	a, tt := narrowApp(t, w, false)
	a.client = api.NewClient(srv.URL)
	ts := a.state("t1")
	d0, d1 := 0, 1
	ts.data.Messages = []api.Message{
		bgdMsg("u1", "user", narrowPart(t, map[string]any{"type": "text", "text": "帮我看看淘宝上那双鞋发货了没"})),
		bgdMsg("a1", "assistant",
			bgdCall(t, "alma browser open https://buyertrade.taobao.com", map[string]any{"stdout": "", "stderr": bgdInstall + ": Alma's browser extension isn't in the user's browser yet, so nothing was done.", "exitCode": 1}, ""),
			narrowPart(t, map[string]any{"type": "text", "state": "done", "text": "我需要用你已登录淘宝的浏览器打开订单页，才能看到物流状态。"})),
	}
	ts.data.Messages[0].Metadata, ts.data.Messages[1].Metadata = api.Meta{Depth: &d0}, api.Meta{Depth: &d1}
	return a, tt
}

func bgdSettle(tt *ui.Tester) {
	for range 6 {
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
		tt.Advance(400 * time.Millisecond)
	}
	tt.Frame()
}

func TestBrowserGuideCard(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	dir := filepath.Join(t.TempDir(), "chrome-extension")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var status atomic.Value
	status.Store(map[string]any{"connected": false, "attachedTabs": []int{}, "extensionPath": dir})
	a, tt := bgdApp(t, 1280, &status)
	var opened []string
	page, store, reveal, window := bgdOpenPage, bgdOpenStore, fileReveal, bgdNewWindow
	var mu sync.Mutex
	note := func(s string) { mu.Lock(); opened = append(opened, s); mu.Unlock() }
	did := func() string {
		mu.Lock()
		defer mu.Unlock()
		out := strings.Join(opened, ", ")
		opened = nil
		return out
	}
	bgdOpenPage = func(b bgdBrowser) { note("page " + b.Name) }
	bgdOpenStore = func(b bgdBrowser) { note("store " + b.Name) }
	revealed := ""
	fileReveal = func(p string) { revealed = p }
	panels := 0
	bgdNewWindow = func(o mygo.WindowOptions) *mygo.Window { panels++; return nil }
	defer func() { bgdOpenPage, bgdOpenStore, fileReveal, bgdNewWindow = page, store, reveal, window }()
	click := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q on screen", label)
		}
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		bgdSettle(tt)
	}
	has := func(label string) bool { _, ok := tt.Find(label); return ok }
	bgdSettle(tt)
	const drag, hint = "Drag this folder onto that page", "Add Alma Browser on the page that opened"
	for _, s := range []string{"Let Alma use your browser", "Add to Chrome", "Add by Hand", "Not Now"} {
		if !has(s) {
			t.Errorf("no %q on the card", s)
		}
	}
	if has(drag) || has(hint) {
		t.Error("the steps show before they are asked for")
	}
	click("Edge")
	click("Add to Edge")
	if got := did(); got != "store Edge" || panels != 1 {
		t.Errorf("did %q, %d panels", got, panels)
	}
	if !has(hint) {
		t.Error("the card doesn't say what is left to do in the store")
	}

	// The other way, and back.
	click("Add by Hand")
	for _, s := range []string{"Open the extensions page", "Turn on Developer mode, top right", drag, "Alma's extension folder", "Not Now"} {
		if !has(s) {
			t.Errorf("no %q among the steps by hand", s)
		}
	}
	click("Web Store")
	if !has("Add to Edge") || has(drag) || has(hint) {
		t.Error("Web Store doesn't bring the store back")
	}
	click("Add by Hand")
	click("Open Edge")
	if got := did(); got != "page Edge" || panels != 2 {
		t.Errorf("did %q, %d panels", got, panels)
	}
	if !has("Waiting for the extension…") || has(hint) {
		t.Error("by hand, the page open: the card doesn't say that it waits")
	}
	click(fileRevealLabel())
	if revealed != dir {
		t.Errorf("showed %q", revealed)
	}

	// Installed, its browser closed.
	status.Store(map[string]any{"connected": false, "seen": true, "browser": "Google Chrome", "extensionPath": dir})
	a.bgd.poll.kick()
	bgdSettle(tt)
	if !has("Open Chrome to go on") || has(drag) {
		t.Error("away: not the card for a closed browser")
	}
	click("Add It Again")
	if !has(drag) {
		t.Error("Add It Again doesn't bring the steps")
	}
	click("Web Store")
	click("Add to Edge")

	// It connects while the card is on screen.
	status.Store(map[string]any{"connected": true, "version": "2.0.0", "browser": "Google Chrome", "extensionPath": dir})
	a.bgd.poll.kick()
	bgdSettle(tt)
	if !has("Connected to Chrome") || has("Waiting for the extension…") {
		t.Fatal("the card doesn't show the connection")
	}
	click("Continue")
	msgs := a.state("t1").data.Messages
	if last := msgs[len(msgs)-1]; last.Role() != "user" || last.Message.Parts[0].Text != "The browser extension is connected now. Please go on." {
		t.Errorf("Continue sent %+v", last)
	}
	if has("Connected to Chrome") {
		t.Error("the card stays after the chat went on")
	}
	if a.bgd.opened || a.bgd.again {
		t.Error("the next card wouldn't start over")
	}
}

// With no browser here the card offers one.
func TestBrowserGuideNoBrowser(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	var status atomic.Value
	status.Store(map[string]any{"connected": false, "extensionPath": "/x/chrome-extension"})
	_, tt := bgdApp(t, 1280, &status)
	bgdFind = func() []bgdBrowser { return nil }
	bgdSettle(tt)
	for _, s := range []string{"Get Chrome, or another browser built on it", "Get Chrome", "Add by Hand"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("no %q on the card", s)
		}
	}
}

func TestBrowserGuideNotNow(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	var status atomic.Value
	status.Store(map[string]any{"connected": false, "extensionPath": "/x/chrome-extension"})
	_, tt := bgdApp(t, 1280, &status)
	bgdSettle(tt)
	r, ok := tt.Find("Not Now")
	if !ok {
		t.Fatal("no Not Now")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	bgdSettle(tt)
	if _, ok := tt.Find("Let Alma use your browser"); ok {
		t.Error("the card is still there")
	}
}

// TestBrowserGuideShots draws the card in its states, and the panel, into
// $ALMA_SETTINGS_SHOTS.
func TestBrowserGuideShots(t *testing.T) {
	dir := os.Getenv("ALMA_SETTINGS_SHOTS")
	if dir == "" {
		t.Skip("ALMA_SETTINGS_SHOTS not set")
	}
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	path := "/Users/me/alma/chrome-extension"
	states := []struct {
		name string
		st   map[string]any
	}{
		{"install", map[string]any{"connected": false, "extensionPath": path}},
		{"opened", map[string]any{"connected": false, "extensionPath": path}},
		{"byhand", map[string]any{"connected": false, "extensionPath": path}},
		{"away", map[string]any{"connected": false, "seen": true, "browser": "Google Chrome", "extensionPath": path}},
		{"outdated", map[string]any{"connected": true, "outdated": true, "browser": "Google Chrome", "extensionPath": path}},
		{"ready", map[string]any{"connected": true, "version": "2.0.0", "browser": "Google Chrome", "extensionPath": path}},
	}
	write := func(tt *ui.Tester, name string) {
		var b bytes.Buffer
		png.Encode(&b, tt.Image())
		if err := os.WriteFile(filepath.Join(dir, "bgd-"+name+".png"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []struct {
		lang string
		dark bool
		w    int
	}{{"zh", false, 1280}, {"en", true, 1280}, {"ru", false, 820}} {
		i18n.SetLanguage(v.lang)
		mode := map[bool]string{false: "light", true: "dark"}[v.dark]
		for _, s := range states {
			var status atomic.Value
			status.Store(s.st)
			a, tt := bgdApp(t, v.w, &status)
			tt.SetScale(2)
			tt.SetDark(v.dark)
			a.bgd.opened, a.bgd.byHand = s.name == "opened", s.name == "byhand"
			bgdSettle(tt)
			write(tt, s.name+"-"+v.lang+"-"+mode)
			if s.name == "opened" || s.name == "byhand" || s.name == "ready" {
				pt := ui.NewTester(a.bgdPanelView, bgdPanelW, bgdPanelH)
				pt.SetScale(2)
				pt.SetDark(v.dark)
				bgdSettle(pt)
				write(pt, "panel-"+s.name+"-"+v.lang+"-"+mode)
			}
		}
	}
}

// TestBrowserExtensionSettings: the page has the same guide while the
// extension isn't there, and only its status once it is.
func TestBrowserExtensionSettings(t *testing.T) {
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	shots := os.Getenv("ALMA_SETTINGS_SHOTS")
	var status atomic.Value
	serve := func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/chrome-relay/status":
			json.NewEncoder(w).Encode(status.Load())
		case "/api/chrome-relay/token":
			w.Write([]byte(`{"token":"abc"}`))
		default:
			return false
		}
		return true
	}
	find, pages := bgdFind, bgdOpensPages
	bgdFind = func() []bgdBrowser {
		return []bgdBrowser{{ID: "chrome", Name: "Chrome", Page: "chrome://extensions"}}
	}
	bgdOpensPages = func() bool { return true }
	defer func() { bgdFind, bgdOpensPages = find, pages }()
	for _, v := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"zh", true}} {
		mode := map[bool]string{false: "light", true: "dark"}[v.dark]
		status.Store(map[string]any{"connected": false, "extensionPath": "/Users/me/alma/chrome-extension"})
		sAdvOpen["chromeRelay"] = true
		sh := newSettingsHarnessWith(t, "chromeRelay", 1000, serve)
		i18n.SetLanguage(v.lang)
		sh.a.settingsTree = map[string]any{"general": map[string]any{"theme": mode, "language": v.lang}}
		sh.tt.SetDark(v.dark)
		settle := func() {
			for range 8 {
				sh.frames(2)
				time.Sleep(15 * time.Millisecond)
				sh.tt.Advance(300 * time.Millisecond)
			}
			sh.frames(2)
		}
		shot := func(name string) {
			if shots == "" {
				return
			}
			var b bytes.Buffer
			png.Encode(&b, sh.tt.Image())
			os.WriteFile(filepath.Join(shots, "bgd-settings-"+name+"-"+v.lang+"-"+mode+".png"), b.Bytes(), 0o644)
		}
		settle()
		has := func(s string) bool { _, ok := sh.tt.Find(s); return ok }
		if !has(i18n.T("browserGuide.addTo", "", "browser", "Chrome")) || has(i18n.T("browserGuide.notNow", "")) {
			t.Errorf("%s: not the guide without its Not Now", v.lang)
		}
		shot("install")
		status.Store(map[string]any{"connected": true, "version": "2.0.0", "browser": "Google Chrome", "extensionPath": "/Users/me/alma/chrome-extension"})
		sh.a.bgd.poll.kick()
		settle()
		if has(i18n.T("browserGuide.addTo", "", "browser", "Chrome")) || !has(i18n.T("browserGuide.connected", "", "browser", "Chrome")) {
			t.Errorf("%s: the page doesn't show the connection", v.lang)
		}
		shot("ready")
	}
	delete(sAdvOpen, "chromeRelay")
}

// The card is asked for at every frame: a reply is read once, and again
// when one of its calls has something new.
func TestBgdNeedReadsAReplyOnce(t *testing.T) {
	sh := func(out string) any { return map[string]any{"stdout": out, "stderr": ""} }
	kept := map[string]bgdTurn{}
	m := bgdMsg("a1", "assistant", bgdCall(t, "alma browser tabs", sh(""), ""))
	msgs := []api.Message{bgdMsg("u1", "user"), m}
	if code, _ := bgdNeed(msgs, kept); code != "" || len(kept) != 1 {
		t.Fatalf("it worked: %q, kept %d", code, len(kept))
	}
	msgs[1].Message.Parts = append(msgs[1].Message.Parts, bgdCall(t, "alma browser tabs", sh(bgdInstall+": add it"), ""))
	if code, id := bgdNeed(msgs, kept); code != bgdInstall || id != "a1" {
		t.Fatalf("the next call failed: %q in %q", code, id)
	}
	if n := testing.AllocsPerRun(20, func() { bgdNeed(msgs, kept) }); n > 0 {
		t.Errorf("a frame with nothing new allocates %v times", n)
	}
}

// Off macOS the browser is run with the address, and macOS's open is asked
// for that browser by name.
func TestBrowserGuideStoreAddress(t *testing.T) {
	u, err := url.Parse(bgdStore)
	if err != nil || u.Scheme != "https" || u.Host != "chromewebstore.google.com" || !strings.HasSuffix(u.Path, "/meaojblmncdbfbkgfefiimiekddebmhd") {
		t.Errorf("the store's page: %q %v", bgdStore, err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browser is a shell script")
	}
	dir := t.TempDir()
	out, run := filepath.Join(dir, "args"), filepath.Join(dir, "browser")
	if err := os.WriteFile(run, []byte("#!/bin/sh\nprintf '%s' \"$*\" > '"+out+".new' && mv '"+out+".new' '"+out+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := bgdBrowser{ID: "chrome", Name: "Chrome", run: run}
	for page, want := range map[string]string{bgdStore: bgdStore, "": ""} {
		os.Remove(out)
		cmd := bgdCommand("linux", b, page)
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(out); string(got) != want {
			t.Errorf("ran with %q, want %q", got, want)
		}
	}
	if got := strings.Join(bgdCommand("darwin", b, bgdStore).Args, " "); got != "/usr/bin/open -a "+run+" "+bgdStore {
		t.Errorf("macOS: %s", got)
	}
}
