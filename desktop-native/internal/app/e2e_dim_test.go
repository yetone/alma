//go:build e2e

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// dimPane is the sidebar's snapshot with Dim as the agent of pane.
func dimPane(raw, pane string) string {
	var snap map[string]any
	json.Unmarshal([]byte(raw), &snap)
	panes, _ := snap["panes"].([]any)
	for _, p := range panes {
		if m, _ := p.(map[string]any); m["pane_id"] == pane {
			m["agent"], m["agent_session"] = "dim", map[string]any{"agent": "dim", "kind": "id", "value": "s2"}
		}
	}
	b, _ := json.Marshal(snap)
	return string(b)
}

// A Dim chat in the whole window: its mark and name in the header and the
// sidebar, and what it asks (a command to run, a question) as the card over
// the composer.
func TestE2EDimChat(t *testing.T) {
	for _, screen := range []string{"zh-approve.txt", "en-ask.txt"} {
		for _, dark := range []bool{false, true} {
			scheme := map[bool]string{false: "light", true: "dark"}[dark]
			name := strings.TrimSuffix(screen, ".txt")
			t.Run(name+"-"+scheme, func(t *testing.T) {
				b, err := os.ReadFile(filepath.Join("..", "..", "..", "server-go", "internal", "herdr", "testdata", "dimscreens", screen))
				if err != nil {
					t.Fatal(err)
				}
				p := herdr.ParsePrompt(string(b))
				if p == nil {
					t.Fatal("the screen reads as no prompt")
				}
				hdcE2EFixture = func(fx *hdcFixture) {
					fx.Screens["p2"] = string(b)
					for i := range fx.Snapshot.Panes {
						if fx.Snapshot.Panes[i].PaneID == "p2" {
							fx.Snapshot.Panes[i].Status, fx.Snapshot.Panes[i].Agent = "blocked", "dim"
							fx.Snapshot.Panes[i].Session.Agent = "dim"
						}
					}
					var chat map[string]any
					json.Unmarshal(fx.Chats["p2"], &chat)
					chat["agent"] = "dim"
					chat["settings"] = map[string]any{"cwd": "/Users/me/dev/alma", "gitBranch": "main", "model": "gpt-5.5", "permissionMode": "workspace-write"}
					fx.Chats["p2"], _ = json.Marshal(chat)
				}
				hdcE2ESnapshot = func(s string) string {
					s = strings.ReplaceAll(s, `"agent_status": "idle"`, `"agent_status": "blocked"`)
					return dimPane(strings.ReplaceAll(s, `"agent_status":"idle"`, `"agent_status":"blocked"`), "p2")
				}
				t.Cleanup(func() { hdcE2EFixture, hdcE2ESnapshot = nil, nil })
				e := hdcE2ESetup(t, dark)
				e.cur = "p2"
				e.tt.Frame()
				first := p.Options[0].Label
				e.until(t, "the card's first choice "+first, func() bool { return hdcHasTextPart(e.tt.Texts(), first) })
				if !e.tt.HasText("Message Dim") {
					t.Errorf("the composer does not name Dim; texts: %q", e.tt.Texts())
				}
				e.tt.Move(640, 5)
				e.idle(900 * time.Millisecond)
				shot(t, e.tt, "dim-"+name+"-"+scheme)
			})
		}
	}
}
