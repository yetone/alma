package platform

import (
	"math"
	"slices"
	"time"
)

// TouchGesture turns fingers on a touchscreen into what the mouse and a
// touchpad do, as on phones, for a backend whose system makes touches a
// mouse that presses where a finger lands and selects text as it moves
// (alma patch: touch scrolling on Windows): a tap clicks where it lands,
// and one held there TouchLongPress or longer right-clicks, as Windows's
// press and hold does; a finger moving further than TouchSlop scrolls the
// content under it along with it, as a touchpad's phased gesture, and
// coasts on when it flicks (Coast); two pinch to zoom between them and
// scroll as they move together. A finger landing while the content
// coasts stops it, and doesn't tap.
//
// Positions are in DIPs, ids tell the fingers apart. The events have no
// Mods, nor Clicks: the backend adds them.
type TouchGesture struct {
	// fingers are down, in the order they landed; the first two count.
	fingers []touchFinger
	// tap tells that the only finger down stayed within TouchSlop of
	// where it landed, at startX, startY at time start.
	tap            bool
	startX, startY float64
	start          time.Time
	// caught tells that the fingers landed on content coasting, which
	// they stopped: they tap nothing.
	caught bool
	// x, y is where the fingers last scrolled from: the finger, or the
	// midpoint of two, dist apart.
	x, y, dist float64
	// scrolling tells that a phased scroll began, and ends as the last
	// finger lifts.
	scrolling bool
	// moves are the last places the fingers scrolled to, for the speed
	// they lift at.
	moves []touchMove
	// coasting tells that the content coasts on at vx, vy DIPs a second
	// the way the fingers went, as of coastAt.
	coasting bool
	vx, vy   float64
	coastAt  time.Time
}

type touchFinger struct {
	id   uint64
	x, y float64
}

type touchMove struct {
	at   time.Time
	x, y float64
}

const (
	// TouchSlop is how far a finger moves before it scrolls rather than
	// taps, in DIPs.
	TouchSlop = 8
	// TouchLongPress is how long a finger held still right-clicks.
	TouchLongPress = 500 * time.Millisecond

	// touchFlingWindow is how far back the moves before a finger lifts
	// tell its speed: a finger that stopped before lifting coasts not.
	touchFlingWindow = 100 * time.Millisecond
	// touchFlingMin and touchFlingMax bound the speed content coasts at,
	// in DIPs a second.
	touchFlingMin = 250
	touchFlingMax = 8000
	// touchCoastStop is the speed coasting stops at.
	touchCoastStop = 20
	// touchFriction is the time coasting takes to slow to 1/e of its
	// speed, as UIScrollView's normal deceleration (0.998 a millisecond).
	touchFriction = 500 * time.Millisecond
)

// Begin puts finger id down at x, y at now.
func (g *TouchGesture) Begin(id uint64, x, y float64, now time.Time) []SurfaceEvent {
	if g.find(id) >= 0 {
		return nil
	}
	var out []SurfaceEvent
	if len(g.fingers) == 0 {
		g.caught = false
		if g.coasting {
			out = g.stopCoasting(out)
			g.caught = true
		}
	}
	g.fingers = append(g.fingers, touchFinger{id, x, y})
	g.tap = len(g.fingers) == 1 && !g.caught
	if len(g.fingers) == 1 {
		g.startX, g.startY, g.start = x, y, now
	}
	g.anchor()
	return out
}

// Move moves finger id to x, y at now.
func (g *TouchGesture) Move(id uint64, x, y float64, now time.Time) []SurfaceEvent {
	i := g.find(id)
	if i < 0 {
		return nil
	}
	g.fingers[i].x, g.fingers[i].y = x, y
	var out []SurfaceEvent
	switch {
	case i >= 2:
	case len(g.fingers) == 1:
		if (g.tap || g.caught) && !g.scrolling && math.Hypot(x-g.startX, y-g.startY) < TouchSlop {
			break
		}
		g.tap = false
		out = g.scroll(out, x, y, now)
	default:
		g.tap = false
		a, b := g.fingers[0], g.fingers[1]
		mx, my := (a.x+b.x)/2, (a.y+b.y)/2
		out = g.scroll(out, mx, my, now)
		if d := math.Hypot(a.x-b.x, a.y-b.y); d > 0 {
			if g.dist > 0 && d != g.dist {
				out = append(out, SurfaceEvent{Kind: PointerZoom, X: mx, Y: my, Scale: d / g.dist})
			}
			g.dist = d
		}
	}
	return out
}

// End lifts finger id at x, y at now; canceled, as when the system takes
// the touch, it neither moves, taps, nor coasts. The content coasts on
// once the last finger lifts from a flick: Coasting tells, and Coast
// moves it.
func (g *TouchGesture) End(id uint64, x, y float64, now time.Time, canceled bool) []SurfaceEvent {
	i := g.find(id)
	if i < 0 {
		return nil
	}
	var out []SurfaceEvent
	if !canceled {
		out = g.Move(id, x, y, now)
	}
	g.fingers = slices.Delete(g.fingers, i, i+1)
	if len(g.fingers) > 0 {
		g.anchor()
		return out
	}
	if g.tap && !canceled {
		button := 0
		if now.Sub(g.start) >= TouchLongPress {
			button = 1
		}
		out = append(out,
			SurfaceEvent{Kind: PointerDown, X: g.startX, Y: g.startY, Button: button},
			SurfaceEvent{Kind: PointerUp, X: g.startX, Y: g.startY, Button: button})
	}
	g.tap = false
	if g.scrolling {
		g.scrolling = false
		out = append(out, SurfaceEvent{Kind: PointerScroll, X: g.x, Y: g.y, Precise: true, Phase: ScrollPhaseEnded})
		if !canceled {
			g.vx, g.vy = g.speed(now)
			if math.Hypot(g.vx, g.vy) >= touchFlingMin {
				g.coasting, g.coastAt = true, now
			}
		}
	}
	g.moves = g.moves[:0]
	if g.coasting {
		return out
	}
	// Nothing hovers once the fingers are gone.
	return append(out, SurfaceEvent{Kind: PointerLeave})
}

