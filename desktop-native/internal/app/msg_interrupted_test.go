package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// miState is a thread that ends with m.
func miState(m api.Message) *threadState {
	return &threadState{id: "t1", data: &api.ThreadWithMessages{Messages: []api.Message{m}}}
}

func TestMsgInterruptedPersistsWithPartialReply(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })
	for _, lang := range []string{"en", "zh-CN", "ja", "ru"} {
		i18n.SetLanguage(lang)
		m := makeMsg(t, "partial", []api.Part{{Type: "text", Text: "partial reply"}}, map[string]any{"turnEndReason": "error"})
		if text := msgInterruptedText(miState(m), &m, false); text == "" || (lang == "zh-CN" && !strings.Contains(text, "回复已中断")) {
			t.Fatalf("%s: missing interruption notice: %q", lang, text)
		}
		if m.Message.Parts[0].Text != "partial reply" {
			t.Fatal("notice changed the saved answer")
		}
	}
}

func TestMsgInterruptedDoesNotLabelStopsSuccessfulOrStreamingReplies(t *testing.T) {
	for _, tc := range []struct {
		reason                   string
		stopped, streaming, user bool
	}{
		{reason: "stop"}, {reason: "length"}, {}, {reason: "error", stopped: true}, {reason: "error", streaming: true}, {reason: "error", user: true},
	} {
		m := makeMsg(t, "m", nil, map[string]any{"turnEndReason": tc.reason, "stopped": tc.stopped})
		if tc.user {
			m.Message.Role = "user"
		}
		if got := msgInterruptedText(miState(m), &m, tc.streaming); got != "" {
			t.Errorf("%+v: unwanted interruption: %s", tc, got)
		}
	}
}

// The notice says something new, or nothing: not beside the error card, not
// under a row that is itself the error, not on a reply the chat went on from.
func TestMsgInterruptedSaysItOnce(t *testing.T) {
	bad := map[string]any{"turnEndReason": "error"}
	m := makeMsg(t, "partial", nil, bad)
	if msgInterruptedText(miState(m), &m, false) == "" {
		t.Fatal("no notice on the last reply")
	}
	card := miState(m)
	card.lastError = "ACP connection closed"
	if got := msgInterruptedText(card, &m, false); got != "" {
		t.Errorf("beside the error card: %q", got)
	}
	on := miState(m)
	on.data.Messages = append(on.data.Messages, makeMsg(t, "next", nil, nil))
	if got := msgInterruptedText(on, &m, false); got != "" {
		t.Errorf("on an answered reply: %q", got)
	}
	g := makeMsg(t, "genfail-1766", nil, bad)
	if got := msgInterruptedText(miState(g), &g, false); got != "" {
		t.Errorf("under a genfail row: %q", got)
	}
}

// cutDM is a bot's own chat whose last reply ran its steps and then broke:
// reasoning and a tool call, no words.
func cutDM(t *testing.T, room bool) (*App, *threadState) {
	t.Helper()
	const id = "th_dm_cut"
	dm := id
	a := New()
	a.botsEnsureMaps()
	a.defaultModel = "p:m"
	a.socket = &api.Socket{}
	if room {
		a.bots.rooms = []api.BotRoom{{ThreadID: id, Title: "Room", Mode: "group", Members: []api.BotRoomMember{
			{BotID: "alma", Slug: "alma", Name: "Alma", Role: "member", Enabled: true}}}}
	} else {
		a.bots.bots = []api.BotProfile{{ID: "alma", Slug: "alma", Name: "Alma", DmThreadID: &dm, Enabled: true}}
	}
	t.Cleanup(a.Close)
	at := time.Date(2027, 1, 2, 4, 28, 0, 0, time.Local)
	reply := botMeta(botIMMsgAt(t, "b1", "assistant", at.Add(time.Minute),
		map[string]any{"type": "reasoning", "text": "CUT_THOUGHT"},
		map[string]any{"type": "tool-Bash", "toolCallId": "t1", "state": "output-available",
			"input": map[string]any{"command": "CUT_COMMAND"}, "output": "CUT_OUTPUT"}),
		api.Meta{Extra: map[string]json.RawMessage{"turnEndReason": json.RawMessage(`"error"`)}})
	ts := a.state(id)
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: id, Title: "Alma"}}
	ts.data.Messages = []api.Message{
		botIMMsgAt(t, "u1", "user", at, map[string]any{"type": "text", "text": "去修一下"}), reply,
	}
	return a, ts
}

