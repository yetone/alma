package herdr

// The grid the view showing a pane has room for, sent to the host on the
// screen socket as {"type":"size","cols":C,"rows":R}. The host holds a
// herdr-core pane at that size while the socket is open (an attach that
// may resize, as Herdr.app's window is). With no viewer a herdr-core
// terminal is 200×120, taller than the view, and a full-screen program
// (Claude Code) drew its input box and status line below it (菜汤Andy).
// An older host, or the old herdr, lets the message pass.

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// ScreenSizeSettle is how long a size waits for the next one before it
// goes: a window dragged bigger resizes the pane once it stops, not on
// every frame. Tests shorten it.
var ScreenSizeSettle = 60 * time.Millisecond

// TerminalDisplay is the palette used to answer OSC 10 and 11 in the pane.
type TerminalDisplay struct {
	FG string `json:"fg"`
	BG string `json:"bg"`
}

// screenSize is the size the view asked for, for the socket's sender.
type screenSize struct {
	mu         sync.Mutex
	cols, rows int
	display    TerminalDisplay
	claim      bool // ClaimSize: send it again even unchanged
	ch         chan struct{}
}

func (s *screenSize) signal() {
	select {
	case s.ch <- struct{}{}:
	default:
	}
}

// SetSize asks the host to size the pane to cols×rows cells, the grid the
// view has room for; it goes when it changed, and again on each new socket.
func (f *ScreenFeed) SetSize(cols, rows int) {
	f.SetGrid(cols, rows, TerminalDisplay{})
}

// SetGrid sends palette changes even when the view has not resized.
func (f *ScreenFeed) SetGrid(cols, rows int, display TerminalDisplay) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s := &f.size
	s.mu.Lock()
	if s.cols == cols && s.rows == rows && s.display == display {
		s.mu.Unlock()
		return
	}
	s.cols, s.rows, s.display = cols, rows, display
	s.mu.Unlock()
	s.signal()
}

// ClaimSize sends the size again, unchanged: the view took the focus, and
// its size is the pane's again after another viewer (Herdr.app) had it.
func (f *ScreenFeed) ClaimSize() {
	s := &f.size
	s.mu.Lock()
	if s.cols == 0 {
		s.mu.Unlock()
		return
	}
	s.claim = true
	s.mu.Unlock()
	s.signal()
}

// sendSizes writes the size on ws until ctx ends: the one asked for when
// the socket opens, then each change (and claim) once it settles.
func (f *ScreenFeed) sendSizes(ctx context.Context, ws *websocket.Conn) {
	s := &f.size
	var sent [2]int
	var colors TerminalDisplay
	for {
		s.mu.Lock()
		want, claim, display := [2]int{s.cols, s.rows}, s.claim, s.display
		s.claim = false
		s.mu.Unlock()
		if want[0] > 0 && (want != sent || claim || colors != display) {
			m := map[string]any{"type": "size", "cols": want[0], "rows": want[1]}
			if display.FG != "" && display.BG != "" {
				m["display"] = display
				// RESIZE takes ownership from other viewers. A palette
				// change alone must only update this viewer's facts.
				if sent == want && !claim {
					m = map[string]any{"type": "display", "display": display}
				}
			}
			b, _ := json.Marshal(m)
			if ws.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
			sent, colors = want, display
		}
		select {
		case <-ctx.Done():
			return
		case <-s.ch:
		}
		sleepCtx(ctx, ScreenSizeSettle)
	}
}
