package markdown

// Directive blocks: folds, tabs, columns, cards, stat tiles and file
// trees, drawn with the surrounding Markdown theme.

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var (
	directiveFileIcon   = lucideIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	directiveFolderIcon = lucideIcon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
)

type directivePane struct {
	block  int
	title  string
	blocks []int
}

type directiveAnimKey struct {
	kind string
	at   int
}

func (st *viewState) directiveChildren(i int) []int {
	d := st.doc
	var out []int
	for j := i + 1; j < d.Block(i).Next; j = d.Block(j).Next {
		out = append(out, j)
	}
	return out
}

// directiveRunEnd returns the last consecutive sibling pane directive of
// the same name, or first when it is alone.
func (st *viewState) directiveRunEnd(first, to int) int {
	d := st.doc
	name := d.Block(first).Directive
	last := first
	for j := d.Block(first).Next; j < to && d.Block(j).Parent == d.Block(first).Parent; j = d.Block(j).Next {
		b := d.Block(j)
		if b.Kind != parser.Directive || b.Directive != name {
			break
		}
		last = j
	}
	return last
}

func (st *viewState) directivePanes(i int, pane string) []directivePane {
	d := st.doc
	children := st.directiveChildren(i)
	first := -1
	for k, j := range children {
		if b := d.Block(j); b.Kind == parser.Directive && b.Directive == pane {
			first = k
			break
		}
	}
	if first < 0 {
		return nil
	}
	var out []directivePane
	lead := children[:first]
	for k := first; k < len(children); k++ {
		j := children[k]
		b := d.Block(j)
		if b.Kind == parser.Directive && b.Directive == pane {
			p := directivePane{block: j, title: b.Title}
			if len(out) == 0 {
				p.blocks = append(p.blocks, lead...)
			}
			p.blocks = append(p.blocks, st.directiveChildren(j)...)
			out = append(out, p)
		} else if len(out) > 0 {
			out[len(out)-1].blocks = append(out[len(out)-1].blocks, j)
		}
	}
	return out
}

func (st *viewState) directiveRunPanes(first, last int, pane string) []directivePane {
	d := st.doc
	var out []directivePane
	for j := first; j <= last; j = d.Block(j).Next {
		b := d.Block(j)
		if b.Kind == parser.Directive && b.Directive == pane {
			out = append(out, directivePane{block: j, title: b.Title, blocks: st.directiveChildren(j)})
		}
	}
	return out
}

// directiveBlocks renders a list of block indices, keeping consecutive
// runs together so nested pane directives still group.
func (st *viewState) directiveBlocks(c *ui.Context, ids []int, base spanStyle) ui.Element {
	th := &st.th
	col := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Gap(th.em(0.5))
	return col.Children(func() {
		d := st.doc
		for k := 0; k < len(ids); {
			start := ids[k]
			end := k
			for end+1 < len(ids) && d.Block(ids[end]).Next == ids[end+1] {
				end++
			}
			to := d.Block(ids[end]).Next
			ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
				st.blockRange(c, start, to, false, false, base)
			})
			k = end + 1
		}
	})
}

func (st *viewState) directiveGroupBlock(c *ui.Context, first, last int, base spanStyle) ui.Element {
	d := st.doc
	b := d.Block(first)
	name := b.Directive
	pane := name
	switch name {
	case "cards":
		pane = "card"
	case "tabs":
		pane = "tab"
	case "columns":
		pane = "column"
	}
	var panes []directivePane
	if name == "card" || name == "tab" || name == "column" {
		if last > first {
			panes = st.directiveRunPanes(first, last, pane)
		} else {
			panes = []directivePane{{block: first, title: b.Title, blocks: st.directiveChildren(first)}}
		}
	} else {
		panes = st.directivePanes(first, pane)
		if len(panes) == 0 {
			return st.directiveBlocks(c, st.directiveChildren(first), base)
		}
	}
	switch pane {
	case "tab":
		return st.directiveTabs(c, panes, base)
	case "column":
		return st.directiveColumns(c, panes, base)
	default:
		return st.directiveCards(c, panes, base)
	}
}

