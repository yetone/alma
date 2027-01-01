package turns

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/msgtree"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func botDMTestDB(t *testing.T, threadID, metadata string) *sql.DB {
	t.Helper()
	db := routetest.DB(t, `
CREATE TABLE chat_threads (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	is_generating INTEGER DEFAULT 0,
	metadata TEXT DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE chat_messages (
	id TEXT PRIMARY KEY,
	thread_id TEXT NOT NULL,
	parent_id TEXT,
	slot_id TEXT,
	depth INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL,
	timestamp TEXT NOT NULL,
	metadata TEXT DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	parent_tool_call_id TEXT
);`)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, is_generating, metadata, created_at, updated_at) VALUES (?, '贴心小秘', 1, ?, '2026-12-27T12:37:00.000Z', '2026-12-27T12:37:00.000Z')`, threadID, metadata); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, parent_id, slot_id, depth, message, timestamp, metadata, created_at, updated_at) VALUES (?, ?, NULL, ?, 0, '{"id":"u1","role":"user","parts":[{"type":"text","text":"看看佛学资料"}]}', '2026-12-27T12:37:08.000Z', '{}', '2026-12-27T12:37:08.000Z', '2026-12-27T12:37:08.000Z')`, threadID+"--u1", threadID, threadID+"--u1"); err != nil {
		t.Fatal(err)
	}
	return db
}

func wireRealFailureNotice(t *testing.T, db *sql.DB, th *recThreads, tr *turn) {
	t.Helper()
	tr.r.FailureNotice = func(ctx context.Context, threadID, uiID string, text any) bool {
		id := threadID + "--" + uiID
		part := jsonx.NewObject()
		part.Set("type", "text")
		part.Set("text", text)
		msg := jsonx.NewObject()
		msg.Set("id", uiID)
		msg.Set("role", "assistant")
		msg.Set("parts", []any{part})
		meta := jsonx.NewObject()
		meta.Set("turnEndReason", "error")
		if err := msgtree.Insert(ctx, db, msgtree.Request{
			ThreadID: threadID,
			Row: msgtree.Row{
				ID:       id,
				Message:  jsonx.MarshalString(msg),
				Metadata: jsonx.MarshalString(meta),
				SlotID:   id,
			},
			AppendToActivePath: true,
			ParentFromPath:     true,
			Role:               "assistant",
		}); err != nil {
			t.Errorf("msgtree.Insert failure notice: %v", err)
			return false
		}
		_ = th.Broadcast(ctx, "message_added", json.RawMessage(`{"id":"`+id+`"}`), nil)
		return true
	}
}

