package app

import (
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// botRoomEmptyFixture is a room with no messages, its members in the roster.
func botRoomEmptyFixture(t *testing.T, paused bool) (*App, *threadState, string) {
	t.Helper()
	const thread = "th_room_empty"
	a := New()
	a.botsEnsureMaps()
	a.bots.rooms = []api.BotRoom{{
		ThreadID: thread,
		Title:    "Launch Squad",
		Mode:     "group",
		Paused:   paused,
		Members: []api.BotRoomMember{
			{BotID: "alma", Slug: "alma", Name: "Alma", Color: "#d97757", Role: "member", Enabled: true},
			{BotID: "designer", Slug: "designer", Name: "Designer", Color: "#c084fc", Role: "member", Enabled: true},
		},
	}}
	t.Cleanup(a.Close)
	ts := a.state(thread)
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: thread, Title: "Launch Squad"}}
	return a, ts, thread
}

// TestBotRoomEmptyGuide: a room with no messages says what it is, how its
// members answer, and offers a button that puts the caret in the composer
// (yetone/alma#82).
func TestBotRoomEmptyGuide(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })

	for _, dark := range []bool{false, true} {
		a, ts, _ := botRoomEmptyFixture(t, false)
		tt := botIMTester(t, a, ts, dark, true, 420)
		botIMPump(tt)

		title := i18n.T("bots.room.emptyTitle", "")
		detail := i18n.T("bots.room.emptyDetail", "")
		action := i18n.T("bots.room.emptyAction", "")
		if !tt.HasText(title) || !tt.HasText(detail) {
			t.Errorf("dark=%v: room guide missing: %q", dark, tt.Texts())
		}
		if !tt.HasText(action) {
			t.Fatalf("dark=%v: room guide has no %q button: %q", dark, action, tt.Texts())
		}
		if err := tt.Click(action); err != nil {
			t.Fatalf("dark=%v: click %q: %v", dark, action, err)
		}
		tt.Frame()
		if !a.f6.cmpReq {
			t.Errorf("dark=%v: %q did not ask the composer for focus", dark, action)
		}
	}
}

// TestBotRoomEmptyGuideScope: the guide is only for an empty room at rest —
// not once a message is there, not while a member is thinking, not in a bot
// DM, and a paused room says to resume it instead.
func TestBotRoomEmptyGuideScope(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })

	title := i18n.T("bots.room.emptyTitle", "")
	pausedTitle := i18n.T("bots.room.emptyPausedTitle", "")
	action := i18n.T("bots.room.emptyAction", "")

	a, ts, _ := botRoomEmptyFixture(t, false)
	ts.data.Messages = []api.Message{
		botIMMsgAt(t, "u1", "user", time.Date(2026, 12, 20, 15, 41, 0, 0, time.UTC),
			map[string]any{"type": "text", "text": "hello"}),
	}
	tt := botIMTester(t, a, ts, false, true, 420)
	botIMPump(tt)
	if tt.HasText(title) {
		t.Errorf("a room with a message still shows the empty guide: %q", tt.Texts())
	}

	a, ts, thread := botRoomEmptyFixture(t, false)
	a.generating[thread] = true
	t.Cleanup(func() { delete(a.generating, thread) })
	tt = botIMTester(t, a, ts, false, true, 420)
	botIMPump(tt)
	if tt.HasText(title) {
		t.Errorf("a room whose member is thinking shows the empty guide: %q", tt.Texts())
	}

	dmApp, dmTS := botIMDMFixture(t)
	tt = botIMTester(t, dmApp, dmTS, false, false, 420)
	botIMPump(tt)
	if tt.HasText(title) {
		t.Errorf("a bot DM with no messages shows the room guide: %q", tt.Texts())
	}

	a, ts, _ = botRoomEmptyFixture(t, true)
	tt = botIMTester(t, a, ts, false, true, 420)
	botIMPump(tt)
	if !tt.HasText(pausedTitle) || !tt.HasText(i18n.T("bots.room.emptyPausedDetail", "")) {
		t.Errorf("a paused empty room does not say to resume it: %q", tt.Texts())
	}
	if tt.HasText(title) || tt.HasText(action) {
		t.Errorf("a paused empty room offers the write action: %q", tt.Texts())
	}
}
