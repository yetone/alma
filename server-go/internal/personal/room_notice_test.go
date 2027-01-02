package personal

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestPostNoticeCallbackSkippedWhenNotCreated(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
	h.threads["room1"] = true
	h.postDedup = true

	var mu sync.Mutex
	var calls int
	a.SetOnNoticePosted(func(_ context.Context, _ string, _ *jsonx.Object) {
		mu.Lock()
		calls++
		mu.Unlock()
	})

	a.mu.Lock()
	a.notifyToLocked(context.Background(), "room1", "herdr done", obj("type", "message", "status", "done", "botId", "b-dev"), nil, "run:r1", nil)
	a.mu.Unlock()

	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 0 {
		t.Fatalf("OnNoticePosted called %d times when created=false, want 0", got)
	}
}

func TestPostNoticeCallbackSkippedWhenHiddenRepeat(t *testing.T) {
	runFinish := func(t *testing.T, reportOf string) int {
		t.Helper()
		a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
		h.threads["room1"] = true
		h.threads["bg1"] = true
		h.reportOf = reportOf

		var mu sync.Mutex
		var calls int
		a.SetOnNoticePosted(func(_ context.Context, threadID string, meta *jsonx.Object) {
			mu.Lock()
			if threadID == "room1" && sv(meta, "type") == "message" {
				calls++
			}
			mu.Unlock()
		})

		a.mu.Lock()
		run := a.newRunLocked(obj("kind", "dispatch", "title", "Herdr follow-up", "threadId", "bg1", "reportThreadId", "room1", "botId", "b-dev", "status", "running"))
		a.finishRunLocked(context.Background(), run, "done", sp("@designer ready for review"), nil, true)
		a.mu.Unlock()

		if reportOf == "" {
			waitFor(t, h, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return calls == 1
			})
		} else {
			time.Sleep(30 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return calls
	}

	if got := runFinish(t, "room1--a1"); got != 0 {
		t.Fatalf("hidden duplicate report invoked OnNoticePosted %d times, want 0", got)
	}
	if got := runFinish(t, ""); got != 1 {
		t.Fatalf("visible report invoked OnNoticePosted %d times, want 1", got)
	}
}

func TestNodeHostPostNoticeCreatedSemantics(t *testing.T) {
	ctx := context.Background()
	meta := obj("type", "message", "status", "done")

	// GoPostNotice passthrough: created=true and created=false.
	var goCreated bool
	nh := &NodeHost{
		GoPostNotice: func(context.Context, string, string, string, *jsonx.Object, any) (string, bool, bool) {
			return "t--pn-12345678", goCreated, true
		},
	}
	goCreated = true
	id, created, err := nh.PostNotice(ctx, "t", "hi", "12345678", meta, nil)
	if err != nil || id != "t--pn-12345678" || !created {
		t.Fatalf("GoPostNotice created=true: id=%q created=%v err=%v", id, created, err)
	}
	goCreated = false
	id, created, err = nh.PostNotice(ctx, "t", "hi", "12345678", meta, nil)
	if err != nil || id != "t--pn-12345678" || created {
		t.Fatalf("GoPostNotice created=false: id=%q created=%v err=%v", id, created, err)
	}

	// Node fallback path returns created=false conservatively.
	fallback := &NodeHost{
		Call: func(_ context.Context, _ any, _ bool) (any, error) {
			return "t--pn-fallback", nil
		},
	}
	id, created, err = fallback.PostNotice(ctx, "t", "hi", "12345678", meta, nil)
	if err != nil || id != "t--pn-fallback" || created {
		t.Fatalf("Node fallback: id=%q created=%v err=%v, want created=false", id, created, err)
	}
}

func TestFlushLockedNoticeCallbackConcurrentAndCtxCancelSafe(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true}}`)
	h.threads["room1"] = true

	const total = 12
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(total)

	var mu sync.Mutex
	seen := make(map[string]bool, total)
	ctxCanceled := 0

	a.SetOnNoticePosted(func(cbCtx context.Context, threadID string, meta *jsonx.Object) {
		defer wg.Done()
		// Wait until after the caller cancels its context and flushLocked has released a.mu.
		<-release
		// Re-entering a.mu must never deadlock with flushLocked.
		_ = a.Settings()
		_ = a.MainThreadID(cbCtx)
		mu.Lock()
		if cbCtx.Err() != nil {
			ctxCanceled++
		}
		if threadID == "room1" && sv(meta, "type") == "message" {
			seen[sv(meta, "seq")] = true
		}
		mu.Unlock()
	})

	parentCtx, cancel := context.WithCancel(context.Background())

	a.mu.Lock()
	for i := range total {
		n := jsonx.NewObject()
		n.Set("noticeId", noticeKey())
		n.Set("threadId", "room1")
		n.Set("text", "update "+strconv.Itoa(i))
		n.Set("meta", obj("type", "message", "status", "done", "botId", "b-dev", "seq", strconv.Itoa(i)))
		a.st.queue = append(a.st.queue, n)
	}
	a.flushLocked(parentCtx)
	a.mu.Unlock()

	// Cancel upstream context immediately after flushLocked returns, then let callbacks proceed.
	cancel()
	close(release)

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async OnNoticePosted callbacks (possible deadlock)")
	}

	mu.Lock()
	defer mu.Unlock()
	if ctxCanceled != 0 {
		t.Fatalf("async callback received canceled ctx %d times, want 0", ctxCanceled)
	}
	if len(seen) != total {
		t.Fatalf("saw %d distinct callbacks, want %d", len(seen), total)
	}
}
