package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func ev(typ string, data any) api.Event {
	b, _ := json.Marshal(data)
	return api.Event{Type: typ, Data: b}
}

func mustMsg(id, role, text string, depth int) api.Message {
	return api.Message{
		ID: id, ThreadID: "t1",
		Message:  api.UIMessage{ID: id, Role: role, Parts: []api.Part{{Type: "text", Text: text}}},
		Metadata: api.Meta{Depth: &depth},
	}
}

func liveApp() (*App, *threadState) {
	forgetDocks()
	a := New()
	a.threadsReady = true
	a.threads = []api.Thread{{ID: "t1", Title: "Hello", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}}
	a.current = "t1"
	ts := a.state("t1")
	ts.data = &api.ThreadWithMessages{Thread: a.threads[0]}
	return a, ts
}

func ids(ts *threadState) []string {
	var out []string
	for _, m := range ts.data.Messages {
		out = append(out, m.ID)
	}
	return out
}

func TestStreamingTurn(t *testing.T) {
	a, ts := liveApp()
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
	a.handleEvent(ev("message_added", mustMsg("u1", "user", "hi", 0)))
	a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "", 1)))
	a.handleEvent(ev("message_delta", map[string]any{"messageId": "a1", "threadId": "t1", "deltas": []map[string]any{
		{"type": "text_append", "seq": 1, "partIndex": 0, "text": "Hel"},
		{"type": "text_append", "seq": 2, "partIndex": 0, "text": "lo"},
	}}))
	if got := ts.data.Messages[1].Message.Parts[0].Text; got != "Hello" {
		t.Fatalf("streamed text %q", got)
	}
	// Render mid-stream: no panic, text visible.
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	if !tt.HasText("hi") {
		t.Fatalf("user text not rendered: %v", tt.Texts())
	}
	a.handleEvent(ev("generation_completed", map[string]any{"threadId": "t1"}))
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false}))
	if a.generating["t1"] {
		t.Fatal("still generating")
	}
	tt.Frame()
}

// A server fetch requested before a live write cannot drop the live row
// (rule 2), and the vanish guard holds.
func TestStaleSnapshotKeepsLiveMessage(t *testing.T) {
	a, ts := liveApp()
	requestedAt := nowMs() - 5_000
	ts.entryFence = requestedAt - 1
	a.handleEvent(ev("message_added", mustMsg("u1", "user", "hi", 0)))
	snap := &api.ThreadWithMessages{Thread: ts.data.Thread}
	a.applySnapshot(ts, snap, requestedAt)
	if got := ids(ts); len(got) != 1 || got[0] != "u1" {
		t.Fatalf("live message vanished: %v", got)
	}
}

func TestDeletedMessageStaysGone(t *testing.T) {
	a, ts := liveApp()
	a.handleEvent(ev("message_added", mustMsg("u1", "user", "hi", 0)))
	a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "yo", 1)))
	a.handleEvent(ev("message_deleted", map[string]any{"id": "a1", "threadId": "t1"}))
	if got := ids(ts); len(got) != 1 {
		t.Fatalf("not deleted: %v", got)
	}
	// a late echo of the deleted row is ignored (tombstone)
	a.handleEvent(ev("message_updated", mustMsg("a1", "assistant", "yo!", 1)))
	a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "yo!", 1)))
	if got := ids(ts); len(got) != 1 {
		t.Fatalf("tombstoned row revived: %v", got)
	}
}

// The optimistic user row is replaced in place by the echo carrying its id.
func TestOptimisticEcho(t *testing.T) {
	a, ts := liveApp()
	a.sendTo("t1", "hello") // no socket: only the optimistic write matters here
	if len(ts.data.Messages) != 1 {
		t.Fatalf("no optimistic row")
	}
	oid := ts.data.Messages[0].ID
	echo := mustMsg("u1", "user", "hello", 0)
	echo.Metadata.OptimisticID = oid
	a.handleEvent(ev("message_added", echo))
	if got := ids(ts); len(got) != 1 || got[0] != "u1" {
		t.Fatalf("echo not merged: %v", got)
	}
}

