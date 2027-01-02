package app

import (
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A phone's guide presses its buttons here: the page opens in the browser
// it names, with the folder over it.
func TestBrowserGuideForPhone(t *testing.T) {
	var status atomic.Value
	status.Store(map[string]any{"connected": false, "attachedTabs": []int{}, "extensionPath": "/x/chrome-extension"})
	a, _ := bgdApp(t, 1280, &status)
	var mu sync.Mutex
	var did []string
	note := func(s string) { mu.Lock(); did = append(did, s); mu.Unlock() }
	page, store, start, window, clip := bgdOpenPage, bgdOpenStore, bgdStart, bgdNewWindow, bgdClipboard
	bgdOpenStore = func(b bgdBrowser) { note("store " + b.Name) }
	bgdOpenPage = func(b bgdBrowser) { note("page " + b.Name) }
	bgdStart = func(b bgdBrowser) { note("start " + b.Name) }
	bgdNewWindow = func(mygo.WindowOptions) *mygo.Window { note("panel"); return nil }
	bgdClipboard = func(s string) error { note("copy " + s); return nil }
	defer func() {
		bgdOpenPage, bgdOpenStore, bgdStart, bgdNewWindow, bgdClipboard = page, store, start, window, clip
	}()
	// ask presses a button and says what came of it: want things done.
	ask := func(body string, want ...string) string {
		t.Helper()
		mu.Lock()
		did = nil
		mu.Unlock()
		code, out := a.brIabHandle(api.BrIabRequest{Op: "browser-guide", Body: json.RawMessage(body)})
		if code != 200 {
			t.Errorf("%s: %d", body, code)
		}
		for range 100 {
			mu.Lock()
			n := len(did)
			mu.Unlock()
			if n >= len(want) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		left := append([]string(nil), did...)
		for _, w := range want {
			i := slices.Index(left, w)
			if i < 0 {
				t.Errorf("%s did %q, not %q", body, did, w)
				continue
			}
			left = append(left[:i], left[i+1:]...)
		}
		if len(left) > 0 {
			t.Errorf("%s also did %q", body, left)
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	if got := ask(`{"action":"look"}`); got != `{"browsers":[{"id":"chrome","name":"Chrome"},{"id":"edge","name":"Edge"}],"store":true,"success":true}` {
		t.Errorf("look: %s", got)
	}
	if got := ask(`{"action":"store","browser":"edge"}`, "store Edge", "panel"); got != `{"browser":"Edge","success":true}` {
		t.Errorf("store: %s", got)
	}
	if !a.bgd.opened || a.bgd.byHand || a.bgd.pick != 1 {
		t.Error("the card on this computer doesn't show the store opened")
	}
	if got := ask(`{"action":"extensions","browser":"edge"}`, "page Edge", "panel"); got != `{"browser":"Edge","success":true}` {
		t.Errorf("extensions: %s", got)
	}
	if !a.bgd.opened || !a.bgd.byHand || a.bgd.pick != 1 {
		t.Error("the card on this computer doesn't show the step done")
	}
	ask(`{"action":"extensions"}`, "page Chrome", "panel") // the one used last
	ask(`{"action":"browser","browser":"edge"}`, "start Edge")
	ask(`{"action":"close"}`)
	if got := ask(`{"action":"what"}`); got != `{"error":"unknown action","success":false}` {
		t.Errorf("unknown: %s", got)
	}
	// An old extension is reloaded on the page: there is nothing to drag.
	status.Store(map[string]any{"connected": true, "outdated": true, "extensionPath": "/x/chrome-extension"})
	ask(`{"action":"extensions"}`, "page Chrome")

	// Where the browser refuses its own pages the address is copied, and the
	// phone says to paste it.
	status.Store(map[string]any{"connected": false, "extensionPath": "/x/chrome-extension"})
	bgdOpensPages = func() bool { return false }
	if got := ask(`{"action":"look"}`); got != `{"browsers":[{"id":"chrome","name":"Chrome","page":"chrome://extensions"},{"id":"edge","name":"Edge","page":"edge://extensions"}],"store":true,"success":true}` {
		t.Errorf("look, no pages: %s", got)
	}
	ask(`{"action":"extensions","browser":"edge"}`, "copy edge://extensions", "page Edge", "panel")
	ask(`{"action":"store","browser":"edge"}`, "store Edge", "panel") // the store takes no pasting

	bgdFind = func() []bgdBrowser { return nil }
	if got := ask(`{"action":"look"}`); got != `{"code":"no_browser","error":"No Chrome, or browser built on it, on this computer.","success":false}` {
		t.Errorf("no browser: %s", got)
	}
	a.client.Remote = true
	if got := ask(`{"action":"extensions"}`); got != `{"code":"elsewhere","error":"Alma is running on another computer.","success":false}` {
		t.Errorf("elsewhere: %s", got)
	}
}
