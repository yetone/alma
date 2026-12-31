package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// chat.followUpBehavior: the send key steers (default) or queues a
// running reply, ⌘↩ (steerOnce) does the other, QuickChat always steers.
func TestFollowUpBehavior(t *testing.T) {
	a, _ := liveApp()
	a.cmpInit()
	steers := func(flip bool) bool {
		a.cmp.steerOnce = flip
		defer func() { a.cmp.steerOnce = false }()
		return a.cmpFollowUpSteers()
	}
	for _, tc := range []struct {
		name         string
		tree         map[string]any
		enter, cmdCR bool
	}{
		{"unset", nil, true, false},
		{"queue", map[string]any{"chat": map[string]any{"followUpBehavior": "queue"}}, false, true},
		{"steer", map[string]any{"chat": map[string]any{"followUpBehavior": "steer"}}, true, false},
		{"junk", map[string]any{"chat": map[string]any{"followUpBehavior": 3.0}}, true, false},
	} {
		a.settingsTree = tc.tree
		if got := steers(false); got != tc.enter {
			t.Errorf("%s: Enter steers=%v, want %v", tc.name, got, tc.enter)
		}
		if got := steers(true); got != tc.cmdCR {
			t.Errorf("%s: ⌘↩ steers=%v, want %v", tc.name, got, tc.cmdCR)
		}
		// A coding agent's chat has its own (TestAgentFollowUpBehavior):
		// Steer here stopped the agent there (yetone/alma#393).
		if a.hdcInterrupts(false, true) || !a.hdcInterrupts(true, true) {
			t.Errorf("%s: the setting changed Enter in an agent's chat", tc.name)
		}
		if a.followUpSteerDefault() != tc.enter {
			t.Errorf("%s: the streaming button's label disagrees with Enter", tc.name)
		}
	}
	a.qw.quick = true
	a.settingsTree = nil
	if !steers(false) || !steers(true) {
		t.Error("QuickChat did not steer")
	}
	if settingsDefaults["chat.followUpBehavior"] != "steer" {
		t.Errorf("default %v", settingsDefaults["chat.followUpBehavior"])
	}
	if settingsDefaults["chat.agentFollowUpBehavior"] != "agent" {
		t.Errorf("agents' default %v", settingsDefaults["chat.agentFollowUpBehavior"])
	}
	found := 0
	for _, p := range settingsResetPaths["chat"] {
		if p == "chat.followUpBehavior" || p == "chat.agentFollowUpBehavior" {
			found++
		}
	}
	if found != 2 {
		t.Error("Restore defaults leaves a follow-up setting")
	}
}

// chat.agentFollowUpBehavior: Enter hands a working agent the message
// (default) or stops its turn first, ⌘Enter does the other, and nothing
// stops an idle one.
func TestAgentFollowUpBehavior(t *testing.T) {
	a, _ := liveApp()
	for _, tc := range []struct {
		name  string
		value any
		enter bool
	}{
		{"unset", nil, false},
		{"agent", "agent", false},
		{"stop", "stop", true},
		{"junk", 3.0, false},
	} {
		chat := map[string]any{}
		if tc.value != nil {
			chat["agentFollowUpBehavior"] = tc.value
		}
		a.settingsTree = map[string]any{"chat": chat}
		if a.hdcInterrupts(false, true) != tc.enter || a.hdcInterrupts(true, true) == tc.enter {
			t.Errorf("%s: Enter stops=%v, ⌘Enter stops=%v", tc.name, a.hdcInterrupts(false, true), a.hdcInterrupts(true, true))
		}
		if a.hdcInterrupts(false, false) || a.hdcInterrupts(true, false) {
			t.Errorf("%s: an idle agent was stopped", tc.name)
		}
		if !a.followUpSteerDefault() {
			t.Errorf("%s: the agent setting changed Alma's own default", tc.name)
		}
	}
}

// Exercise the composer itself: the normal send steers as on mobile,
// and Cmd/Ctrl+Enter still lets the next message wait.
func TestComposerFollowUp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pref   string
		mods   ui.Modifiers
		upload bool
		queue  bool
	}{
		{"default", "", 0, false, false},
		{"alternate", "", ui.Cmd, false, true},
		{"queue", "queue", 0, false, true},
		{"queue alternate", "queue", ui.Cmd, false, false},
		{"queue during upload", "steer", ui.Cmd, true, true},
		{"steer during upload", "queue", ui.Cmd, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ts, _ := queueApp(t)
			a.client = api.NewClient("http://127.0.0.1:1")
			if tc.pref != "" {
				a.settingsTree = map[string]any{"chat": map[string]any{"followUpBehavior": tc.pref}}
			}
			tt := ui.NewTester(a.View, 1100, 760)
			for range 3 {
				tt.Frame()
			}
			var ph *cmpAtt
			if tc.upload {
				ph = a.ux24Placeholder("t1", "notes.txt", "text/plain", 2)
			}
			tt.Type("follow up")
			tt.Frame()
			tt.Key(tc.mods, ui.KeyEnter)
			tt.Frame()
			if tc.upload {
				a.ux24Replace("t1", ph, []*cmpAtt{{name: "notes.txt", mediaType: "text/plain", dataURL: "data:text/plain,hi"}})
			}
			if tc.queue {
				if queuedTexts(a) != "follow up" || len(ts.data.Messages) != 0 {
					t.Fatalf("queued %q, sent %q", queuedTexts(a), sentTexts(ts))
				}
				return
			}
			if len(a.cmp.queue["t1"]) != 0 || sentTexts(ts) != "follow up" || !n1IsSteeringRow(&ts.data.Messages[0]) {
				t.Fatalf("expected a steer, queued %q, sent %q", queuedTexts(a), sentTexts(ts))
			}
		})
	}
}
