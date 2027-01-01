package personal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// perThreadHost wraps fakeHost with per-thread generating state, per-message
// text lookup, and per-thread PostNotice busy state.
type perThreadHost struct {
	*fakeHost
	genThreads  map[string]bool
	busyThreads map[string]bool
	msgTexts    map[string]string
	metaByID    map[string]*jsonx.Object
}

func newPerThreadHost(threads ...string) *perThreadHost {
	th := map[string]bool{}
	for _, id := range threads {
		th[id] = true
	}
	return &perThreadHost{
		fakeHost:    &fakeHost{threads: th},
		genThreads:  map[string]bool{},
		busyThreads: map[string]bool{},
		msgTexts:    map[string]string{},
		metaByID:    map[string]*jsonx.Object{},
	}
}

func (h *perThreadHost) ThreadMetadata(_ context.Context, id string) *jsonx.Object {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.threads[id] {
		return nil
	}
	if m, ok := h.metaByID[id]; ok {
		return m.Clone()
	}
	o := jsonx.NewObject()
	o.Set("title", "T "+id)
	if strings.HasPrefix(id, "bg") {
		o.Set("personalRun", jsonx.NewObject())
	}
	return o
}

func (h *perThreadHost) IsGenerating(_ context.Context, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.genThreads[id]
}

func (h *perThreadHost) MessageText(_ context.Context, id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.msgTexts[id]; ok {
		return t
	}
	return "default reply"
}

func (h *perThreadHost) PostNotice(_ context.Context, th, text, noticeID string, meta *jsonx.Object, replyTo any) (string, error) {
	h.mu.Lock()
	busy := h.busyThreads[th]
	h.mu.Unlock()
	if busy {
		return "", nil
	}
	return h.fakeHost.PostNotice(context.Background(), th, text, noticeID, meta, replyTo)
}

func newBotAskAgent(t *testing.T, stateJSON string, h *perThreadHost) *Agent {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(dir, h)
	a.now = func() time.Time { return fixedNow }
	a.sleep = func(time.Duration) {}
	return a
}

func TestBotAskWaitsAndWakesDispatchCaller(t *testing.T) {
	ctx := context.Background()
	h := newPerThreadHost("main")
	a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

	replyTo := obj("threadId", "main", "messageId", "u1", "role", "user", "excerpt", "coordinate")
	parent, err := a.Dispatch(ctx, DispatchInput{
		Title:   "Coordinator",
		Task:    "Delegate to specialist and summarize",
		BotID:   "bot_lead",
		ReplyTo: replyTo,
	})
	if err != nil {
		t.Fatal(err)
	}
	parentID := sv(parent, "id")
	parentTh := sv(parent, "threadId")
	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

	child, err := a.Dispatch(ctx, DispatchInput{
		Title:          "Specialist check",
		Task:           "Analyze dataset",
		BotID:          "bot_spec",
		BotName:        "Specialist",
		SourceThreadID: parentTh,
		ReportThreadID: parentTh,
	})
	if err != nil {
		t.Fatal(err)
	}
	childID := sv(child, "id")
	childTh := sv(child, "threadId")
	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

	// Parent ends Turn 1 while child is still running: must stay running and not report yet.
	h.mu.Lock()
	h.msgTexts["p1"] = "Delegated analysis to Specialist, waiting for results."
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))

	gotParent := a.GetRun(parentID)
	if gotParent.Val("status") != "running" || gotParent.Val("awaitingTasks") != float64(1) || gotParent.Val("reportMessageId") != nil {
		t.Fatalf("parent finished prematurely: %s", jsonx.MarshalString(gotParent))
	}
	if len(h.notices) != 0 {
		t.Fatalf("expected no notices while waiting for child, got %v", h.notices)
	}

	// Child finishes: parent wakes with child result (no passive notice posted to parent thread).
	h.mu.Lock()
	h.msgTexts["c1"] = "Specialist result: metric improved by 18%."
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", childTh, "source", "dispatch", "assistantMessageId", "c1"))

	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })
	h.mu.Lock()
	wakeTurn := h.turns[2]
	noticesAfterChild := append([]string(nil), h.notices...)
	h.mu.Unlock()
	if !strings.HasPrefix(wakeTurn, parentTh+"|") || !strings.Contains(wakeTurn, "Specialist result: metric improved by 18%.") {
		t.Fatalf("unexpected wake turn: %s", wakeTurn)
	}
	if !strings.Contains(wakeTurn, `"botAskWake":true`) || !strings.Contains(wakeTurn, `"botId":"bot_lead"`) {
		t.Fatalf("wake turn missing metadata: %s", wakeTurn)
	}
	if len(noticesAfterChild) != 0 {
		t.Fatalf("expected no passive notice card on caller thread, got %v", noticesAfterChild)
	}
	gotParent = a.GetRun(parentID)
	if rt, ok := jsonx.AsObject(gotParent.Val("replyTo")); !ok || sv(rt, "messageId") != "u1" {
		t.Fatalf("parent lost replyTo metadata: %s", jsonx.MarshalString(gotParent))
	}
	if gotChild := a.GetRun(childID); gotChild.Val("reportStatus") != "delivered" {
		t.Fatalf("expected child reportStatus delivered, got %s", jsonx.MarshalString(gotChild))
	}

	// Duplicate child completion event must not wake parent again.
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", childTh, "source", "dispatch", "assistantMessageId", "c1"))
	if len(h.turns) != 3 {
		t.Fatalf("duplicate child completion triggered extra turn: %d", len(h.turns))
	}

	// Parent finishes Turn 2: marked done and final conclusion reported to main.
	h.mu.Lock()
	h.msgTexts["p2"] = "Final summary: metric improved by 18%."
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p2"))

	gotParent = a.GetRun(parentID)
	if gotParent.Val("status") != "done" || gotParent.Val("awaitingTasks") != nil || gotParent.Val("reportStatus") != "delivered" {
		t.Fatalf("parent did not finish cleanly after wake turn: %s", jsonx.MarshalString(gotParent))
	}
	if len(h.notices) != 1 || !strings.HasPrefix(h.notices[0], "main|Final summary: metric improved by 18%.|") {
		t.Fatalf("unexpected final notice: %v", h.notices)
	}
}

