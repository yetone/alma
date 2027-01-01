package app

// The sidebar files a lead's Alma threads under the lead's row, indented,
// and the lead's row folds them (Discord: Han_tiv): side by side with the
// lead, its threads read as unrelated chats.

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// leadNestMax is how deep leads/legion trees and forks nest.
const leadNestMax = 4
type leadNest struct {
	ver    int
	built  bool
	parent map[string]string // a thread's id → its lead's thread id
	folded map[string]bool   // leads the person folded (true) or opened (false); the rest follow leadFoldDefault

	// The list drawn now.
	depth  map[string]int        // a row's depth
	kids   map[string]int        // a lead's threads in the list (shown or folded)
	lgLeaf map[string]lgLeafInfo // Legion Level-2+ leaf sub-sessions (Discord: 毛丁)

	// fork_nest.go: the leads' threads and the forks, together.
	allKey sbForkKey
	all    map[string]string
	leads  map[string]bool // the leads among all's parents

	sets leadThreadSets // lead_unread.go

	acts any // the row with a fold whose hover buttons are out (sbFoldStill)
}

// leadNestParents maps each Alma thread of an Alma lead to the lead, from
// the list of leads and the links of the leads open (they come sooner).
func (a *App) leadNestParents(h *leadHub) map[string]string {
	n := &h.nest
	if n.built && n.ver == h.allVer {
		return n.parent
	}
	n.built, n.ver = true, h.allVer
	n.parent = map[string]string{}
	set := func(lid, cid string) {
		if cid == lid {
			return
		}
		for up, k := lid, 0; up != "" && k <= leadNestMax; up, k = n.parent[up], k+1 {
			if up == cid { // a loop
				return
			}
		}
		n.parent[cid] = lid
	}
	for ref, s := range h.all {
		lid, ok := strings.CutPrefix(ref, "alma:")
		if !ok {
			continue
		}
		for _, cr := range s.Children {
			if cid, ok := strings.CutPrefix(cr, "alma:"); ok {
				set(lid, cid)
			}
		}
	}
	for ref, r := range h.refs {
		lid, ok := strings.CutPrefix(ref, "alma:")
		if !ok || r.links == nil || r.links.Lead == nil {
			continue
		}
		for _, ch := range r.links.Children {
			if cid, ok := strings.CutPrefix(ch.Ref, "alma:"); ok {
				set(lid, cid)
			}
		}
	}
	for leadRef, op := range h.legionOps {
		lid, ok := strings.CutPrefix(leadRef, "alma:")
		if !ok {
			continue
		}
		for _, m := range op.Members {
			if cid, ok := strings.CutPrefix(m.Ref, "alma:"); ok {
				set(lid, cid)
			}
		}
	}
	return n.parent
}

// leadNestRows puts each lead's threads in rows right under the lead, in
// their own order; a folded lead's are left out but for the open one. A
// thread whose lead is not in rows stays where it is. Forks file under
// their source the same way (fork_nest.go).
func (a *App) leadNestRows(rows []int) []int {
	flat := a.sbExpandTree(rows, true, true)
	if len(flat) == 0 {
		return rows
	}
	out := make([]int, 0, len(flat))
	for _, fr := range flat {
		if fr.kind == lgFlatThread {
			out = append(out, fr.rowIdx)
		}
	}
	return out
}