// A reset sync is not a turn transition (postmortem/012).
func TestResetIsNotTurnEnd(t *testing.T) {
	a, _ := liveApp()
	a.current = ""
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false, "reason": "reset"}))
	if a.unread["t1"] {
		t.Fatal("reset marked the thread unread")
	}
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
	a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false}))
	a.handleEvent(ev("generation_completed", map[string]any{"threadId": "t1"})) // w8: the mark is generation_completed's
	if !a.unread["t1"] {
		t.Fatal("finished turn not marked unread")
	}
}

func TestViewsRender(t *testing.T) {
	a, _ := liveApp()
	a.current = ""
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	if !tt.HasText("Hello") || !tt.HasText("New Chat") {
		t.Fatalf("sidebar missing: %v", tt.Texts())
	}
	tt.SetDark(true)
	tt.Frame()
	a.sidebarShown = false
	tt.Frame()
}

// A deleted thread stays deleted when a late echo (rename response,
// thread_updated) or a list fetched before the delete arrives after it.
func TestDeletedThreadNotRevived(t *testing.T) {
	a, _ := liveApp()
	a.removeThread("t1")
	a.mergeThreadMeta(api.Thread{ID: "t1", Title: "Renamed"})
	if a.threadByID("t1") != nil {
		t.Fatal("late thread meta revived a deleted thread")
	}
	a.handleEvent(ev("thread_updated", map[string]any{"id": "t1", "title": "Renamed"}))
	if a.threadByID("t1") != nil {
		t.Fatal("thread_updated revived a deleted thread")
	}
	a.mergeThreadMeta(api.Thread{ID: "t2", Title: "Other"})
	if a.threadByID("t2") == nil {
		t.Fatal("a new thread was not added")
	}
}

func TestContextUsageUpdate(t *testing.T) {
	a, _ := liveApp()
	a.handleEvent(ev("context_usage_update", map[string]any{"threadId": "t1", "usagePercent": 8.2, "totalTokens": 10500, "contextWindow": 128000}))
	u := a.ctxUsage["t1"]
	if u == nil || u.UsagePercent != 8.2 || u.TotalTokens != 10500 || u.ContextWindow != 128000 {
		t.Fatalf("usage %+v", u)
	}
	// A step's update carries no output reserve: the one GET gave stays.
	u.OutputReserve = 32000
	a.handleEvent(ev("context_usage_update", map[string]any{"threadId": "t1", "usagePercent": 9.1, "totalTokens": 11648, "contextWindow": 128000}))
	if u := a.ctxUsage["t1"]; u.TotalTokens != 11648 || u.OutputReserve != 32000 {
		t.Fatalf("after a step: %+v", u)
	}
}

// A regenerate replaces the assistant's slot; the old version's leftover
// accumulator must not live-write it back at generation_completed (map
// order made this flaky: the old row won about one run in eight).
func TestRegenerateNotRevivedByStaleAccumulator(t *testing.T) {
	for range 30 {
		a, ts := liveApp()
		a.handleEvent(ev("message_added", mustMsg("u1", "user", "hi", 0)))
		old := mustMsg("a1", "assistant", "old", 1)
		old.Metadata.SlotID = "a1" // the server's slot id is the first version's id
		a.handleEvent(ev("message_added", old))
		a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false}))
		a.handleEvent(ev("message_updated", old)) // re-creates a1's accumulator
		a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": true}))
		n := mustMsg("a2", "assistant", "", 1)
		n.Metadata.SlotID = "a1"
		a.handleEvent(ev("message_added", n))
		a.handleEvent(ev("message_delta", map[string]any{"messageId": "a2", "threadId": "t1", "deltas": []map[string]any{
			{"type": "text_append", "seq": 1, "partIndex": 0, "text": "new"},
		}}))
		a.handleEvent(ev("generation_completed", map[string]any{"threadId": "t1", "assistantMessageId": "a2"}))
		a.handleEvent(ev("thread_generating", map[string]any{"id": "t1", "isGenerating": false}))
		if got := ids(ts); len(got) != 2 || got[1] != "a2" {
			t.Fatalf("after regenerate: %v", got)
		}
	}
}
