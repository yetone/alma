package cron

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// If the WebSocket drops between the pre-dispatch check and generate_response
// send, the failed dispatch must not leave an orphan active run behind.
func TestDroppedWebSocketDuringDispatchDoesNotLeaveStuckActiveRun(t *testing.T) {
	for _, mode := range []string{"isolated", "main"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			job := h.mustAdd(`{"name":"flaky ws","scheduleType":"every","schedule":"1m","executionMode":"` + mode +
				`","payload":{"threadId":"current-thread","systemEvent":"Check","agentTurn":"Check"}}`)

			var dropOnce atomic.Bool
			dropOnce.Store(true)
			h.handle("thread", func(*jsonx.Object) (any, error) {
				if dropOnce.Swap(false) {
					// Simulate the socket dropping while createThread runs.
					h.ws.mu.Lock()
					h.ws.open = false
					h.ws.mu.Unlock()
				}
				return mkObj("id", "isolated-"+jsonx.FormatNumber(float64(h.threads.Add(1)))), nil
			})

			h.runNow(job)
			if a := h.active(job); a != nil {
				t.Fatalf("failed dispatch left active run behind: %+v", a)
			}
			runs := h.runs(job)
			if len(runs) != 1 || runs[0]["completedAt"] == nil || !strings.Contains(toStr(runs[0]["error"]), "WebSocket not connected") {
				t.Fatalf("expected failed run receipt, got %v", runs)
			}

			// Reconnect socket; the very next tick must dispatch cleanly.
			h.ws.mu.Lock()
			h.ws.open = true
			h.ws.mu.Unlock()
			h.advance(60_000)
			h.runNow(job)
			if got := len(h.sent()); got != 1 {
				t.Fatalf("next tick skipped after failed dispatch: sent=%d", got)
			}
			if h.active(job) == nil {
				t.Fatalf("expected second tick to be active")
			}
		})
	}
}

func TestFullDispatchQueueClosesRun(t *testing.T) {
	h := newHarness(t)
	job := h.mustAdd(`{"name":"full","scheduleType":"every","schedule":"1m","executionMode":"isolated","payload":{"agentTurn":"Check"}}`)
	for len(h.ws.out) < cap(h.ws.out) {
		h.ws.out <- []byte(`{}`)
	}
	h.runNow(job)
	runs := h.runs(job)
	if h.active(job) != nil || len(runs) != 1 || runs[0]["completedAt"] == nil || runs[0]["error"] != "WebSocket send queue full" {
		t.Fatalf("dropped dispatch left an open run: %v", runs)
	}
}

// If createThread fails in main mode after waitForMainDispatch reserved
// s.pending[k], s.pending[k] must be cleared so Stop does not record a phantom
// failure.
func TestMainCreateThreadErrorClearsPendingDispatch(t *testing.T) {
	h := newHarness(t)
	job := h.mustAdd(`{"name":"main fail","scheduleType":"every","schedule":"1m","executionMode":"main","payload":{"threadId":"current-thread","systemEvent":"Check"}}`)
	h.handle("thread", func(*jsonx.Object) (any, error) {
		return nil, errors.New("sqlite busy")
	})

	h.runNow(job)
	var pending int
	h.do(func(*task) { pending = len(h.s.pending) })
	if pending != 0 {
		t.Fatalf("s.pending leaked %d entry after createThread error", pending)
	}
	if h.active(job) != nil {
		t.Fatalf("unexpected active run after createThread error")
	}
}
