package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// The one motion of everything that opens and shuts in place: the sidebar's
// groups, a chat's steps, thinking and tools, settings' Advanced, trees and
// cards (the user: "所有类似的折开与展开与折叠的交互都采用相同的动画，而且这个动画
// 必须要特别的舒服、特别的丝滑、特别的高级，类似于iOS系统级别的动画").
//
// It is iOS's own: a spring that is critically damped, so it sets out
// softly, glides and settles without a bounce, and takes its speed with it
// when a click turns it around on the way. What opens is uncovered from its
// top, coming in with the same spring, what is below rides on its edge, and
// the arrow turns with them. Everything here reads one foldClock, so a list
// of rows, a body and an arrow can't drift apart.
//
// Something new that folds uses foldBody (foldPart for "Show all", foldRows
// or sbFoldList for the rows of a virtual list) and foldTurn, and no
// animation of its own.
const (
	// The springs' response, as SwiftUI's: shutting is brisker.
	foldOpenFor = 340 * time.Millisecond
	foldShutFor = 280 * time.Millisecond

	// foldRest is how near its end a fold is there.
	foldRest = 0.001
	// foldLate is a frame so late that the first one after a click, which
	// builds what opens, would skip the soft start; foldGone is one after
	// which nobody was watching.
	foldLate = 34 * time.Millisecond
	foldGone = 250 * time.Millisecond
	foldStep = 16 * time.Millisecond
)

// foldSpring is a value on its way, critically damped.
type foldSpring struct {
	x, v   float64 // where it is, and its speed a second
	to     float64
	over   time.Duration
	moving bool
	fresh  bool // no frame since it set out
	at     time.Time
}

// head sends the spring to another end, with the speed it has.
func (s *foldSpring) head(now time.Time, to float64, over time.Duration) {
	s.to, s.over = to, over
	if !s.moving {
		s.moving, s.fresh, s.at = true, true, now
	}
}

// step brings a moving spring to now; within rest of its end it is there.
func (s *foldSpring) step(now time.Time, rest float64) {
	if !s.moving {
		return
	}
	dt := now.Sub(s.at)
	if dt <= 0 {
		return
	}
	s.at = now
	if s.fresh && dt > foldLate && dt < foldGone {
		dt = foldStep
	}
	s.fresh = false
	w, t := 2*math.Pi/s.over.Seconds(), dt.Seconds()
	x := s.x - s.to
	b := s.v + w*x
	e := math.Exp(-w * t)
	s.x, s.v = s.to+(x+b*t)*e, (s.v-w*b*t)*e
	if math.Abs(s.x-s.to) < rest && math.Abs(s.v) < rest*w {
		*s = foldSpring{x: s.to, to: s.to}
	}
}

// foldFor is the spring's response, opening or shutting.
func foldFor(open bool) time.Duration {
	if open {
		return foldOpenFor
	}
	return foldShutFor
}

// foldClock is how far open a fold is, on its way.
type foldClock struct {
	foldSpring
	open bool // where it goes
}

// foldAt is a fold at rest.
func foldAt(open bool) foldClock {
	to := float64(boolf(open))
	return foldClock{foldSpring{x: to, to: to}, open}
}

// move brings the fold to now and heads it for open; still puts it there.
// It is the part open, from 0 to 1.
func (f *foldClock) move(now time.Time, open, still bool) float32 {
	if still {
		*f = foldAt(open)
	}
	f.step(now, foldRest)
	if f.open != open {
		f.open = open
		f.head(now, float64(boolf(open)), foldFor(open))
	}
	return float32(min(max(f.x, 0), 1))
}

// foldStill is whether folds open and shut at once: with less motion asked
// for, and in the retro themes, whose windows never glided.
func foldStill(c *ui.Context) bool {
	return c.Preferences().ReduceMotion || c.Instant() || w3On()
}

// foldRide is the Transition of a row while the fold it is in moves: it
// only rides on the edge. Dropping the row's own instead would have it
// leave by its Exit, drawn over itself.
var foldRide = ui.ElementTransition{Colors: true}

type (
	foldKey   struct{}
	foldInKey struct{}
	foldHKey  struct{}

	foldBoxKey  struct{}
	foldPartKey struct{}
)

// foldMove is the part of el's fold that is open in this frame, and whether
// it is moving. An element's first is at rest.
func foldMove(c *ui.Context, el ui.Element, open, still bool) (k float32, moving bool) {
	f := ui.Local(el, foldKey{}, func() foldClock { return foldAt(open) })
	if f == nil {
		return boolf(open), false
	}
	k = f.move(c.Now(), open, still || foldStill(c))
	if f.moving {
		c.AnimationFrame()
	}
	return k, f.moving
}

