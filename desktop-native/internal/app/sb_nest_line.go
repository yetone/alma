package app

// The hairlines between a chat and those filed under it, in every layout of
// the sidebar: ├ for a chat with more under the same one, ╰ for the last,
// and the line of each step further out running on past the rows between two
// of its chats. Each row knows its piece (sbNestLine), worked out over the
// rows the list really shows, after folding, cutting short and gathering
// into groups.

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// sbNestLine is a row's piece of the lines.
type sbNestLine struct {
	on    bool  // it hangs under a row in sight
	first bool  // right under that row
	last  bool  // the last under it
	past  uint8 // bit d: the line of step d runs on past this row
}

// sbNestRow is a row of a list as sbNestLink sees it.
type sbNestRow struct {
	id    string // "" for a Legion member, which is always under the row it came with
	depth *int
	leaf  bool // a Legion member's session: on a rail of its own (lgLeafGuide)
	cut   bool // the first under, or after, a chat group's header
	line  *sbNestLine
}

// sbNestLink works out the lines of a list's n rows. at reports false for
// what is not a chat's row (a header, Show more): no line runs past it. A
// chat whose own one is not in sight above it (folded into a group, cut by a
// project's limit) hangs under the nearest one that is, or is no one's:
// stood in under a stranger, it read as the stranger's.
func (a *App) sbNestLink(n int, at func(i int) (sbNestRow, bool)) {
	var over [leadNestMax + 1]string // the rows over this one, by depth
	top, any := -1, false            // over[:top+1]
	var parent map[string]string
	for i := 0; i < n; i++ {
		r, ok := at(i)
		if !ok || r.cut {
			top = -1
		}
		if !ok {
			continue
		}
		*r.line = sbNestLine{}
		if r.leaf {
			continue
		}
		prev := top
		if *r.depth > 0 && r.id != "" {
			if parent == nil {
				parent = a.sbNestParents()
			}
			*r.depth = sbNestUnder(r.id, parent, over[:top+1])
		}
		d := *r.depth
		over[d], top = r.id, d
		if d > 0 {
			any = true
			r.line.on, r.line.first = true, prev < d
		}
	}
	if !any {
		return
	}
	later := uint8(0) // the steps with a chat further down
	for i := n - 1; i >= 0; i-- {
		r, ok := at(i)
		switch {
		case !ok:
			later = 0
		case r.leaf:
			r.line.past = later
		default:
			own := uint8(1) << *r.depth
			r.line.last = later&own == 0
			r.line.past = later & (own - 1)
			later = r.line.past | own
			later &^= 1 // the topmost chats hang on nothing
		}
		if ok && r.cut {
			later = 0
		}
	}
}

// sbNestUnder is the depth of a chat in sight of the rows over it.
func sbNestUnder(id string, parent map[string]string, over []string) int {
	for pid, k := parent[id], 0; pid != "" && k < 64; pid, k = parent[pid], k+1 {
		for d := len(over) - 1; d >= 0; d-- {
			if over[d] == pid {
				return min(d+1, leadNestMax)
			}
		}
	}
	return 0
}

const (
	sbNestBack  = 10  // a line stands this far before the rows that hang on it
	sbNestArm   = 8.5 // and reaches this far to them
	sbNestStem  = 5   // from under the upper row's title to its foot
	sbNestRound = 5
)

// sbNestLines draws a row's lines at its left. rowX is where the row starts,
// from the topmost chats' left edge; gap is its layout's (leadNestIndent);
// below is the room under it, so that they meet the next row's; mid is the
// middle of its title; edge is its border, which what stands in it starts
// inside of. p is the list's palette, not a lit row's own: the lines are on
// the list's paper.
func sbNestLines(c *ui.Context, p *theme.Palette, l sbNestLine, depth int, rowX, gap, below, mid, edge float32) {
	if !l.on && l.past == 0 {
		return
	}
	ink := p.Foreground.Alpha(0.16)
	x := func(d int) float32 { return leadNestIndent(d, gap) - sbNestBack - rowX - edge }
	below, mid = below+edge, mid-edge
	for d := 1; d <= leadNestMax; d++ {
		if l.past&(1<<d) != 0 {
			ui.Box(c.Key(sbNestPastKey{d})).Absolute().Left(x(d)).Top(-edge).Bottom(-below).Width(1).Background(ink).PassThrough()
		}
	}
	if !l.on {
		return
	}
	above := edge
	if l.first {
		above = below + sbNestStem
	}
	if l.last {
		ui.Box(c.Key("nest-link")).Absolute().Left(x(depth)).Top(-above).Height(above+mid+.5).Width(sbNestArm).
			BorderWidth(0, 0, 1, 1).BorderColor(ink).Radius(0, 0, 0, sbNestRound).PassThrough()
		return
	}
	// One line each, so that no stretch is drawn twice, darker (hdsTreeLink).
	ui.Box(c.Key("nest-link-on")).Absolute().Left(x(depth)).Top(-above).Bottom(-below).Width(1).Background(ink).PassThrough()
	ui.Box(c.Key("nest-link")).Absolute().Left(x(depth) + 1).Top(mid - .5).Height(1).Width(sbNestArm - 1).Background(ink).PassThrough()
}