func TestBotAskConcurrentChildrenWakeOnce(t *testing.T) {
	ctx := context.Background()
	h := newPerThreadHost("main")
	a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

	parent, err := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Run two checks"})
	if err != nil {
		t.Fatal(err)
	}
	parentID := sv(parent, "id")
	parentTh := sv(parent, "threadId")
	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

	c1, err := a.Dispatch(ctx, DispatchInput{Title: "Check One", Task: "one", SourceThreadID: parentTh, ReportThreadID: parentTh})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := a.Dispatch(ctx, DispatchInput{Title: "Check Two", Task: "two", SourceThreadID: parentTh, ReportThreadID: parentTh})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })

	// Parent finishes Turn 1 while both children are running.
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))
	if got := a.GetRun(parentID); got.Val("status") != "running" || got.Val("awaitingTasks") != float64(2) {
		t.Fatalf("expected awaitingTasks=2, got %s", jsonx.MarshalString(got))
	}

	// First child finishes: parent must wait for the second child.
	h.mu.Lock()
	h.msgTexts["m1"] = "Result Alpha"
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(c1, "threadId"), "source", "dispatch", "assistantMessageId", "m1"))

	if len(h.turns) != 3 {
		t.Fatalf("parent woke before all children finished: %d turns", len(h.turns))
	}
	if got := a.GetRun(parentID); got.Val("awaitingTasks") != float64(1) {
		t.Fatalf("expected awaitingTasks=1 after first child, got %s", jsonx.MarshalString(got))
	}
	if gotC1 := a.GetRun(sv(c1, "id")); gotC1.Val("reportStatus") != "queued" {
		t.Fatalf("expected c1 reportStatus queued, got %s", jsonx.MarshalString(gotC1))
	}

	// Second child finishes: parent wakes once with BOTH results.
	h.mu.Lock()
	h.msgTexts["m2"] = "Result Beta"
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(c2, "threadId"), "source", "dispatch", "assistantMessageId", "m2"))

	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 4 })
	wakeTurn := h.turns[3]
	if !strings.HasPrefix(wakeTurn, parentTh+"|") || !strings.Contains(wakeTurn, "Result Alpha") || !strings.Contains(wakeTurn, "Result Beta") {
		t.Fatalf("wake turn missing merged results: %s", wakeTurn)
	}
	if a.GetRun(sv(c1, "id")).Val("reportStatus") != "delivered" || a.GetRun(sv(c2, "id")).Val("reportStatus") != "delivered" {
		t.Fatalf("expected both children delivered")
	}

	h.mu.Lock()
	h.msgTexts["p2"] = "Combined Alpha and Beta."
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p2"))
	if len(h.notices) != 1 || !strings.HasPrefix(h.notices[0], "main|Combined Alpha and Beta.|") {
		t.Fatalf("unexpected final notice: %v", h.notices)
	}
}

