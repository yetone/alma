package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/threads"
)

// A model chosen on the bot's page is the one its chat goes on with; a
// change of anything else leaves the chat's own (Discord: aike888).
func TestBotModelToChat(t *testing.T) {
	ctx := context.Background()
	s, db, sent := botChatServer(t)
	str := func(v string) *string { return &v }
	bot, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer", Model: str("openai:gpt-5")})
	if err != nil {
		t.Fatal(err)
	}
	edit := func(in bots.UpdateBotInput) {
		t.Helper()
		before, err := s.Bots.Registry.GetBot(ctx, bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		after, err := s.Bots.Registry.UpdateBot(ctx, bot.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		s.botModelToChat(ctx, before, after)
	}
	edit(bots.UpdateBotInput{Model: str("openai:gpt-5.5")}) // no chat yet
	chat, _, _, err := s.newBotChat(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	is := func(model, effort string) {
		t.Helper()
		var m, e string
		if err := db.QueryRow(`SELECT COALESCE(model, ''), COALESCE(reasoning_effort, '') FROM chat_threads WHERE id = ?`, chat).Scan(&m, &e); err != nil {
			t.Fatal(err)
		}
		if m != model || e != effort {
			t.Fatalf("the chat is on %q %q, want %q %q", m, e, model, effort)
		}
	}

	*sent = nil
	edit(bots.UpdateBotInput{Model: str("anthropic:opus")})
	is("anthropic:opus", "medium") // the effort it was made with
	if got := strings.Join(*sent, ","); got != "thread_updated "+chat {
		t.Fatal("told the clients:", got)
	}

	// Another one chosen in the chat stays while the bot's does.
	if _, err := db.Exec(`UPDATE chat_threads SET model = 'openai:mini', reasoning_effort = 'low' WHERE id = ?`, chat); err != nil {
		t.Fatal(err)
	}
	*sent = nil
	edit(bots.UpdateBotInput{Name: str("Painter"), Model: str("anthropic:opus")})
	is("openai:mini", "low")
	if len(*sent) != 0 {
		t.Fatal("told the clients:", *sent)
	}

	edit(bots.UpdateBotInput{Model: str("openai:gpt-6"), ReasoningEffort: str("high")})
	is("openai:gpt-6", "high")
}

func TestBotEffortBeforeFirstChat(t *testing.T) {
	s, db, _ := botChatServer(t)
	effort := "high"
	bot, err := s.Bots.Registry.CreateBot(t.Context(), bots.CreateBotInput{Name: "Writer", Slug: "writer", ReasoningEffort: &effort})
	if err != nil {
		t.Fatal(err)
	}
	chat, _, _, err := s.newBotChat(t.Context(), bot)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow("SELECT reasoning_effort FROM chat_threads WHERE id = ?", chat).Scan(&got); err != nil || got != effort {
		t.Fatalf("first chat effort = %q, want %q (%v)", got, effort, err)
	}
}

// Follow a human send into the member's turn, stopping before the model
// runs. A lane created before the user changed the room must follow it too.
func TestBotRoomReasoningEffort(t *testing.T) {
	for _, tc := range []struct{ name, bot, send, want string }{
		{"automatic", "", "max", "max"},
		{"bot override", "high", "max", "high"},
		{"explicit off", "off", "max", "off"},
		{"room off", "", "off", "off"},
		{"saved room", "", "", "low"},
		{"invalid", "unknown", "unknown", "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, db, _ := botChatServer(t)
			t.Setenv("ALMA_NODE_GO_STARTED_TURN", "0")
			s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
			s.Threads.LocalHub = func() bool { return true }
			s.Threads.HiddenThread = s.lanes.Has
			s.Threads.EnableControls(&threads.Controls{
				Gen: &genreg.Registry{}, DB: s.DB,
				PluginGate: func(context.Context, string) bool { return false },
			})
			s.botThreads.PersistImages = func(b []byte) ([]byte, bool) { return b, true }
			s.botThreads.Reindex = func(context.Context, *sql.DB, string) (bool, error) { return true, nil }
			s.Threads.UserSave = s.botThreads.SaveTurnUser
			h := &serverBotHost{s: s, ths: s.botThreads}
			s.Bots.Attach(h)
			mustExec(t, db, `INSERT INTO providers (id,name,type,api_key,enabled,models,available_models,created_at,updated_at)
				VALUES ('test','Test','openai','',1,'[]','[]','1','1')`)
			model := "test:gpt-5"
			b, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Writer", Slug: "writer", Model: &model, ReasoningEffort: &tc.bot})
			if err != nil {
				t.Fatal(err)
			}
			room, err := s.Bots.CreateRoom(ctx, bots.CreateRoomInput{Title: "Docs", MemberBotIDs: []string{b.ID}})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Bots.StopRoom(room.ThreadID)
			lane, err := h.CreateRoomLane(ctx, room.ThreadID, b.ID, "Writer", model)
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE chat_threads SET reasoning_effort = 'low' WHERE id = ?", room.ThreadID)
			mustExec(t, db, "UPDATE chat_threads SET reasoning_effort = 'xhigh' WHERE id = ?", lane)
			calls := make(chan []byte, 1)
			s.Threads.IdleBuild = func(_ context.Context, in threads.IdleSend) (string, func(), func(), string) {
				return "test-turn", func() { calls <- in.Frame }, nil, ""
			}
			frame, _ := json.Marshal(map[string]any{"type": "generate_response", "data": map[string]any{
				"threadId": room.ThreadID, "reasoningEffort": tc.send,
				"userMessage": map[string]any{"id": "hello", "role": "user", "parts": []any{map[string]any{"type": "text", "text": "@writer hello"}}},
			}})
			if !s.handleBotRoomSend(frame) {
				t.Fatal("room send was not handled")
			}
			select {
			case raw := <-calls:
				var req struct {
					Data struct{ ThreadID, ReasoningEffort string }
				}
				if err := json.Unmarshal(raw, &req); err != nil {
					t.Fatal(err)
				}
				if req.Data.ThreadID != lane || req.Data.ReasoningEffort != tc.want {
					t.Fatalf("member turn = %+v, want lane %s at %q", req.Data, lane, tc.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no member turn")
			}
			var stored string
			if err := db.QueryRow("SELECT reasoning_effort FROM chat_threads WHERE id = ?", lane).Scan(&stored); err != nil || stored != "xhigh" {
				t.Fatalf("the turn rewrote the lane's own effort: %q (%v)", stored, err)
			}
		})
	}
}
