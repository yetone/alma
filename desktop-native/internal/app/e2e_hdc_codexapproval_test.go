//go:build e2e

package app

// Codex's approval card asked "-20", the last row of the command it wanted
// to run, with the rest in grey under it (GitHub: #1183). It asks Codex's
// question, then shows the reason and the whole command.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestE2EHdcCodexApproval(t *testing.T) {
	for _, name := range []string{"light", "dark"} {
		t.Run(name, func(t *testing.T) { testE2EHdcCodexApproval(t, name == "dark", name) })
	}
}

func testE2EHdcCodexApproval(t *testing.T, dark bool, name string) {
	var screen atomic.Value
	show := func(name string) {
		b, err := os.ReadFile(filepath.Join("..", "herdr", "testdata", "codex-screens", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		screen.Store(string(b))
	}
	show("approve-run")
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
				fx.Snapshot.Panes[i].Status = "blocked"
			}
		}
		fx.Chats["p2"] = json.RawMessage(`{"page":{"start":0,"end":2,"items":[{"id":"u1","kind":"user","text":"The server build is broken, can you look?","time":"2027-01-02T06:00:00Z"},{"id":"a1","kind":"assistant","text":"Old files in build are in the way. I will rebuild it from a clean folder.","time":"2027-01-02T06:00:05Z"}]},"queued":[],"settings":{"cwd":"/Users/me/alma"},"home":"/Users/me"}`)
	}
	keys := make(chan string, 16)
	hdcE2ERPC = func(method string, params map[string]any) {
		if method == "pane.send_keys" {
			keys <- fmt.Sprint(params["keys"])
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
	run := "rm -rf build && pnpm build:server 2>&1 | tail -20"
	e.until(t, "the question with its reason and command", func() bool {
		return tt.HasText("Would you like to run the following command?") && tt.HasText(run) &&
			tt.HasText("Do you want to rebuild the server from a clean folder?")
	})
	for _, s := range tt.Texts() {
		if s == "Command" || s == "-20" {
			t.Fatalf("a heading, or a piece of the command, besides them: %q", s)
		}
	}
	tt.Move(640, 5)
	e.idle(900 * time.Millisecond)
	shot(t, tt, "hdc-codex-approval-"+name)
	for _, s := range []struct{ screen, text string }{
		{"approve-long", "Install the helper script this project needs, since the sandbox has no network access and cannot write to /usr/local"},
		{"approve-heredoc", "Print a small JSON value to check that Python works outside the sandbox"},
		{"approve-edit-narrow", "Would you like to make the following edits?"},
	} {
		show(s.screen)
		e.until(t, s.screen, func() bool { return tt.HasText(s.text) })
		e.idle(600 * time.Millisecond)
		shot(t, tt, "hdc-codex-"+s.screen+"-"+name)
	}
	tt.Click("Yes, proceed (y)")
	e.until(t, "the answer", func() bool { return len(keys) > 0 })
	if got := <-keys; got != "[enter]" {
		t.Fatalf("sent %s", got)
	}
}
