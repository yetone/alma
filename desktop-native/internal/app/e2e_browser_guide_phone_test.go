//go:build e2e

package app

// The guide on a phone, end to end: what the phone asks the server
// (POST /api/chrome-relay/guide) is done by the desktop app on the same
// computer, and the status it reads says whether one is there to do it.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestE2EBrowserGuideForPhone(t *testing.T) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	const path = "/api/chrome-relay/"
	post := func(body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		resp, err := http.Post(base+path+"guide", "application/json", bytes.NewReader(b))
		if err != nil {
			return 0, map[string]any{"error": err.Error()}
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	desktop := func() bool {
		resp, err := http.Get(base + path + "status")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		var out struct {
			Desktop bool `json:"desktop"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out.Desktop
	}
	if code, _ := post(map[string]any{"action": "look"}); code == 404 {
		t.Skip("the Node server has no guide for phones (E2E_SERVER=go)")
	}

	// No app here: the phone is told so and shows no buttons.
	if desktop() {
		t.Error("the server says an app is connected before one is")
	}
	if code, out := post(map[string]any{"action": "look"}); code != 503 || out["code"] != "desktop_unavailable" {
		t.Errorf("look with no app: %d %v", code, out)
	}

	var mu sync.Mutex
	var did []string
	note := func(s string) { mu.Lock(); did = append(did, s); mu.Unlock() }
	saw := func(s string) bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(did, s) }
	find, pages, page, store, start, window := bgdFind, bgdOpensPages, bgdOpenPage, bgdOpenStore, bgdStart, bgdNewWindow
	bgdFind = func() []bgdBrowser {
		return []bgdBrowser{{ID: "chrome", Name: "Chrome", Page: "chrome://extensions"}, {ID: "edge", Name: "Edge", Page: "edge://extensions"}}
	}
	bgdOpensPages = func() bool { return true }
	bgdOpenPage = func(b bgdBrowser) { note("page " + b.Name) }
	bgdOpenStore = func(b bgdBrowser) { note("store " + b.Name) }
	bgdStart = func(b bgdBrowser) { note("start " + b.Name) }
	bgdNewWindow = func(mygo.WindowOptions) *mygo.Window { note("panel"); return nil }
	defer func() {
		bgdFind, bgdOpensPages, bgdOpenPage, bgdOpenStore, bgdStart, bgdNewWindow = find, pages, page, store, start, window
	}()

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.View, 1280, 800)
	a.Connect(base)
	closed := false
	defer func() {
		if !closed {
			a.Close()
		}
	}()
	p.until(t, "the app on this computer", 20*time.Second, tt, desktop)

	// ask is a tap on the phone; the app's window goes on drawing meanwhile.
	ask := func(body map[string]any) map[string]any {
		t.Helper()
		type res struct {
			code int
			out  map[string]any
		}
		ch := make(chan res, 1)
		go func() { code, out := post(body); ch <- res{code, out} }()
		var r *res
		p.until(t, "the guide's answer", 20*time.Second, tt, func() bool {
			select {
			case x := <-ch:
				r = &x
			default:
			}
			return r != nil
		})
		if r.code != 200 {
			t.Fatalf("%v: %d %v", body, r.code, r.out)
		}
		return r.out
	}
	out := ask(map[string]any{"action": "look"})
	if b, _ := json.Marshal(out["browsers"]); string(b) != `[{"id":"chrome","name":"Chrome"},{"id":"edge","name":"Edge"}]` || out["store"] != true {
		t.Errorf("look: %v", out)
	}
	if out := ask(map[string]any{"action": "store", "browser": "edge"}); out["success"] != true || out["browser"] != "Edge" {
		t.Errorf("store: %v", out)
	}
	p.until(t, "the store in Edge", 5*time.Second, tt, func() bool { return saw("store Edge") })
	if out := ask(map[string]any{"action": "extensions", "browser": "edge"}); out["success"] != true || out["browser"] != "Edge" {
		t.Errorf("extensions: %v", out)
	}
	p.until(t, "Edge's extensions page", 5*time.Second, tt, func() bool { return saw("page Edge") })
	ask(map[string]any{"action": "browser", "browser": "chrome"})
	p.until(t, "Chrome started", 5*time.Second, tt, func() bool { return saw("start Chrome") })
	if out := ask(map[string]any{"action": "close"}); out["success"] != true {
		t.Errorf("close: %v", out)
	}
	if code, _ := post(map[string]any{"action": "format"}); code != 400 {
		t.Errorf("unknown action: %d", code)
	}

	a.Close()
	closed = true
	p.until(t, "the app gone", 20*time.Second, tt, func() bool { return !desktop() })
}
