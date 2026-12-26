package lead

import (
	"context"
	"slices"
	"strings"
	"testing"
)

type reportHost struct {
	*fake
	outcomes []string
	attempts int
	onFirst  func()
}

func (h *reportHost) LeadTurn(ctx context.Context, id, text string) (string, error) {
	h.attempts++
	if h.attempts == 1 && h.onFirst != nil {
		h.onFirst()
	}
	if h.attempts <= len(h.outcomes) {
		outcome := h.outcomes[h.attempts-1]
		if outcome == "lost-ack" {
			h.fake.LeadTurn(ctx, id, text) // Started before the bridge timed out.
			return "", context.DeadlineExceeded
		}
		return outcome, nil
	}
	return h.fake.LeadTurn(ctx, id, text)
}

func newReportRig(t *testing.T, outcomes ...string) (*rig, *reportHost) {
	t.Helper()
	r := newRig(t)
	h := &reportHost{fake: r.f, outcomes: outcomes}
	r.svc.o.Host = h
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))
	child := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Audit","brief":"check it"}`)))
	r.svc.Sweep(r.ctx)
	if h.attempts != 0 {
		t.Fatal("report attempted before stop")
	}
	r.f.setThread(str(at(child, "open.threadId")), "done", strp("Audit passed."))
	return r, h
}

