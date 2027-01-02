package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestBotIMTypingBubbleStages verifies the real-signal lifecycle of the
// trailing typing bubble in a bot DM: thinking -> tool step -> first visible
// text delta (disappears) -> stopped/error (disappears), plus accessibility
// label and Reduce Motion.
func TestBotIMTypingBubbleStages(t *testing.T) {
	at := time.Date(2026, 12, 25, 6, 30, 0, 0, time.UTC)
	a, ts := botIMDMFixture(t,
		botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "帮我看下状态"}),
	)
	a.botsEnsureMaps()
	a.generating[ts.id] = true
	a.bots.speaking[ts.id] = &api.BotAuthorMeta{BotID: "designer", Slug: "designer", Name: "Designer"}
	t.Cleanup(func() {
		delete(a.generating, ts.id)
		delete(a.bots.speaking, ts.id)
	})

	tt := botIMTester(t, a, ts, false, false, 420)
	tt.SetAccessibility(true)

	// Stage 1: generating with no assistant reply yet -> typing bubble shows "Thinking…".
	botIMPump(tt)
	wantThinking := i18n.T("bots.typingThinking", "Thinking…")
	if !tt.HasText(wantThinking) {
		t.Fatalf("stage thinking: typing bubble missing %q: %q", wantThinking, tt.Texts())
	}
	wantA11y := i18n.T("bots.typingA11y", "Bot is replying")
	if _, ok := tt.Find(wantA11y); !ok {
		t.Fatalf("stage thinking: missing accessibility label %q", wantA11y)
	}

	// Stage 2: assistant message has reasoning + running tool call (no text yet)
	// -> typing bubble stays visible and displays the live tool step.
	ts.data.Messages = append(ts.data.Messages, botIMMsgAt(t, "a1", "assistant", at.Add(2*time.Second),
		map[string]any{"type": "reasoning", "text": "thinking privately"},
		map[string]any{"type": "tool-Bash", "toolCallId": "tc1", "state": "input-available",
			"input": map[string]any{"command": "git status"}},
	))
	botIMPump(tt)
	wantStep := a.botTypingStep(ts)
	if wantStep == "" {
		t.Fatal("stage tool: expected non-empty botTypingStep")
	}
	if !tt.HasText(wantStep) {
		t.Fatalf("stage tool: typing bubble missing step %q: %q", wantStep, tt.Texts())
	}

	// Stage 3: first visible text delta arrives -> typing bubble disappears,
	// streaming assistant bubble takes over.
	ts.data.Messages[1].Message.Parts = append(ts.data.Messages[1].Message.Parts, api.Part{
		Type:  "text",
		Text:  "工作区很干净。",
		State: "streaming",
	})
	botIMPump(tt)
	if tt.HasText(wantThinking) || tt.HasText(wantStep) {
		t.Fatalf("stage replying: typing bubble should disappear on first text delta: %q", tt.Texts())
	}
	if !tt.HasText("工作区很干净。") {
		t.Fatalf("stage replying: streamed reply missing: %q", tt.Texts())
	}

	// Stage 4: back to no-text generating, then stopped/errored -> disappears.
	ts.data.Messages = ts.data.Messages[:1]
	botIMPump(tt)
	if !tt.HasText(wantThinking) {
		t.Fatalf("stage re-thinking: typing bubble missing %q: %q", wantThinking, tt.Texts())
	}
	a.generating[ts.id] = false
	botIMPump(tt)
	if tt.HasText(wantThinking) {
		t.Fatalf("stage stopped: typing bubble should disappear when generating=false: %q", tt.Texts())
	}
}

// TestBotDefaultDMFallbackShowsThinking verifies that the default bot (Alma)
// DM, whose server thread_generating omits botAuthor, still shows both the
// composer capsule and the stream's typing bubble via botDMFor fallback.
func TestBotDefaultDMFallbackShowsThinking(t *testing.T) {
	at := time.Date(2026, 12, 25, 6, 35, 0, 0, time.UTC)
	a := New()
	t.Cleanup(a.Close)
	a.botsEnsureMaps()
	dmThread := "th_alma_default_dm"
	a.bots.bots = []api.BotProfile{{
		ID:         "alma",
		Slug:       "alma",
		Name:       "Alma",
		Color:      "#d97757",
		IsDefault:  true,
		DmThreadID: ptr(dmThread),
	}}
	ts := &threadState{
		id: dmThread,
		data: &api.ThreadWithMessages{
			Thread:   api.Thread{ID: dmThread, Title: "Alma"},
			Messages: []api.Message{botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "hello"})},
		},
	}
	a.generating[dmThread] = true
	// Deliberately leave a.bots.speaking[dmThread] unset (mirrors server's nil botAuthor).
	t.Cleanup(func() { delete(a.generating, dmThread) })

	tt := botIMTester(t, a, ts, false, false, 420)
	botIMPump(tt)

	if want := i18n.T("bots.thinking", "", "name", "Alma"); !tt.HasText(want) {
		t.Fatalf("default DM capsule missing %q: %q", want, tt.Texts())
	}
	if want := i18n.T("bots.typingThinking", "Thinking…"); !tt.HasText(want) {
		t.Fatalf("default DM typing bubble missing %q: %q", want, tt.Texts())
	}
}

// TestBotIMTypingBubbleRoomAndReduceMotion checks multi-bot room typing bubble
// text and verifies Reduce Motion renders cleanly with static dots.
func TestBotIMTypingBubbleRoomAndReduceMotion(t *testing.T) {
	a, ts, _, roomID := botRoomFixture(t)
	// Restrict to two thinking bots to verify the merged multi-bot label.
	a.bots.thinking[roomID] = []string{"designer", "alma"}
	tt := botIMTester(t, a, ts, false, false, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	botIMPump(tt)

	wantTwo := i18n.T("bots.thinkingTwo", "", "a", "Designer", "b", "Alma")
	if n := len(tt.FindAll(wantTwo)); n < 2 {
		// Both the typing bubble in the stream and the composer capsule carry it.
		t.Fatalf("expected %q in both typing bubble and capsule, got %d occurrences: %q", wantTwo, n, tt.Texts())
	}

	// Single room thinker shows "Thinking…" in the bubble with the bot's avatar.
	a.bots.thinking[roomID] = []string{"designer"}
	botIMPump(tt)
	wantThinking := i18n.T("bots.typingThinking", "Thinking…")
	if !tt.HasText(wantThinking) {
		t.Fatalf("single room thinker missing %q: %q", wantThinking, tt.Texts())
	}

	// Verify dark theme under Reduce Motion as well.
	p := theme.Dark()
	dt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Grow(1).Background(p.Background).Children(func() {
			a.botIMChat(c, p, ts)
		})
	}, 760, 420)
	dt.SetDark(true)
	dt.SetPreferences(ui.Preferences{ReduceMotion: true})
	botIMPump(dt)
	if !dt.HasText(wantThinking) {
		t.Fatalf("dark ReduceMotion room typing bubble missing %q: %q", wantThinking, dt.Texts())
	}
}