func (st *viewState) directiveBlock(c *ui.Context, i int, base spanStyle) ui.Element {
	b := st.doc.Block(i)
	switch b.Directive {
	case "cards", "tabs", "columns", "card", "tab", "column":
		return st.directiveGroupBlock(c, i, i, base)
	case "stats":
		return st.directiveStats(c, i, base)
	case "tree":
		return st.directiveTree(c, i, base)
	case "details":
		return st.directiveDetails(c, i, base)
	default:
		return st.directiveBlocks(c, st.directiveChildren(i), base)
	}
}

func (st *viewState) directiveCards(c *ui.Context, panes []directivePane, base spanStyle) ui.Element {
	th := &st.th
	row := ui.Row(c).Wrap().Gap(th.em(0.85)).AlignItems(ui.Stretch).AlignSelf(ui.Stretch).MinWidth(0)
	basis := max(float32(220), th.em(16.5))
	return row.Children(func() {
		for _, p := range panes {
			card := ui.Column(c).Basis(basis).Grow(1).Shrink(1).MinWidth(0).
				Padding(th.em(0.9), th.em(1.05)).Radius(14).
				Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder)
			if card.Hovered() {
				card.Border(1, th.Text.Alpha(0.20))
			}
			card.Children(func() {
				if p.title != "" {
					hdr := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0)
					if len(p.blocks) > 0 {
						hdr.Padding(0, 0, th.em(0.45), 0).Margin(0, 0, th.em(0.5), 0).
							BorderWidth(0, 0, 1, 0).BorderColor(th.CodeBlockBorder.Alpha(0.85))
					}
					hdr.Children(func() {
						head := ui.Text(c, p.title).FontSize(th.FontSize).FontWeight(th.StrongWeight).TextColor(th.Text)
						st.note(head.ID(), p.block, -1)
					})
				}
				st.directiveBlocks(c, p.blocks, base)
			})
		}
	})
}

func (st *viewState) directiveColumns(c *ui.Context, panes []directivePane, base spanStyle) ui.Element {
	th := &st.th
	row := ui.Row(c).Wrap().GapX(th.em(1.5)).GapY(th.em(0.85)).AlignItems(ui.Start).AlignSelf(ui.Stretch).MinWidth(0)
	basis := max(float32(200), th.em(15))
	return row.Children(func() {
		for _, p := range panes {
			col := ui.Column(c).Basis(basis).Grow(1).Shrink(1).MinWidth(0).AlignSelf(ui.Stretch)
			col.Children(func() {
				if p.title != "" {
					head := ui.Text(c, p.title).FontSize(th.FontSize).FontWeight(th.StrongWeight).TextColor(th.Text).Margin(0, 0, th.em(0.35), 0)
					st.note(head.ID(), p.block, -1)
				}
				col.Children(func() { st.directiveBlocks(c, p.blocks, base) })
			})
		}
	})
}