func TestBotAskChildCompletesWhileCallerStillGenerating(t *testing.T) {
	t.Run("single fast child", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

		parent, err := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Fast child"})
		if err != nil {
			t.Fatal(err)
		}
		parentID := sv(parent, "id")
		parentTh := sv(parent, "threadId")
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

		h.mu.Lock()
		h.genThreads[parentTh] = true
		h.mu.Unlock()

		child, err := a.Dispatch(ctx, DispatchInput{Title: "Fast", Task: "quick", SourceThreadID: parentTh, ReportThreadID: parentTh})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

		// Child completes while parent Turn 1 is still generating.
		h.mu.Lock()
		h.msgTexts["c1"] = "Fast result ready."
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(child, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))

		if len(h.turns) != 2 {
			t.Fatalf("should not wake parent while Turn 1 is still generating: %d turns", len(h.turns))
		}
		if a.GetRun(sv(child, "id")).Val("reportStatus") != "queued" {
			t.Fatalf("expected queued while caller generating: %s", jsonx.MarshalString(a.GetRun(sv(child, "id"))))
		}

		// Parent Turn 1 finishes: must immediately wake for Turn 2 instead of closing done.
		h.mu.Lock()
		h.genThreads[parentTh] = false
		h.msgTexts["p1"] = "Turn 1 ending"
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))

		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })
		if got := a.GetRun(parentID); got.Val("status") != "running" {
			t.Fatalf("parent should still be running after waking: %s", jsonx.MarshalString(got))
		}
		if !strings.HasPrefix(h.turns[2], parentTh+"|") || !strings.Contains(h.turns[2], "Fast result ready.") {
			t.Fatalf("unexpected wake turn: %s", h.turns[2])
		}
		if len(h.notices) != 0 {
			t.Fatalf("expected no premature report to main: %v", h.notices)
		}

		h.mu.Lock()
		h.msgTexts["p2"] = "Done with fast result."
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p2"))
		if got := a.GetRun(parentID); got.Val("status") != "done" || got.Val("reportStatus") != "delivered" {
			t.Fatalf("expected done after Turn 2: %s", jsonx.MarshalString(got))
		}
	})

	t.Run("one fast child and one still running", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

		parent, err := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Mixed speed"})
		if err != nil {
			t.Fatal(err)
		}
		parentID := sv(parent, "id")
		parentTh := sv(parent, "threadId")
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

		h.mu.Lock()
		h.genThreads[parentTh] = true
		h.mu.Unlock()

		c1, _ := a.Dispatch(ctx, DispatchInput{Title: "Fast", Task: "fast", SourceThreadID: parentTh, ReportThreadID: parentTh})
		c2, _ := a.Dispatch(ctx, DispatchInput{Title: "Slow", Task: "slow", SourceThreadID: parentTh, ReportThreadID: parentTh})
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })

		h.mu.Lock()
		h.msgTexts["c1"] = "Fast output"
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(c1, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))

		// Parent Turn 1 finishes while c2 is still running: must wait for c2.
		h.mu.Lock()
		h.genThreads[parentTh] = false
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))
		if len(h.turns) != 3 || a.GetRun(parentID).Val("awaitingTasks") != float64(1) {
			t.Fatalf("expected parent to wait for c2: turns=%d parent=%s", len(h.turns), jsonx.MarshalString(a.GetRun(parentID)))
		}

		// Now c2 finishes: parent wakes once with BOTH fast and slow outputs.
		h.mu.Lock()
		h.msgTexts["c2"] = "Slow output"
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(c2, "threadId"), "source", "dispatch", "assistantMessageId", "c2"))

		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 4 })
		if !strings.Contains(h.turns[3], "Fast output") || !strings.Contains(h.turns[3], "Slow output") {
			t.Fatalf("merged wake turn missing result: %s", h.turns[3])
		}
	})
}