// TestBotDMTimeoutGiveUpPersistsVisibleFailureNoticeAndRecoversNextTurn covers
// the regression where a bot DM (@xiaomi) hit STREAM_INACTIVITY_TIMEOUT during
// tool execution and ended with no visible text bubble, and verifies that a
// subsequent user message can append cleanly and start a new turn.
func TestBotDMTimeoutGiveUpPersistsVisibleFailureNoticeAndRecoversNextTurn(t *testing.T) {
	ctx := context.Background()
	db := botDMTestDB(t, "botdm-1", `{"botDm":{"botId":"bot_xiaomi","slug":"xiaomi"},"activePath":["botdm-1--u1"]}`)

	tr := nodeLessTurn(t, db, t.TempDir())
	tr.p.ThreadID = "botdm-1"
	tr.p.ProviderID = "antigravity-acp"
	tr.p.ModelID = "gemini-4-neon"
	tr.p.GoEntered = &nodebridge.TurnEnteredFacts{Model: "antigravity-acp:gemini-4-neon", Source: "app", HasSource: true}
	th := &recThreads{}
	tr.r.Threads = th
	reg := &genreg.Registry{}
	reg.NodeSetGen("botdm-1", 11)
	if !reg.GoOwnGen("botdm-1", tr.p.TurnID, 11) {
		t.Fatal("setup gen")
	}
	tr.r.GenEntry = func(threadID string) (string, string, bool) {
		e, ok := reg.Get(threadID)
		return e.Owner, e.TurnID, ok
	}
	tr.r.FixStuck = func(context.Context, string, string) *jsonx.Object { return nil }
	tr.r.DiscardFailed = func(context.Context, string, string) *jsonx.Object { return nil }
	tr.r.LocalRetry = func(context.Context, string, nodebridge.TurnRetryState) (*nodebridge.TurnPrepareResponse, string) {
		return nil, "no next"
	}
	tr.r.RetakeGen = func(threadID, oldTurn, newTurn string) bool { return reg.Retake(threadID, oldTurn, newTurn) }
	wireRealFailureNotice(t, db, th, tr)

	// Exhaust retry budget on STREAM_INACTIVITY_TIMEOUT during a tool call.
	tr.retryState = nodebridge.TurnRetryState{Attempt: 5, Failures: 5}
	duringTool := true
	ms := 600000.0
	resp, err := (localBridge{tr}).TurnFinish(ctx, nodebridge.TurnFinishRequest{
		Error: &nodebridge.TurnError{
			Name:        "StreamInactivityTimeoutError",
			Message:     "STREAM_INACTIVITY_TIMEOUT",
			ThresholdMs: &ms,
			DuringTool:  &duringTool,
			Reason:      "Tool execution produced no output for 600000ms",
		},
	})
	if err != nil {
		t.Fatalf("TurnFinish: %v", err)
	}
	if resp.EndState == "" || len(resp.GenerationError) == 0 {
		t.Fatalf("expected terminal end state and generation_error, got %+v", resp)
	}
	tr.writeEndState(resp)

	// 1. Thread is no longer generating.
	var isGen int
	var threadMeta string
	if err := db.QueryRow(`SELECT is_generating, metadata FROM chat_threads WHERE id = 'botdm-1'`).Scan(&isGen, &threadMeta); err != nil {
		t.Fatal(err)
	}
	if isGen != 0 {
		t.Fatalf("is_generating = %d, want 0", isGen)
	}

	// 2. A visible failure notice assistant row was persisted and appended to activePath.
	var noticeID, noticeMsg, noticeMeta string
	if err := db.QueryRow(`SELECT id, message, metadata FROM chat_messages WHERE thread_id = 'botdm-1' AND id LIKE 'botdm-1--genfail-%'`).Scan(&noticeID, &noticeMsg, &noticeMeta); err != nil {
		t.Fatalf("expected persisted genfail- notice row: %v", err)
	}
	if !strings.Contains(noticeMsg, "⚠️ Generation failed:") || !strings.Contains(noticeMsg, "please retry.") {
		t.Fatalf("failure notice missing visible error/retry text: %s", noticeMsg)
	}
	if !strings.Contains(noticeMeta, `"turnEndReason":"error"`) {
		t.Fatalf("failure notice metadata missing turnEndReason:error: %s", noticeMeta)
	}
	if !strings.Contains(threadMeta, noticeID) {
		t.Fatalf("activePath does not include %s: %s", noticeID, threadMeta)
	}
	if !strings.Contains(th.types(), "generation_error") || !strings.Contains(th.types(), "message_added") {
		t.Fatalf("broadcasts = %q, want generation_error and message_added", th.types())
	}

	// 3. A follow-up user message appends cleanly after the failure notice so a new turn can proceed.
	if err := msgtree.Insert(ctx, db, msgtree.Request{
		ThreadID: "botdm-1",
		Row: msgtree.Row{
			ID:       "botdm-1--u2",
			Message:  `{"id":"u2","role":"user","parts":[{"type":"text","text":"为啥不回我了"}]}`,
			Metadata: `{}`,
			SlotID:   "botdm-1--u2",
		},
		AppendToActivePath: true,
		ParentFromPath:     true,
		Role:               "user",
	}); err != nil {
		t.Fatalf("follow-up user insert failed: %v", err)
	}
	var parentID string
	if err := db.QueryRow(`SELECT parent_id FROM chat_messages WHERE id = 'botdm-1--u2'`).Scan(&parentID); err != nil {
		t.Fatal(err)
	}
	if parentID != noticeID {
		t.Fatalf("follow-up user parent_id = %q, want %q", parentID, noticeID)
	}
}

type endStateFakeBridge struct{ *fakeBridge }