func (st *viewState) directiveTabs(c *ui.Context, panes []directivePane, base spanStyle) ui.Element {
	th := &st.th
	if st.dirTabs == nil {
		st.dirTabs = map[int]int{}
	}
	key := panes[0].block
	chosen := st.dirTabs[key]
	if chosen < 0 || chosen >= len(panes) {
		chosen = 0
	}
	dark := c.Theme().Dark
	group := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Gap(th.em(0.55))
	return group.Children(func() {
		sc := ui.ScrollHorizontal(c).AlignSelf(ui.Start)
		sc.Children(func() {
			strip := ui.Row(c).Padding(3).Gap(3).Radius(10).
				Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).AlignItems(ui.Center)
			strip.Children(func() {
				for idx, p := range panes {
					label := p.title
					if label == "" {
						label = "Tab " + strconv.Itoa(idx+1)
					}
					active := idx == chosen
					btn := ui.ButtonBase(c).Padding(th.em(0.32), th.em(0.82)).Radius(7).Shrink(0).Cursor(ui.CursorPointer).Label(label)
					fg := th.Muted
					if active {
						if dark {
							btn.Background(th.Text.Alpha(0.11)).Border(1, th.Text.Alpha(0.16))
						} else {
							btn.Background(c.Theme().Surface).Border(1, th.CodeBlockBorder).
								Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.06))
						}
						fg = th.Text
					} else if btn.Hovered() {
						btn.Background(th.Text.Alpha(0.05))
						fg = th.Text
					}
					weight := 500
					if active {
						weight = th.StrongWeight
					}
					btn.Children(func() {
						ui.Text(c, label).FontSize(th.em(0.92)).FontWeight(weight).TextColor(fg).Unselectable()
					})
					if btn.Clicked() {
						st.dirTabs[key] = idx
						c.Invalidate()
					}
					st.note(btn.ID(), p.block, 0)
				}
			})
		})
		ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Padding(th.em(0.8), th.em(0.95)).Radius(12).
			Background(th.CodeBlockBackground.Alpha(0.50)).Border(1, th.CodeBlockBorder).Children(func() {
			st.directiveBlocks(c, panes[chosen].blocks, base)
		})
	})
}

func (st *viewState) directiveDetails(c *ui.Context, i int, base spanStyle) ui.Element {
	th := &st.th
	b := st.doc.Block(i)
	summary := b.Title
	if summary == "" {
		summary = "Details"
	}
	if st.details == nil {
		st.details = map[int]bool{}
	}
	open := st.details[b.Start]
	box := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Radius(12).
		Background(th.CodeBlockBackground.Alpha(0.70)).Border(1, th.CodeBlockBorder).Clip()
	return box.Children(func() {
		btn := ui.ButtonBase(c).AlignSelf(ui.Stretch).AlignItems(ui.Center).Justify(ui.Start).
			Padding(th.em(0.58), th.em(0.85)).Gap(th.em(0.55)).Cursor(ui.CursorPointer).Label(summary)
		if btn.Hovered() {
			btn.Background(th.Text.Alpha(0.04))
		}
		btn.Children(func() {
			badge := ui.Box(c).Size(20, 20).Radius(10).Background(th.Text.Alpha(0.06)).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
			badge.Children(func() {
				size := th.em(0.78)
				ic := ui.Icon(c, chevronIcon).Size(size, size).TextColor(th.Muted)
				deg := float32(0)
				if c.Direction() == ui.RightToLeft {
					deg = 180
				}
				if open {
					deg = 90
				}
				ic.TransformOrigin(0.5, 0.5).Rotate(ic.AnimateWith(directiveAnimKey{"details", b.Start}, deg, 180*time.Millisecond, detailsEase))
			})
			txt := ui.Text(c, summary).FontSize(th.FontSize).FontWeight(500).TextColor(th.Text)
			st.note(txt.ID(), i, -1)
			ui.Spacer(c)
			hint := "Expand"
			if open {
				hint = "Collapse"
			}
			ui.Text(c, hint).FontSize(th.em(0.78)).TextColor(th.Muted.Alpha(0.8)).Unselectable()
		})
		if btn.Clicked() {
			open = !open
			st.details[b.Start] = open
			c.Invalidate()
		}
		if !open {
			return
		}
		ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Padding(th.em(0.75), th.em(0.95)).
			BorderWidth(1, 0, 0, 0).BorderColor(th.CodeBlockBorder.Alpha(0.85)).Children(func() {
			st.directiveBlocks(c, st.directiveChildren(i), base)
		})
	})
}

