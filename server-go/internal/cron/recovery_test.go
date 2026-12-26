package cron

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A stopped cron generation must release the job's active slot and close its
// open run so subsequent ticks are not skipped as "still running".
func TestGenerationStoppedReleasesActiveRunAndAllowsNextTick(t *testing.T) {
	for _, mode := range []string{"isolated", "main"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			job := h.mustAdd(`{"name":"frequent check","scheduleType":"every","schedule":"1m","executionMode":"` + mode +
				`","payload":{"threadId":"current-thread","systemEvent":"Check","agentTurn":"Check","timeoutSeconds":0}}`)
			h.runNow(job)
			first := h.active(job)
			if first == nil {
				t.Fatalf("expected active run after first tick")
			}

			// Stopping an unrelated thread (e.g. the user's main conversation)
			// must NOT release the running cron job.
			h.wsEvent("generation_stopped", mkObj("threadId", "current-thread"))
			h.wsEvent("generation_stopped", mkObj("threadId", first.threadID, "source", "cron", "cronRunId", first.runID, "cronAttemptId", "old"))
			h.wsEvent("thread_generating", mkObj("id", first.threadID, "isGenerating", false, "reason", "reset"))
			if h.active(job) == nil {
				t.Fatalf("unrelated stop or reset released active run")
			}

			// Overlapping tick while genuinely running must still be skipped.
			h.advance(60_000)
			h.runNow(job)
			if got := len(h.sent()); got != 1 {
				t.Fatalf("overlapping tick dispatched while still running: sent=%d", got)
			}

			// Stopping the cron run's own thread ends the turn on the backend.
			// settleStoppedRows also broadcasts message_updated right after.
			h.wsEvent("generation_stopped", mkObj("threadId", first.threadID))
			h.wsEvent("message_updated", mkObj("threadId", first.threadID))

			if a := h.active(job); a != nil {
				t.Fatalf("active run left behind after generation_stopped: %+v", a)
			}
			runs := h.runs(job)
			if len(runs) != 1 || runs[0]["completedAt"] == nil || runs[0]["error"] != "Generation stopped" {
				t.Fatalf("first run not closed as stopped: %v", runs)
			}

			// The next tick must run instead of skipping as "still running".
			h.advance(60_000)
			h.runNow(job)
			if got := len(h.sent()); got != 2 {
				t.Fatalf("next tick skipped after generation_stopped: sent=%d", got)
			}
			second := h.active(job)
			if second == nil || second.runID == first.runID || second.threadID == first.threadID {
				t.Fatalf("expected fresh active run on next tick, got %+v (first %+v)", second, first)
			}
		})
	}
}

// Stopping a restart-recovered cron turn must also release the adopted run.
func TestGenerationStoppedReleasesRestartRecoveredRun(t *testing.T) {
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
	if got := len(h2.sent()); got != 1 {
		t.Fatalf("next tick skipped after recovered run stopped: sent=%d", got)
	}
}

// A late generation_stopped while a run is already settling (delivering a
// completed reply) must not abort settlement or overwrite its receipt.
func TestGenerationStoppedIgnoresSettlingRun(t *testing.T) {
	h := newHarness(t)
	job := h.reminder("isolated", "2026-09-12T16:07:27Z")
	if _, err := h.update(job.Val("id"), `{"payload":{"deliverTo":"42","deliveryPlatform":"discord"}}`); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	h.handle("deliver", func(*jsonx.Object) (any, error) {
		close(started)
		<-release
		return jsonx.NewObject(), nil
	})

	h.due(job)
	info := h.active(job)
	h.complete(job)
	<-started

	// Run is now settling (awaiting delivery).
	h.wsEvent("generation_stopped", mkObj("threadId", info.threadID))
	close(release)

	h.eventually("delivery receipt", func() bool { return h.runs(job)[0]["completedAt"] != nil })
	if got := h.runError(job); got != "[Delivery Success]" {
		t.Fatalf("settling run corrupted by generation_stopped: error=%v", got)
	}
}

// Deleting a running cron thread must immediately release the job's active slot.
func TestThreadDeletedReleasesActiveRun(t *testing.T) {
	h := newHarness(t)
	job := h.mustAdd(`{"name":"ephemeral","scheduleType":"every","schedule":"1m","executionMode":"isolated","payload":{"agentTurn":"Check","timeoutSeconds":0}}`)
	h.runNow(job)
	first := h.active(job)
	if first == nil {
		t.Fatalf("expected active run")
	}

	h.wsEvent("thread_deleted", mkObj("id", first.threadID))
	if a := h.active(job); a != nil {
		t.Fatalf("active run left behind after thread_deleted: %+v", a)
	}
	runs := h.runs(job)
	if len(runs) != 1 || runs[0]["completedAt"] == nil || runs[0]["error"] != "Thread deleted while running" {
		t.Fatalf("run not closed on thread_deleted: %v", runs)
	}

	h.advance(60_000)
	h.runNow(job)
	if got := len(h.sent()); got != 2 {
		t.Fatalf("next tick skipped after thread_deleted: sent=%d", got)
	}
}

// Control test: a genuinely long-running job (timeoutSeconds: 0, DB still
// reports is_generating=1) must keep its mutual exclusion across ticks and
// watchdog passes.
func TestLongRunningJobPreservesMutualExclusion(t *testing.T) {
	db := threadsDB(t)
	h := newHarnessDB(t, t.TempDir(), db)
	job := h.mustAdd(`{"name":"long job","scheduleType":"every","schedule":"5m","executionMode":"isolated","payload":{"agentTurn":"Long task","timeoutSeconds":0}}`)
	h.runNow(job)
	info := h.dispatched(db, job, 1, `{"isCron":true}`)

	// Even hours later, while is_generating == 1 and timeoutSeconds == 0,
	// neither watchdog nor a new tick may evict the running job.
	h.at(2 * 3600_000)
	if a := h.active(job); a == nil || a.runID != info.runID {
		t.Fatalf("long-running job evicted by watchdog: %+v", a)
	}
	h.runNow(job)
	if got := len(h.sent()); got != 1 {
		t.Fatalf("long-running job overlapped by new tick: sent=%d", got)
	}
}