type sbNestPastKey struct{ d int }

// sbNestAt is where a Legion member's row stands: left is the topmost chats'
// left edge, gap its layout's.
type sbNestAt struct {
	line      sbNestLine
	depth     int
	left, gap float32
}

// sbLeafGuide draws what runs beside a Legion member's session, in the box
// around its row: its own rail, and the lines on their way past it. extra is
// the room under the last row of its project.
func sbLeafGuide(c *ui.Context, p *theme.Palette, at sbNestAt, leaf lgLeafInfo, extra float32) {
	lgLeafGuidePad(c, p, at.left+lgLeafGuideX(leaf.baseDepth, at.gap), extra, leaf.last)
	sbNestLines(c, p, sbNestLine{past: at.line.past}, 0, -at.left, at.gap, 0, 0, 0)
}

// nestRow is a Legion member's row for sbNestLink.
func (r *lgFlatRow) nestRow() sbNestRow {
	return sbNestRow{depth: &r.depth, leaf: r.isLeaf, line: &r.line}
}

// put notes a row's place for threadRow, which finds it by the chat's id.
func (n *leadNest) put(id string, m sbNestMark) {
	if n.depth == nil {
		n.depth, n.kids = map[string]int{}, map[string]int{}
	}
	if n.lgLeaf == nil {
		n.lgLeaf = map[string]lgLeafInfo{}
	}
	if n.line == nil {
		n.line = map[string]sbNestLine{}
	}
	sbNestSet(n.depth, id, m.depth, m.depth > 0)
	sbNestSet(n.kids, id, m.kids, m.kids > 0)
	sbNestSet(n.lgLeaf, id, m.lgLeaf, m.isLgLeaf)
	sbNestSet(n.line, id, m.line, m.line != sbNestLine{})
}

func sbNestSet[V any](m map[string]V, id string, v V, has bool) {
	if has {
		m[id] = v
	} else {
		delete(m, id)
	}
}

// sbFlatLink works out the lines of rows drawn as they are, and notes them
// for threadRow.
func (a *App) sbFlatLink(rows []lgFlatRow) {
	a.sbNestLink(len(rows), func(i int) (sbNestRow, bool) {
		r := &rows[i]
		return sbNestRow{id: a.sbRowID(r.kind, r.rowIdx), depth: &r.depth, leaf: r.isLeaf, line: &r.line}, true
	})
	n := &a.leadHub().nest
	for i := range rows {
		if r := &rows[i]; r.kind == lgFlatThread {
			if t := a.sbThread(r.rowIdx); t != nil {
				n.put(t.ID, sbNestMark{depth: r.depth, kids: r.kids, isLgLeaf: r.isLeaf, lgLeaf: r.leaf, line: r.line})
			}
		}
	}
}

// sbSimpleLink works out the lines of Simple's list, its chats gathered into
// their groups, and notes them for threadRow.
func (a *App) sbSimpleLink(items []sbSimpleItem) {
	n := &a.leadHub().nest
	nested := len(n.depth) > 0
	for i := 0; i < len(items) && !nested; i++ {
		nested = items[i].lgDepth > 0
	}
	if !nested {
		return // most lists: no chat under another
	}
	for i := range items { // a group's chats come without their place
		if it := &items[i]; it.inGroup {
			if t := a.sbThread(it.rowIdx); t != nil {
				it.lgDepth = n.depth[t.ID]
			}
		}
	}
	a.sbNestLink(len(items), func(i int) (sbNestRow, bool) {
		it := &items[i]
		if it.isGroup {
			return sbNestRow{}, false
		}
		cut := !it.inGroup && i > 0 && items[i-1].inGroup
		return sbNestRow{id: a.sbRowID(it.lgKind, it.rowIdx), depth: &it.lgDepth, leaf: it.lgIsLeaf, cut: cut, line: &it.line}, true
	})
	if n.line == nil {
		n.line = map[string]sbNestLine{}
	}
	for i := range items {
		it := &items[i]
		if it.isGroup || it.lgKind != lgFlatThread {
			continue
		}
		if t := a.sbThread(it.rowIdx); t != nil {
			sbNestSet(n.depth, t.ID, it.lgDepth, it.lgDepth > 0)
			sbNestSet(n.line, t.ID, it.line, it.line != sbNestLine{})
		}
	}
}

func (a *App) sbRowID(k lgFlatKind, ri int) string {
	if k == lgFlatThread {
		if t := a.sbThread(ri); t != nil {
			return t.ID
		}
	}
	return ""
}