func TestBotAskFromPlainChatPostsNoticeWithoutWaking(t *testing.T) {
	ctx := context.Background()
	h := newPerThreadHost("main", "proj1")
	// proj1 is a plain project chat with an old finished inbound run routed to it.
	h.metaByID["proj1"] = obj("title", "Project Chat")
	a := newBotAskAgent(t, `{
		"settings":{"threadId":"main","reportResults":true},
		"runs":[{"id":"oldinb01","kind":"inbound","status":"done","threadId":"proj1","title":"Old routed"}]
	}`, h)

	h.mu.Lock()
	h.busyThreads["proj1"] = true
	h.mu.Unlock()

	child, err := a.Dispatch(ctx, DispatchInput{
		Title:          "Review",
		Task:           "Review patch",
		SourceThreadID: "proj1",
		ReportThreadID: "proj1",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

	h.mu.Lock()
	h.msgTexts["c1"] = "Looks good to ship."
	h.mu.Unlock()
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(child, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))

	// Notice is queued because proj1 is busy; no wake turn is started.
	if len(h.turns) != 1 {
		t.Fatalf("plain chat must not be auto-woken: %d turns", len(h.turns))
	}
	if len(h.notices) != 0 || a.GetRun(sv(child, "id")).Val("reportStatus") != "queued" {
		t.Fatalf("expected queued notice for busy plain chat: notices=%v run=%s", h.notices, jsonx.MarshalString(a.GetRun(sv(child, "id"))))
	}

	// Also verify head-of-line: main being busy does not block proj1 notice flush.
	h.mu.Lock()
	h.busyThreads["main"] = true
	h.busyThreads["proj1"] = false
	h.mu.Unlock()
	a.mu.Lock()
	a.st.queue = append([]*jsonx.Object{obj("noticeId", "main-old-01", "text", "waiting for main", "meta", obj("type", "message"))}, a.st.queue...)
	a.mu.Unlock()

	// proj1 finishes its turn: queued notice flushes immediately, still no wake turn on proj1.
	a.ThreadEvent(ctx, "generation_completed", obj("threadId", "proj1", "assistantMessageId", "u2"))
	if len(h.turns) != 1 {
		t.Fatalf("plain chat must not be auto-woken on turn end: %d turns", len(h.turns))
	}
	if len(h.notices) != 1 || !strings.HasPrefix(h.notices[0], "proj1|Looks good to ship.|") {
		t.Fatalf("expected queued notice flushed immediately to proj1, got %v", h.notices)
	}
	if got := a.GetRun(sv(child, "id")); got.Val("reportStatus") != "delivered" {
		t.Fatalf("expected delivered after proj1 flush: %s", jsonx.MarshalString(got))
	}
}

func TestBotAskDoesNotWakeStoppedCaller(t *testing.T) {
	t.Run("stop parent before child finishes", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

		parent, err := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Wait"})
		if err != nil {
			t.Fatal(err)
		}
		parentID := sv(parent, "id")
		parentTh := sv(parent, "threadId")
		child, err := a.Dispatch(ctx, DispatchInput{Title: "Child", Task: "work", SourceThreadID: parentTh, ReportThreadID: parentTh})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))
		if _, err := a.Stop(ctx, parentID, false); err != nil {
			t.Fatal(err)
		}

		// Child completes later: must not wake stopped parent or post to main.
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(child, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))
		if len(h.turns) != 2 {
			t.Fatalf("stopped parent was woken: %d turns", len(h.turns))
		}
		if got := a.GetRun(parentID); got.Val("status") != "failed" || got.Val("stopped") != true {
			t.Fatalf("stopped parent changed state: %s", jsonx.MarshalString(got))
		}
		if gotChild := a.GetRun(sv(child, "id")); gotChild.Val("reportSkipReason") != "caller_stopped" {
			t.Fatalf("expected caller_stopped skip reason: %s", jsonx.MarshalString(gotChild))
		}
		if len(h.notices) != 0 {
			t.Fatalf("unexpected notices after parent stop: %v", h.notices)
		}
	})

	t.Run("stop all does not cross wake", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

		parent, _ := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Wait"})
		parentTh := sv(parent, "threadId")
		_, _ = a.Dispatch(ctx, DispatchInput{Title: "Child", Task: "work", SourceThreadID: parentTh, ReportThreadID: parentTh})
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

		if _, err := a.Stop(ctx, "", true); err != nil {
			t.Fatal(err)
		}
		if len(h.turns) != 2 || len(h.notices) != 0 {
			t.Fatalf("Stop --all triggered wake or notice: turns=%d notices=%v", len(h.turns), h.notices)
		}
	})
}

