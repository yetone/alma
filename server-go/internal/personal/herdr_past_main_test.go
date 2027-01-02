package personal

import (
	"context"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestHerdrStoppedAfterMainConversationChanges(t *testing.T) {
	ctx := context.Background()
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
	h.mu.Lock()
	h.threads["second"] = true
	h.mu.Unlock()
	w := HerdrWatch{ThreadID: "main", PaneID: "w1:p2", WorkspaceID: "w1", Workspace: "alma", Task: "Fix it"}

	if err := a.SetMainThread(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	unrelated := w
	unrelated.ThreadID = "other"
	if r := a.HerdrStopped(ctx, "unrelated", unrelated, ""); r != nil {
		t.Fatalf("unrelated conversation started a run: %s", jsonx.MarshalString(r))
	}
	run := a.HerdrStopped(ctx, "fixed", w, "/tmp/snap/main.md")
	if run == nil {
		t.Fatal("expected a follow-up for a chat followed from the previous main conversation")
	}
	waitFor(t, h, func() bool { return len(h.turns) == 1 })
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(run, "threadId"), "source", "dispatch", "assistantMessageId", "a1"))
	got := a.GetRun(sv(run, "id"))
	if sv(got, "reportStatus") != "delivered" {
		t.Fatalf("report not delivered: %s", jsonx.MarshalString(got))
	}
	if len(h.notices) != 1 || !strings.HasPrefix(h.notices[0], "second|") || !strings.Contains(h.notices[0], "All done: the report is shipped.") {
		t.Fatalf("notices: %v", h.notices)
	}

	again := a.HerdrStopped(ctx, "merged", w, "")
	if again == nil || sv(again, "id") != sv(run, "id") {
		t.Fatalf("expected the same follow-up thread: %s", jsonx.MarshalString(again))
	}
	waitFor(t, h, func() bool { return len(h.turns) == 2 })
}
