package app

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func lgGraphSummary(nodes, edges int) string {
	return i18n.T("legion.graph.summary", "{{nodes}} nodes · {{edges}} dependencies",
		"nodes", strconv.Itoa(nodes), "edges", strconv.Itoa(edges))
}

// The header and preview share a single check of each server snapshot.
// Running the sort and counting every rune in long tasks on every frame can
// be expensive. Editing always starts from a private copy, never this view.
type lgGraphOverview struct {
	source  *api.LegionGraph
	slots   []api.LegionSlot
	lang    string
	plain   bool
	plan    api.LegionGraph
	problem string
}

func (x *lgxState) graphOverview(s *api.LegionSquad) *lgGraphOverview {
	v := &x.preview
	lang, plain := i18n.Language(), lgPlainTerms()
	if v.source != s.Graph || !slices.Equal(v.slots, s.Slots) || v.lang != lang || v.plain != plain {
		*v = lgGraphOverview{source: s.Graph, slots: slices.Clone(s.Slots), lang: lang, plain: plain}
		if s.Graph == nil {
			v.plan = lgGraphSuggestion(s)
		} else {
			v.plan = *s.Graph
			v.problem = (&lgGraphEditor{squad: s, graph: v.plan}).validate()
		}
	}
	return v
}

// The squad always shows the graph it will deploy. A new formation starts
// with a preview of the squad's members, marked as a draft until saved.
func (a *App) lgGraphPreview(c *ui.Context, p *theme.Palette, s *api.LegionSquad) {
	locked := s.ActiveOp != nil
	view := a.lgx().graphOverview(s)
	graph := view.plan
	ui.Column(c.Key("lg-graph-preview")).FillWidth().Gap(6).Padding(10, 12).Radius(lgCardR).Background(p.Card).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			summary := lgGraphSummary(len(graph.Nodes), len(graph.Edges))
			if len(s.Slots) == 0 {
				summary = i18n.T("legion.deployNeedsMembers", "Add someone to the squad first")
			} else if s.Graph == nil {
				summary = i18n.T("legion.graph.suggestion", "Draft from squad · Save the graph before deploying")
			}
			ui.Text(c, summary).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Shrink(1).MaxLines(2).Ellipsis("…")
			if !locked && len(s.Slots) > 0 {
				if g4Btn(c.Key("lg-graph-edit"), p, g4B{v: g4Outline, sm: true, icon: lgIOpen,
					label: i18n.T("legion.graph.edit", "Edit graph"), disabled: a.lg().busy != ""}).Clicked() {
					a.lgx().graph = newLGGraphEditor(s)
				}
			}
		})
		if len(graph.Nodes) > 0 {
			var editable map[string]string
			if !locked && len(s.Slots) > 0 && a.lg().busy == "" {
				editable = map[string]string{}
			}
			if id := lgGraphMini(c, p, graph, editable); id != "" {
				g := newLGGraphEditor(s)
				g.selectNode(id)
				a.lgx().graph = g
			}
		}
		if view.problem != "" {
			ui.Text(c, view.problem).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive)
		}
	})
}

type lgGraphMiniKey struct{}

type lgGraphMiniLayout struct {
	first        *api.LegionGraphNode
	w, h, column float32
	dots         bool
	positions    map[string]ui.Rect
}

// lgGraphMiniArrange fits the topology into a short strip, independent of where
// nodes were dragged on the editor's much larger canvas. Each column is a
// dependency level. A crowded overview falls back to dots, never tiny text.
func lgGraphMiniArrange(graph api.LegionGraph, w float32) lgGraphMiniLayout {
	if len(graph.Nodes) == 0 || w <= 0 {
		return lgGraphMiniLayout{}
	}
	view := lgGraphMiniLayout{first: &graph.Nodes[0], w: w}
	levels, _ := lgGraphLevels(graph, false)
	if len(levels) == 0 {
		return view
	}
	rows := 1
	for _, level := range levels {
		rows = max(rows, len(level))
	}
	h := min(float32(rows)*34+10, 166)
	colW := min((w+22)/float32(len(levels)), 140)
	rowH := (h - 10) / float32(rows)
	nw, nh := colW-22, float32(24)
	view.dots = nw < 58 || rowH < 28
	if view.dots {
		colW = min(140, w/float32(len(levels)))
		nw = min(colW*.65, rowH*.65, 10)
		nh = nw
	}
	view.h, view.column = h, colW
	view.positions = make(map[string]ui.Rect, len(graph.Nodes))
	for col, level := range levels {
		for row, i := range level {
			x := w/2 + (float32(col)-float32(len(levels)-1)/2)*colW
			y := h/2 + (float32(row)-float32(len(level)-1)/2)*rowH
			view.positions[graph.Nodes[i].ID] = ui.Rect{X: x - nw/2, Y: y - nh/2, W: nw, H: nh}
		}
	}
	return view
}

