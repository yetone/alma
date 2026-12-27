package app

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// navGlide is magpie's .nav-hl: a list's selection is one shape that slides
// from row to row (transform and height .3s cubic-bezier(.25,.9,.3,1)). It
// sets off as a row is pressed, so it is under the finger rather than
// catching up with it, and goes back if the press is let go off the row. The
// rows draw no selected ground of their own.
//
// The list paints it (Draw, under its rows) at the row's box as laid out
// this frame, so it scrolls with the rows; what animates is only its
// offset from that row, which no scrolling changes.
//
//	g.begin(p, radius)  // before the rows
//	g.row(row, active)  // each row, while building it
//	g.end(list)         // once the rows are built, with the list holding them
type navGlide struct {
	p                *theme.Palette
	radius           float32
	act, press       ui.Element // the open row and the pressed one this frame
	hasAct, hasPress bool
	to               ui.Element // the row the shape goes to
	toID             uint64
	ok               bool
	prevOld          ui.Rect // last frame's row, where it is laid out now
	hasPrevOld       bool
	off              [4]float32 // the shape's offset from the row: x, y, w, h
	shown            bool       // the shape was drawn last frame (else it lands at once)
	// wash draws .nav-hl's own look, fg at 6.5%, under a .nav-sub's rows;
	// else the open row's card (sbOnLook).
	wash bool
}

var mgGlideEase = ui.CubicBezier(.25, .9, .3, 1) // .nav-hl's transition

const mgGlideDur = 300 * time.Millisecond

// mgGlideBleed is how far the shape may paint past the list's sides: room
// for sbOnPaint's 1px ring (light) and its 2px blur (dark).
const mgGlideBleed = 4

type glideKey int

// glideOn: the retro looks keep their own selected row.
func glideOn() bool { return !w3On() }

// begin starts a frame of the list.
func (g *navGlide) begin(p *theme.Palette, radius float32) {
	g.p, g.radius = p, radius
	g.hasAct, g.hasPress, g.hasPrevOld = false, false, false
}

// row reports one of the list's rows, active the open one. It answers
// whether the shape is (or is going) under it: such a row draws no ground.
func (g *navGlide) row(row ui.Element, active bool) (under bool) {
	if !glideOn() {
		return false
	}
	pressed := row.Pressed()
	if pressed {
		g.press, g.hasPress = row, true
	}
	if active {
		g.act, g.hasAct = row, true
	}
	if g.ok && row.ID() == g.toID {
		g.prevOld, g.hasPrevOld = row.LayoutBounds(), true
	}
	return pressed || active && !g.hasPress
}

// end picks where the shape goes and moves it there.
func (g *navGlide) end(list ui.Element) {
	to, ok := g.act, g.hasAct
	if g.hasPress {
		to, ok = g.press, true
	}
	if !ok || !glideOn() {
		g.ok, g.shown = false, false
		return
	}
	// A row built for the first time (the list just mounted: back from
	// Herdr, another sidebar mode) has no box yet, but paint runs after
	// this frame's layout and finds it there. Waiting a frame for it left
	// the open row bare for one frame at every sidebar switch — the
	// selection blinking out and back (the user).
	fresh := to.LayoutBounds().W <= 0
	list.Draw(g.paint)
	switch {
	case g.shown && to.ID() != g.toID && g.hasPrevOld && !fresh:
		// From where it is now, at the old row plus its offset, to the new row.
		o, n := g.prevOld, to.LayoutBounds()
		from := [4]float32{o.X + g.off[0] - n.X, o.Y + g.off[1] - n.Y, o.W + g.off[2] - n.W, o.H + g.off[3] - n.H}
		for i := range from {
			list.Jump(glideKey(i), from[i])
		}
	case !g.shown || to.ID() != g.toID || fresh:
		for i := range g.off {
			list.Jump(glideKey(i), 0)
		}
	}
	for i := range g.off {
		g.off[i] = list.AnimateWith(glideKey(i), 0, mgGlideDur, mgGlideEase)
	}
	g.to, g.toID, g.ok, g.shown = to, to.ID(), true, true
}

// paint draws the shape under the rows, in the list's box.
func (g *navGlide) paint(pt *ui.Painter, box ui.Rect) {
	if !g.ok {
		return
	}
	b := g.to.LayoutBounds()
	if b.W <= 0 {
		return
	}
	r := ui.Rect{X: b.X + g.off[0], Y: b.Y + g.off[1], W: b.W + g.off[2], H: b.H + g.off[3]}
	// The list's scroll edges cut it off above and below; its sides do
	// not: rows as wide as the list put the card's ring and shadow just
	// outside it, and cutting them there left the card without its left
	// and right edges ("左右的border都被裁了").
	box.X -= mgGlideBleed
	box.W += 2 * mgGlideBleed
	pt.Clip(box, 0, func() {
		if g.wash {
			pt.Fill(r, mgNavHl(g.p), g.radius)
			return
		}
		sbOnPaint(pt, r, g.radius, g.p)
	})
}

// sbOnPaint is sbOnLook painted: the open row's card.
func sbOnPaint(pt *ui.Painter, r ui.Rect, radius float32, p *theme.Palette) {
	if p.Dark {
		pt.Shadow(r, radius, 0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.3))
		pt.Fill(r, p.SidebarAccent, radius)
		pt.Clip(r, radius, func() { pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 0.5}, ui.RGBA(255, 255, 255, 0.08), 0) })
		return
	}
	pt.Shadow(r, radius, 0, 0, 0, 1, ui.RGBA(0, 0, 0, 0.07))
	pt.Fill(r, p.SidebarAccent, radius)
}

// mgNavHl is .nav-hl's ground: the muted fill a hovered sidebar row wears
// (p.Muted), so an open or highlighted row stands out as clearly as the one
// under the pointer.
func mgNavHl(p *theme.Palette) ui.Color { return p.Muted }