// Cancel ends the fingers' gesture and its coasting, as when the window
// loses them.
func (g *TouchGesture) Cancel() []SurfaceEvent {
	var out []SurfaceEvent
	if g.coasting {
		// A fling has no fingers left to report the final leave. An
		// interruption ends it just as its last natural frame would.
		return append(g.stopCoasting(out), SurfaceEvent{Kind: PointerLeave})
	}
	if len(g.fingers) == 0 {
		return out
	}
	g.fingers = g.fingers[:0]
	g.tap, g.caught = false, false
	if g.scrolling {
		g.scrolling = false
		out = append(out, SurfaceEvent{Kind: PointerScroll, X: g.x, Y: g.y, Precise: true, Phase: ScrollPhaseEnded})
	}
	g.moves = g.moves[:0]
	return append(out, SurfaceEvent{Kind: PointerLeave})
}

// Has reports whether finger id is down.
func (g *TouchGesture) Has(id uint64) bool { return g.find(id) >= 0 }

// Fingers reports how many fingers are currently down.
func (g *TouchGesture) Fingers() int { return len(g.fingers) }

// Coasting reports whether the content coasts on after a flick, which
// Coast moves on at each of the display's refreshes, or a timer's.
func (g *TouchGesture) Coasting() bool { return g.coasting }

// Coast moves coasting content on to now, slowing it, and stops it once
// it has slowed down.
func (g *TouchGesture) Coast(now time.Time) []SurfaceEvent {
	if !g.coasting {
		return nil
	}
	dt := now.Sub(g.coastAt).Seconds()
	if dt <= 0 {
		return nil
	}
	g.coastAt = now
	// The speed falls by e every touchFriction: the content goes as far
	// as the speed takes it over dt, falling meanwhile.
	tau := touchFriction.Seconds()
	decay := math.Exp(-dt / tau)
	dx, dy := g.vx*tau*(1-decay), g.vy*tau*(1-decay)
	g.vx, g.vy = g.vx*decay, g.vy*decay
	var out []SurfaceEvent
	if dx != 0 || dy != 0 {
		out = append(out, SurfaceEvent{Kind: PointerScroll, X: g.x, Y: g.y, DX: -dx, DY: -dy, Precise: true, Momentum: true, Phase: ScrollPhaseMomentum})
	}
	if math.Hypot(g.vx, g.vy) < touchCoastStop {
		out = g.stopCoasting(out)
		out = append(out, SurfaceEvent{Kind: PointerLeave})
	}
	return out
}

func (g *TouchGesture) stopCoasting(out []SurfaceEvent) []SurfaceEvent {
	g.coasting, g.vx, g.vy = false, 0, 0
	return append(out, SurfaceEvent{Kind: PointerScroll, X: g.x, Y: g.y, Precise: true, Momentum: true, Phase: ScrollPhaseMomentumEnded})
}

// scroll scrolls the content at the last point along to x, y, following
// the fingers: the other way from a scroll bar's thumb. The first scroll
// of the fingers begins a phased gesture, which the content under them
// latches as it does a touchpad's.
func (g *TouchGesture) scroll(out []SurfaceEvent, x, y float64, now time.Time) []SurfaceEvent {
	if x != g.x || y != g.y {
		phase := ScrollPhaseChanged
		if !g.scrolling {
			g.scrolling, phase = true, ScrollPhaseBegan
		}
		out = append(out, SurfaceEvent{Kind: PointerScroll, X: g.x, Y: g.y, DX: g.x - x, DY: g.y - y, Precise: true, Phase: phase})
		g.moves = append(g.moves, touchMove{now, x, y})
		if len(g.moves) > 32 {
			g.moves = slices.Delete(g.moves, 0, len(g.moves)-32)
		}
	}
	g.x, g.y = x, y
	return out
}

// speed is how fast, in DIPs a second, the fingers moved over the last
// touchFlingWindow up to now, as they lift.
func (g *TouchGesture) speed(now time.Time) (vx, vy float64) {
	n := len(g.moves)
	if n < 2 {
		return 0, 0
	}
	last := g.moves[n-1]
	if now.Sub(last.at) > touchFlingWindow/2 {
		return 0, 0 // the fingers rested before lifting
	}
	first := last
	for i := n - 2; i >= 0 && now.Sub(g.moves[i].at) <= touchFlingWindow; i-- {
		first = g.moves[i]
	}
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0 {
		return 0, 0
	}
	vx, vy = (last.x-first.x)/dt, (last.y-first.y)/dt
	if v := math.Hypot(vx, vy); v > touchFlingMax {
		vx, vy = vx*touchFlingMax/v, vy*touchFlingMax/v
	}
	return vx, vy
}

// anchor scrolls and pinches from where the fingers are now.
func (g *TouchGesture) anchor() {
	a := g.fingers[0]
	g.x, g.y, g.dist = a.x, a.y, 0
	if len(g.fingers) > 1 {
		b := g.fingers[1]
		g.x, g.y, g.dist = (a.x+b.x)/2, (a.y+b.y)/2, math.Hypot(a.x-b.x, a.y-b.y)
	}
	// The speed is the fingers' since then.
	g.moves = g.moves[:0]
}

func (g *TouchGesture) find(id uint64) int {
	return slices.IndexFunc(g.fingers, func(f touchFinger) bool { return f.id == id })
}
