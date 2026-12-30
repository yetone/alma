package cron

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (h *harness) socketOpen(open bool) {
	h.ws.mu.Lock()
	h.ws.open = open
	h.ws.mu.Unlock()
}

func (h *harness) checkDispatchFailure(job *jsonx.Object, want string) {
	h.t.Helper()
	h.do(func(*task) {
		k := mapKey(job.Val("id"))
		if h.s.active[k] != nil || h.s.pending[k] != nil || h.s.consumed[k] {
			h.t.Error("failed dispatch still holds the job")
		}
	})
	r := h.runs(job)
	if len(r) != 1 || r[0]["completedAt"] == nil || r[0]["queuedAttemptId"] != nil || !strings.Contains(toStr(r[0]["error"]), want) {
		h.t.Fatalf("want one failed receipt containing %q, got %v", want, r)
	}
}

func TestWSDispatchFailure(t *testing.T) {
	for _, mode := range []string{"main", "isolated"} {
		for _, cause := range []string{"WebSocket not connected", "WebSocket send queue full", "thread creation failed", "WebSocket disconnected before write"} {
			t.Run(mode+"/"+cause, func(t *testing.T) {
				h := newHarness(t)
				job := h.mustAdd(`{"name":"check","scheduleType":"every","schedule":"1m","executionMode":"` + mode + `","payload":{"threadId":"current-thread","systemEvent":"check","agentTurn":"check"}}`)
				switch cause {
				case "WebSocket not connected":
					h.handle("thread", func(*jsonx.Object) (any, error) {
						h.socketOpen(false)
						return mkObj("id", "side"), nil
					})
				case "WebSocket send queue full":
					for len(h.ws.out) < cap(h.ws.out) {
						h.ws.out <- wsFrame{}
					}
				case "thread creation failed":
					h.handle("thread", func(*jsonx.Object) (any, error) { return nil, errors.New(cause) })
				}
				h.runNow(job)
				if cause == "WebSocket disconnected before write" {
					if len(h.ws.out) != 1 || h.active(job) == nil {
						t.Fatal("generation not queued")
					}
					h.socketOpen(false)
					h.ws.drainUnwritten()
					if len(h.ws.out) != 0 {
						t.Fatal("stale frame left for reconnect")
					}
				}
				h.checkDispatchFailure(job, cause)
				h.handle("thread", nil)
				h.socketOpen(false)
				h.ws.drainUnwritten()
				h.socketOpen(true)
				h.advance(60000)
				h.runNow(job)
				if h.active(job) == nil || !eqStrings(h.sentTypes(), []string{"generate_response"}) {
					t.Fatal("next dispatch did not run exactly once")
				}
			})
		}
	}
}

func TestQueuedReminderRestart(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("main", "2026-09-12T16:07:27Z")
	h.due(job)
	g := h.active(job)
	if g == nil || h.runs(job)[0]["queuedAttemptId"] != g.attemptID {
		t.Fatal("missing durable queue marker")
	}
	db := threadsDB(t)
	if _, err := db.Exec("INSERT INTO chat_threads VALUES (?,0,NULL)", g.threadID); err != nil {
		t.Fatal(err)
	}
	restarted := newHarnessDB(t, h.dir, db)
	restarted.checkDispatchFailure(job, "restarted before WebSocket dispatch")
	if restarted.job(job).Val("enabled") != false || len(restarted.sent()) != 0 {
		t.Fatal("queued one-shot replayed")
	}
	if !restarted.s.Drain(3 * time.Second) {
		t.Fatal("failure delivery did not finish")
	}
	const want = "Backend restarted before WebSocket dispatch [Failure Notice Sent]"
	got := restarted.job(job)
	if got.Val("runCount") != 1.0 || got.Val("lastRunAt") == nil || got.Val("lastRunResult") != want || restarted.runError(job) != want {
		t.Fatalf("incomplete settlement: %s, receipt %v", jsonx.MarshalString(got), restarted.runs(job))
	}
	posts := restarted.opsOf("post")
	if len(posts) != 1 || posts[0].Val("threadId") != "current-thread" || get(posts[0].Val("meta"), "runId") != g.runID {
		t.Fatalf("expected one failure card for the queued run: %v", posts)
	}
	obs := restarted.opsOf("observe")
	if len(obs) != 1 || obs[0].Val("hook") != "end" || obs[0].Val("runId") != g.runID || obs[0].Val("threadId") != g.threadID {
		t.Fatalf("missing run end: %v", obs)
	}
	again := newHarnessDB(t, h.dir, db)
	again.checkDispatchFailure(job, "restarted before WebSocket dispatch")
	if again.job(job).Val("runCount") != 1.0 || len(again.opsOf("post")) != 0 || len(again.opsOf("observe")) != 0 || len(again.sent()) != 0 {
		t.Fatal("second restart repeated the settlement or dispatch")
	}
}