// foldHeight is the height of an element that glides to one it is told, as
// a fold does: a group that rows join and leave.
func foldHeight(c *ui.Context, el ui.Element, h float32) float32 {
	s := ui.Local(el, foldHKey{}, func() foldSpring { return foldSpring{x: float64(h), to: float64(h)} })
	if s == nil {
		return h
	}
	to := float64(h)
	if foldStill(c) {
		*s = foldSpring{x: to, to: to}
		return h
	}
	s.step(c.Now(), 0.05)
	if s.to != to {
		s.head(c.Now(), to, foldFor(to > s.x))
	}
	if s.moving {
		c.AnimationFrame()
	}
	return float32(s.x)
}

// foldTurn turns a fold's arrow, from shut degrees to open ones.
func foldTurn(c *ui.Context, ic ui.Element, open bool, shut, opened float32) ui.Element {
	k, _ := foldMove(c, ic, open, false)
	if deg := shut + (opened-shut)*k; deg != 0 {
		ic.TransformOrigin(.5, .5).Rotate(deg)
	}
	return ic
}

// foldOpts are what a body asks of its fold.
type foldOpts struct {
	// over is the gap its column has over it, gap the one it has under it:
	// it comes with the body, so that shut it takes no room at all. A body
	// under its header asks for over; gap is for one that nothing is over.
	over, gap float32
	// still opens and shuts it at once.
	still bool
}

// foldBox is how tall a moving body is: its natural height times the part
// open, and what is left to glide of a change it had on the way.
type foldBox struct {
	tall float32
	off  foldSpring
}

// room is the height to give a body of natural height h, k of it open. One
// that grows or empties on the way (a list that was still loading, a form
// its own click took away) doesn't jump there.
func (b *foldBox) room(now time.Time, h, k float32, open bool) float32 {
	if d := float64(k * (b.tall - h)); d != 0 && b.tall > 0 {
		b.off.x += d
		b.off.head(now, 0, foldFor(open))
	}
	b.tall = h
	return max(0, k*h+float32(b.off.x))
}

// foldBody is what opens and shuts under a header: fn builds it in body,
// at its own height, of which the fold uncovers a part from the top. Shut,
// it is not built. A body longer than the window moves through the window's
// height only, so 5 rows and 500 fold alike. At rest nothing is cut off: a
// card's shadow, a focus ring.
func foldBody(c *ui.Context, key any, open bool, o foldOpts, fn func(body ui.Element, moving bool)) (outer ui.Element, moving bool) {
	outer = ui.Column(c.Key(key)).Shrink(0)
	if o.over > 0 || o.gap > 0 {
		outer.Margin(-o.over, 0, -o.gap, 0)
	}
	k, moving := foldMove(c, outer, open, o.still)
	b := ui.Local(outer, foldBoxKey{}, func() foldBox { return foldBox{} })
	if b == nil {
		b = &foldBox{}
	}
	if o.still || foldStill(c) {
		b.off = foldSpring{}
	}
	if b.off.step(c.Now(), 0.05); b.off.moving {
		moving = true
		c.AnimationFrame()
	}
	if !open && !moving {
		*b = foldBox{}
		outer.Height(0).ClipY()
		return outer, false
	}
	// The body is made inside outer: an element joins the parent being
	// built when it is made.
	outer.Children(func() {
		body := ui.Column(c.Key(foldInKey{})).Shrink(0)
		if o.over > 0 || o.gap > 0 {
			body.Padding(o.over, 0, o.gap, 0)
		}
		h := body.LayoutBounds().H
		if moving {
			_, wh := c.Size()
			h = b.room(c.Now(), min(h, max(wh, 1)), k, open)
			outer.ClipY().Opacity(k).Height(h)
		} else {
			b.tall = h
		}
		fn(body, moving)
	})
	return outer, moving
}

// foldCropped is what foldPart knows of its content: how tall its first
// part is, and all of it.
type foldCropped struct {
	low, all float32
	guess    bool // all is what it was as the click came
	whole    bool // the last frame drew all of it, and that is what is measured
}

