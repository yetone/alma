package lead

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

type spawnSlowCreateHost struct {
	*fake
	mu      sync.Mutex
	created int
	entered chan struct{}
	release chan struct{}
}

func (h *spawnSlowCreateHost) CreateThread(ctx context.Context, title, projectID, model, effort string) (string, error) {
	h.mu.Lock()
	h.created++
	first := h.created == 1
	h.mu.Unlock()
	if first {
		close(h.entered)
		<-h.release
	}
	return h.fake.CreateThread(ctx, title, projectID, model, effort)
}

func TestSpawnRejectsAtCapacityWithoutOrphanThreads(t *testing.T) {
	r := newRig(t)
	for i := 1; i <= childrenMax; i++ {
		id := fmt.Sprintf("c%d", i)
		r.f.threads[id] = &fakeThread{title: id, state: "idle"}
		must(r.svc.Attach(r.ctx, obj(t, fmt.Sprintf(`{"lead":"alma:lead1","child":"alma:%s"}`, id))))
	}
	threadsBefore := len(r.f.threads)
	sentBefore := len(r.f.sent)
	herdrBefore := len(r.f.herdrStarts)

	// Alma spawn at 60/60 must fail with 409 without creating an orphaned thread.
	if _, err := r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"alma","title":"Overflow","brief":"do work"}`)); status(err) != 409 {
		t.Fatalf("alma spawn at limit: got %v, want 409", err)
	}
	if len(r.f.threads) != threadsBefore {
		t.Fatalf("alma spawn at limit leaked thread: got %d threads, want %d", len(r.f.threads), threadsBefore)
	}
	if len(r.f.sent) != sentBefore {
		t.Fatalf("alma spawn at limit called SendAlma: got %d, want %d", len(r.f.sent), sentBefore)
	}

	// Coding-agent (Herdr) spawn at 60/60 must fail with 409 without starting a pane.
	if _, err := r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"claude","title":"Overflow Herdr","brief":"do work"}`)); status(err) != 409 {
		t.Fatalf("herdr spawn at limit: got %v, want 409", err)
	}
	if len(r.f.herdrStarts) != herdrBefore {
		t.Fatalf("herdr spawn at limit leaked pane: got %d calls, want %d", len(r.f.herdrStarts), herdrBefore)
	}

	// Archiving one child frees a slot and lets the next spawn succeed.
	must(r.svc.Archive(r.ctx, obj(t, `{"lead":"alma:lead1","child":"#1"}`)))
	got := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"alma","title":"After archive","brief":"do work"}`)))
	expectAt(t, got, map[string]any{"agent": "alma", "title": "After archive"})
	if len(r.f.threads) != threadsBefore+1 {
		t.Fatalf("expected 1 new thread after archive, got %d (was %d)", len(r.f.threads), threadsBefore)
	}
}

func TestConcurrentSpawnsAtLastSlotCreateOnlyOneThread(t *testing.T) {
	r := newRig(t)
	h := &spawnSlowCreateHost{
		fake:    r.f,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	s := r.open(Options{Host: h})
	t.Cleanup(s.Stop)

	for i := 1; i <= childrenMax-1; i++ {
		id := fmt.Sprintf("c%d", i)
		r.f.threads[id] = &fakeThread{title: id, state: "idle"}
		must(s.Attach(r.ctx, obj(t, fmt.Sprintf(`{"lead":"alma:lead1","child":"alma:%s"}`, id))))
	}

	firstErr := make(chan error, 1)
	go func() {
		_, err := s.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","agent":"alma","title":"Winner","brief":"first"}`))
		firstErr <- err
	}()
	<-h.entered

	// While the 60th spawn is creating its thread, concurrent spawns must see
	// the reserved slot and reject with 409 without calling CreateThread.
	const contenders = 4
	var wg sync.WaitGroup
	errs := make([]error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = s.Spawn(r.ctx, obj(t, fmt.Sprintf(`{"lead":"alma:lead1","agent":"alma","title":"Contender %d","brief":"race"}`, idx)))
		}(i)
	}
	wg.Wait()
	close(h.release)

	if err := <-firstErr; err != nil {
		t.Fatalf("first spawn failed: %v", err)
	}
	for i, err := range errs {
		if status(err) != 409 {
			t.Fatalf("contender %d: got %v, want 409", i, err)
		}
	}
	h.mu.Lock()
	created := h.created
	h.mu.Unlock()
	if created != 1 {
		t.Fatalf("expected exactly 1 CreateThread call across racing spawns, got %d", created)
	}
}
