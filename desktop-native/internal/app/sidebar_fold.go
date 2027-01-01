package app

import (
	"github.com/egoist/mygo/ui"
)

// Every group of the sidebar folds by the one motion of fold.go (the user:
// "展开与折叠动画一点都不统一，而且整个动画也不舒服"): its rows are uncovered
// from under its header, and what is below glides with their edge. Each
// list used to fold its own way: at once, staggered after a jump, on a
// spring, or a wait and then a jump.

// sbFoldMinRow is less than any row is high: how many rows a moving fold
// can show at most.
const sbFoldMinRow = 22

// sbFoldMinRoom is the least height a fold moves through.
const sbFoldMinRoom = 96

type (
	sbFoldKey   struct{}
	sbFoldInKey struct{}
)

// sbFoldKept is foldBody for n rows of which some stay in sight under a
// shut group (the open chat).
func sbFoldKept(c *ui.Context, key string, open bool, reach float32, t func() ui.ElementTransition, n int, id func(int) string, kept func(int) bool, row func(i int, first, last bool)) (moving bool) {
	ui.Column(c.Key(key)).Shrink(0).Children(func() {
		moving = sbFoldEach(c, reach, t, n, id, func(i int) bool { return open || kept(i) }, row)
	})
	return moving
}

// sbFoldEach is n rows of which shown tells the ones in sight: rows that
// come and go together are cut to what one edge has uncovered of them, as a
// list's are, and those between them only ride on it. At rest they move as
// t says when one comes, goes or changes place; it is asked row by row, as
// one over it may hold a fold that moves. first and last are a row's
// place among those in sight; the first one's line reaches that far over it.
func sbFoldEach(c *ui.Context, reach float32, t func() ui.ElementTransition, n int, id func(int) string, shown func(int) bool, row func(i int, first, last bool)) (moving bool) {
	type part struct {
		i          int
		out, in    ui.Element
		k, y, h, r float32
		seg        int
	}
	var parts []part
	var segs []float32 // the height of the rows between two that stay
	k := float32(-1)   // of the last of those
	for i := range n {
		pt := part{i: i, seg: -1}
		pt.out = ui.Column(c.Key(id(i))).Shrink(0)
		on := shown(i)
		var moves bool
		if pt.k, moves = foldMove(c, pt.out, on, false); !moves {
			if !on {
				pt.out.Height(0).ClipY().Transition(foldRide) // it keeps its place, to come from
				continue
			}
			k = -1
		}
		if len(parts) == 0 {
			pt.r = reach
		}
		pt.out.Children(func() { pt.in = ui.Column(c.Key(sbFoldInKey{})).Shrink(0) })
		if moves {
			moving = true
			if pt.k != k {
				segs, k = append(segs, 0), pt.k
			}
			pt.seg, pt.h = len(segs)-1, pt.in.LayoutBounds().H
			pt.y = segs[pt.seg]
			segs[pt.seg] += pt.h
		}
		parts = append(parts, pt)
	}
	for j, pt := range parts {
		if pt.seg >= 0 {
			h := min(max(pt.k*segs[pt.seg]-pt.y, 0), pt.h)
			// The cut leaves the line its reach into the row over it.
			pt.out.ClipY().Opacity(pt.k).Margin(-pt.r, 0, 0, 0).Padding(pt.r, 0, 0, 0).Height(h + pt.r)
		}
		if moving {
			pt.out.Transition(foldRide)
		} else {
			pt.out.Transition(t())
		}
		pt.in.Children(func() { row(pt.i, j == 0, j == len(parts)-1) })
	}
	return moving
}

// sbFoldRows is foldBody for rows of the sidebar's lists.
func (a *App) sbFoldRows(c *ui.Context, key string, open bool, fn func(body ui.Element)) {
	glide := a.sb.glideIn
	foldBody(c, key, open, foldOpts{}, func(body ui.Element, moving bool) {
		if moving {
			a.sb.glideIn = nil // the sliding selection is painted over the list, past the fold's edge
		}
		fn(body)
	})
	a.sb.glideIn = glide
}