// sbNestOrder puts each row whose parent is in rows right under it, in
// rows' order, and leaves out a folded parent's (but for the open one and
// the rows above it when keepCurrent). mark gets each row's depth and how many rows it has under
// it, folded or not. Past leadNestMax rows stay at that depth rather than
// going missing.
func (a *App) sbNestOrder(rows []int, parent map[string]string, keepCurrent bool, mark func(id string, d, kids int)) []int {
	if len(parent) == 0 || len(rows) == 0 {
		return rows
	}
	// A leaving row's ghost (ri past a.threads) neither nests nor has rows
	// under it: it stays where it was while it goes.
	idOf := func(ri int) string {
		if ri < len(a.threads) {
			return a.threads[ri].ID
		}
		return ""
	}
	shown := make(map[string]bool, len(rows))
	for _, ri := range rows {
		if id := idOf(ri); id != "" {
			shown[id] = true
		}
	}
	var kidsOf map[string][]int
	top := make([]int, 0, len(rows))
	for _, ri := range rows {
		if pid := parent[idOf(ri)]; pid != "" && shown[pid] {
			if kidsOf == nil {
				kidsOf = map[string][]int{}
			}
			kidsOf[pid] = append(kidsOf[pid], ri)
			continue
		}
		top = append(top, ri)
	}
	if kidsOf == nil {
		return rows
	}
	// The open conversation, and the rows on its way up, stay under a
	// folded row.
	var keep map[string]bool
	if keepCurrent && a.current != "" {
		keep = map[string]bool{}
		for id, d := a.current, 0; id != "" && !keep[id] && d <= len(rows); id, d = parent[id], d+1 {
			keep[id] = true
		}
	}
	out := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	var emit func(ri, d int)
	emit = func(ri, d int) {
		if seen[ri] { // a loop the parent maps let through
			return
		}
		seen[ri] = true
		out = append(out, ri)
		id := idOf(ri)
		ks := kidsOf[id]
		mark(id, d, len(ks))
		if len(ks) == 0 {
			return
		}
		fold := a.leadFolded(id)
		for _, k := range ks {
			if !fold || keep[idOf(k)] {
				emit(k, min(d+1, leadNestMax))
			}
		}
	}
	for _, ri := range top {
		emit(ri, 0)
	}
	return out
}

// leadFoldPath is Settings → User Interface → Advanced → "Fold a lead's
// chats under it", default off: on, a lead's threads start folded under
// its row until its chevron opens them, for someone who only follows the
// main chat (Discord: Miracle-).
const leadFoldPath = "ui.foldLeadThreads"

// leadFolded is whether a lead's threads are folded: the person's own
// choice on its chevron, else true for a Legion commander (so squad members
// start tucked inside their commander), else the setting, which speaks for
// forks too (X: @LockUrLep).
func (a *App) leadFolded(id string) bool {
	if a.sbFoldHeld("kids:", id) {
		return false // its rows are still on their way out
	}
	h := a.leadHub()
	n := &h.nest
	if f, ok := n.folded[id]; ok {
		return f
	}
	if _, isLg := h.legionOps[leadAlmaRef(id)]; isLg {
		return true
	}
	return truthy(a.settingAt(leadFoldPath))
}

// leadNestDepth is a sidebar row's depth under its lead.
func (a *App) leadNestDepth(id string) int { return a.leadHub().nest.depth[id] }

// leadNestIndent is how far a row of depth d sits in from its lead's.
func leadNestIndent(d int, gap float32) float32 { return float32(d) * (12 + gap) }

// leadNestConnector draws a subtle curved L-connector (╰) in the indentation
// gutter to the left of a nested sub-chat row, tying child/forked chats
// visually to their parent (matching Herdr's hdsTreeLink).
func leadNestConnector(c *ui.Context, p *theme.Palette, rowH float32) {
	ink := p.Foreground.Alpha(0.16)
	mid := rowH / 2
	ui.Box(c.Key("nest-link")).Absolute().Left(-10).Top(-3).Height(mid + 3.5).Width(8.5).
		BorderWidth(0, 0, 1, 1).BorderColor(ink).Radius(0, 0, 0, 5).PassThrough()
}

const (
	sbFoldGap = 2  // from the title's last letter to the arrow's box
	sbFoldW   = 12 // the arrow's room in the row; what takes the click reaches 3 past it
)

// sbFoldAfter draws a row's title with the arrow that folds its rows right
// after the words, and returns what grows in the row. The arrow used to come
// before the title, so a row with one started a column further in than the
// rows over and under it (user feedback: 「总觉得文字没有靠左对齐」). A long
// title ends in its ellipsis before the arrow. A nil fold is a row without
// rows under it: the title alone.
func sbFoldAfter(c *ui.Context, title func() ui.Element, fold func()) ui.Element {
	if fold == nil {
		return title().Grow(1).MinWidth(0)
	}
	box := ui.Row(c.Key("title-fold")).Grow(1).MinWidth(0).Gap(sbFoldGap).AlignItems(ui.Center)
	box.Children(func() {
		title().Shrink(1).MinWidth(0)
		fold()
	})
	return box
}

