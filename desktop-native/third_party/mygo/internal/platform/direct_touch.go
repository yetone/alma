package platform

import (
	"math"
	"time"
)

// TouchTarget is what a finger landed on. Only explicit controls drag
// immediately. A conversation row can itself support mouse reordering
// without a swipe on it starting a drag.
type TouchTarget struct {
	ID       uint64
	Dismiss  uint64 // an open panel owns this outside tap
	Disabled bool
	Busy     bool // a mouse press or drag already owns the pointer
	Handle   bool // a slider, splitter, or other dedicated grip
	Text     bool // a hold followed by a drag selects text
	Window   bool // a title bar
}

// TouchPhase corresponds to a finger's lifetime, not the scroll's.
type TouchPhase uint8

const (
	TouchBegan TouchPhase = iota
	TouchMoved
	TouchEnded
	TouchCancelled
)

// TouchSample is one contact in the surface's coordinate space, in DIPs.
type TouchSample struct {
	Phase TouchPhase
	ID    uint64
	X, Y  float64
	At    time.Time
	Mods  Modifiers
}

// DirectTouch adapts TouchGesture to controls drawn by MyGo. The driver
// and Tester both use this path. In particular a button never gets a
// speculative PointerDown that would have to be undone when scrolling.
type DirectTouch struct {
	gesture   TouchGesture
	target    TouchTarget
	drag      bool
	highlight uint64
	clicks    ClickCounter
	// DoubleClick is the system interval, or zero for the default.
	DoubleClick time.Duration
}

func touchHit(send func(SurfaceEvent) bool, x, y float64) TouchTarget {
	var hit TouchTarget
	send(SurfaceEvent{Kind: TouchHitTest, Touch: &hit, X: x, Y: y})
	return hit
}

// InputBatch delivers the contacts AppKit reported in one event. Publish
// their coordinates together before measuring the midpoint and distance.
// Otherwise moving two fingers in parallel is interpreted as two pinches,
// one against each finger's previous position. Move sees the same final
// distance on the next contact and sends no second scroll or zoom.
func (t *DirectTouch) InputBatch(samples []TouchSample, send func(SurfaceEvent) bool) {
	g := &t.gesture
	if len(samples) > 1 && g.Fingers() > 1 {
		for _, s := range samples {
			if s.Phase == TouchMoved || s.Phase == TouchEnded {
				if i := g.find(s.ID); i >= 0 {
					g.fingers[i].x, g.fingers[i].y = s.X, s.Y
				}
			}
		}
	}
	for _, s := range samples {
		t.Input(s, send)
	}
}