// sbFoldSet is the folds moving in one of the sidebar's lists. A list
// keeps its rows as items of their own while they fold, under their keys,
// so nothing that finds a row by its place in the list (the pinned header,
// a reveal, a drag) has to know: each row is only cut to the part of it
// that the fold's edge has uncovered.
type sbFoldSet struct {
	runs  []*sbFoldRun
	still bool // reduced motion: groups open and shut at once
	// top is the item to bring to the list's top with the next build: the
	// header of a group shut from its pinned copy.
	top any

	// slide's, as the list was last laid out: the height its folds had
	// uncovered, and the empty height at its end.
	laid, tail float64
}

// sbFoldRun is one group opening or shutting.
type sbFoldRun struct {
	id    string
	open  bool
	clock foldClock
	k     float32 // the part of it that shows
	was   float32 // that part as slide last saw it, 0 before it did

	// room is the height under the header that shows: a longer group
	// moves through that much only, so 5 chats and 500 fold alike.
	room float32

	// before is the list's items before the click, with their gaps, until
	// the next build tells which of them are the group's (learn).
	before map[any]float32
	rows   map[any]struct{} // the items only the open group has
	gaps   map[any]float32  // by item that stays: its gap shut, less its gap open

	head any // the header's item
	pin  *sbFoldPin
	segs []*sbFoldSeg
	h    map[any]float32 // the rows' whole heights
}

// sbFoldPin is where the rows of a group shut from its pinned header
// start: the first row in sight below that header, and how much of it was
// behind it.
type sbFoldPin struct {
	key  any
	skip float32
}

// sbFoldSeg is rows of a run with nothing between them. The open chat
// stays in sight under its shut group and parts the group's rows in two.
type sbFoldSeg struct {
	keys []any
	y    []float32
	skip float32
	all  float32 // the height it moves through
	v    float32 // the height uncovered
}

// sbFoldRef is an item's part in a run.
type sbFoldRef struct {
	run *sbFoldRun
	seg *sbFoldSeg // nil for an item that stays
	i   int
	gap float32 // what its gap has more when the group is shut
	top bool    // that gap is over it
	inv bool    // it stays, and comes into sight as the group shuts
}

func (f *sbFoldSet) run(id string) *sbFoldRun {
	for _, r := range f.runs {
		if r.id == id {
			return r
		}
	}
	return nil
}

// held reports whether a shut group's rows are in the list still.
func (f *sbFoldSet) held(id string) bool {
	r := f.run(id)
	return r != nil && r.before == nil
}

// moving reports whether anything folds.
func (f *sbFoldSet) moving() bool { return len(f.runs) > 0 }

// stop ends every fold where it is going: the list is built anew by
// something else (a reveal, Fold all, another mode).
func (f *sbFoldSet) stop() { f.runs, f.top = nil, nil }

// sbFoldList is one of the sidebar's lists, as its folds need it.
type sbFoldList[T any] struct {
	set   *sbFoldSet
	state *ui.ListState
	lead  int // rows before the items
	items []T
	key   func(*T) any
	name  func(*T) string  // the fold an item's row opens and shuts, "" for none
	gap   func(*T) float32 // the part of an item's gap that depends on its neighbours
	above bool             // that gap is over the item, not under it
	ref   func(*T) *sbFoldRef
}

