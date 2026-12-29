package acpsession

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestManagerBotIdentityIsFreshAndReleasedPerPrompt(t *testing.T) {
	r := newRig(t)
	s := r.session("lane")
	issued, released := 0, 0
	r.m.d.BotTurnEnv = func(_ context.Context, threadID string) (map[string]string, func()) {
		if threadID != "lane" {
			t.Fatalf("identity requested for %q", threadID)
		}
		issued++
		return map[string]string{"ALMA_BOT_ID": "review-host", "ALMA_ROOM_ID": "room", "ALMA_TURN_TOKEN": fmt.Sprintf("token-%d", issued)}, func() { released++ }
	}
	for n := 1; n <= 2; n++ {
		r.ctxTurn = [2]string{"lane", fmt.Sprintf("message-%d", n)}
		_, err := r.m.Prompt(context.Background(), s, "session", func() (any, error) {
			st := r.writes[s.TurnFile][len(r.writes[s.TurnFile])-1]
			if st.BotID != "review-host" || st.RoomThreadID != "room" || st.TurnToken != fmt.Sprintf("token-%d", n) || st.MessageID != r.ctxTurn[1] {
				t.Fatal("prompt did not receive its current identity")
			}
			if released != n-1 {
				t.Fatal("identity revoked before prompt settled")
			}
			return nil, errors.New("agent failed")
		})
		if err == nil || issued != n || released != n {
			t.Fatalf("lifecycle: err=%v issued=%d released=%d", err, issued, released)
		}
		if st := r.writes[s.TurnFile][len(r.writes[s.TurnFile])-1]; st != (TurnState{ThreadID: "lane"}) {
			t.Fatal("settled turn retained its identity")
		}
	}
	for _, key := range []string{"ALMA_BOT_ID", "ALMA_ROOM_ID", "ALMA_TURN_TOKEN"} {
		if r.spawns[0].Env[key] != "" {
			t.Fatalf("long-lived process received %s", key)
		}
	}
}

func TestManagerDoesNotIssueBotIdentityWithoutMatchingTurn(t *testing.T) {
	for _, turn := range [][2]string{{"other", "message"}, {"lane", ""}, {"", "message"}, {"", ""}} {
		t.Run(fmt.Sprintf("thread=%s,message=%s", turn[0], turn[1]), func(t *testing.T) {
			r := newRig(t)
			s := r.session("lane")
			r.ctxTurn = turn
			r.m.d.BotTurnEnv = func(context.Context, string) (map[string]string, func()) {
				t.Fatal("issued authority without a matching active turn")
				return nil, nil
			}
			r.m.Prompt(context.Background(), s, "session", func() (any, error) { return nil, nil })
		})
	}
}

func TestManagerCancelledPromptClearsAndRevokesBotIdentity(t *testing.T) {
	r := newRig(t)
	s := r.session("lane")
	r.ctxTurn = [2]string{"lane", "message"}
	released := false
	r.m.d.BotTurnEnv = func(context.Context, string) (map[string]string, func()) {
		return map[string]string{"ALMA_BOT_ID": "review-host", "ALMA_TURN_TOKEN": "token"}, func() { released = true }
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := r.m.Prompt(ctx, s, "session", func() (any, error) {
		cancel()
		return nil, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) || !released {
		t.Fatal("cancelled prompt did not release its authority")
	}
	if st := r.writes[s.TurnFile][len(r.writes[s.TurnFile])-1]; st != (TurnState{ThreadID: "lane"}) {
		t.Fatal("cancelled prompt retained its identity")
	}
}