func TestBotAskWakesRoutineCallerAndHandlesQuietOrFailedChild(t *testing.T) {
	t.Run("routine caller waits and resumes", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main", "routine-th-1")
		h.metaByID["routine-th-1"] = obj("title", "Daily Digest", "isCron", true)
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`, h)

		a.OnRoutineStart("job1", "Daily Digest", "cronrun1", "routine-th-1")
		child, err := a.Dispatch(ctx, DispatchInput{
			Title:          "Fetch stats",
			Task:           "Gather metrics",
			SourceThreadID: "routine-th-1",
			ReportThreadID: "routine-th-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 1 })

		job := obj("id", "job1", "name", "Daily Digest", "payload", obj())
		a.OnRoutineEnd(ctx, job, "cronrun1", sp("Waiting for stats."), nil, "routine-th-1")

		rrun := a.runForCronLocked("cronrun1")
		if rrun.Val("status") != "running" || rrun.Val("awaitingTasks") != float64(1) || len(h.notices) != 0 {
			t.Fatalf("routine did not wait for child: %s notices=%v", jsonx.MarshalString(rrun), h.notices)
		}

		h.mu.Lock()
		h.msgTexts["c1"] = "Stats gathered: 42 items."
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(child, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))

		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })
		if !strings.HasPrefix(h.turns[1], "routine-th-1|") || !strings.Contains(h.turns[1], "Stats gathered: 42 items.") {
			t.Fatalf("routine wake turn mismatch: %s", h.turns[1])
		}
		if a.GetRun(sv(rrun, "id")).Val("resumed") != true {
			t.Fatalf("expected resumed=true on routine run: %s", jsonx.MarshalString(a.GetRun(sv(rrun, "id"))))
		}

		h.mu.Lock()
		h.msgTexts["r2"] = "Daily digest complete: 42 items."
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", "routine-th-1", "source", "cron", "assistantMessageId", "r2"))
		if got := a.GetRun(sv(rrun, "id")); got.Val("status") != "done" || got.Val("reportStatus") != "delivered" {
			t.Fatalf("routine did not finish cleanly: %s", jsonx.MarshalString(got))
		}
		if len(h.notices) != 1 || !strings.HasPrefix(h.notices[0], "main|Daily digest complete: 42 items.|") {
			t.Fatalf("unexpected final notice: %v", h.notices)
		}
	})

	t.Run("quiet child with reportResults off still wakes parent", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":false}}`, h)

		parent, _ := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Wait"})
		parentID := sv(parent, "id")
		parentTh := sv(parent, "threadId")
		child, _ := a.Dispatch(ctx, DispatchInput{Title: "Quiet", Task: "check", SourceThreadID: parentTh, ReportThreadID: parentTh})
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))
		h.mu.Lock()
		h.msgTexts["c1"] = "(no output)"
		h.mu.Unlock()
		a.ThreadEvent(ctx, "generation_completed", obj("threadId", sv(child, "threadId"), "source", "dispatch", "assistantMessageId", "c1"))

		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })
		if !strings.HasPrefix(h.turns[2], parentTh+"|") || !strings.Contains(h.turns[2], "Nothing to report") {
			t.Fatalf("quiet child did not wake parent: %s", h.turns[2])
		}
		if got := a.GetRun(parentID); got.Val("status") != "running" {
			t.Fatalf("expected parent running after wake: %s", jsonx.MarshalString(got))
		}
	})

	t.Run("failed child still wakes parent with error details", func(t *testing.T) {
		ctx := context.Background()
		h := newPerThreadHost("main")
		a := newBotAskAgent(t, `{"settings":{"threadId":"main","reportResults":false}}`, h)

		parent, _ := a.Dispatch(ctx, DispatchInput{Title: "Coordinator", Task: "Wait"})
		parentTh := sv(parent, "threadId")
		child, _ := a.Dispatch(ctx, DispatchInput{Title: "Failing", Task: "run", SourceThreadID: parentTh, ReportThreadID: parentTh})
		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 2 })

		a.ThreadEvent(ctx, "generation_completed", obj("threadId", parentTh, "source", "dispatch", "assistantMessageId", "p1"))
		a.ThreadEvent(ctx, "generation_error", obj("threadId", sv(child, "threadId"), "error", "upstream timeout"))

		waitFor(t, h.fakeHost, func() bool { return len(h.turns) == 3 })
		if !strings.HasPrefix(h.turns[2], parentTh+"|") || !strings.Contains(h.turns[2], "status: failed") || !strings.Contains(h.turns[2], "upstream timeout") {
			t.Fatalf("failed child did not wake parent with error: %s", h.turns[2])
		}
	})
}
