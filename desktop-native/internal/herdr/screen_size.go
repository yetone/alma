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

// screenSize is the size the view asked for, for the socket's sender.
type screenSize struct {
	mu         sync.Mutex
	cols, rows int
	clipboard  screenClipboard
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
	if cols <= 0 || rows <= 0 {
		return
	}
	s := &f.size
	s.mu.Lock()
	if s.cols == cols && s.rows == rows {
		s.mu.Unlock()
		return
	}
	s.cols, s.rows = cols, rows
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
	var sentFocus uint32
	for {
		s.mu.Lock()
		want, claim := [2]int{s.cols, s.rows}, s.claim
		focus := s.clipboard.focus
		s.claim = false
		s.mu.Unlock()
		if want[0] > 0 && (want != sent || claim) {
			b, _ := json.Marshal(map[string]any{"type": "size", "cols": want[0], "rows": want[1]})
			if ws.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
			sent = want
		}
		if sent[0] > 0 && focus != sentFocus {
			b, _ := json.Marshal(map[string]any{"type": "clipboard", "focus": focus})
			if ws.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
			sentFocus = focus
		}
		select {
		case <-ctx.Done():
			return
		case <-s.ch:
		}
		sleepCtx(ctx, ScreenSizeSettle)
	}
}
