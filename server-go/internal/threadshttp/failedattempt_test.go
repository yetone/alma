package threadshttp

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestG25FixStuckToolStates(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["u1","t--a1"]}`)
	message(t, db, "u1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	message(t, db, "t--a1", "t", "", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:02.000Z")
	exec(t, db, `UPDATE chat_messages SET message = ?, metadata = '{"model":"p:m"}' WHERE id = 't--a1'`,
		`{"id":"a1","role":"assistant","parts":[{"type":"reasoning","text":"r","state":"streaming"},{"type":"tool-bash","toolCallId":"c1","state":"input-available","input":{}},{"type":"tool-bash","toolCallId":"c2","state":"output-available","output":"x"},{"type":"text","text":"hi"}]}`)
	var reindexed []string
	svc.Reindex = func(_ context.Context, _ *sql.DB, id string) (bool, error) {
		reindexed = append(reindexed, id)
		return true, nil
	}
	row := svc.FixStuckToolStates(context.Background(), "t--a1", "Generation failed")
	if row == nil {
		t.Fatal("nothing fixed")
	}
	var msg, md string
	db.QueryRow(`SELECT message, metadata FROM chat_messages WHERE id = 't--a1'`).Scan(&msg, &md)
	want := `{"id":"a1","role":"assistant","parts":[{"type":"reasoning","text":"r","state":"done"},{"type":"tool-bash","toolCallId":"c1","state":"output-error","input":{},"errorText":"Generation failed"},{"type":"tool-bash","toolCallId":"c2","state":"output-available","output":"x"},{"type":"text","text":"hi"}]}`
	if msg != want {
		t.Fatalf("message\n got %s\nwant %s", msg, want)
	}
	if !strings.HasPrefix(md, `{"model":"p:m","_stuckStateFixed":`) {
		t.Fatalf("metadata %s", md)
	}
	if len(reindexed) != 1 || reindexed[0] != "t--a1" {
		t.Fatalf("reindexed %v", reindexed)
	}
	if m, _ := jsonx.AsObject(row.Val("metadata")); m == nil || m.Val("_stuckStateFixed") == nil {
		t.Fatalf("broadcast row %s", jsonx.Marshal(row))
	}
	if svc.FixStuckToolStates(context.Background(), "t--a1", "Generation failed") != nil {
		t.Fatal("a settled row was rewritten")
	}
	if svc.FixStuckToolStates(context.Background(), "u1", "Generation failed") != nil {
		t.Fatal("a user row was rewritten")
	}
}

func TestFixStuckToolStatesIncludesTaskID(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["u1","t--a1"]}`)
	message(t, db, "u1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	message(t, db, "t--a1", "t", "", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:02.000Z")
	exec(t, db, `UPDATE chat_messages SET message = ? WHERE id = 't--a1'`,
		`{"id":"a1","role":"assistant","parts":[`+
			`{"type":"tool-Task","toolCallId":"call_run","state":"input-available","input":{"description":"Compile"}},`+
			`{"type":"dynamic-tool","toolName":"Task","toolCallId":"call_done","state":"input-available","input":{"description":"Test"}},`+
			`{"type":"tool-Bash","toolCallId":"call_bash","state":"input-available","input":{}}`+
			`]}`)
	svc.TaskByToolCall = func(messageID, toolCallID string) (StuckTaskInfo, bool) {
		if messageID != "t--a1" {
			return StuckTaskInfo{}, false
		}
		switch toolCallID {
		case "call_run":
			return StuckTaskInfo{ID: "agent-111", Status: "running", Running: true}, true
		case "call_done":
			return StuckTaskInfo{ID: "agent-222", Status: "completed", Running: false}, true
		}
		return StuckTaskInfo{}, false
	}
	row := svc.FixStuckToolStates(context.Background(), "t--a1", "Stream timed out (a tool produced no output for 600s)")
	if row == nil {
		t.Fatal("expected updated row")
	}
	var msg string
	db.QueryRow(`SELECT message FROM chat_messages WHERE id = 't--a1'`).Scan(&msg)
	if !strings.Contains(msg, `taskId: \"agent-111\"`) || !strings.Contains(msg, `TaskOutput(task_id: \"agent-111\", block: true)`) {
		t.Fatalf("running Task part missing taskId/TaskOutput hint: %s", msg)
	}
	if !strings.Contains(msg, `taskId: \"agent-222\"`) || !strings.Contains(msg, `TaskOutput(task_id: \"agent-222\", block: false)`) {
		t.Fatalf("completed Task part missing taskId/TaskOutput hint: %s", msg)
	}
	if !strings.Contains(msg, `"toolCallId":"call_bash","state":"output-error","input":{},"errorText":"Stream timed out (a tool produced no output for 600s)"`) {
		t.Fatalf("non-Task part altered unexpectedly: %s", msg)
	}
}