func TestConcurrentRunWhileReconnecting(t *testing.T) {
	for _, mode := range []string{"main", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			job := h.mustAdd(`{"name":"check","scheduleType":"every","schedule":"1m","executionMode":"` + mode + `","payload":{"threadId":"current-thread","systemEvent":"check"}}`)
			h.socketOpen(false)
			h.do(func(tk *task) {
				// spawn returns at the first await. Simulate a manual run after
				// the socket opened but before the waiting tick gets the loop.
				h.s.spawn(func(tk *task) { h.s.executeJob(tk, job) })
				h.socketOpen(true)
				h.s.executeJob(tk, job)
			})
			if !h.s.Drain(5 * time.Second) {
				t.Fatal("reconnect did not finish")
			}
			g, runs := h.active(job), h.runs(job)
			if g == nil || len(runs) != 1 || runs[0]["id"] != g.runID || len(h.opsOf("thread")) != 1 || len(h.ws.out) != 1 {
				t.Fatalf("overlapping dispatches: %v, %d threads, %d frames", runs, len(h.opsOf("thread")), len(h.ws.out))
			}
			h.socketOpen(false)
			h.ws.drainUnwritten()
			h.checkDispatchFailure(job, disconnectedBeforeWrite)
		})
	}
}

func TestStopCancelsIsolatedReconnect(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	h.socketOpen(false)
	h.due(job)
	h.s.Stop()
	if !h.s.Drain(3*time.Second) || len(h.opsOf("thread")) != 0 {
		t.Fatal("stale dispatch survived Stop")
	}
	h.checkDispatchFailure(job, "Service stopped before dispatch")
}

func TestStopDuringRetryReconnectClosesOnce(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	h.due(job)
	frame := <-h.ws.out
	if !h.ws.prepareWrite(&frame) {
		t.Fatal("first attempt never reached the write boundary")
	}
	h.socketOpen(false)
	h.do(func(*task) {
		h.s.spawn(func(tk *task) {
			if err := h.s.executeIsolated(tk, job, 1); err != nil {
				t.Error(err)
			}
		})
	})
	h.s.Stop()
	if !h.s.Drain(3*time.Second) || len(h.opsOf("thread")) != 1 || h.job(job).Val("runCount") != 1.0 {
		t.Fatal("stopped retry started a thread or settled twice")
	}
	h.checkDispatchFailure(job, "Service stopped before completion")
}

func TestDisconnectSeparatesWrittenAndQueued(t *testing.T) {
	h := newHarness(t)
	first := h.reminder("main", "2026-09-12T16:07:27Z")
	second := h.reminder("isolated", "2026-09-12T16:08:27Z")
	h.due(first)
	h.due(second)
	if len(h.ws.out) != 2 {
		t.Fatal("expected two queued generations")
	}
	f := <-h.ws.out
	if !h.ws.prepareWrite(&f) || h.runs(first)[0]["queuedAttemptId"] != nil {
		t.Fatal("write boundary not persisted")
	}
	h.socketOpen(false)
	h.ws.drainUnwritten()
	h.checkDispatchFailure(second, "disconnected before write")
	h.socketOpen(true)
	h.runNow(first)
	if h.active(first) == nil || len(h.sent()) != 0 {
		t.Fatal("uncertain write failed or replayed")
	}
	g := h.active(first)
	h.complete(first)
	h.wsEvent("generation_completed", mkObj("threadId", g.threadID, "source", "cron", "cronRunId", g.runID, "cronAttemptId", g.attemptID, "assistantMessageId", "reply:"+g.threadID))
	h.eventually("late receipt", func() bool { return h.active(first) == nil })
	if len(h.opsOf("post")) != 1 || len(h.runs(first)) != 1 || h.runs(first)[0]["result"] != "Reminder delivered" {
		t.Fatalf("duplicate or lost delivery: %v", h.runs(first))
	}
}

func TestDisconnectAfterDequeue(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	h.due(job)
	if len(h.ws.out) != 1 {
		t.Fatal("missing frame")
	}
	f := <-h.ws.out
	h.socketOpen(false)
	if h.ws.prepareWrite(&f) {
		t.Fatal("writer started on dead socket")
	}
	h.checkDispatchFailure(job, "disconnected before write")
}

func TestUncertainWriteWaitsForThread(t *testing.T) {
	db := threadsDB(t)
	h := newHarnessDB(t, t.TempDir(), db)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	h.due(job)
	g := h.dispatched(db, job, 1, `{"isCron":true}`)
	h.socketOpen(false)
	h.ws.drainUnwritten()
	h.socketOpen(true)
	h.at(orphanedRunIdleMS)
	if h.active(job) == nil || len(h.sent()) != 0 {
		t.Fatal("interrupted or retried a generating thread")
	}
	if _, err := db.Exec("UPDATE chat_threads SET is_generating=0 WHERE id=?", g.threadID); err != nil {
		t.Fatal(err)
	}
	h.cleanup()
	h.checkDispatchFailure(job, "without a completion event")
	if !eqStrings(h.sentTypes(), []string{"stop_generation"}) {
		t.Fatal("unexpected replay after missed completion")
	}
}

func TestStaleFrameCannotFailRetry(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	h.due(job)
	old := h.active(job)
	if old == nil {
		t.Fatal("missing first attempt")
	}
	h.do(func(tk *task) {
		if err := h.s.executeIsolated(tk, job, 1); err != nil {
			t.Error(err)
		}
	})
	current := h.active(job)
	if current == nil || current.runID != old.runID || current.attemptID == old.attemptID || len(h.ws.out) != 2 {
		t.Fatal("missing retry")
	}
	stale := <-h.ws.out
	if h.ws.prepareWrite(&stale) {
		t.Fatal("wrote stale attempt")
	}
	h.do(func(tk *task) { h.s.failUnwritten(tk, stale, disconnectedBeforeWrite) })
	if h.active(job) == nil || h.runs(job)[0]["queuedAttemptId"] != current.attemptID {
		t.Fatal("stale attempt closed retry")
	}
}
