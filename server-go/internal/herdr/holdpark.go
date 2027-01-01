package herdr

// hold-park.ts: the size a terminal view holds a herdr-core pane at, kept
// after the view closes (ParkedHolds), and what one screen socket asks for
// (ViewHold).

import (
	"sync"
	"time"
)

// ScreenHold is HerdrCoreHold as a view uses it: *CoreHold is one.
type ScreenHold interface {
	Resize(cols, rows int)
	setDisplay(terminalDisplay)
	Close()
	Ended() bool
	Size() (cols, rows int)
}

// ParkedHolds is the holds of terminal views that closed, kept by pane.
// herdr-core sizes a terminal no viewer holds to its headless 200×120, so
// a desktop view that closed sent its pane back to 200 columns, and on the
// phone each wrapped row ran on into the next. A parked hold keeps the pane
// at the size it was last shown at until a view takes it again or the
// terminal ends.
type ParkedHolds struct {
	limit int
	mu    sync.Mutex
	held  map[string]ScreenHold
	order []string // held's keys, oldest first (a Map's order)
}

// NewParkedHolds keeps at most limit holds (0: 32).
func NewParkedHolds(limit int) *ParkedHolds {
	if limit <= 0 {
		limit = 32
	}
	return &ParkedHolds{limit: limit, held: map[string]ScreenHold{}}
}

func (p *ParkedHolds) drop(pane string) {
	delete(p.held, pane)
	for i, k := range p.order {
		if k == pane {
			p.order = append(p.order[:i:i], p.order[i+1:]...)
			return
		}
	}
}

// Take is the pane's parked hold, for a view opening on it; nil when none
// is still held.
func (p *ParkedHolds) Take(pane string) ScreenHold {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.held[pane]
	p.drop(pane)
	if h == nil || h.Ended() {
		return nil
	}
	return h
}

// Park keeps a closed view's hold; the pane's older one, and the oldest
// past the limit, let go.
func (p *ParkedHolds) Park(pane string, hold ScreenHold) {
	p.mu.Lock()
	old := p.held[pane]
	p.drop(pane)
	var closing []ScreenHold
	if old != nil && old != hold {
		closing = append(closing, old)
	}
	if !hold.Ended() {
		p.held[pane] = hold
		p.order = append(p.order, pane)
		for _, k := range append([]string(nil), p.order...) {
			if p.held[k].Ended() {
				p.drop(k)
			}
		}
		for len(p.held) > p.limit {
			k := p.order[0]
			closing = append(closing, p.held[k])
			p.drop(k)
		}
	}
	p.mu.Unlock()
	for _, h := range closing {
		h.Close()
	}
}

// Size is how many holds are parked.
func (p *ParkedHolds) Size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.held)
}

// TakenHold is a hold a view took: the parked one it took over and the
// size that one had (Before, when HasBefore), or a new one.
type TakenHold struct {
	Hold       ScreenHold
	HasBefore  bool
	BeforeCols int
	BeforeRows int
}

// ViewHold is the size one screen socket asks for. A desktop's terminal
// view holds the pane at its grid, and the hold is parked when the view
// closes. A phone asks only while its keyboard is up (typing), for the
// rows above the keyboard; when the keyboard goes, or the phone leaves,
// the pane gets its size back: the parked hold it took over goes back to
// its size and is parked again, and a hold of its own lets go.
type ViewHold struct {
	take func(cols, rows int, display terminalDisplay) *TakenHold
	park func(ScreenHold)

	mu     sync.Mutex
	hold   ScreenHold
	before *TakenHold // nil: none
	typing bool
	// linger keeps a phone's hold a moment after its socket closed
	// (Leave); nil: it lets go at once.
	linger func(*Lingering)
}

// LeaveGrace is how long a phone's hold outlives its socket. A phone on
// the relay loses its link now and then and is back on a new socket in a
// few seconds; giving the pane its size back at the drop and asking for
// the phone's again on the new socket resized it twice, and the agent
// drew its whole screen twice, wide then narrow, under the reader
// (yetone/alma-releases#957).
const LeaveGrace = 15 * time.Second

// Lingering is a phone's hold whose socket closed, kept for the phone
// to come back to (LeaveGrace), and the parked hold's size it took over.
type Lingering struct {
	Hold   ScreenHold
	Before *TakenHold // nil: the phone's own hold
}

// NewViewHold is new ViewHold(take, park).
func NewViewHold(take func(cols, rows int, display terminalDisplay) *TakenHold, park func(ScreenHold)) *ViewHold {
	return &ViewHold{take: take, park: park}
}

// Ask holds the pane at cols×rows; false when it can't be held (an old
// herdr's pane).
func (v *ViewHold) Ask(cols, rows int, typing bool, display terminalDisplay) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.hold != nil && !v.hold.Ended() {
		v.hold.Resize(cols, rows)
	} else {
		v.hold, v.before = nil, nil
		if taken := v.take(cols, rows, display); taken != nil {
			v.hold = taken.Hold
			if taken.HasBefore {
				v.before = taken
			}
		}
	}
	// A parked hold may still be using the previous viewer's theme.
	if v.hold != nil && display.fg != "" {
		v.hold.setDisplay(display)
	}
	v.typing = typing
	return v.hold != nil
}

func (v *ViewHold) setDisplay(d terminalDisplay) {
	if d.fg == "" {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.hold != nil {
		v.hold.setDisplay(d)
	}
}

// Release: the view let go (the keyboard went away, or the socket closed).
func (v *ViewHold) Release() {
	v.mu.Lock()
	defer v.mu.Unlock()
	hold := v.hold
	v.hold = nil
	if hold == nil {
		return
	}
	if v.typing {
		giveBack(hold, v.before, v.park)
	} else {
		v.park(hold)
	}
	v.before = nil
	v.typing = false
}

// Leave: the socket closed. A phone's hold lingers (linger) for the phone
// to take again on its next socket; anything else is Release.
func (v *ViewHold) Leave() {
	v.mu.Lock()
	if v.typing && v.linger != nil && v.hold != nil && !v.hold.Ended() {
		l := &Lingering{Hold: v.hold, Before: v.before}
		v.hold, v.before, v.typing = nil, nil, false
		v.mu.Unlock()
		v.linger(l)
		return
	}
	v.mu.Unlock()
	v.Release()
}

// giveBack lets go of a phone's hold: a parked hold it took over goes
// back to its size and is parked again, and a hold of its own closes.
func giveBack(hold ScreenHold, before *TakenHold, park func(ScreenHold)) {
	if before != nil && !hold.Ended() {
		hold.Resize(before.BeforeCols, before.BeforeRows)
		park(hold)
		return
	}
	hold.Close()
}
