package cron

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Stopped or deleted execution threads must release the active slot and close
// the open run so subsequent ticks are not skipped as "still running".
func TestStoppedOrDeletedRunReleasesSlot(t *testing.T) {
	cases := []struct {
		name, mode, event, wantErr string
	}{
		{"isolated", "isolated", "generation_stopped", "Generation stopped"},
		{"main", "main", "generation_stopped", "Generation stopped"},
		{"deleted", "isolated", "thread_deleted", "Thread deleted while running"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			job := h.mustAdd(`{"name":"frequent check","scheduleType":"every","schedule":"1m","executionMode":"` + c.mode +
				`","payload":{"threadId":"current-thread","systemEvent":"Check","agentTurn":"Check","timeoutSeconds":0}}`)
			h.runNow(job)
			first := h.active(job)
			if first == nil {
				t.Fatalf("expected active run after first tick")
			}

			// Unrelated threads, stale attempts and state resets must not release it.
			h.wsEvent("generation_stopped", mkObj("threadId", "current-thread"))
			h.wsEvent("thread_deleted", mkObj("id", "current-thread"))
			h.wsEvent("generation_stopped", mkObj("threadId", first.threadID, "source", "cron", "cronRunId", first.runID, "cronAttemptId", "old"))
			h.wsEvent("thread_generating", mkObj("id", first.threadID, "isGenerating", false, "reason", "reset"))
			if h.active(job) == nil {
				t.Fatalf("unrelated stop, delete, stale attempt or reset released active run")
			}

			// An overlapping tick while still running must be skipped.
			h.advance(60_000)
			h.runNow(job)
			if got := len(h.sent()); got != 1 {
				t.Fatalf("overlapping tick dispatched while still running: sent=%d", got)
			}

			if c.event == "thread_deleted" {
				h.wsEvent("thread_deleted", mkObj("id", first.threadID))
			} else {
				h.wsEvent("generation_stopped", mkObj("threadId", first.threadID))
				h.wsEvent("message_updated", mkObj("threadId", first.threadID))
			}
			if a := h.active(job); a != nil {
				t.Fatalf("active run left behind after %s: %+v", c.event, a)
			}
			runs := h.runs(job)
			if len(runs) != 1 || runs[0]["completedAt"] == nil || runs[0]["error"] != c.wantErr {
				t.Fatalf("unexpected run receipt after %s: %v", c.event, runs)
			}
			if len(h.opsOf("deliver")) != 0 || len(h.opsOf("post")) != 0 {
				t.Fatalf("unexpected notice after %s: deliver=%d post=%d", c.event, len(h.opsOf("deliver")), len(h.opsOf("post")))
			}

			h.advance(60_000)
			h.runNow(job)
			second := h.active(job)
			if got := len(h.sent()); got != 2 || second == nil || second.runID == first.runID || second.threadID == first.threadID {
				t.Fatalf("next tick failed after %s: sent=%d second=%+v first=%+v", c.event, got, second, first)
			}
		})
	}
}

func TestStoppedRestartRecoveredRunReleasesSlot(t *testing.T) {
	db := threadsDB(t)
	h := newHarness(t)
	job := h.mustAdd(`{"name":"recovering job","scheduleType":"every","schedule":"1m","executionMode":"main","payload":{"threadId":"current-thread","systemEvent":"Check"}}`)
	h.runNow(job)
	info := h.dispatched(db, job, 1, `{"isCron":true,"cronFor":"current-thread"}`)

	h2 := newHarnessDB(t, h.dir, db)
	if a := h2.active(job); a == nil || !a.recovering {
		t.Fatalf("expected adopted recovering run, got %+v", a)
	}
	h2.wsEvent("generation_stopped", mkObj("threadId", info.threadID))
	if a := h2.active(job); a != nil {
		t.Fatalf("recovering run left behind after generation_stopped: %+v", a)
	}
	runs := h2.runs(job)
	if len(runs) != 1 || runs[0]["completedAt"] == nil || runs[0]["error"] != "Resumed after a restart, then stopped" {
		t.Fatalf("recovered run not closed as stopped: %v", runs)
	}

	h2.advance(60_000)
	h2.runNow(job)
	if got := len(h2.sent()); got != 1 || h2.active(job) == nil {
		t.Fatalf("next tick skipped after recovered run stopped: sent=%d active=%+v", got, h2.active(job))
	}
}

func TestStoppedOrDeletedEventIgnoresSettlingRun(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	if _, err := h.update(job.Val("id"), `{"payload":{"deliverTo":"42","deliveryPlatform":"discord"}}`); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	h.handle("deliver", func(*jsonx.Object) (any, error) {
		close(started)
		<-release
		return jsonx.NewObject(), nil
	})

	h.due(job)
	info := h.active(job)
	h.complete(job)
	<-started

	h.wsEvent("generation_stopped", mkObj("threadId", info.threadID))
	h.wsEvent("thread_deleted", mkObj("id", info.threadID))
	close(release)

	h.eventually("delivery receipt", func() bool { return h.runs(job)[0]["completedAt"] != nil })
	if got := h.runError(job); got != "[Delivery Success]" {
		t.Fatalf("settling run corrupted: error=%v", got)
	}
}