func (st *viewState) directiveStats(c *ui.Context, i int, base spanStyle) ui.Element {
	d := st.doc
	th := &st.th
	children := st.directiveChildren(i)
	list := -1
	for k, j := range children {
		if d.Block(j).Kind == parser.List {
			list = k
			break
		}
	}
	wrap := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Gap(th.em(0.5))
	return wrap.Children(func() {
		if list < 0 {
			st.directiveBlocks(c, children, base)
			return
		}
		if list > 0 {
			st.directiveBlocks(c, children[:list], base)
		}
		listID := children[list]
		grid := ui.Row(c).Wrap().Gap(th.em(0.75)).AlignItems(ui.Stretch).AlignSelf(ui.Stretch).MinWidth(0)
		grid.Children(func() {
			for item := listID + 1; item < d.Block(listID).Next; item = d.Block(item).Next {
				st.directiveStatTile(c, item, base)
			}
		})
		if list+1 < len(children) {
			st.directiveBlocks(c, children[list+1:], base)
		}
	})
}

func (st *viewState) directiveStatTile(c *ui.Context, item int, base spanStyle) {
	d := st.doc
	th := &st.th
	var firstID int = -1
	var extra []int
	for j := item + 1; j < d.Block(item).Next; j = d.Block(j).Next {
		if firstID < 0 && d.Block(j).Kind == parser.Paragraph {
			firstID = j
			continue
		}
		extra = append(extra, j)
	}
	var from, value, label string
	var delta int64
	hasDelta := false
	if firstID >= 0 {
		text := strings.TrimSpace(parser.PlainText(d.Inlines(firstID)))
		value, label = text, ""
		if at := strings.LastIndex(value, " · "); at >= 0 {
			value, label = value[:at], strings.TrimSpace(value[at+len(" · "):])
		}
		from = ""
		for _, sep := range []string{" → ", " -> "} {
			if at := strings.Index(value, sep); at >= 0 {
				from, value = strings.TrimSpace(value[:at]), value[at+len(sep):]
				break
			}
		}
		value = strings.TrimSpace(value)
		delta, hasDelta = statDelta(from, value)
	}
	// NumberFlow-inspired Bento KPI card: quiet label on top with a semantic
	// directional delta capsule, breathing standalone hero figure, and a calm
	// comparison baseline bar below (no strikethrough clutter).
	tile := ui.Column(c).Basis(max(float32(172), th.em(13))).Grow(1).Shrink(1).MinWidth(0).
		Padding(th.em(0.88), th.em(1.05)).Radius(14).Gap(th.em(0.32)).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder)
	if tile.Hovered() {
		tile.Border(1, th.Text.Alpha(0.20))
	}
	tile.Children(func() {
		if firstID >= 0 {
			st.note(tile.ID(), firstID, -1)
			if label != "" || hasDelta {
				top := ui.Row(c).AlignItems(ui.Center).Gap(th.em(0.45)).AlignSelf(ui.Stretch).MinWidth(0)
				top.Children(func() {
					if label != "" {
						el := ui.Text(c, label).FontSize(th.em(0.84)).FontWeight(500).TextColor(th.Muted).
							SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						st.note(el.ID(), firstID, -1)
					}
					ui.Spacer(c)
					if hasDelta {
						deltaTone := th.Alert[1]
						arrow := "↗"
						if delta < 0 {
							deltaTone = th.Alert[4]
							arrow = "↘"
						}
						pill := ui.Row(c).Padding(1.5, 6.5).Radius(999).Gap(2.5).AlignItems(ui.Center).
							Background(deltaTone.Alpha(0.13)).Border(1, deltaTone.Alpha(0.24)).Shrink(0)
						pill.Children(func() {
							ui.Text(c, arrow).FontSize(th.em(0.74)).FontWeight(600).TextColor(deltaTone).Unselectable()
							el := ui.Text(c, deltaText(delta)).FontSize(th.em(0.76)).FontWeight(600).
								TextColor(deltaTone).FontFeatures("tnum")
							st.note(el.ID(), firstID, -1)
						})
					}
				})
			}
			if value != "" {
				hero := ui.Text(c, value).FontSize(th.em(1.65)).FontWeight(th.StrongWeight).TextColor(th.Text)
				st.note(hero.ID(), firstID, -1)
			}
			if from != "" {
				foot := ui.Row(c).AlignItems(ui.Center).Gap(th.em(0.4)).AlignSelf(ui.Stretch).MinWidth(0).Margin(th.em(0.1), 0, 0, 0)
				foot.Children(func() {
					ui.Box(c).Padding(1, 5).Radius(4).Background(th.Text.Alpha(0.06)).Shrink(0).Children(func() {
						el := ui.Text(c, from).FontSize(th.em(0.76)).TextColor(th.Muted).FontFeatures("tnum")
						st.note(el.ID(), firstID, -1)
					})
					if fv, _, ok1 := statLeadingNumber(from); ok1 {
						if tv, _, ok2 := statLeadingNumber(value); ok2 {
							hi := max(math.Abs(fv), math.Abs(tv))
							if hi > 0 {
								ratio := float32(math.Abs(tv) / hi)
								barTone := th.Link
								if hasDelta && delta > 0 {
									barTone = th.Alert[1]
								} else if hasDelta && delta < 0 {
									barTone = th.Alert[0]
								}
								ui.Box(c).Grow(1).Height(4).Radius(2).Background(th.Text.Alpha(0.08)).Draw(func(pt *ui.Painter, r ui.Rect) {
									w := max(float32(4), r.W*min(1, ratio))
									pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, barTone.Alpha(0.70), 2)
								})
							}
						}
					}
				})
			}
		}
		if len(extra) > 0 {
			ui.Column(c).Margin(th.em(0.35), 0, 0, 0).MinWidth(0).Children(func() {
				st.directiveBlocks(c, extra, base)
			})
		}
	})
}

