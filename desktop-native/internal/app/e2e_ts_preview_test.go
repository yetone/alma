//go:build e2e

package app

// A failed preview start (ts_preview_ws.go): the demo workspace has no
// project type, so both "Run dev server" and a preview chip end on
// "Failed to start preview server" with the server's error and Retry, as
// Electron's preview panel does. $S/tsref/ts-preview-ref.mjs shoots the
// Electron side (ts-preview-*).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const tsPreviewDetail = "Could not detect project type. Ensure you have a package.json with dependencies installed, or an index.html file."

func TestE2ETsPreviewError(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(artScheme(dark), func(t *testing.T) {
			e := artE2ESetup(t, dark)
			a, tt := e.a, e.tt
			s := a.artS()
			name := func(n string) string { return "ts-preview-" + artScheme(dark) + "-" + n }
			failed := func() bool {
				return artPreviewStatus(s) == "error" && !s.brw.requested && tt.HasText("Failed to start preview server") && tt.HasText("Retry")
			}
			check := func(what string) {
				t.Helper()
				if s.preview == nil || s.preview.LastError != tsPreviewDetail {
					t.Errorf("%s: lastError = %+v", what, s.preview)
				}
				// The error survives the status polls (the endpoint reports
				// "stopped"): the browser's, and the dock's badge refresh.
				a.artRefreshBadges()
				e.idle(2500 * time.Millisecond)
				if artPreviewStatus(s) != "error" || !tt.HasText("Failed to start preview server") {
					t.Errorf("%s: the error did not stay (status %q)", what, artPreviewStatus(s))
				}
			}
			e.wait(t, "dock ready", a.artReady)
			a.artSetTab(artTabPreview)
			a.artSetOpen(true)
			e.settle(t, "preview controls", func() bool {
				tt.Advance(16 * time.Millisecond)
				return tt.HasText("Run dev server")
			})
			tt.Move(640, 20)
			shot(t, tt, name("idle"))

			// "Run dev server" (the idle page's button, as Electron's ref clicks).
			runs := tt.FindAll("Run dev server")
			if len(runs) == 0 {
				t.Fatal("no Run dev server button")
			}
			r := runs[len(runs)-1]
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			// handleStartPreview lists the HTML entries first, then starts.
			e.wait(t, "start requested", func() bool { return s.brw.requested })
			if got := artPreviewStatus(s); got != "starting" {
				t.Fatalf("after Run dev server: status %q", got)
			}
			e.settle(t, "start failed", failed)
			if a.tsPreviewS().frames == 0 {
				t.Errorf("no preview_status frame from /ws/preview")
			}
			check("run")
			tt.Move(640, 20)
			e.idle(300 * time.Millisecond)
			shot(t, tt, name("error"))

			// Retry leaves the error page at once and comes back to it.
			before := a.tsPreviewS().frames
			if err := tt.Click("Retry"); err != nil {
				t.Fatal(err)
			}
			e.wait(t, "retry requested", func() bool { return s.brw.requested })
			if got := artPreviewStatus(s); got != "starting" {
				t.Errorf("after Retry: status %q", got)
			}
			e.settle(t, "retry failed", failed)
			if a.tsPreviewS().frames == before {
				t.Errorf("retry: no preview_status frame")
			}
			check("retry")
			tt.Move(640, 20)
			e.idle(300 * time.Millisecond)
			shot(t, tt, name("retry"))

			// A preview chip with chat.openLinksInApp enabled: the dock opens on Preview and fails the same way.
			prevTree := a.settingsTree
			a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
			t.Cleanup(func() { a.settingsTree = prevTree })
			a.artSetOpen(false)
			s.preview = nil
			id := "ts-preview-chip-" + artScheme(dark)
			th := msgToolsThread(id, "Run it", []map[string]any{{"type": "text", "state": "done", "text": "Up at `http://localhost:5173/`."}})
			th["workspaceId"] = s.wsID
			raw, _ := json.Marshal(map[string]any{"threads": []any{th}})
			if _, err := api.NewClient(e.base).ImportData(context.Background(), map[string]any{"version": 1, "data": json.RawMessage(raw)}); err != nil {
				t.Fatal(err)
			}
			a.fetchThreads()
			a.openThread(id)
			cs := a.tsCodeS()
			chip := tsPreviewScheme + "http://localhost:5173/"
			e.settle(t, "chip thread", func() bool {
				ts := a.states[id]
				return a.current == id && ts != nil && ts.data != nil && a.artReady() && cs.rects[chip].W > 0
			})
			r = cs.rects[chip]
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			if !s.open || s.tab != artTabPreview || artPreviewStatus(s) != "starting" {
				t.Fatalf("after the chip: open %v tab %q status %q", s.open, s.tab, artPreviewStatus(s))
			}
			for end := time.Now().Add(20 * time.Second); !failed(); e.idle(200 * time.Millisecond) {
				if time.Now().After(end) {
					shot(t, tt, name("chip-timeout"))
					t.Fatalf("chip: status %q requested %v preview %+v open %v tab %q", artPreviewStatus(s), s.brw.requested, s.preview, s.open, s.tab)
				}
			}
			check("chip")
			if strings.Contains(s.preview.LastError, "alma api") {
				t.Errorf("lastError carries the client's prefix: %q", s.preview.LastError)
			}
			tt.Move(640, 20)
			e.idle(300 * time.Millisecond)
			shot(t, tt, name("chip"))
		})
	}
}
