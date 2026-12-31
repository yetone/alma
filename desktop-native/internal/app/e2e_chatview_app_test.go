//go:build e2e

package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// TestE2EChatviewApp shoots the window-wide app layers as the
// scratchpad's cvappref/ref.mjs shoots Electron: the updater dialog's
// states, the Space×7 onboarding replay's stages and the Christmas
// thread, light and dark.
func TestE2EChatviewApp(t *testing.T) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	llm := fakeLLM(t)
	req := func(method, path string, body any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		r, err := http.NewRequest(method, base+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	req("POST", "/api/providers", map[string]any{"id": "fake", "name": "Fake", "type": "custom", "apiKey": "x", "baseURL": llm,
		"enabled": true, "models": []string{"fake-1"}, "apiFormat": "openai-chat"})
	req("PUT", "/api/settings", map[string]any{"chat": map[string]any{"defaultModel": "fake:fake-1"},
		"onboarding": map[string]any{"dismissed": true, "permissionsDismissed": true}})
	at := func(sec int) string {
		return time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC).Add(time.Duration(sec) * time.Second).Format("2006-01-02T15:04:05.000Z")
	}
	// p1: seeded just before the Christmas shots and removed after them,
	// so the updater/onboarding shots show the ref's empty list.
	importXmas := func(id string) {
		req("POST", "/api/data/import", map[string]any{"data": map[string]any{"threads": []any{map[string]any{
			"id": id, "title": "Xmas thread", "model": "fake:fake-1", "metadata": map[string]any{"activePath": []any{id + "-1", id + "-2"}},
			"createdAt": at(0), "updatedAt": at(20), "messages": []any{
				map[string]any{"id": id + "-1", "role": "user", "parts": []any{map[string]any{"type": "text", "text": "Is it Christmas?"}},
					"_parentId": nil, "_depth": 0, "_metadata": map[string]any{}, "_createdAt": at(10)},
				map[string]any{"id": id + "-2", "role": "assistant", "parts": []any{map[string]any{"type": "step-start"},
					map[string]any{"type": "text", "text": "<span christmas>\n\nMerry Christmas!", "state": "done"}},
					"_parentId": id + "-1", "_depth": 1, "_metadata": map[string]any{"model": "fake:fake-1"}, "_createdAt": at(20)},
			}}}}})
	}

	local := filepath.Join(t.TempDir(), "local.json")
	cvLocalPath = func() string { return local }
	aboutVersion = func() string { return "0.4.230" } // what ref.mjs's Electron shows
	cvXmasNow = func() time.Time { return time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local) }
	const notes = "## What's new\n- Faster startup\n- Fixed **sidebar** flicker\n\nThanks for using Alma."

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	view := func(c *ui.Context) { a.View(c) }
	tt := ui.NewTester(view, 1280, 820)
	tt.SetScale(2)
	a.Connect(base)
	defer a.Close()
	p.until(t, "connect + models", 20*time.Second, tt, func() bool {
		return a.connected && a.threadsReady && len(a.models) > 0 && a.defaultModel != ""
	})
	settle := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			select {
			case fn := <-p.ch:
				fn()
			default:
			}
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
	}
	// wait advances the window's clock by d, as fast as it goes.
	wait := func(d time.Duration) {
		for ; d > 0; d -= 50 * time.Millisecond {
			select {
			case fn := <-p.ch:
				fn()
			default:
			}
			tt.Advance(min(d, 50*time.Millisecond))
			tt.Frame()
		}
	}
	step := func(d time.Duration) {
		for ; d > 0; d -= 4 * time.Millisecond {
			tt.Advance(min(d, 4*time.Millisecond))
			tt.Frame()
		}
	}

	for _, scheme := range []string{"light", "dark"} {
		tt.SetDark(scheme == "dark")
		name := func(s string) string { return scheme + "-" + s }
		a.sidebarShown = true
		a.navigate("")
		settle(1200 * time.Millisecond)
		wait(1200 * time.Millisecond) // let the welcome page's entrance finish
		tt.Move(10, 400)

		// The updater.
		pending := &pkgUpdate{Version: "1.2.0", Notes: notes}
		states := []struct {
			name string
			u    aboutUpdate
		}{
			{"available", aboutUpdate{status: "update-available", version: "1.2.0", pending: pending}},
			{"downloading", aboutUpdate{status: "downloading", version: "1.2.0", pending: pending, transferred: 41943040, total: 104857600, bps: 2621440, downloading: true}},
			{"downloaded", aboutUpdate{status: "update-downloaded", version: "1.2.0", pending: pending}},
			{"error", aboutUpdate{status: "error", version: "1.2.0", detail: "Network error", pending: pending, downloadErr: "Network error"}},
		}
		for _, s := range states {
			aboutUpd = s.u
			a.cvOpenUpdater()
			if s.name == "available" {
				step(50 * time.Millisecond)
				shot(t, tt, name("app-1a-upd-in-50"))
				step(50 * time.Millisecond)
				shot(t, tt, name("app-1a-upd-in-100"))
			}
			wait(600 * time.Millisecond)
			shot(t, tt, name("app-upd-"+s.name))
			a.cvCloseUpdater()
			wait(400 * time.Millisecond)
		}
		aboutUpd = aboutUpdate{}

		// The onboarding replay: Space ×7.
		onbAsksSound(t, true) // the whole intro, on the systems without sound too
		tt.ClickAt(640, 30)   // as ref.mjs: off the composer, which takes Space
		wait(100 * time.Millisecond)
		for range 7 {
			tt.Key(0, ui.KeySpace)
			wait(100 * time.Millisecond)
		}
		if !a.cvApp().onb.visible {
			t.Fatal("Space×7 did not open the onboarding")
		}
		wait(800 * time.Millisecond)
		shot(t, tt, name("app-onb-1-check"))
		if err := tt.Click("Continue Silently"); err != nil {
			t.Fatal(err)
		}
		tt.Move(10, 400)
		wait(100 * time.Millisecond)
		shot(t, tt, name("app-onb-1b-mute-0"))
		wait(750 * time.Millisecond)
		shot(t, tt, name("app-onb-1b-mute-750"))
		wait(2000 * time.Millisecond)
		shot(t, tt, name("app-onb-1c-black"))
		tt.Key(0, ui.KeySpace)
		wait(1000 * time.Millisecond)
		shot(t, tt, name("app-onb-2a-title-1000"))
		wait(1500 * time.Millisecond)
		shot(t, tt, name("app-onb-2a-title-2500"))
		wait(5200*time.Millisecond - 2500*time.Millisecond)
		shot(t, tt, name("app-onb-2-title"))
		tt.Key(0, ui.KeySpace)
		wait(5200 * time.Millisecond)
		shot(t, tt, name("app-onb-3-sub"))
		tt.Key(0, ui.KeySpace)
		wait(3000 * time.Millisecond)
		shot(t, tt, name("app-onb-4a-button-3000"))
		wait(12300 * time.Millisecond)
		shot(t, tt, name("app-onb-4-button"))
		if err := tt.Click("Start Now"); err != nil {
			t.Fatal(err)
		}
		tt.Move(10, 400)
		wait(1000 * time.Millisecond)
		shot(t, tt, name("app-onb-5a-exit-1000"))
		wait(3000 * time.Millisecond)
		if a.cvApp().onb.visible {
			t.Fatal("the onboarding did not complete")
		}
		shot(t, tt, name("app-onb-5-done"))

		// Christmas.
		xid := "cv-xmas-" + scheme // p1: a fresh id per scheme (a deleted id stays gone in this session)
		importXmas(xid)
		a.sbFetchThreads()
		p.until(t, "xmas in the list", 10*time.Second, tt, func() bool {
			return slices.ContainsFunc(a.threads, func(th api.Thread) bool { return th.ID == xid })
		})
		a.cgRevealSkip() // ref.mjs reloads the page here: no reveal left running
		a.navigate(xid)
		p.until(t, "xmas thread", 10*time.Second, tt, func() bool {
			ts := a.states[xid]
			return a.current == xid && ts != nil && ts.data != nil
		})
		settle(800 * time.Millisecond)
		wait(1500 * time.Millisecond)
		if !a.cvIsSnowing() {
			t.Fatal("the Christmas thread is not snowing")
		}
		// The message row draws the stocking in the marker's place.
		if !tt.HasText("Christmas") || tt.HasText("Merry Christmas! <--Christmas-->") || slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "<--") || strings.Contains(s, "christmas>") }) {
			t.Fatalf("the marker is not the stocking: %q", tt.Texts())
		}
		shot(t, tt, name("app-xmas-1-snow"))
		a.cvXmasToggleEffect()
		wait(500 * time.Millisecond)
		shot(t, tt, name("app-xmas-2-nosnow"))
		a.cvXmasToggleEffect()
		a.cvXmasToggleMusic()
		wait(500 * time.Millisecond)
		shot(t, tt, name("app-xmas-3-muted"))
		a.cvXmasToggleMusic()
		a.navigate("")
		a.deleteThread(xid) // p1: the next scheme starts empty again (the app's own delete)
		p.until(t, "xmas gone", 10*time.Second, tt, func() bool {
			return !slices.ContainsFunc(a.threads, func(th api.Thread) bool { return th.ID == xid })
		})
		settle(500 * time.Millisecond)
	}
}