// foldPart is content that shows whole while it is open and only its first
// part while shut: a long text's first lines, a list's first rows. fn draws
// it, whole or not; low is how tall the first part is, 0 to go by how tall
// it was. It reports whether it is moving.
func foldPart(c *ui.Context, key any, open bool, low float32, fn func(whole, moving bool)) (moving bool) {
	outer := ui.Column(c.Key(key)).Shrink(0).MinWidth(0)
	k, moving := foldMove(c, outer, open, false)
	s := ui.Local(outer, foldPartKey{}, func() foldCropped { return foldCropped{} })
	if s == nil {
		s = &foldCropped{}
	}
	outer.Children(func() {
		body := ui.Column(c.Key(foldInKey{})).Shrink(0).MinWidth(0)
		whole, h := open || moving, body.LayoutBounds().H
		switch {
		case !moving && open:
			s.all, s.guess = h, false
		case !moving && s.whole:
			s.guess = false
			c.AnimationFrame() // its first part is there to measure in the next
		case !moving:
			s.low, s.guess = h, false
		default:
			first := low
			if first == 0 {
				first = s.low
			}
			if s.guess && open {
				first, s.low, s.guess = h, h, false
			}
			switch {
			case s.guess:
				whole, first = false, h
			case first == 0 && !open:
				// Shut before it was ever seen shut: its first part takes
				// the place of the rest at once, and is measured.
				whole, first, s.guess = false, s.all*(1-k), true
			default:
				_, wh := c.Size()
				s.all = max(first, min(h, max(wh, 1)))
			}
			outer.ClipY().Height(first + max(0, s.all-first)*k)
		}
		s.whole = whole
		body.Children(func() { fn(whole, moving) })
	})
	return moving
}

// foldRows are the folds moving in a list that builds only its rows in
// sight and knows how tall they are: a file tree, a model picker. Every row
// keeps its place and key in the list and is cut by itself to what the edge
// has uncovered of it.
type foldRows struct {
	runs map[string]*foldClock
}

// foldCut is how much of a row shows: all of it, unless on.
type foldCut struct {
	on   bool
	out  bool // it is going: not there for the keyboard any more
	h, k float32
}

// ask sends fold id to open, where the caller's state goes with this click.
func (f *foldRows) ask(c *ui.Context, id string, open bool) {
	if foldStill(c) {
		delete(f.runs, id)
		return
	}
	r := f.runs[id]
	if r == nil {
		if f.runs == nil {
			f.runs = map[string]*foldClock{}
		}
		at := foldAt(!open)
		r = &at
		f.runs[id] = r
	}
	r.move(c.Now(), open, false)
	c.AnimationFrame()
}

// tick brings the folds to this frame, before its rows are listed.
func (f *foldRows) tick(c *ui.Context) {
	for id, r := range f.runs {
		if r.move(c.Now(), r.open, foldStill(c)); !r.moving {
			delete(f.runs, id)
			continue
		}
		c.AnimationFrame()
	}
}

// shows reports whether the rows of fold id belong in this frame's list:
// it is open, or on its way.
func (f *foldRows) shows(id string, open bool) bool {
	r := f.runs[id]
	if r == nil {
		return open
	}
	r.move(r.at, open, false) // a reveal opened one that was shutting
	return true
}

// foldCutRows cuts the rows of fold id, which is what the list has under
// its header, and returns those to keep. view is the list's height: a
// longer fold moves through that much only.
func foldCutRows[T any](f *foldRows, id string, view float32, rows []T, tall func(*T) float32, cut func(*T) *foldCut) []T {
	r := f.runs[id]
	if r == nil {
		return rows
	}
	k := float32(min(max(r.x, 0), 1))
	full := func(i int) float32 {
		if ct := cut(&rows[i]); ct.on {
			return ct.h
		}
		return tall(&rows[i])
	}
	view = max(view, 1)
	n, all := 0, float32(0)
	for ; n < len(rows) && all < view; n++ {
		all += full(n)
	}
	rows = rows[:n]
	edge, y := k*min(all, view), float32(0)
	for i := range rows {
		h, ct := full(i), cut(&rows[i])
		if !ct.on {
			ct.k = 1
		}
		ct.on, ct.out = true, ct.out || !r.open
		ct.h, ct.k = min(max(edge-y, 0), h), ct.k*k
		y += h
	}
	return rows
}

// row builds a row of such a list, as tall as shows of it; fn builds what
// is in it, at its own height.
func (k foldCut) row(c *ui.Context, key any, fn func()) {
	e := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	if k.on {
		e.ClipY().Opacity(k.k).Height(k.h)
	}
	e.Children(func() {
		ui.Column(c.Key(foldInKey{})).FillWidth().Shrink(0).Children(fn)
	})
}
