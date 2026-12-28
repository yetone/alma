//go:build e2e

package app

// Inline code holding an address (ts_codelink.go): a local preview
// server's is a PreviewLinkChip, any other http(s) one an InlineCodeLink.
// $S/tsref/ts-codelink-ref.mjs shoots the Electron side (ts-codelink-*).

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const tsCodeLinkText = "The dev server is up at `http://localhost:5173/` and the API at `127.0.0.1:8080`, or `http://127.0.0.1:3000/app`.\n\n" +
	"Read the docs at `https://example.com/docs/getting-started` and the notes in `notes.txt`.\n\n" +
	"On the LAN it is `my.local:8788` (`http://10.0.0.111:8788/`); `curl http://x` stays code."

func TestE2ETsCodeLinks(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(artScheme(dark), func(t *testing.T) {
			e := artE2ESetup(t, dark)
			a, tt := e.a, e.tt
			s := a.artS()
			cs := a.tsCodeS()
			e.wait(t, "workspace bound", func() bool { return a.artReady() })
			id := "ts-codelink-" + artScheme(dark)
			th := msgToolsThread(id, "What changed?", []map[string]any{{"type": "text", "state": "done", "text": tsCodeLinkText}})
			th["workspaceId"] = s.wsID
			raw, _ := json.Marshal(map[string]any{"threads": []any{th}})
			if _, err := api.NewClient(e.base).ImportData(context.Background(), map[string]any{"version": 1, "data": json.RawMessage(raw)}); err != nil {
				t.Fatal(err)
			}
			a.fetchThreads()
			a.openThread(id)
			chip := tsPreviewScheme + "http://localhost:5173/"
			e.settle(t, "thread", func() bool {
				ts := a.states[id]
				return a.current == id && ts != nil && ts.data != nil && len(ts.data.Messages) == 2 && tt.HasText("notes.txt") && a.artReady() && cs.rects[chip].W > 0
			})
			tt.Move(640, 20)
			e.idle(600 * time.Millisecond)
			shot(t, tt, "ts-codelink-"+artScheme(dark)+"-rest")

			// Chips: the two local addresses, labelled without the scheme.
			for _, u := range []string{"http://localhost:5173/", "http://127.0.0.1:3000/app", "http://127.0.0.1:8080"} {
				if r := cs.rects[tsPreviewScheme+u]; !(r.W > 0) {
					t.Errorf("%s: no chip", u)
				}
			}
			if tt.HasText("http://localhost:5173/") {
				t.Errorf("the chip shows its address as text")
			}
			// A link: the https address; plain code: the address without a
			// scheme; the file reference still a link.
			if !tsIsLink(tt, "https://example.com/docs/getting-started") {
				t.Errorf("https address: not a link")
			}
			// codeurl.go: a LAN address, with or without its scheme, is a
			// link; code with more in it is not.
			for _, c := range []string{"my.local:8788", "http://10.0.0.111:8788/"} {
				if !tsIsLink(tt, c) {
					t.Errorf("%s: not a link", c)
				}
			}
			if tsIsLink(tt, "curl http://x") {
				t.Errorf("curl http://x: a link")
			}
			if !tsIsLink(tt, "notes.txt") {
				t.Errorf("notes.txt: not a link")
			}

			r := cs.rects[chip]
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			e.idle(400 * time.Millisecond)
			if cs.hov[chip] < .99 {
				t.Errorf("chip hover = %v", cs.hov[chip])
			}
			shot(t, tt, "ts-codelink-"+artScheme(dark)+"-hover-chip")

			u, ok := tt.Find("https://example.com/docs/getting-started")
			if !ok {
				t.Fatal("https address not found")
			}
			tt.Move(u.X+u.W/2, u.Y+u.H/2)
			e.idle(400 * time.Millisecond)
			if cs.hov[chip] > .01 {
				t.Errorf("chip hover after leaving = %v", cs.hov[chip])
			}
			shot(t, tt, "ts-codelink-"+artScheme(dark)+"-hover-url")
			if l, ok := tt.Find("my.local:8788"); ok {
				tt.Move(l.X+l.W/2, l.Y+l.H/2)
				e.idle(400 * time.Millisecond)
				shot(t, tt, "ts-codelink-"+artScheme(dark)+"-hover-lan")
			}

			// With chat.openLinksInApp off (default), the chip opens the
			// system browser instead of the dock.
			var extOpened []string
			prevOpen := brLinkOpen
			brLinkOpen = func(u string) { extOpened = append(extOpened, u) }
			t.Cleanup(func() { brLinkOpen = prevOpen })
			if s.open {
				t.Fatal("dock open before the click")
			}
			r = cs.rects[chip]
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			if s.open || len(extOpened) != 1 || extOpened[0] != "http://localhost:5173/" {
				t.Fatalf("default click: open %v extOpened %q", s.open, extOpened)
			}

			// With chat.openLinksInApp on, the chip opens the dock on Preview
			// and starts the server.
			prevTree := a.settingsTree
			a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
			t.Cleanup(func() { a.settingsTree = prevTree })
			r = cs.rects[chip]
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			if !s.open || s.tab != artTabPreview || !s.brw.requested {
				t.Fatalf("after the click: open %v tab %q start requested %v", s.open, s.tab, s.brw.requested)
			}
			tt.Move(640, 20)
			e.idle(1500 * time.Millisecond)
			shot(t, tt, "ts-codelink-"+artScheme(dark)+"-opened")
		})
	}
}