func lgGraphMini(c *ui.Context, p *theme.Palette, graph api.LegionGraph, states map[string]string) string {
	if len(graph.Nodes) == 0 {
		return ""
	}
	box := ui.Box(c.Key("lg-graph-mini")).FillWidth().Shrink(0).Clip()
	w := box.LayoutBounds().W
	if w <= 0 {
		c.AnimationFrame()
		return ""
	}
	// Both squad and live plans are immutable. Re-layout only for new
	// snapshots and window resizes.
	view := ui.Local(box, lgGraphMiniKey{}, func() lgGraphMiniLayout { return lgGraphMiniLayout{} })
	if view.first != &graph.Nodes[0] || view.w != w {
		*view = lgGraphMiniArrange(graph, w)
	}
	if view.h <= 0 {
		return ""
	}
	box.Height(view.h)
	positions := view.positions
	chosen := ""
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		for _, e := range graph.Edges {
			from, to := positions[e.From], positions[e.To]
			x0, y0 := r.X+from.X+from.W, r.Y+from.Y+from.H/2
			x1, y1 := r.X+to.X, r.Y+to.Y+to.H/2
			x1 -= min(2, (x1-x0)/10)
			mid := (x0 + x1) / 2
			ink := p.Foreground.Alpha(.36)
			if states[e.From] == "approved" {
				ink = p.Foreground.Alpha(.68)
			}
			var path ui.Path
			path.MoveTo(x0, y0)
			if !view.dots && x1-x0 > view.column {
				// A long dependency skips one or more columns. Route it
				// along the margin instead of through an intervening tile.
				lane := r.Y + 3
				delta := y0 + y1 - (2*r.Y + r.H)
				if delta > 1 || abs32f(delta) <= 1 && int(from.X/view.column+.5)%2 == 1 {
					lane = r.Y + r.H - 3
				}
				path.CubeTo(x0+14, y0, x0+6, lane, x0+20, lane).
					LineTo(x1-20, lane).CubeTo(x1-6, lane, x1-14, y1, x1, y1)
			} else {
				path.CubeTo(mid, y0, mid, y1, x1, y1)
			}
			if x1-x0 > 10 {
				path.MoveTo(x1-3, y1-2.5).LineTo(x1, y1).LineTo(x1-3, y1+2.5)
			}
			pt.StrokePath(&path, 1.2, ink)
		}
	})
	box.Children(func() {
		for _, n := range graph.Nodes {
			state, pos := states[n.ID], positions[n.ID]
			fg, bg, border := p.Foreground, p.Card, p.Border
			switch state {
			case "approved":
				bg, fg, border = p.Primary, p.PrimaryForeground, p.Primary
			case "starting", "running", "review", "ready":
				border, bg = p.Primary, p.Card.Mix(p.Primary, .07)
			case "blocked":
				fg, bg = p.MutedForeground, p.Muted
			case "failed":
				border, fg = p.Destructive, p.Destructive
			}
			var tile ui.Element
			if states == nil {
				tile = ui.Row(c.Key("mini-" + n.ID))
			} else {
				tile = ui.ButtonBase(c.Key("mini-" + n.ID)).Label(n.Title)
				if tile.Clicked() {
					chosen = n.ID
				}
				if tile.Hovered() {
					border, bg = fg, bg.Mix(fg, .06)
				}
			}
			tile.Absolute().Left(pos.X).Top(pos.Y).Size(pos.W, pos.H).
				Radius(min(6, pos.H/2)).Background(bg).Tooltip(n.Title).AlignItems(ui.Center).Justify(ui.Center)
			if view.dots {
				if state != "approved" {
					tile.Background(border.Mix(fg, .55))
				}
				continue
			}
			tile.Padding(0, 7).Gap(4).Border(1, border).Children(func() {
				if state == "approved" {
					ui.Icon(c, bdICheck).Size(10, 10).TextColor(fg).Shrink(0)
				}
				ui.Text(c, n.Title).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(fg).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
			})
		}
	})
	return chosen
}