func TestG25DiscardFailedAssistant(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t", "T", `{"activePath":["u1","t--a1"],"savedTails":{"t--a1":[],"x":["y"]},"k":1}`)
	message(t, db, "u1", "t", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	message(t, db, "t--a1", "t", "", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:02.000Z")
	message(t, db, "t--a0", "t", "", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:02.000Z")
	exec(t, db, `UPDATE chat_messages SET message = '{"id":"a","role":"assistant","parts":[]}' WHERE id IN ('t--a1','t--a0')`)
	ctx := context.Background()
	if svc.DiscardFailedAssistant(ctx, "t", "t--a0") != nil {
		t.Fatal("a row off the tail was discarded")
	}
	if svc.DiscardFailedAssistant(ctx, "t", "u1") != nil || svc.DiscardFailedAssistant(ctx, "other", "t--a1") != nil {
		t.Fatal("a user row or another thread's row was discarded")
	}
	row := svc.DiscardFailedAssistant(ctx, "t", "t--a1")
	if row == nil {
		t.Fatal("not discarded")
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 't--a1'`).Scan(&n)
	if n != 0 {
		t.Fatal("the row is still there")
	}
	var meta string
	db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&meta)
	if meta != `{"activePath":["u1"],"savedTails":{"x":["y"]},"k":1}` {
		t.Fatalf("metadata %s", meta)
	}
	if m, _ := jsonx.AsObject(row.Val("metadata")); m == nil || len(m.Val("activePath").([]any)) != 1 {
		t.Fatalf("thread row %s", jsonx.Marshal(row))
	}

	// Non-empty text/reasoning preamble row (retryable timeout with no tool steps) is also discarded cleanly.
	message(t, db, "t--a2", "t", "", "2026-01-01T00:00:03.000Z", "2026-01-01T00:00:03.000Z")
	exec(t, db, `UPDATE chat_messages SET message = '{"id":"a2","role":"assistant","parts":[{"type":"reasoning","text":"hmm"},{"type":"text","text":"正在生成 Excel..."}]}' WHERE id = 't--a2'`)
	exec(t, db, `UPDATE chat_threads SET metadata = '{"activePath":["u1","t--a2"],"savedTails":{}}' WHERE id = 't'`)
	if row2 := svc.DiscardFailedAssistant(ctx, "t", "t--a2"); row2 == nil {
		t.Fatal("non-empty preamble row not discarded")
	}
	db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 't--a2'`).Scan(&n)
	if n != 0 {
		t.Fatal("non-empty preamble row is still in chat_messages")
	}
}

func TestG26RollbackFailedReplacement(t *testing.T) {
	db, _, svc := setupB26(t)
	// a1 was retried: its replacement a2 (slot a1) took its place, a1's
	// tail [u2 a3] saved under a1.
	thread(t, db, "t", "T", `{"activePath":["u1","a2"],"savedTails":{"a1":["u2","a3"],"a2":[],"x":["y"]},"k":1}`)
	message(t, db, "u1", "t", "", ts, ts)
	message(t, db, "a1", "t", "", ts, ts)
	message(t, db, "a2", "t", "a1", ts, ts)
	message(t, db, "u2", "t", "", ts, ts)
	message(t, db, "a3", "t", "", ts, ts)
	message(t, db, "b", "t", "", ts, ts) // another slot
	ctx := context.Background()
	if svc.RollbackFailedReplacement(ctx, "t", "a1", "b") != nil {
		t.Fatal("a row of another slot was rolled back")
	}
	if svc.RollbackFailedReplacement(ctx, "other", "a1", "a2") != nil {
		t.Fatal("another thread's rows were rolled back")
	}
	if svc.RollbackFailedReplacement(ctx, "t", "a1", "missing") != nil {
		t.Fatal("a missing replacement was rolled back")
	}
	row := svc.RollbackFailedReplacement(ctx, "t", "a1", "a2")
	if row == nil {
		t.Fatal("not rolled back")
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 'a2'`).Scan(&n)
	if n != 0 {
		t.Fatal("the replacement is still there")
	}
	var meta string
	db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 't'`).Scan(&meta)
	if meta != `{"activePath":["u1","a1","u2","a3"],"savedTails":{"x":["y"]},"k":1}` {
		t.Fatalf("metadata %s", meta)
	}
	if m, _ := jsonx.AsObject(row.Val("metadata")); m == nil || len(m.Val("activePath").([]any)) != 4 {
		t.Fatalf("thread row %s", jsonx.Marshal(row))
	}

	// The target back on the path: nothing to roll back.
	message(t, db, "a4", "t", "a1", ts, ts)
	exec(t, db, `UPDATE chat_threads SET metadata = '{"activePath":["u1","a1","a4"]}' WHERE id = 't'`)
	if svc.RollbackFailedReplacement(ctx, "t", "a1", "a4") != nil {
		t.Fatal("rolled back with the target on the path")
	}
	// The replacement off the path (another version selected).
	exec(t, db, `UPDATE chat_threads SET metadata = '{"activePath":["u1"]}' WHERE id = 't'`)
	if svc.RollbackFailedReplacement(ctx, "t", "a1", "a4") != nil {
		t.Fatal("rolled back a replacement off the path")
	}
	db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = 'a4'`).Scan(&n)
	if n != 1 {
		t.Fatal("a refused rollback deleted the row")
	}
}

func TestFailureNoticeStampsBotAuthor(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t-bot", "贴心小秘", `{"botDm":{"botId":"bot_xiaomi","slug":"xiaomi"},"activePath":["u1"]}`)
	message(t, db, "u1", "t-bot", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	svc.ThreadBotAuthor = func(_ context.Context, threadID string) *jsonx.Object {
		if threadID != "t-bot" {
			return nil
		}
		o := jsonx.NewObject()
		o.Set("botId", "bot_xiaomi")
		o.Set("slug", "xiaomi")
		o.Set("name", "贴心小秘")
		return o
	}
	svc.Reindex = func(_ context.Context, _ *sql.DB, _ string) (bool, error) { return true, nil }
	var pushed []string
	ok := svc.FailureNotice(context.Background(), "t-bot", "genfail-123", "⚠️ Generation failed: Stream timed out — please retry.", func(_ context.Context, typ string, _ any) error {
		pushed = append(pushed, typ)
		return nil
	})
	if !ok {
		t.Fatal("FailureNotice returned false")
	}
	var rawMsg, rawMeta string
	if err := db.QueryRow(`SELECT message, metadata FROM chat_messages WHERE id = 't-bot--genfail-123'`).Scan(&rawMsg, &rawMeta); err != nil {
		t.Fatalf("query failure notice row: %v", err)
	}
	if !strings.Contains(rawMsg, "Stream timed out") {
		t.Fatalf("message missing visible text: %s", rawMsg)
	}
	if !strings.Contains(rawMeta, `"turnEndReason":"error"`) || !strings.Contains(rawMeta, `"slug":"xiaomi"`) {
		t.Fatalf("metadata missing turnEndReason or botAuthor: %s", rawMeta)
	}
	if len(pushed) != 1 || pushed[0] != "message_added" {
		t.Fatalf("pushed = %v, want [message_added]", pushed)
	}
}