func statLeadingNumber(s string) (float64, string, bool) {
	i := 0
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		i++
	}
	digits := 0
	for i+digits < len(s) && s[i+digits] >= '0' && s[i+digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return 0, "", false
	}
	i += digits
	if i < len(s) && s[i] == ',' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
		return 0, "", false
	}
	if i < len(s) && s[i] == '.' {
		frac := 0
		for i+1+frac < len(s) && s[i+1+frac] >= '0' && s[i+1+frac] <= '9' {
			frac++
		}
		if frac > 0 {
			i += 1 + frac
		}
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, "", false
	}
	return v, s[i:], true
}

func statDelta(before, after string) (int64, bool) {
	from, unit, ok := statLeadingNumber(strings.TrimSpace(before))
	if !ok {
		return 0, false
	}
	to, toUnit, ok := statLeadingNumber(strings.TrimSpace(after))
	if !ok || strings.TrimSpace(unit) != strings.TrimSpace(toUnit) || from == 0 {
		return 0, false
	}
	pct := (to - from) / from * 100
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0, false
	}
	pct = math.Floor(pct + 0.5)
	if pct == 0 || pct > float64(math.MaxInt64) || pct < float64(math.MinInt64) {
		return 0, false
	}
	return int64(pct), true
}

func deltaText(pct int64) string {
	if pct < 0 {
		return "\u2212" + strconv.FormatUint(uint64(-(pct+1))+1, 10) + "%"
	}
	return "+" + strconv.FormatInt(pct, 10) + "%"
}

func (st *viewState) directiveTree(c *ui.Context, i int, base spanStyle) ui.Element {
	d := st.doc
	th := &st.th
	children := st.directiveChildren(i)
	list := -1
	for k, j := range children {
		if d.Block(j).Kind == parser.List {
			list = k
			break
		}
	}
	wrap := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Gap(th.em(0.5))
	return wrap.Children(func() {
		if list < 0 {
			st.directiveBlocks(c, children, base)
			return
		}
		if list > 0 {
			st.directiveBlocks(c, children[:list], base)
		}
		st.directiveTreeNodes(c, children[list], base)
		if list+1 < len(children) {
			st.directiveBlocks(c, children[list+1:], base)
		}
	})
}