// A reply of steps alone draws no bubble in the messenger stream. Cut off
// there, the turn showed nothing at all under the person's message, and an
// hour of silence looked like an hour of work (postmortem/882).
func TestBotIMSaysAReplyWasCutAfterItsSteps(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, ts := cutDM(t, false)
		if botIMVisible(&ts.data.Messages[1]) {
			t.Fatal("the fixture's reply draws a bubble: it is not the case this is about")
		}
		tt := botIMTester(t, a, ts, dark, false, 420)
		botIMPump(tt)
		botIMShot(t, tt, map[bool]string{false: "bot-dm-cut-light.png", true: "bot-dm-cut-dark.png"}[dark])
		if !tt.HasText("Reply interrupted") {
			t.Fatalf("dark=%v: nothing says the reply was cut: %q", dark, tt.Texts())
		}
		// Its step is done: going on must not do it again.
		if !tt.HasText("Continue") || tt.HasText("Retry") {
			t.Errorf("dark=%v: want Continue alone: %q", dark, tt.Texts())
		}
		if s := strings.Join(tt.Texts(), "\n"); strings.Contains(s, "CUT_") {
			t.Errorf("dark=%v: the steps reached the stream: %q", dark, s)
		}
	}
}

func TestBotIMCutNoticeGoes(t *testing.T) {
	shows := func(a *App, ts *threadState) bool {
		tt := botIMTester(t, a, ts, false, false, 420)
		botIMPump(tt)
		return tt.HasText("Reply interrupted")
	}
	a, ts := cutDM(t, false)
	a.generating[ts.id] = true
	if shows(a, ts) {
		t.Error("while the next attempt runs")
	}
	a.generating[ts.id] = false
	ts.lastError = "terminated"
	if shows(a, ts) {
		t.Error("beside the error over the composer")
	}
	ts.lastError = ""
	// Alma's hourly look finds nothing to say: the person still waits.
	quiet := time.Date(2027, 1, 2, 4, 30, 0, 0, time.Local)
	nudge := botMeta(botIMMsgAt(t, "n1", "user", quiet, map[string]any{"type": "text", "text": "[System: look around]"}),
		api.Meta{Extra: map[string]json.RawMessage{"personalNudge": json.RawMessage("true")}})
	ts.data.Messages = append(ts.data.Messages, nudge,
		botIMMsgAt(t, "s1", "assistant", quiet.Add(time.Second), map[string]any{"type": "text", "text": "(no output)"}))
	if !shows(a, ts) {
		t.Error("a silent reply after it took the notice away")
	}
	if k := a.retryTurnKind(ts.id); k != retryTurnContinue {
		t.Errorf("behind a silent reply: kind %d, want Continue", k)
	}
	ts.data.Messages = append(ts.data.Messages, botIMMsgAt(t, "b2", "assistant", time.Date(2027, 1, 2, 4, 31, 0, 0, time.Local),
		map[string]any{"type": "text", "text": "修好了"}))
	if shows(a, ts) {
		t.Error("after a reply that came through")
	}
	// A room says so too; whoever takes the floor speaks next, so no button.
	a, ts = cutDM(t, true)
	tt := botIMTester(t, a, ts, false, false, 420)
	botIMPump(tt)
	if !tt.HasText("Reply interrupted") || tt.HasText("Continue") || tt.HasText("Retry") {
		t.Errorf("room: want the notice without a button: %q", tt.Texts())
	}
}