// Input delivers a change to a surface. Once a press turns into a drag
// only the finger which started it controls the handle.
func (t *DirectTouch) Input(s TouchSample, send func(SurfaceEvent) bool) {
	g := &t.gesture
	if s.Phase == TouchCancelled {
		t.Cancel(send)
		return
	}
	if s.Phase == TouchBegan {
		if t.drag || g.Has(s.ID) {
			return
		}
		if g.Fingers() == 0 {
			t.target = touchHit(send, s.X, s.Y)
			if t.target.Busy {
				return
			}
		} else {
			t.clicks = ClickCounter{}
		}
		t.deliver(g.Begin(s.ID, s.X, s.Y, s.At), s, send)
		if g.tap && !t.target.Disabled && t.target.ID != 0 {
			t.highlight = t.target.ID
			send(SurfaceEvent{Kind: TouchHighlight, ID: t.highlight})
		} else {
			t.clearHighlight(send)
		}
		return
	}
	if !g.Has(s.ID) {
		return
	}
	if t.target.Dismiss != 0 {
		// Don't even press the button under a dismissing finger. Menus
		// that disappear or change while it is down invalidate the tap.
		if !g.tap || math.Hypot(s.X-g.startX, s.Y-g.startY) >= TouchSlop {
			t.Cancel(send)
		} else if s.Phase == TouchEnded {
			if touchHit(send, g.startX, g.startY) == t.target && touchHit(send, s.X, s.Y) == t.target {
				send(SurfaceEvent{Kind: TouchDismiss, X: g.startX, Y: g.startY, Touch: &t.target})
			}
			t.Cancel(send)
		}
		return
	}
	// Do not let a held finger press a new control which has taken
	// the place of the original one, e.g. a transient approval card.
	if g.tap && !t.drag {
		d := math.Hypot(s.X-g.startX, s.Y-g.startY)
		canDrag := t.target.Handle || t.target.Window ||
			t.target.Text && s.At.Sub(g.start) >= TouchLongPress
		startDrag := canDrag && d >= TouchSlop && s.Phase == TouchMoved
		tapping := s.Phase == TouchEnded && d < TouchSlop
		if startDrag || tapping {
			if t.target.Disabled || touchHit(send, g.startX, g.startY) != t.target ||
				tapping && touchHit(send, s.X, s.Y) != t.target {
				t.Cancel(send)
				return
			}
		}
		if startDrag {
			t.clicks = ClickCounter{}
			t.clearHighlight(send)
			t.drag = true
			if !t.target.Window {
				send(SurfaceEvent{Kind: PointerDown, X: g.startX, Y: g.startY, Clicks: 1, Mods: s.Mods, Touch: &t.target})
			}
		}
	}
	if t.drag {
		if t.target.Window {
			// The next location is relative to the window's new origin.
			send(SurfaceEvent{Kind: TouchWindowMove, DX: s.X - g.startX, DY: s.Y - g.startY, Touch: &t.target})
		} else {
			kind := PointerMove
			if s.Phase == TouchEnded {
				kind = TouchDragEnd
			}
			send(SurfaceEvent{Kind: kind, X: s.X, Y: s.Y, Clicks: 1, Mods: s.Mods, Touch: &t.target})
		}
		if s.Phase == TouchEnded {
			t.drag = false
			t.deliver(g.Cancel(), s, send)
		}
		return
	}
	switch s.Phase {
	case TouchMoved:
		t.deliver(g.Move(s.ID, s.X, s.Y, s.At), s, send)
	case TouchEnded:
		// End includes the last movement, even when the system
		// coalesced every movement between landing and lifting.
		t.deliver(g.End(s.ID, s.X, s.Y, s.At, false), s, send)
	}
}

func (t *DirectTouch) deliver(events []SurfaceEvent, s TouchSample, send func(SurfaceEvent) bool) {
	if len(events) > 0 {
		t.clearHighlight(send)
	}
	clicks := 0
	for _, ev := range events {
		ev.Touch, ev.Mods = &t.target, s.Mods
		switch ev.Kind {
		case PointerDown, PointerUp:
			if s.Mods&ModCtrl != 0 {
				ev.Button = 1
			}
			if ev.Kind == PointerDown {
				d := DefaultDoubleClick
				if t.DoubleClick > 0 {
					d.Time = t.DoubleClick
				}
				clicks = t.clicks.Press(ev.Button, ev.X, ev.Y, uint32(s.At.UnixMilli()), d)
			}
			ev.Clicks = clicks
		case PointerScroll, PointerZoom:
			t.clicks = ClickCounter{}
		}
		send(ev)
	}
}

func (t *DirectTouch) clearHighlight(send func(SurfaceEvent) bool) {
	if t.highlight != 0 {
		t.highlight = 0
		send(SurfaceEvent{Kind: TouchHighlight})
	}
}

// Cancel releases any grip and stops a fling. It is safe to call again
// when both the recognizer and the window report the same interruption.
func (t *DirectTouch) Cancel(send func(SurfaceEvent) bool) {
	t.clicks = ClickCounter{}
	if t.drag && !t.target.Window {
		send(SurfaceEvent{Kind: TouchDragCancel, Touch: &t.target})
	}
	t.drag = false
	t.deliver(t.gesture.Cancel(), TouchSample{}, send)
}

// Coasting reports whether another display refresh is needed.
func (t *DirectTouch) Coasting() bool { return t.gesture.Coasting() }

// Coast advances a fling on the same clock as Input.
func (t *DirectTouch) Coast(now time.Time, send func(SurfaceEvent) bool) {
	t.deliver(t.gesture.Coast(now), TouchSample{}, send)
}