func (endStateFakeBridge) TurnEndState(_ context.Context, _ nodebridge.TurnEndStateRequest) (*nodebridge.TurnEndStateResponse, error) {
	return &nodebridge.TurnEndStateResponse{OK: true}, nil
}

// TestBotDMBridgedErrorPersistsVisibleFailureNotice covers the Node-bridged Go
// turn end-state path (used by bot DMs when plugins may participate) and
// ensures plain non-bot-DM threads do not get extra genfail- rows.
func TestBotDMBridgedErrorPersistsVisibleFailureNotice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		threadMeta string
		wantNotice bool
	}{
		{name: "bot dm", threadMeta: `{"botDm":{"botId":"bot_xiaomi","slug":"xiaomi"},"activePath":["th-1--u1"]}`, wantNotice: true},
		{name: "plain thread", threadMeta: `{"activePath":["th-1--u1"]}`, wantNotice: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db := botDMTestDB(t, "th-1", tc.threadMeta)
			b := endStateFakeBridge{newFakeBridge()}
			th := &recThreads{}
			r := &Runner{
				Bridge:  b,
				Threads: th,
				DB:      func() *sql.DB { return db },
			}
			tr := &turn{
				r:   r,
				ctx: ctx,
				p:   &nodebridge.TurnPrepareResponse{TurnID: "tu-bridged", ThreadID: "th-1"},
			}
			wireRealFailureNotice(t, db, th, tr)

			tr.writeEndState(&nodebridge.TurnFinishResponse{
				OK:              true,
				EndState:        "es-1",
				GenerationError: json.RawMessage(`{"threadId":"th-1","error":"Failed to send user message: executor has not processed the previous input yet"}`),
			})

			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE thread_id = 'th-1' AND id LIKE 'th-1--genfail-%'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if tc.wantNotice && count != 1 {
				t.Fatalf("bot DM notice count = %d, want 1", count)
			}
			if !tc.wantNotice && count != 0 {
				t.Fatalf("plain thread notice count = %d, want 0", count)
			}
		})
	}
}

// TestBotDMPartialCapturedErrorPersistsVisibleFailureNotice verifies that a
// bot DM turn ending with a non-retryable captured stream error also persists
// a visible failure notice.
func TestBotDMPartialCapturedErrorPersistsVisibleFailureNotice(t *testing.T) {
	ctx := context.Background()
	db := botDMTestDB(t, "botdm-cap", `{"botDm":{"botId":"bot_xiaomi","slug":"xiaomi"},"activePath":["botdm-cap--u1"]}`)

	tr := nodeLessTurn(t, db, t.TempDir())
	tr.p.ThreadID = "botdm-cap"
	tr.p.ProviderID = "antigravity-acp"
	tr.p.ModelID = "gemini-4-neon"
	tr.p.GoEntered = &nodebridge.TurnEnteredFacts{Model: "antigravity-acp:gemini-4-neon", Source: "app", HasSource: true}
	th := &recThreads{}
	tr.r.Threads = th
	tr.r.FinishFacts = func(context.Context, *nodebridge.TurnPrepareResponse) *FinishFacts {
		return &FinishFacts{Window: 100000}
	}
	wireRealFailureNotice(t, db, th, tr)

	_, err := (localBridge{tr}).TurnFinish(ctx, nodebridge.TurnFinishRequest{
		Outcome:       &nodebridge.TurnOutcome{MessageStorageID: "botdm-cap--a1", FinalizeByGo: &nodebridge.TurnFinalizeByGo{Written: false}},
		CapturedError: &nodebridge.TurnError{Name: "Error", Message: "ACP connection closed"},
	})
	if err != nil {
		t.Fatalf("TurnFinish: %v", err)
	}
	var noticeMsg string
	if err := db.QueryRow(`SELECT message FROM chat_messages WHERE thread_id = 'botdm-cap' AND id LIKE 'botdm-cap--genfail-%'`).Scan(&noticeMsg); err != nil {
		t.Fatalf("expected persisted genfail- notice row: %v", err)
	}
	if !strings.Contains(noticeMsg, "ACP connection closed") || !strings.Contains(noticeMsg, "please retry.") {
		t.Fatalf("unexpected notice message: %s", noticeMsg)
	}
}
