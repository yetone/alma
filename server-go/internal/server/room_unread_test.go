package server

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
)

func TestRoomUnreadBotIDs(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	s := &Server{cfg: Config{DataDir: dir}, db: db}
	h := &serverBotHost{s: s}

	base := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	ts := func(sec int) string {
		return base.Add(time.Duration(sec) * time.Second).Format("2006-01-02T15:04:05.000Z")
	}
	insertMsg := func(id, threadID, role, text, meta string, sec int, parentToolCallID any) {
		t.Helper()
		msg := fmt.Sprintf(`{"role":%q,"parts":[{"type":"text","text":%q}]}`, role, text)
		if _, err := db.Exec(`
			INSERT INTO chat_messages (id, thread_id, slot_id, depth, parent_tool_call_id, message, timestamp, metadata, created_at, updated_at)
			VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?, ?)`,
			id, threadID, id, parentToolCallID, msg, ts(sec), meta, ts(sec), ts(sec)); err != nil {
			t.Fatal(err)
		}
	}

	// Legacy room without readAt returns empty so existing rooms don't falsely light up.
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('r-legacy', 'Legacy', '{"botRoom":true}', ?, ?)`, ts(0), ts(0)); err != nil {
		t.Fatal(err)
	}
	insertMsg("m0", "r-legacy", "assistant", "old reply", `{"botAuthor":{"botId":"b1","name":"Bot 1","slug":"b1"}}`, 5, nil)
	if got := h.RoomUnreadBotIDs(ctx, "r-legacy"); len(got) != 0 {
		t.Fatalf("legacy room without readAt: got %v, want empty", got)
	}

	// Room with readAt at +10s.
	readAt10 := base.Add(10 * time.Second).UnixMilli()
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('r1', 'Room', ?, ?, ?)`,
		fmt.Sprintf(`{"botRoom":true,"readAt":%d}`, readAt10), ts(0), ts(0)); err != nil {
		t.Fatal(err)
	}
	// Before and at readAt: ignored.
	insertMsg("m1", "r1", "assistant", "before read", `{"botAuthor":{"botId":"b0","name":"B0","slug":"b0"}}`, 5, nil)
	insertMsg("m2", "r1", "assistant", "at read", `{"botAuthor":{"botId":"b0","name":"B0","slug":"b0"}}`, 10, nil)
	// After readAt: b1 speaks, then b2 speaks, then b1 speaks again, plus ignored rows.
	insertMsg("m3", "r1", "assistant", "first", `{"botAuthor":{"botId":"b1","name":"B1","slug":"b1"}}`, 15, nil)
	insertMsg("m4", "r1", "assistant", "system note", `{"source":"room-system"}`, 16, nil)
	insertMsg("m5", "r1", "assistant", "subagent", `{"botAuthor":{"botId":"b9","name":"B9","slug":"b9"}}`, 17, "tc_1")
	insertMsg("m6", "r1", "assistant", "second", `{"botAuthor":{"botId":"b2","name":"B2","slug":"b2"}}`, 20, nil)
	insertMsg("m7", "r1", "assistant", "dup", `{"botAuthor":{"botId":"b3","name":"B3","slug":"b3"},"personalDuplicateOf":"m6"}`, 21, nil)
	insertMsg("m8", "r1", "assistant", "third", `{"botAuthor":{"botId":"b1","name":"B1","slug":"b1"}}`, 25, nil)

	got := h.RoomUnreadBotIDs(ctx, "r1")
	want := []string{"b1", "b2"}
	if !slices.Equal(got, want) {
		t.Fatalf("RoomUnreadBotIDs = %v, want %v", got, want)
	}

	// Owner sends a message at +30s, then only b3 replies at +35s -> stops at owner message.
	insertMsg("m9", "r1", "user", "got it", `{}`, 30, nil)
	insertMsg("m10", "r1", "assistant", "follow-up", `{"botAuthor":{"botId":"b3","name":"B3","slug":"b3"}}`, 35, nil)
	got = h.RoomUnreadBotIDs(ctx, "r1")
	want = []string{"b3"}
	if !slices.Equal(got, want) {
		t.Fatalf("after owner message: got %v, want %v", got, want)
	}

	// Advance readAt past +35s -> empty.
	readAt40 := base.Add(40 * time.Second).UnixMilli()
	if _, err := db.Exec(`UPDATE chat_threads SET metadata = ? WHERE id = 'r1'`,
		fmt.Sprintf(`{"botRoom":true,"readAt":%d}`, readAt40)); err != nil {
		t.Fatal(err)
	}
	if got := h.RoomUnreadBotIDs(ctx, "r1"); len(got) != 0 {
		t.Fatalf("after readAt advanced: got %v, want empty", got)
	}

	// Orchestrator.GetRoom hydrates Runtime.UnreadBotIDs.
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	orch.Attach(h)
	s.Bots = orch
	if err := bots.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES ('r1', 'Room', 'group', ?, ?)`, ts(0), ts(0)); err != nil {
		t.Fatal(err)
	}
	insertMsg("m11", "r1", "assistant", "fresh", `{"botAuthor":{"botId":"b2","name":"B2","slug":"b2"}}`, 45, nil)
	room, err := orch.GetRoom(ctx, "r1")
	if err != nil || room == nil {
		t.Fatalf("GetRoom: err=%v room=%v", err, room)
	}
	if !slices.Equal(room.Runtime.UnreadBotIDs, []string{"b2"}) {
		t.Fatalf("GetRoom Runtime.UnreadBotIDs = %v, want [b2]", room.Runtime.UnreadBotIDs)
	}
}