// ask starts folding group id, or turns its fold around; the caller
// changes the group's own state and has the list built again. pinned is
// the item whose copy is pinned over the list's top, when that is what
// was clicked, and pinnedH its height. A group whose header is out of
// sight changes at once.
func (l sbFoldList[T]) ask(id string, open bool, pinned string, pinnedH float32) {
	f := l.set
	if r := f.run(id); r != nil {
		r.open = open
		return
	}
	first, last := l.state.Visible()
	find := func(name string) int {
		at := -1
		for i := range l.items {
			if l.name(&l.items[i]) != name {
				continue
			}
			if row := i + l.lead; row >= first && row <= last {
				return i // a group in two projects: the one in sight
			}
			if at < 0 {
				at = i
			}
		}
		return at
	}
	r := &sbFoldRun{id: id, open: open, clock: foldAt(!open), k: boolf(!open)}
	_, _, view := l.state.Metrics()
	top := func(i int) float32 { return float32(l.state.RowOffset(i + l.lead)) }
	switch h := find(id); {
	case pinned != "" && !open:
		h = find(pinned)
		if h < 0 {
			return
		}
		// The header itself takes the place of its copy, with the rows
		// in sight where they are.
		f.top, r.head = l.key(&l.items[h]), l.key(&l.items[h])
		for i := max(h+1, first-l.lead); i < len(l.items); i++ {
			if top(i+1) > pinnedH {
				r.pin = &sbFoldPin{l.key(&l.items[i]), max(pinnedH-top(i), 0)}
				break
			}
		}
		r.room = float32(view) - pinnedH
	case h < 0 || h+l.lead < first || h+l.lead > last:
		return
	default:
		r.head, r.room = l.key(&l.items[h]), float32(view)-top(h)
	}
	if f.still {
		return
	}
	r.room = max(r.room, sbFoldMinRoom)
	r.before = make(map[any]float32, len(l.items))
	for i := range l.items {
		r.before[l.key(&l.items[i])] = l.gap(&l.items[i])
	}
	f.runs = append(f.runs, r)
}

// built is run on a list's items when they were built anew: rebuild builds
// them once more, with the rows of the groups shutting. It returns the
// items to show.
func (l sbFoldList[T]) built(rebuild func() []T) []T {
	if len(l.set.runs) == 0 {
		return l.items
	}
	if l.learn() {
		l.items = rebuild()
	}
	return l.attach()
}

// scroll brings the header of a group shut from its pinned copy to the
// top, in the frame that shows it shutting.
func (l sbFoldList[T]) scroll() {
	if l.set.top == nil {
		return
	}
	for i := range l.items {
		if l.key(&l.items[i]) == l.set.top {
			l.state.ScrollTo(i+l.lead, ui.Start)
			break
		}
	}
	l.set.top = nil
}

// slide is run just before the list is built. A list that gets too short
// for where it is scrolled to comes back with the fold that shortens it, on
// its curve and over all of its time: left to itself it would stand still
// until its end came into sight, and then come back at the speed of the
// edge. Until it is there, an empty row (tail) holds its end up. It returns
// how many rows the list has after its items: that one, or none.
func (l sbFoldList[T]) slide() int {
	f := l.set
	off, content, view := l.state.Metrics()
	jump := f.top != nil
	l.scroll()
	var now, end float64
	var shuts *sbFoldRun
	for _, r := range f.runs {
		for _, s := range r.segs {
			if now += float64(s.v); r.open {
				end += float64(s.all)
			}
		}
		if !r.open {
			shuts = r
		}
	}
	rest := content - f.tail - f.laid
	f.laid, f.tail = now, 0
	if len(f.runs) > 0 && !jump {
		to := off
		if shuts != nil && shuts.was > 0 {
			stop := min(max(rest+end-view, 0), off)
			to = stop + (off-stop)*float64(min(shuts.k/shuts.was, 1))
		}
		if to < off {
			l.state.ScrollBy(to - off)
		}
		if known := shuts == nil || shuts.was > 0; known {
			f.tail = max(to+view-rest-now, 0)
		}
	}
	for _, r := range f.runs {
		r.was = r.k
	}
	return int(boolf(f.tail > 0))
}

// end builds the row slide asked for, i being past the list's items.
func (f *sbFoldSet) end(c *ui.Context) {
	ui.Box(c.Key(sbFoldKey{})).Shrink(0).Height(float32(f.tail))
}

// learn finds the rows of the folds just asked for, by what the build
// after the click has that the one before it had not, or the other way
// round. It reports whether the list is to be built again, with the rows
// of a group that is shutting.
func (l sbFoldList[T]) learn() (again bool) {
	f := l.set
	kept := f.runs[:0]
	for _, r := range f.runs {
		if r.before == nil {
			kept = append(kept, r)
			continue
		}
		now := make(map[any]float32, len(l.items))
		for i := range l.items {
			now[l.key(&l.items[i])] = l.gap(&l.items[i])
		}
		shut, open := r.before, now
		if !r.open {
			shut, open = now, r.before
		}
		r.rows, r.gaps, r.h, r.before = map[any]struct{}{}, map[any]float32{}, map[any]float32{}, nil
		for k, g := range open {
			if sg, ok := shut[k]; !ok {
				if r.open && f.other(r, k) {
					continue // cut from another fold's rows, not this one's
				}
				r.rows[k] = struct{}{}
			} else if sg != g {
				r.gaps[k] = sg - g
			}
		}
		if len(r.rows) == 0 {
			continue
		}
		again = again || !r.open
		kept = append(kept, r)
	}
	clear(f.runs[len(kept):])
	f.runs = kept
	return again
}

