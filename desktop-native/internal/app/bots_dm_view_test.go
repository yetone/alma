package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ui.botDMChatView: a bot's DM draws in the chat list — tool steps and all —
// instead of the bubbles, a room keeps the bubbles, and the bot row's menu
// goes there and back (Discord: Taichi94).
func TestBotDMChatView(t *testing.T) {
	if !slices.Contains(settingsResetPaths["ui"], botDMChatViewPath) {
		t.Fatalf("%q missing from settingsResetPaths[ui]", botDMChatViewPath)
	}
	at := time.Date(2026, 12, 23, 5, 1, 0, 0, time.UTC)
	for _, dark := range []bool{false, true} {
		a, ts := botIMDMFixture(t,
			botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "which layout reads best?"}),
			botIMMsgAt(t, "b1", "assistant", at.Add(time.Minute),
				map[string]any{"type": "tool-Bash", "toolCallId": "t1", "state": "output-available",
					"input": map[string]any{"command": "ls layouts"}, "output": "a b c"},
				map[string]any{"type": "text", "text": "Three layouts, the second one reads best."}),
		)
		a.settingsTree = map[string]any{"ui": map[string]any{"chatWidth": "wide"}}
		a.current = ts.id
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Grow(1).Background(p.Background).Children(func() { a.chatOrBotIM(c, p, ts) })
		}, 760, 420)
		tt.SetScale(2)
		tt.SetDark(dark)
		botIMPump(tt)
		reply := "Three layouts, the second one reads best."
		if !tt.HasText(reply) || a.bots.imW[ts.id] == 0 {
			t.Fatalf("dark=%v: the DM did not open as bubbles: %q", dark, tt.Texts())
		}
		if l, _ := a.botDMViewLabel(); l != i18n.T("bots.sidebar.viewChat", "") {
			t.Fatalf("menu offers %q", l)
		}
		assistant := &ts.data.Messages[1]
		if !a.botIMRegenerates(ts.id, assistant) {
			t.Fatal("a bubble DM's reply takes Regenerate in its menu")
		}
		name := map[bool]string{false: "light", true: "dark"}[dark]
		botIMShot(t, tt, "bot-dm-view-bubbles-"+name+".png")

		a.botDMSetChatView(true)
		delete(a.bots.imW, ts.id)
		botIMPump(tt)
		if a.botIMThread(ts.id) || a.bots.imW[ts.id] != 0 {
			t.Fatalf("dark=%v: the DM still draws bubbles", dark)
		}
		if !tt.HasText(reply) {
			t.Fatalf("dark=%v: the reply is missing in the chat view: %q", dark, tt.Texts())
		}
		if a.botIMRegenerates(ts.id, assistant) {
			t.Fatal("the chat view's toolbar has Regenerate; the menu repeats it")
		}
		if got := a.settingsTree["ui"].(map[string]any)["chatWidth"]; got != "wide" {
			t.Fatalf("the switch lost another UI setting: %v", got)
		}
		if l, _ := a.botDMViewLabel(); l != i18n.T("bots.sidebar.viewBubbles", "") {
			t.Fatalf("menu offers %q", l)
		}
		botIMShot(t, tt, "bot-dm-view-chat-"+name+".png")

		a.botDMSetChatView(false)
		botIMPump(tt)
		if !a.botIMThread(ts.id) || a.bots.imW[ts.id] == 0 {
			t.Fatalf("dark=%v: the DM did not go back to bubbles", dark)
		}
	}

	a, ts, _, room := botRoomFixture(t)
	a.settingsTree = map[string]any{"ui": map[string]any{botDMChatViewKey: true}}
	if !a.botIMThread(room) || a.botIMThread(ts.id+"-other") {
		t.Fatal("a room keeps the bubbles, an ordinary chat never has them")
	}
}

// TestBotDMMainConversationChatView: the default bot's DM is the main
// conversation — the thread the sidebar's Alma card opens — and always draws
// in the chat list, with its reasoning folds, tool steps and the message rail,
// whatever ui.botDMChatView says (issue #321). The other bots' DMs still
// follow the setting.
func TestBotDMMainConversationChatView(t *testing.T) {
	at := time.Date(2026, 12, 26, 5, 1, 0, 0, time.UTC)
	mainDM := "th_main_conv"
	reply := "Three layouts, the second one reads best."
	for _, dark := range []bool{false, true} {
		a := New()
		a.botsEnsureMaps()
		a.bots.bots = []api.BotProfile{{ID: "alma", Slug: "alma", Name: "Alma", Color: "#d97757",
			DmThreadID: &mainDM, Enabled: true, IsDefault: true}}
		a.settingsTree = map[string]any{"ui": map[string]any{}}
		t.Cleanup(a.Close)
		ts := a.state(mainDM)
		ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: mainDM, Title: "Alma"}, Messages: []api.Message{
			botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "which layout reads best?"}),
			botIMMsgAt(t, "b1", "assistant", at.Add(time.Minute),
				map[string]any{"type": "tool-Bash", "toolCallId": "t1", "state": "output-available",
					"input": map[string]any{"command": "ls layouts"}, "output": "a b c"},
				map[string]any{"type": "text", "text": reply}),
		}}
		a.current = ts.id
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		for _, chatView := range []bool{false, true} {
			a.botDMSetChatView(chatView)
			if a.botIMThread(ts.id) {
				t.Fatalf("dark=%v chatView=%v: the default bot's DM reads as an IM thread", dark, chatView)
			}
			delete(a.bots.imW, ts.id)
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Grow(1).Background(p.Background).Children(func() { a.chatOrBotIM(c, p, ts) })
			}, 760, 420)
			tt.SetScale(2)
			tt.SetDark(dark)
			botIMPump(tt)
			if a.bots.imW[ts.id] != 0 {
				t.Fatalf("dark=%v chatView=%v: the default bot's DM drew the bubble stream", dark, chatView)
			}
			if !tt.HasText(reply) {
				t.Fatalf("dark=%v chatView=%v: the reply is missing in the chat view: %q", dark, chatView, tt.Texts())
			}
		}
	}

	// A non-default bot's DM still follows the setting.
	a := New()
	a.botsEnsureMaps()
	a.bots.bots = []api.BotProfile{{ID: "designer", Slug: "designer", Name: "Designer", Color: "#c084fc",
		DmThreadID: &mainDM, Enabled: true}}
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	t.Cleanup(a.Close)
	ts := a.state(mainDM)
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: mainDM, Title: "Designer"}, Messages: []api.Message{
		botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "hi"}),
	}}
	a.current = ts.id
	a.botDMSetChatView(false)
	if !a.botIMThread(ts.id) {
		t.Fatal("a non-default bot's DM still reads as bubbles when DMs are bubbles")
	}
	a.botDMSetChatView(true)
	if a.botIMThread(ts.id) {
		t.Fatal("a non-default bot's DM switches to the chat view with the setting")
	}
}
