package personal

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type busyMapHost struct {
	*fakeHost
	busyByThread map[string]bool
}

func (h *busyMapHost) PostNotice(ctx context.Context, th, text, noticeID string, meta *jsonx.Object, replyTo any) (string, error) {
	h.mu.Lock()
	busy := h.busyByThread[th]
	h.mu.Unlock()
	if busy {
		h.mu.Lock()
		h.noticeKeys = append(h.noticeKeys, noticeID)
		h.mu.Unlock()
		return "", nil
	}
	return h.fakeHost.PostNotice(ctx, th, text, noticeID, meta, replyTo)
}

func TestEnqueueNoticeQueuesWhenBusyDedupesAndAvoidsHOLBlocking(t *testing.T) {
	a, base, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
	base.threads["caller"] = true
	base.threads["idle_other"] = true
	h := &busyMapHost{
		fakeHost:     base,
		busyByThread: map[string]bool{"main": true, "caller": true},
	}
	a.host = h
	ctx := context.Background()

	// 1. Busy main thread notice stays queued.
	if err := a.EnqueueNotice(ctx, EnqueueNoticeInput{
		ThreadID: "main",
		NoticeID: "rgoal_main_done",
		Text:     "Main goal done",
		Meta:     obj("type", "message", "kind", "room_goal"),
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Busy caller thread notice stays queued and duplicate key does not double-queue.
	if err := a.EnqueueNotice(ctx, EnqueueNoticeInput{
		ThreadID: "caller",
		NoticeID: "rgoal_g1_done",
		Text:     "Caller goal done",
		Meta:     obj("type", "message", "kind", "room_goal"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.EnqueueNotice(ctx, EnqueueNoticeInput{
		ThreadID: "caller",
		NoticeID: "rgoal_g1_done",
		Text:     "Caller goal done",
		Meta:     obj("type", "message", "kind", "room_goal"),
	}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	if got := len(a.st.queue); got != 2 {
		a.mu.Unlock()
		t.Fatalf("expected 2 deduplicated queued notices, got %d", got)
	}
	a.mu.Unlock()

	// 3. Idle third thread is NOT head-of-line blocked behind busy main/caller.
	if err := a.EnqueueNotice(ctx, EnqueueNoticeInput{
		ThreadID: "idle_other",
		NoticeID: "rgoal_idle_done",
		Text:     "Idle goal done",
		Meta:     obj("type", "message", "kind", "room_goal"),
	}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	if len(h.notices) != 1 || h.notices[0] != `idle_other|Idle goal done|{"type":"message","kind":"room_goal"}` {
		t.Fatalf("expected idle_other notice flushed immediately, got %v", h.notices)
	}
	h.mu.Unlock()

	// 4. When caller finishes its turn, caller notice flushes immediately with its exact key.
	h.mu.Lock()
	h.busyByThread["caller"] = false
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", "caller"))

	h.mu.Lock()
	if len(h.notices) != 2 || h.notices[1] != `caller|Caller goal done|{"type":"message","kind":"room_goal"}` {
		t.Fatalf("expected caller notice flushed on turn end, got %v", h.notices)
	}
	foundKey := false
	for _, k := range h.noticeKeys {
		if k == "rgoal_g1_done" {
			foundKey = true
		}
	}
	h.mu.Unlock()
	if !foundKey {
		t.Fatalf("expected deterministic key rgoal_g1_done in %v", h.noticeKeys)
	}
}

func TestRoomGoalTaskRunStillSkippedFromMainReport(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
	ctx := context.Background()
	run, err := a.Dispatch(ctx, DispatchInput{
		Title:          "Subtask",
		Task:           "Do subtask",
		SourceThreadID: "room_1",
		RoomThreadID:   "room_1",
		GoalTaskID:     "gtask_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(run, "threadId"), "assistantMessageId", "m1"))
	got := a.GetRun(sv(run, "id"))
	if got.Val("reportSkipReason") != "room_goal_task" {
		t.Fatalf("expected room_goal_task skip reason, got %s", jsonx.MarshalString(got))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.notices) != 0 {
		t.Fatalf("expected no main notice for room goal task, got %v", h.notices)
	}
}