func (f *sbFoldSet) other(r *sbFoldRun, key any) bool {
	for _, o := range f.runs {
		if _, ok := o.rows[key]; ok && o != r {
			return true
		}
	}
	return false
}

// attach gives the items their parts in the folds moving and leaves out
// the rows no fold can uncover, returning the items to show. The group
// clicked last has its rows first: it may hold another that moves.
func (l sbFoldList[T]) attach() []T {
	f := l.set
	if len(f.runs) == 0 {
		return l.items
	}
	for _, r := range f.runs {
		r.segs = r.segs[:0]
	}
	out := l.items[:0]
	var cur *sbFoldSeg
	var on, pinning *sbFoldRun // pinning: past its header, before its first row in sight
	for i := range l.items {
		it := l.items[i]
		key := l.key(&it)
		var r *sbFoldRun
		ref := sbFoldRef{}
		for j := len(f.runs) - 1; j >= 0; j-- {
			o := f.runs[j]
			if _, ok := o.rows[key]; ok {
				r = o
				break
			}
			if g, ok := o.gaps[key]; ok && ref.run == nil {
				ref.run, ref.gap, ref.top = o, g, l.above
			}
			if o.pin != nil && o.head == key {
				pinning = o
			}
		}
		if pinning != nil && key == pinning.pin.key {
			if r != pinning {
				pinning = nil
			}
		}
		if r == nil {
			cur, on = nil, nil
			if pinning != nil && key != pinning.head {
				ref.run, ref.inv = pinning, true
			}
			*l.ref(&it) = ref
			out = append(out, it)
			continue
		}
		skip := float32(0)
		if pinning != nil {
			if key != pinning.pin.key {
				continue // above what was in sight
			}
			skip, pinning = pinning.pin.skip, nil
		}
		if on != r {
			cur, on = &sbFoldSeg{skip: skip}, r
			r.segs = append(r.segs, cur)
		}
		if float32(len(cur.keys)-1)*sbFoldMinRow > r.room {
			continue
		}
		*l.ref(&it) = sbFoldRef{run: r, seg: cur, i: len(cur.keys)}
		cur.keys = append(cur.keys, key)
		out = append(out, it)
	}
	for _, r := range f.runs {
		r.measure()
	}
	return out
}

// tick moves the folds to this frame, before the list's items are built.
// It reports whether one ended: the items are built without it then.
func (f *sbFoldSet) tick(c *ui.Context) (ended bool) {
	f.still = foldStill(c)
	if len(f.runs) == 0 {
		return false
	}
	now := c.Now()
	kept := f.runs[:0]
	for _, r := range f.runs {
		// Its first frame shows it as it was: the rows are built and
		// measured in it.
		r.k = r.clock.move(now, r.open, f.still)
		if !r.clock.moving {
			ended = true
			continue
		}
		r.measure()
		kept = append(kept, r)
	}
	clear(f.runs[len(kept):])
	f.runs = kept
	if len(kept) > 0 {
		c.AnimationFrame()
	}
	return ended
}

// measure places the rows of a run and the edge that uncovers them.
func (r *sbFoldRun) measure() {
	for _, s := range r.segs {
		s.y = s.y[:0]
		y := -s.skip
		for _, k := range s.keys {
			s.y = append(s.y, y)
			h, ok := r.h[k]
			if !ok {
				h = sbFoldMinRow
			}
			if y += h; !ok {
				y = max(y, 0) // only the first row starts over the edge
			}
		}
		s.all = min(max(y, 0), r.room)
		s.v = r.k * s.all
	}
}

