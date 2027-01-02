package server

import (
	"context"
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

func roomLaneEffortHost(t *testing.T) (*serverBotHost, *sql.DB, *bots.Registry) {
	t.Helper()
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	s := &Server{cfg: Config{DataDir: dir}, db: db, Bots: bots.NewOrchestrator(reg)}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }
	s.Threads.HiddenThread = s.lanes.Has
	if err := bots.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	return &serverBotHost{s: s, ths: &threadshttp.Service{DB: s.DB}}, db, reg
}

func threadEffort(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var effort sql.NullString
	if err := db.QueryRow(`SELECT "reasoning_effort" FROM "chat_threads" WHERE "id" = ?`, id).Scan(&effort); err != nil {
		t.Fatalf("thread %s: %v", id, err)
	}
	return effort.String
}

func setThreadEffort(t *testing.T, db *sql.DB, id, effort string) {
	t.Helper()
	if effort == "" {
		if _, err := db.Exec(`UPDATE "chat_threads" SET "reasoning_effort" = NULL WHERE "id" = ?`, id); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := db.Exec(`UPDATE "chat_threads" SET "reasoning_effort" = ? WHERE "id" = ?`, effort, id); err != nil {
		t.Fatal(err)
	}
}

// A new room lane takes the room thread's reasoning effort, not the
// create-thread default of medium (yetone/alma#775).
func TestRoomLaneInheritsRoomReasoningEffort(t *testing.T) {
	ctx := context.Background()
	h, db, _ := roomLaneEffortHost(t)
	room, err := h.CreateRoomThread(ctx, "DeepSeek room", "openai:gpt", "")
	if err != nil {
		t.Fatal(err)
	}
	setThreadEffort(t, db, room, "xhigh")
	lane, err := h.CreateRoomLane(ctx, room, "alma", "Room lane · Alma · DeepSeek room", "openai:gpt")
	if err != nil {
		t.Fatal(err)
	}
	if got := threadEffort(t, db, lane); got != "xhigh" {
		t.Fatalf("new lane effort = %q, want room effort xhigh", got)
	}
}

// Changing the room's reasoning effort reaches an existing lane on the
// next bot turn, so a model that rejects medium can run after the owner
// raises the room (yetone/alma#775).
func TestRoomLaneTurnUsesUpdatedRoomReasoningEffort(t *testing.T) {
	ctx := context.Background()
	h, db, _ := roomLaneEffortHost(t)
	room, err := h.CreateRoomThread(ctx, "DeepSeek room", "openai:gpt", "")
	if err != nil {
		t.Fatal(err)
	}
	lane, err := h.CreateRoomLane(ctx, room, "alma", "Room lane · Alma · DeepSeek room", "openai:gpt")
	if err != nil {
		t.Fatal(err)
	}
	if got := threadEffort(t, db, lane); got != "medium" {
		t.Fatalf("lane created with room default: effort = %q, want medium", got)
	}
	setThreadEffort(t, db, room, "high")
	_ = h.StartBotTurn(ctx, bots.StartBotTurnOpts{
		ThreadID: lane, Model: "openai:gpt", BotID: "alma", RoomThreadID: room,
		Source: "bot-room", UserText: "[Room]",
	})
	if got := threadEffort(t, db, lane); got != "high" {
		t.Fatalf("lane effort after room change and next turn = %q, want high", got)
	}
	if got := threadEffort(t, db, room); got != "high" {
		t.Fatalf("room effort = %q, want high", got)
	}
}

// When the room has no reasoning effort of its own, a lane keeps the
// create-thread default. A bot's own effort stays on that bot's chat and
// does not override the room (yetone/alma#775).
func TestRoomLaneKeepsDefaultWhenRoomEffortUnset(t *testing.T) {
	ctx := context.Background()
	h, db, reg := roomLaneEffortHost(t)
	effort := "high"
	bot, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Designer", Slug: "designer", ReasoningEffort: &effort})
	if err != nil {
		t.Fatal(err)
	}
	room, err := h.CreateRoomThread(ctx, "Unset effort room", "openai:gpt", "")
	if err != nil {
		t.Fatal(err)
	}
	setThreadEffort(t, db, room, "")
	lane, err := h.CreateRoomLane(ctx, room, bot.ID, "Room lane · Designer · Unset effort room", "openai:gpt")
	if err != nil {
		t.Fatal(err)
	}
	if got := threadEffort(t, db, lane); got != "medium" {
		t.Fatalf("lane effort with room unset = %q, want default medium", got)
	}
	_ = h.StartBotTurn(ctx, bots.StartBotTurnOpts{
		ThreadID: lane, Model: "openai:gpt", BotID: bot.ID, RoomThreadID: room,
		Source: "bot-room", UserText: "[Room]",
	})
	if got := threadEffort(t, db, lane); got != "medium" {
		t.Fatalf("lane effort after turn with room unset = %q, want default medium", got)
	}
}