func TestReportRetryBoundaries(t *testing.T) {
	t.Run("live state changed before retry", func(t *testing.T) {
		r, h := newReportRig(t, "failed")
		r.svc.Sweep(r.ctx)
		r.now.Add(5_000)
		// A separate refresh can observe idle after the sweep saw done.
		h.setThread(h.sent[0].threadID, "idle", strp("Audit passed."))
		r.svc.lock()
		r.svc.setLive(AlmaRef(h.sent[0].threadID), "idle", nil, "")
		r.svc.mu.Unlock()
		r.svc.deliverReports(r.ctx)
		r.svc.Sweep(r.ctx)
		if len(h.turns()) != 1 {
			t.Fatalf("same stop reported %d times", len(h.turns()))
		}
	})
	for _, action := range []string{"archive", "resume"} {
		t.Run(action+" clears stale retry", func(t *testing.T) {
			r, h := newReportRig(t, "failed", "failed")
			r.svc.Sweep(r.ctx)
			r.now.Add(5_000)
			r.svc.Sweep(r.ctx)
			if action == "archive" {
				must(r.svc.Archive(r.ctx, obj(t, `{"lead":"alma:lead1","child":"#1"}`)))
			} else {
				h.setThread(h.sent[0].threadID, "running", strp("Continuing."))
			}
			r.svc.Sweep(r.ctx)
			if r.svc.pending["alma:lead1"] != nil || h.attempts != 2 {
				t.Fatal("obsolete stop retained its retry timer")
			}
		})
	}
	t.Run("bounded backoff", func(t *testing.T) {
		delays := []int64{5, 10, 20, 40, 80, 160, 300, 300}
		r, h := newReportRig(t, slices.Repeat([]string{"failed"}, len(delays))...)
		r.svc.Sweep(r.ctx)
		for i, delay := range delays {
			r.now.Add(delay*1000 - 1)
			r.svc.Sweep(r.ctx)
			if h.attempts != i+1 {
				t.Fatalf("unexpected attempt before %ds: %d", delay, h.attempts)
			}
			r.now.Add(1)
			r.svc.Sweep(r.ctx)
		}
		if h.attempts != len(delays)+1 || len(h.turns()) != 1 {
			t.Fatal("report did not recover after a long outage")
		}
	})
	t.Run("wake during delivery", func(t *testing.T) {
		for _, running := range []bool{false, true} {
			r, h := newReportRig(t)
			id := h.sent[0].threadID
			h.onFirst = func() {
				r.svc.WakeThread(id, running)
				if running {
					h.setThread(id, "done", strp("Second turn."))
				}
			}
			r.svc.Sweep(r.ctx)
			r.svc.Sweep(r.ctx)
			r.svc.Sweep(r.ctx)
			turns := h.turns()
			if running && (len(turns) != 2 || !strings.Contains(turns[1].text, "Second turn.")) {
				t.Fatalf("missing second turn: %+v", turns)
			}
			if !running && len(turns) != 1 {
				t.Fatalf("repeated report: %+v", turns)
			}
		}
	})
	t.Run("wait during rejection", func(t *testing.T) {
		r, h := newReportRig(t, "failed")
		h.onFirst = func() {
			w := must(r.svc.Wait(r.ctx, obj(t, `{"lead":"alma:lead1","children":["#1"],"timeoutMs":1000}`)))
			expectAt(t, w, map[string]any{"timedOut": false, "children.0.lastReply": "Audit passed."})
		}
		r.svc.Sweep(r.ctx)
		r.now.Add(settledPollMs)
		r.svc.Sweep(r.ctx)
		if h.attempts != 1 || len(h.turns()) != 0 {
			t.Fatal("report repeated after wait")
		}
	})
	t.Run("save and reload", func(t *testing.T) {
		r, h := newReportRig(t, "failed")
		r.svc.Sweep(r.ctx)
		for i := 0; i < 2; i++ {
			r.svc.lock()
			r.svc.save()
			r.svc.mu.Unlock()
			r.svc.Stop()
			r.svc = r.open(Options{Host: h})
			t.Cleanup(r.svc.Stop)
			r.now.Add(settledPollMs)
			r.svc.Sweep(r.ctx)
			if h.attempts != 2 || len(h.turns()) != 1 {
				t.Fatalf("reload %d: attempts=%d turns=%d", i, h.attempts, len(h.turns()))
			}
		}
	})
	t.Run("canceled before dispatch", func(t *testing.T) {
		r, h := newReportRig(t)
		ctx, cancel := context.WithCancel(r.ctx)
		cancel()
		r.svc.Sweep(ctx)
		if h.attempts != 0 {
			t.Fatal("dispatched on a canceled context")
		}
		r.now.Add(5_000)
		r.svc.Sweep(r.ctx)
		if len(h.turns()) != 1 {
			t.Fatal("report dropped on cancellation")
		}
	})
	t.Run("direct tell preserves contract", func(t *testing.T) {
		r, _ := newReportRig(t, "failed", "busy")
		if !r.svc.TellRef(r.ctx, "alma:lead1", "note") || r.svc.TellRef(r.ctx, "alma:lead1", "note") {
			t.Fatal("direct tell must only retry busy")
		}
	})
	t.Run("sibling completes during backoff", func(t *testing.T) {
		r, h := newReportRig(t, "failed")
		r.svc.Sweep(r.ctx)
		child := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"Review","brief":"review it"}`)))
		r.svc.Sweep(r.ctx)
		r.f.setThread(str(at(child, "open.threadId")), "done", strp("Review passed."))
		r.now.Add(5_000)
		r.svc.Sweep(r.ctx)
		r.svc.Sweep(r.ctx)
		turns := h.turns()
		if len(turns) != 1 || !strings.Contains(turns[0].text, "Audit passed.") || !strings.Contains(turns[0].text, "Review passed.") {
			t.Fatalf("expected one combined report, got %+v", turns)
		}
	})
}

func TestReportDeliveryRecovery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcomes []string
		attempts int
	}{
		{"failed", []string{"failed"}, 2},
		{"busy", []string{"busy"}, 2},
		{"failed_then_busy", []string{"failed", "busy", "busy"}, 4},
		{"lost_ack", []string{"lost-ack"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, h := newReportRig(t, tc.outcomes...)
			for i := 1; i <= tc.attempts; i++ {
				r.now.Add(5_000)
				r.svc.Sweep(r.ctx)
				if h.attempts != i || (i < tc.attempts && len(r.f.turns()) != 0) {
					t.Fatalf("sweep %d: attempts=%d, turns=%d", i, h.attempts, len(r.f.turns()))
				}
			}
			r.svc.Sweep(r.ctx)
			r.now.Add(settledPollMs)
			r.svc.Sweep(r.ctx)
			turns := r.f.turns()
			if h.attempts != tc.attempts || len(turns) != 1 || turns[0].threadID != "lead1" ||
				!strings.Contains(turns[0].text, "<lead-report>") || !strings.Contains(turns[0].text, "Audit passed.") {
				t.Fatalf("attempts=%d, turns=%+v, want exactly one delivery", h.attempts, turns)
			}
		})
	}
}