// row builds an item's row, cut to what its fold has uncovered of it. A
// row at rest has the same two boxes around it, so it keeps its state when
// a fold starts and ends.
func (ref sbFoldRef) row(a *App, c *ui.Context, key any, body func()) {
	out := ui.Column(c.Key(sbFoldKey{})).Shrink(0)
	out.Children(func() {
		in := ui.Column(c.Key(sbFoldInKey{})).Shrink(0)
		r := ref.run
		if r == nil {
			in.Children(body)
			return
		}
		switch {
		case ref.seg != nil:
			h := in.LayoutBounds().H
			if h > 0 {
				r.h[key] = h
			}
			if r.k < 1 {
				top := ref.seg.y[ref.i]
				full, known := r.h[key]
				if !known {
					full = sbFoldMinRow
				}
				if top < 0 {
					in.Margin(top, 0, 0, 0)
					full, top = full+top, 0
				}
				out.Clip().Opacity(r.k).Height(min(max(ref.seg.v-top, 0), full))
				// The sliding selection is painted over the list at its
				// row's whole box; a row that folds draws its own.
				glide := a.sb.glideIn
				a.sb.glideIn = nil
				in.Children(body)
				a.sb.glideIn = glide
				return
			}
			if top := ref.seg.y[ref.i]; top < 0 {
				out.Clip()
				in.Margin(top, 0, 0, 0)
			}
		case ref.inv:
			if h := in.LayoutBounds().H; h > 0 {
				r.h[key] = h
			}
			out.Clip().Opacity(1 - r.k).Height(max((1-r.k)*r.h[key], 0))
		case ref.gap != 0:
			if g := ref.gap * (1 - r.k); ref.top {
				in.Margin(g, 0, 0, 0)
			} else {
				in.Margin(0, 0, g, 0)
			}
		}
		in.Children(body)
	})
}

// shown is how much of a row h high shows, for the pinned header that adds
// the rows up (sbGtdStickyState).
func (ref sbFoldRef) shown(h float32) float32 {
	r := ref.run
	switch {
	case r == nil:
		return h
	case ref.seg != nil:
		top := ref.seg.y[ref.i]
		if top < 0 {
			h, top = h+top, 0
		}
		if r.k < 1 {
			h = min(max(ref.seg.v-top, 0), h)
		}
		return h
	case ref.inv:
		return h * (1 - r.k)
	}
	return h + ref.gap*(1-r.k)
}

// sbFolds are the folds of each list.
type sbFolds struct {
	simple, proj, smart, gtd sbFoldSet
}

// stop ends the folds of every list.
func (f *sbFolds) stop() {
	f.simple.stop()
	f.proj.stop()
	f.smart.stop()
	f.gtd.stop()
}

// sbFoldTick moves every list's folds to this frame.
func (a *App) sbFoldTick(c *ui.Context) {
	s := &a.sb
	fs := &s.mo.folds
	fs.simple.tick(c)
	if fs.proj.tick(c) {
		s.proj.rev++
	}
	if fs.smart.tick(c) {
		s.smart.rev++
	}
	if fs.gtd.tick(c) {
		s.gtdRev++
	}
}

// sbFoldHeld reports whether the list whose items are being built still
// shows the rows of a shut group, kind and id naming its fold.
func (a *App) sbFoldHeld(kind, id string) bool {
	f := a.sb.mo.foldIn
	return f != nil && len(f.runs) > 0 && f.held(kind+id)
}

// sbFoldAsk folds group id of the list in sight, called before its state
// changes; pinned is the height of the header pinned over the list when
// the group is shut from it, else 0.
func (a *App) sbFoldAsk(id string, open bool, pinned float32) {
	a.ux21OwnMove() // the rows under it move by this click (ux21_shift.go)
	head := ""
	switch a.sidebarMode {
	case "project":
		if pinned > 0 {
			head = "p:" + a.sb.mo.x.sticky
		}
		a.sbProjFolds().ask(id, open, head, pinned)
	case "gtd":
		if pinned > 0 {
			head = "sec:" + a.sb.gtdItems[a.sbGtdStickyIndex()].sec
		}
		a.sbGtdFolds().ask(id, open, head, pinned)
	case "smart":
		a.sbSmartFolds().ask(id, open, "", 0)
	default:
		a.sbSimpleFolds().ask(id, open, "", 0)
	}
}
