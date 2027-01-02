package app

import (
	"context"
	"sync"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdcScreenTap reads an open pane's plain screen once for every watch on
// it: the status line (hdcStatusEffect) and the question watch
// (hdcScreenAskEffect) each read it on their own clock, so a working
// Claude's chat sent pane.read every 2 s and every 1.5 s, some 70 a
// minute, for the same screen. Each watch says how often it needs it;
// the tap reads at the shortest of those and hands every read to all.
// Every watch sees a read at least as often as before, and the
// first comes at once.
type hdcScreenTap struct {
	mu      sync.Mutex
	b       *herdr.ChatBackend
	pane    string
	subs    map[*hdcTapSub]struct{}
	run     *hdcTapRun // nil while no watch is on
	reading bool       // a read is in flight
	done    time.Time  // when the last read came back
	now     bool       // read without waiting (a watch just joined)
	last    string     // what the last good read showed
}

// hdcTapRun is the tap's reading loop, from its first watch to its last.
type hdcTapRun struct {
	cancel context.CancelFunc
	wake   chan struct{}
}

// hdcTapRead is one read of the screen.
type hdcTapRead struct {
	screen string
	err    error
}

// hdcTapSub is one watch on the tap.
type hdcTapSub struct {
	t     *hdcScreenTap
	every time.Duration
	ch    chan hdcTapRead
}

// screenTap is ps's tap on b's pane id (a new one when the pane or its
// computer changed).
func (ps *hdcPaneSt) screenTap(b *herdr.ChatBackend, id string) *hdcScreenTap {
	ps.tapMu.Lock()
	defer ps.tapMu.Unlock()
	if t := ps.tap; t != nil && t.b == b && t.pane == id {
		return t
	}
	ps.tap = &hdcScreenTap{b: b, pane: id, subs: map[*hdcTapSub]struct{}{}}
	return ps.tap
}

// join adds a watch wanting a read every `every`; its reads come on
// sub.ch, the first at once (or the one in flight).
func (t *hdcScreenTap) join(every time.Duration) *hdcTapSub {
	s := &hdcTapSub{t: t, every: every, ch: make(chan hdcTapRead, 1)}
	t.mu.Lock()
	t.subs[s] = struct{}{}
	if t.run == nil {
		ctx, cancel := context.WithCancel(context.Background())
		t.run = &hdcTapRun{cancel: cancel, wake: make(chan struct{}, 1)}
		t.reading, t.done = false, time.Time{}
		go t.loop(ctx, t.run)
	}
	if !t.reading {
		t.now = true
	}
	t.pokeLocked()
	t.mu.Unlock()
	return s
}

func (t *hdcScreenTap) pokeLocked() {
	if t.run == nil {
		return
	}
	select {
	case t.run.wake <- struct{}{}:
	default:
	}
}

// setEvery changes how often the watch wants a read, from its next one.
func (s *hdcTapSub) setEvery(d time.Duration) {
	t := s.t
	t.mu.Lock()
	if s.every != d {
		s.every = d
		t.pokeLocked()
	}
	t.mu.Unlock()
}

// leave ends the watch; the tap stops with its last one.
func (s *hdcTapSub) leave() {
	t := s.t
	t.mu.Lock()
	delete(t.subs, s)
	if len(t.subs) == 0 && t.run != nil {
		t.run.cancel()
		t.run = nil
	}
	t.mu.Unlock()
}

// shown is the screen as last read, "" before the first read.
func (t *hdcScreenTap) shown() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last
}

// next waits for the watch's next read; false once ctx is done.
func (s *hdcTapSub) next(ctx context.Context) (hdcTapRead, bool) {
	select {
	case <-ctx.Done():
		return hdcTapRead{}, false
	case r := <-s.ch:
		return r, true
	}
}

func (t *hdcScreenTap) loop(ctx context.Context, run *hdcTapRun) {
	for {
		t.mu.Lock()
		if t.run != run {
			t.mu.Unlock()
			return
		}
		var every time.Duration
		for s := range t.subs {
			if every == 0 || s.every < every {
				every = s.every
			}
		}
		wait := time.Until(t.done.Add(every))
		if t.now || t.done.IsZero() {
			wait = 0
		}
		t.mu.Unlock()
		if wait > 0 {
			tm := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				tm.Stop()
				return
			case <-run.wake:
				tm.Stop()
				continue // joined, left or retimed: the wait anew
			case <-tm.C:
			}
		}
		t.mu.Lock()
		if t.run != run {
			t.mu.Unlock()
			return
		}
		t.now, t.reading = false, true
		t.mu.Unlock()
		screen, err := t.b.Screen(ctx, t.pane, false)
		t.mu.Lock()
		if t.run != run {
			t.mu.Unlock()
			return
		}
		t.reading = false
		t.done = time.Now()
		if err == nil {
			t.last = screen
		}
		r := hdcTapRead{screen, err}
		for s := range t.subs {
			select { // the newest read only: one not taken yet is stale
			case <-s.ch:
			default:
			}
			s.ch <- r
		}
		t.mu.Unlock()
	}
}
