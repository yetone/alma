package app

import (
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdcLastUserTimeFallsBackToServerTurnStartedAt(t *testing.T) {
	serverStart := time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC)
	loadedUser := serverStart.Add(30 * time.Minute)
	queuedTime := serverStart.Add(15 * time.Minute)

	// Tail page with only assistant/tool steps and a queued mid-turn prompt
	// falls back to the server-provided turn start instead of returning zero.
	tailOnly := []herdr.ChatItem{
		{ID: "t1", Kind: herdr.KindTool, Time: serverStart.Add(10 * time.Minute)},
		{ID: "q1", Kind: herdr.KindUser, Queued: true, Time: queuedTime},
		{ID: "a1", Kind: herdr.KindAssistant, Time: serverStart.Add(20 * time.Minute)},
	}
	if got := hdcLastUserTime(tailOnly, serverStart); !got.Equal(serverStart) {
		t.Fatalf("tail-only hdcLastUserTime = %v, want %v", got, serverStart)
	}

	// Once a non-queued user item is present in the loaded items, its time wins.
	withUser := append(tailOnly, herdr.ChatItem{ID: "u2", Kind: herdr.KindUser, Time: loadedUser})
	if got := hdcLastUserTime(withUser, serverStart); !got.Equal(loadedUser) {
		t.Fatalf("with loaded user hdcLastUserTime = %v, want %v", got, loadedUser)
	}

	// A loaded non-queued user item without a timestamp must not fall back to an
	// older turn's server timestamp.
	withTimelessUser := append(tailOnly, herdr.ChatItem{ID: "u3", Kind: herdr.KindUser})
	if got := hdcLastUserTime(withTimelessUser, serverStart); !got.IsZero() {
		t.Fatalf("timeless loaded user hdcLastUserTime = %v, want zero", got)
	}

	// Sending a new prompt from rest still supersedes the server fallback.
	var send hdcSendMotion
	justSent := serverStart.Add(40 * time.Minute)
	st := herdr.ChatState{
		TurnStartedAt: serverStart,
		Sending:       []herdr.ChatItem{{ID: "sending:1", Kind: herdr.KindUser, Time: justSent}},
	}
	send.note(&st, false, justSent)
	if got := send.asked(&st, hdcLastUserTime(tailOnly, st.TurnStartedAt)); !got.Equal(justSent) {
		t.Fatalf("send.asked with new prompt = %v, want %v", got, justSent)
	}
}