// sbFoldArrow is that arrow, of a group: right when shut, down when open.
func sbFoldArrow(c *ui.Context, key, tip string, open bool, fg ui.Color) (clicked, over bool) {
	b := ui.ButtonBase(c.Key(key)).Size(sbFoldW+6, 18).Margin(0, -3).Radius(radiusSm).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Label(tip).Tooltip(tip)
	over = b.Hovered()
	col := fg.Alpha(.55)
	if over {
		col = fg
	}
	col = fadeColor(b, fgKey{}, col, hoverDuration)
	b.Children(func() { sbFoldGlyph(c, open, col) })
	return b.Clicked(), over
}

func sbFoldGlyph(c *ui.Context, open bool, col ui.Color) {
	foldTurn(c, ui.Icon(c.Key("chev"), leadIcChevronR).Size(sbFoldW, sbFoldW).TextColor(col).Shrink(0), open, 0, 90)
}

// sbFoldStill says whether a row with a fold draws its hover buttons now,
// given that they are due. They take their room from the title, so after a
// long one they would push the arrow from under the pointer and put Archive
// there: while the pointer is on the arrow (over), buttons not out yet wait.
// key is the row, not its chat: GTD can list one chat twice.
func (a *App) sbFoldStill(key any, over, due bool) bool {
	n := &a.leadHub().nest
	show := due && (!over || n.acts == key)
	if show {
		n.acts = key
	} else if n.acts == key {
		n.acts = nil
	}
	return show
}

// sbKidsMark is what folds the chats under a chat: not the arrow of the
// groups, projects and bots, which it was taken for (X: @LockUrLep), but
// lucide's corner-down-right, the way to the rows below. Folded, it says how
// many there are.
func sbKidsMark(c *ui.Context, tip string, open bool, kids int, fg ui.Color) (clicked, over bool) {
	b := ui.ButtonBase(c.Key("lead-fold")).Height(18).MinWidth(sbFoldW+6).Padding(0, 3).Margin(0, -3).Gap(sbNestGap).Radius(radiusSm).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Label(tip).Tooltip(tip)
	over = b.Hovered()
	col := fg.Alpha(.55)
	if over {
		col = fg
	}
	col = fadeColor(b, fgKey{}, col, hoverDuration)
	b.Children(func() {
		ui.Icon(c, cmpCornerDownRight).Size(sbFoldW, sbFoldW).TextColor(col).Shrink(0)
		if n := sbNestCount(open, kids); n != "" {
			ui.Text(c, n).FontSize(mgTextLabel).LineHeight(1.43).FontFeatures("tnum").TextColor(col).NoWrap().Shrink(0)
		}
	})
	return b.Clicked(), over
}

const sbNestGap = 2

func sbNestCount(open bool, kids int) string {
	if open || kids <= 0 {
		return ""
	}
	return strconv.Itoa(kids)
}

// sbNestW is the mark's room in the row.
func sbNestW(c *ui.Context, open bool, kids int) float32 {
	n := sbNestCount(open, kids)
	if n == "" {
		return sbFoldW
	}
	w, _ := c.MeasureText(0, ui.Span{Text: n, Size: mgTextLabel})
	return sbFoldW + sbNestGap + w + 1
}

// sbNestFold is that mark on a chat with kids rows under it; it reports a
// click, and whether the pointer is on it.
func (a *App) sbNestFold(c *ui.Context, id string, kids int, fg ui.Color) (clicked, over bool) {
	n := &a.leadHub().nest
	open := !a.leadFolded(id)
	_, isLg := a.leadHub().legionOps[leadAlmaRef(id)]
	tip := i18n.T("lead.hideThreads", "Hide its threads")
	if isLg {
		tip = i18n.T("legion.nest.hideAgents", "Hide squad agents")
	}
	if !open {
		tip = i18n.T("lead.showThreads", "Show its threads")
		if isLg {
			tip = i18n.T("legion.nest.showAgents", "Show squad agents")
		}
	}
	if clicked, over = sbKidsMark(c, tip, open, kids, fg); !clicked {
		return false, over
	}
	if n.folded == nil {
		n.folded = map[string]bool{}
	}
	a.sbFoldAsk("kids:"+id, !open, 0)
	n.folded[id] = open
	a.sbTouch() // the layouts that cache their rows build them again
	return true, over
}
