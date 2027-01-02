//go:build e2e

package app

// /status from a Codex chat opened a panel in Codex's terminal and the chat
// stayed as it was (GitHub: #1756). It shows the command and, under it, what
// the panel says, and no banner asks about it: a panel waits on nobody.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestE2EHdcCodexPanel(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) { testE2EHdcCodexPanel(t, dark, name) })
	}
}

func testE2EHdcCodexPanel(t *testing.T, dark bool, name string) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "herdr", "testdata", "codex-screens", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	status := read("status")
	rule := strings.Repeat("─", 100)
	talk, _, _ := strings.Cut(status, "  >_ Session status")
	rest := strings.TrimRight(talk, "\n") + "\n\n\n" + rule + "\n› Ask Codex to do anything\n" + rule + "\n  GPT-6 Sol default fast · /w · hello there\n"
	var screen atomic.Value
	screen.Store(rest)
	hdcE2EScreen = func(id, text string) string {
		if id == "p2" {
			return screen.Load().(string)
		}
		return text
	}
	hdcE2EFixture = func(fx *hdcFixture) {
		for i := range fx.Snapshot.Panes {
			if fx.Snapshot.Panes[i].PaneID == "p2" {
				fx.Snapshot.Panes[i].Agent = "codex"
				fx.Snapshot.Panes[i].Session.Agent = "codex"
				fx.Snapshot.Panes[i].Status = "idle"
			}
		}
		fx.Chats["p2"] = json.RawMessage(`{"page":{"start":0,"end":2,"items":[{"id":"u1","kind":"user","text":"hello there","time":"2027-01-02T06:00:00Z"},{"id":"a1","kind":"assistant","text":"reply 1","time":"2027-01-02T06:00:05Z"}]},"queued":[],"settings":{"cwd":"/Users/me/alma"},"home":"/Users/me"}`)
	}
	var prompts atomic.Int32
	hdcE2ERPC = func(method string, params map[string]any) {
		if method != "agent.prompt" {
			return
		}
		prompts.Add(1)
		if text, _ := params["text"].(string); text == "/status" {
			screen.Store(status)
		} else if text == "/hooks" {
			screen.Store(strings.TrimRight(talk, "\n") + "\n\n\n  Hooks\n" + strings.SplitN(read("hooks"), "  Hooks\n", 2)[1])
		}
	}
	t.Cleanup(func() { hdcE2EFixture, hdcE2ERPC, hdcE2EScreen = nil, nil, nil })
	e := hdcE2ESetup(t, dark)
	e.cur = "p2"
	tt := e.tt
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("texts:", strings.Join(tt.Texts(), " | "))
		}
	})
	tt.Frame()
	e.until(t, "the chat", func() bool { return tt.HasText("reply 1") })
	e.idle(hdcScreenAskPoll + time.Second) // its screen is read once

	send := func(text string, n int32) {
		t.Helper()
		r := e.find(t, "Attach files") // the textarea is above the toolbar
		tt.ClickAt(r.X+200, r.Y-25)
		e.idle(200 * time.Millisecond)
		tt.Type(text)
		e.idle(300 * time.Millisecond)
		for i := 0; i < 3 && prompts.Load() < n; i++ { // the "/" list may take the first Enter
			tt.Key(0, ui.KeyEnter)
			e.idle(500 * time.Millisecond)
		}
		if got := prompts.Load(); got != n {
			t.Fatalf("%q: %d prompts sent, want %d; texts: %s", text, got, n, strings.Join(tt.Texts(), " | "))
		}
	}
	shown := func(s string) bool { return strings.Contains(strings.Join(tt.Texts(), "\n"), s) }
	if shown("Session status") {
		t.Fatal("the panel shows before anything was sent")
	}
	send("/status", 1)
	e.until(t, "the command and its panel", func() bool {
		return tt.HasText("/status") && tt.HasText("Shown on the terminal") && shown("100% left (12 used / 258K)")
	})
	if shown("Worked for") || shown("esc close") {
		t.Fatal("the talk or the panel's keys came along: " + strings.Join(tt.Texts(), " | "))
	}
	tt.Move(640, 5)
	e.idle(900 * time.Millisecond)
	shot(t, tt, "hdc-codex-panel-"+name)

	// The next one is sent with that panel still up, and shows its own. Its
	// rows look like choices, and it asks nothing.
	send("/hooks", 2)
	e.until(t, "the next command's panel", func() bool { return shown("Lifecycle hooks from config and enabled plugins.") })
	e.idle(2*hdcScreenAskPoll + time.Second)
	if n := len(tt.FindAll("Shown on the terminal")); n != 2 {
		t.Fatalf("%d commands shown, want both: %s", n, strings.Join(tt.Texts(), " | "))
	}
	if !shown("100% left (12 used / 258K)") {
		t.Fatal("what the first command showed is gone")
	}
	for id, ps := range e.a.hdcSt().panes {
		if ps.screenAsk || ps.prompt.prompt != nil {
			t.Fatalf("%s: the panel is asked about", id)
		}
	}
	shot(t, tt, "hdc-codex-panels-"+name)

	// The "/" list has Codex's own commands, and says which one is Alma's.
	r := e.find(t, "Attach files")
	tt.ClickAt(r.X+200, r.Y-25)
	e.idle(200 * time.Millisecond)
	tt.Type("/re")
	e.until(t, "the list of commands", func() bool { return tt.HasText("/recap") })
	for _, want := range []string{"/review", "/resume", "/rename", "/rewind", "Alma"} {
		if !tt.HasText(want) {
			t.Errorf("%q isn't in the list: %s", want, strings.Join(tt.Texts(), " | "))
		}
	}
	e.idle(600 * time.Millisecond)
	shot(t, tt, "hdc-codex-commands-"+name)
}