func (st *viewState) directiveTreeNodes(c *ui.Context, listID int, base spanStyle) {
	d := st.doc
	th := &st.th
	col := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0).Gap(th.em(0.25))
	col.Children(func() {
		for item := listID + 1; item < d.Block(listID).Next; item = d.Block(item).Next {
			st.directiveTreeNode(c, item, base)
		}
	})
}

func (st *viewState) directiveTreeNode(c *ui.Context, item int, base spanStyle) {
	d := st.doc
	th := &st.th
	children := st.directiveChildren(item)
	label := -1
	rest := children
	if len(children) > 0 && d.Block(children[0]).Kind == parser.Paragraph {
		label = children[0]
		rest = children[1:]
	}
	childList := -1
	for k, j := range rest {
		if d.Block(j).Kind == parser.List {
			childList = k
			break
		}
	}
	before := rest
	var after []int
	if childList >= 0 {
		before = rest[:childList]
		after = rest[childList+1:]
	}
	labelText := ""
	if label >= 0 {
		labelText = strings.TrimSpace(parser.PlainText(d.Inlines(label)))
	}
	dir := childList >= 0 || strings.HasSuffix(labelText, "/")
	open := true
	if st.dirTree != nil {
		if v, ok := st.dirTree[d.Block(item).Start]; ok {
			open = v
		}
	}
	node := ui.Column(c).AlignSelf(ui.Stretch).MinWidth(0)
	node.Children(func() {
		if dir {
			row := ui.ButtonBase(c).AlignSelf(ui.Stretch).AlignItems(ui.Center).Justify(ui.Start).
				Gap(th.em(0.45)).Padding(th.em(0.18), th.em(0.35)).Radius(6).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(th.Text.Alpha(0.05))
			}
			row.Children(func() {
				ic := ui.Icon(c, chevronIcon).Size(th.em(0.82), th.em(0.82)).TextColor(th.Muted).Shrink(0)
				deg := float32(0)
				if open {
					deg = 90
				}
				ic.TransformOrigin(0.5, 0.5).Rotate(ic.AnimateWith(directiveAnimKey{"tree", d.Block(item).Start}, deg, 150*time.Millisecond, detailsEase))
				ui.Icon(c, directiveFolderIcon).Size(th.em(0.95), th.em(0.95)).TextColor(th.Link.Alpha(0.85)).Shrink(0)
				if label >= 0 {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						st.blockRange(c, label, d.Block(label).Next, false, false, base)
					})
				}
			})
			if row.Clicked() {
				open = !open
				if st.dirTree == nil {
					st.dirTree = map[int]bool{}
				}
				st.dirTree[d.Block(item).Start] = open
				c.Invalidate()
			}
		} else {
			row := ui.Row(c).AlignItems(ui.Center).Gap(th.em(0.45)).Padding(th.em(0.16), th.em(0.35)).
				PaddingStart(th.em(1.45)).Radius(6).AlignSelf(ui.Stretch).MinWidth(0)
			if row.Hovered() {
				row.Background(th.Text.Alpha(0.04))
			}
			row.Children(func() {
				ui.Icon(c, directiveFileIcon).Size(th.em(0.92), th.em(0.92)).TextColor(th.Muted).Shrink(0)
				if label >= 0 {
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						st.blockRange(c, label, d.Block(label).Next, false, false, base)
					})
				}
			})
		}
		if !dir || open {
			body := ui.Column(c).Margin(0, 0, 0, th.em(0.75)).PaddingStart(th.em(0.85)).MinWidth(0).
				AlignSelf(ui.Stretch).Gap(th.em(0.2)).BorderStartWidth(1).BorderColor(th.Rule.Alpha(0.75))
			body.Children(func() {
				if len(before) > 0 {
					st.directiveBlocks(c, before, base)
				}
				if childList >= 0 {
					st.directiveTreeNodes(c, rest[childList], base)
				}
				if len(after) > 0 {
					st.directiveBlocks(c, after, base)
				}
			})
		}
	})
}
