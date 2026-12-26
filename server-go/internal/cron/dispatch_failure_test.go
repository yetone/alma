package cron

import (
	"errors"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestDispatchFailureClosesRunAndRecovers(t *testing.T) {
	setWS := func(h *harness, open bool) {
		h.ws.mu.Lock()
		h.ws.open = open
		h.ws.mu.Unlock()
	}
	dropWS := func(h *harness) func() {
		h.handle("thread", func(*jsonx.Object) (any, error) {
			setWS(h, false)
			return mkObj("id", "side-1"), nil
		})
		return func() {
			h.handle("thread", nil)
			setWS(h, true)
		}
	}

	cases := []struct {
		name, mode, wantErr string
		fail                func(*harness) func()
	}{
		{"isolated/dropped-ws", "isolated", "WebSocket not connected", dropWS},
		{"main/dropped-ws", "main", "WebSocket not connected", dropWS},
		{"isolated/full-queue", "isolated", "WebSocket send queue full", func(h *harness) func() {
			for len(h.ws.out) < cap(h.ws.out) {
				h.ws.out <- []byte(`{}`)
			}
			return func() {
				for len(h.ws.out) > 0 {
					<-h.ws.out
				}
			}
		}},
		{"main/create-thread-error", "main", "sqlite busy", func(h *harness) func() {
			h.handle("thread", func(*jsonx.Object) (any, error) { return nil, errors.New("sqlite busy") })
			return func() { h.handle("thread", nil) }
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			job := h.mustAdd(`{"name":"dispatch","scheduleType":"every","schedule":"1m","executionMode":"` + tc.mode +
				`","payload":{"threadId":"current-thread","systemEvent":"Check","agentTurn":"Check"}}`)

			restore := tc.fail(h)
			h.runNow(job)

			var pending int
			h.do(func(*task) { pending = len(h.s.pending) })
			if pending != 0 || h.active(job) != nil {
				t.Fatalf("leaked state after failed dispatch: pending=%d active=%+v", pending, h.active(job))
			}
			if runs := h.runs(job); len(runs) != 1 || runs[0]["completedAt"] == nil || !strings.Contains(toStr(runs[0]["error"]), tc.wantErr) {
				t.Fatalf("expected failed run containing %q, got %v", tc.wantErr, runs)
			}

			restore()
			h.advance(60_000)
			h.runNow(job)
			if got := h.sentTypes(); !eqStrings(got, []string{"generate_response"}) || h.active(job) == nil {
				t.Fatalf("next tick did not recover cleanly: sent=%v active=%+v", got, h.active(job))
			}
		})
	}
}
