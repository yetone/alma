package bots

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"unicode/utf8"
)

// Regression test for gtask_eae10aa540 defect #2: task result summaries
// were cut at exactly 2000 bytes with byte slicing, which can split a
// multi-byte UTF-8 sequence. The production SQL audit (2026-12-30) found
// 2 summary rows of exactly 2000B whose tails were invalid UTF-8.

func newTruncateTestBoard(t *testing.T) (*GoalBoard, string, string) {
	t.Helper()
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	def, err := reg.EnsureDefaultBot(ctx, "")
	if err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	gb := NewGoalBoard(reg)
	roomID := "room_truncate_probe"
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'Trunc Room', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID); err != nil {
		t.Fatalf("insert chat_threads: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'Trunc Room', 'lead', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID); err != nil {
		t.Fatalf("insert bot_rooms: %v", err)
	}
	if _, err := gb.UpsertGoal(ctx, roomID, UpsertGoalInput{Title: "Truncate Probe", Objective: "exercise truncation paths", Status: "executing"}); err != nil {
		t.Fatalf("UpsertGoal: %v", err)
	}
	return gb, roomID, def.ID
}

// A >2000B CJK summary must persist as a valid-UTF-8 prefix of the input,
// never exceeding the 2000-byte cap and never splitting a rune.
func TestUpdateTaskSummaryTruncationStaysValidUTF8(t *testing.T) {
	gb, roomID, botID := newTruncateTestBoard(t)
	ctx := context.Background()
	task, err := gb.AddTask(ctx, roomID, AddGoalTaskInput{Title: "summary probe", OwnerBotID: botID})
	if err != nil {
		t.Fatalf("AddTask: %v", err)
	}
	// 800 x 3-byte runes = 2400B; byte 2000 lands inside rune #667.
	summary := strings.Repeat("设", 800)
	if len(summary) != 2400 {
		t.Fatalf("fixture size: %d", len(summary))
	}
	updated, err := gb.UpdateTask(ctx, task.ID, UpdateGoalTaskInput{ResultSummary: &summary})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if updated == nil || updated.ResultSummary == nil {
		t.Fatalf("summary not persisted")
	}
	stored := *updated.ResultSummary
	if len(stored) > 2000 {
		t.Fatalf("summary exceeds cap: %d", len(stored))
	}
	if !utf8.ValidString(stored) {
		tail := stored
		if len(tail) > 6 {
			tail = tail[len(tail)-6:]
		}
		t.Fatalf("DEFECT #2 RED: stored summary is invalid UTF-8 (len=%d, tail=%q)", len(stored), tail)
	}
	if !strings.HasPrefix(summary, stored) {
		t.Fatalf("stored summary is not a prefix of the input")
	}
	// ASCII far over the cap must still cut at exactly 2000 bytes.
	ascii := strings.Repeat("x", 2500)
	up2, err := gb.UpdateTask(ctx, task.ID, UpdateGoalTaskInput{ResultSummary: &ascii})
	if err != nil {
		t.Fatalf("UpdateTask ascii: %v", err)
	}
	if got := *up2.ResultSummary; got != ascii[:2000] {
		t.Fatalf("ascii truncation changed: len=%d", len(got))
	}
}
