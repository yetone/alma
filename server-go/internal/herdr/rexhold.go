package herdr

import (
	"sync"
	"time"
)

// rexHold sizes a Rex terminal to the view in Alma that shows it. It only
// asks: Rex gives a terminal the size of the app that owns it, and Alma's
// while no app has it open, so one on the person's screen is never resized
// under them.
type rexHold struct {
	s     *rexSource
	block string

	mu         sync.Mutex
	cols, rows int
	busy       bool // a goroutine is asking
	ended      bool
}

func (s *rexSource) hold(block string, cols, rows int) *rexHold {
	h := &rexHold{s: s, block: block}
	h.Resize(cols, rows)
	return h
}

// Resize asks for the size without waiting; of several, the last stands. The
// same size is asked for again: an app may have had the terminal since.
func (h *rexHold) Resize(cols, rows int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cols <= 0 || rows <= 0 || h.ended {
		return
	}
	h.cols, h.rows = cols, rows
	if !h.busy {
		h.busy = true
		go h.ask()
	}
}

func (h *rexHold) ask() {
	for {
		cols, rows := h.Size()
		_, err := h.s.blockCall(h.block, "resize", obj("columns", float64(cols), "rows", float64(rows)), 5*time.Second)
		if err == nil {
			h.s.stale(h.block)
		}
		h.mu.Lock()
		if e, ok := asRPCError(err); ok && (e.Code == "not_found" || e.Code == "session_not_found") {
			h.ended = true
		}
		if h.ended || cols == h.cols && rows == h.rows {
			if err != nil {
				h.cols, h.rows = 0, 0 // the next ask is a new one
			}
			h.busy = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
	}
}

// Close leaves the terminal at its size, until an app or a view wants another.
func (h *rexHold) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ended = true
}

func (h *rexHold) Ended() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ended
}

func (h *rexHold) Size() (cols, rows int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cols, h.rows
}

// stale has what a block says of itself asked again.
func (s *rexSource) stale(block string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.facts[block]; f != nil {
		f.at = time.Time{}
	}
}
