package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (g *lgGraphEditor) close() {
	switch {
	case g.confirm:
		g.confirm = false
	case len(g.waves) > 0:
		g.waves, g.details = nil, false
	case g.dirty():
		g.confirm = true
	default:
		g.open = false
	}
}

func lgGraphChanged() string {
	return i18n.T("legion.graph.changed", "The squad changed. Reload before saving.")
}

func (a *App) lgSaveGraph(g *lgGraphEditor) {
	if g.err = g.validate(); g.err != "" {
		return
	}
	st := a.lg()
	s := st.squad()
	if s == nil || s.ID != g.squad.ID || s.ActiveOp != nil || s.UpdatedAt > g.revision {
		g.err = lgGraphChanged()
		return
	}
	id, graph, version := s.ID, lgGraphCopy(&g.graph), g.revision
	var out *api.LegionGraphView
	a.lgDo("graph-save", func(ctx context.Context, cl *api.Client) (err error) {
		out, err = cl.LegionSetGraph(ctx, id, graph, version)
		return err
	}, func(err error) {
		if err != nil {
			var apiErr *api.Error
			g.err = lgErrText(err)
			if errors.As(err, &apiErr) && apiErr.Status == 409 {
				g.err = lgGraphChanged()
			}
			return
		}
		if s := st.squad(); s != nil && s.ID == id && s.UpdatedAt <= out.UpdatedAt {
			s.Graph, s.Formation, s.UpdatedAt, s.Scaffold = out.Graph, out.Formation, out.UpdatedAt, nil
		}
		g.open = false
	})
}

// Reload is itself undoable. Undo restores the draft, not the stale version
// token, so the user can bring their work forward after checking the change.
func (a *App) lgReloadGraph(g *lgGraphEditor) {
	id := g.squad.ID
	var out *api.LegionGraphView
	a.lgDo("graph-reload", func(ctx context.Context, cl *api.Client) (err error) {
		out, err = cl.LegionGraph(ctx, id)
		return err
	}, func(err error) {
		if err != nil {
			g.err = lgErrText(err)
			return
		}
		g.remember("")
		g.revision = out.UpdatedAt
		g.graph = lgGraphDraft(g.squad, out.Graph)
		g.saved = lgGraphCopy(&g.graph)
		if g.node(g.selected) == nil && len(g.graph.Nodes) > 0 {
			g.selected = g.graph.Nodes[0].ID
		}
		g.canvas.fit(g.graph)
	})
}

func (a *App) lgGraphDialog(c *ui.Context, p *theme.Palette) {
	x := a.lgx()
	g := x.graph
	if g == nil {
		return
	}
	st := a.lg()
	s := st.squad()
	if s == nil || s.ID != g.squad.ID {
		x.graph = nil
		return
	}
	g.squad = s
	ww, wh := c.Size()
	width := min(1140, ww-26)
	narrow := width < 662
	busy := st.busy != ""
	locked := s.ActiveOp != nil
	close := func() {
		if !busy {
			g.close()
		}
	}
	header := func() {
		g.toolbar(c, p, width, busy || locked, func() { a.lgReloadGraph(g) })
		if narrow {
			ui.Row(c.Key("lg-graph-switch")).FillWidth().Justify(ui.Center).Padding(0, 8, 10, 8).Children(func() {
				current := "canvas"
				if g.details {
					current = "node"
				}
				label := i18n.T("legion.graph.node", "Node")
				if len(g.waves) > 0 {
					label = i18n.T("legion.graph.sequence", "Sequence")
				}
				if tab, ok := sSegmented(c, p, "lg-graph-tab", current, []selOpt{
					{"canvas", i18n.T("legion.graph.canvas", "Canvas")}, {"node", label},
				}); ok {
					g.details = tab == "node"
				}
			})
		}
	}
	body := func() {
		height := wh*.86 - 112
		if narrow {
			height -= 40
		}
		ui.Row(c.Key("lg-graph-workspace")).FillWidth().Height(max(140, min(height, 730))).Shrink(0).Disabled(busy || locked || g.confirm).Children(func() {
			if !narrow || !g.details {
				ui.Column(c.Key("lg-graph-body")).Grow(1).MinWidth(0).FillHeight().Children(func() {
					g.canvasView(c, p, g.simulationStates())
					g.viewportTools(c, p)
				})
			}
			if !narrow && len(g.graph.Nodes) == 0 {
				return
			}
			if !narrow {
				ui.Box(c).Width(1).FillHeight().Background(p.Border)
			}
			if !narrow || g.details {
				panel := ui.Column(c.Key("lg-graph-fields")).FillHeight().MinHeight(0).Background(p.Card)
				if narrow {
					panel.FillWidth()
				} else {
					panel.Width(min(322, max(272, width*.31))).Shrink(0)
				}
				panel.Children(func() {
					if len(g.waves) > 0 {
						g.simulation(c, p)
					} else {
						a.lgGraphInspector(c, p, s, g)
					}
				})
			}
		})
	}
	footer := func() {
		text, fg := lgGraphSummary(len(g.graph.Nodes), len(g.graph.Edges)), p.MutedForeground
		switch {
		case g.confirm:
			text, fg = i18n.T("legion.graph.discard", "Discard changes?"), p.Foreground
		case locked:
			text, fg = i18n.T("legion.graph.locked", "This squad has deployed. The formation is locked."), p.Destructive
		case g.err != "":
			text, fg = g.err, p.Destructive
		case s.UpdatedAt > g.revision:
			text, fg = lgGraphChanged(), p.Destructive
		case len(g.waves) > 0:
			text = i18n.T("legion.graph.dryRun", "Simulation only. No members will start.")
		}
		ui.Text(c, text).FontSize(textXs).LineHeight(lhXs).TextColor(fg).MaxLines(2).Ellipsis("…").Tooltip(text).MinWidth(0).Shrink(1).Grow(1)
		if g.confirm {
			if g4Btn(c.Key("keep"), p, g4B{v: g4Outline, label: i18n.T("common.back", "Back")}).Clicked() {
				g.confirm = false
			}
			if g4Btn(c.Key("discard"), p, g4B{v: g4Danger, label: i18n.T("hooks.discard", "Discard")}).Clicked() {
				g.open = false
			}
			return
		}
		if len(g.waves) > 0 {
			if g4Btn(c.Key("edit"), p, g4B{v: g4Outline, icon: apIArrowLeft, label: i18n.T("legion.graph.edit", "Edit graph")}).Clicked() {
				g.close()
			}
			return
		}
		if g4Btn(c.Key("cancel"), p, g4B{v: g4Ghost, label: i18n.T("common.cancel", "Cancel"), disabled: busy}).Clicked() {
			close()
		}
		if g4Btn(c.Key("save"), p, g4B{v: g4Primary, label: i18n.T("common.save", "Save"), spin: st.busy == "graph-save", disabled: busy || locked || s.UpdatedAt > g.revision}).Clicked() {
			a.lgSaveGraph(g)
		}
	}
	bdDialogSheet(c, p, "lg-graph-editor-"+s.ID, &g.pres, g.open, close, width, header, body, footer)
	if !g.open && !g.pres.leaving && !g.pres.was {
		x.graph = nil
	}
}

func (g *lgGraphEditor) toolbar(c *ui.Context, p *theme.Palette, width float32, disabled bool, reload func()) {
	sim := len(g.waves) > 0
	ui.Row(c.Key("graph-tools")).FillWidth().Padding(12, 14).Gap(5).AlignItems(ui.Center).Disabled(disabled || g.confirm).Children(func() {
		if width >= 390 {
			ui.Icon(c, lgFormIcons["graph"]).Size(16, 16).Shrink(0).TextColor(p.MutedForeground)
		}
		title := lgFormation("graph")
		if width > 480 {
			title += " · " + g.squad.Name
		}
		ui.Text(c, title).FontSize(13).FontWeight(600).LineHeight(1.35).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Grow(1)
		if sim {
			lgChip(c, p, "sim", i18n.T("legion.graph.simulate", "Simulate"))
			return
		}
		if g4Btn(c.Key("undo"), p, g4B{v: g4Ghost, sm: true, icon: lgIUndo, tip: i18n.T("legion.undo", "Undo"), disabled: len(g.history) == 0}).Clicked() {
			g.undo()
		}
		if g4Btn(c.Key("reload"), p, g4B{v: g4Ghost, sm: true, icon: lgIRefresh, tip: i18n.T("legion.graph.reload", "Reload graph")}).Clicked() {
			reload()
		}
		tool := func(id string, icon *ui.SVG, label string, v g4BtnV, disable bool) bool {
			b := g4B{v: v, sm: true, icon: icon, label: label, disabled: disable}
			if width < 670 {
				b.tip, b.iconOnly = label, true
			}
			return g4Btn(c.Key(id), p, b).Clicked()
		}
		if tool("arrange", luLayoutGrid, i18n.T("legion.graph.arrange", "Auto layout"), g4Ghost, len(g.graph.Nodes) == 0) {
			g.arrange()
			g.details = false
		}
		if tool("simulate", lgIPlay, i18n.T("legion.graph.simulate", "Simulate"), g4Outline, len(g.graph.Nodes) == 0) {
			if g.err = g.validate(); g.err == "" {
				g.waves, g.err = lgGraphLevels(g.graph, true)
				g.step, g.details, g.followStep = 0, true, false
				g.canvas.fit(g.graph)
			}
		}
		if tool("add", bdIPlus, i18n.T("legion.graph.add", "Add node"), g4Primary, len(g.graph.Nodes) >= lgGraphLimit) {
			g.add()
			g.details = true
		}
	})
}

func (g *lgGraphEditor) viewportTools(c *ui.Context, p *theme.Palette) {
	v := &g.canvas
	ui.Row(c.Key("graph-viewport")).FillWidth().Shrink(0).Gap(2).Padding(6, 10).AlignItems(ui.Center).Children(func() {
		if g4Btn(c.Key("minus"), p, g4B{v: g4Ghost, sm: true, icon: bdIMinus, tip: i18n.T("imagePreview.zoomOut", "Zoom out"), disabled: v.zoom <= .1}).Clicked() {
			v.scaleAt(v.w/2, v.h/2, .8)
		}
		if g4Btn(c.Key("reset"), p, g4B{v: g4Ghost, sm: true, label: strconv.Itoa(int(v.zoom*100+.5)) + "%", tip: i18n.T("infographic.resetZoom", "Reset zoom")}).Clicked() && v.zoom > 0 {
			v.scaleAt(v.w/2, v.h/2, 1/v.zoom)
		}
		if g4Btn(c.Key("plus"), p, g4B{v: g4Ghost, sm: true, icon: bdIPlus, tip: i18n.T("imagePreview.zoomIn", "Zoom in"), disabled: v.zoom >= 2}).Clicked() {
			v.scaleAt(v.w/2, v.h/2, 1.25)
		}
		if g4Btn(c.Key("fit"), p, g4B{v: g4Ghost, sm: true, icon: apIMaximize, tip: i18n.T("legion.graph.fit", "Fit graph")}).Clicked() {
			v.fit(g.graph)
		}
		if len(g.waves) == 0 && v.w > 385 {
			msg := i18n.T("legion.graph.drag", "Drag nodes to move them. Drag a dot to another node to connect.")
			ui.Text(c, msg).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Shrink(1).TextAlign(ui.End).MaxLines(2).Tooltip(msg)
		}
	})
}

func (g *lgGraphEditor) simulationStates() map[string]string {
	if len(g.waves) == 0 {
		return nil
	}
	states := make(map[string]string, len(g.graph.Nodes))
	for i, wave := range g.waves {
		state := "blocked"
		if i < g.step {
			state = "approved"
		} else if i == g.step {
			state = "running"
		}
		for _, j := range wave {
			states[g.graph.Nodes[j].ID] = state
		}
	}
	return states
}

// A step assumes that the previous group passed review. Each member only
// occurs once per step. Rehearsing never changes node or operation state.
func (g *lgGraphEditor) simulation(c *ui.Context, p *theme.Palette) {
	ui.Scroll(c.Key("simulation")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).Padding(14).Gap(6).FillWidth().Children(func() {
			sDesc(c, p, i18n.T("legion.graph.sequenceHint", "Each step assumes the previous work passed review. A member takes one node at a time."), 0)
			for i, wave := range g.waves {
				active := i == g.step
				label := i18n.T("legion.graph.step", "Step {{n}}", "n", strconv.Itoa(i+1))
				edge, ink := p.Border, p.Foreground
				if active {
					edge, ink = p.Primary, p.Primary
				}
				row := ui.ButtonBase(c.Key(i)).Column().AlignItems(ui.Start).FillWidth().Gap(5).Padding(10).Radius(8).Border(1, edge).Label(label)
				if active && g.followStep {
					row.ScrollIntoView()
					g.followStep = false
				}
				if active || row.Hovered() {
					row.Background(p.Foreground.Alpha(.04))
				}
				row.Children(func() {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						if i < g.step {
							ui.Icon(c, bdICheck).Size(12, 12).TextColor(ink)
						}
						ui.Text(c, label).FontSize(textSm).FontWeight(600).LineHeight(lhSm).TextColor(ink)
					})
					for _, j := range wave {
						n := g.graph.Nodes[j]
						text := []string{n.Title}
						if u := lgGraphUnit(g.squad, n.UnitID); u != nil {
							text = append(text, lgCallsign(u.Callsign))
						}
						ui.Text(c, strings.Join(text, " · ")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).MaxLines(2)
					}
				})
				if row.Clicked() {
					g.step = i
				}
			}
			if g.step == len(g.waves) {
				done := ui.Text(c, i18n.T("legion.graph.complete", "All nodes approved. Ready for debrief.")).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground)
				if g.followStep {
					done.ScrollIntoView()
					g.followStep = false
				}
			}
		})
	})
	ui.Row(c).FillWidth().Shrink(0).Justify(ui.End).Gap(6).Padding(10, 14).Children(func() {
		if g4Btn(c.Key("prev"), p, g4B{v: g4Ghost, sm: true, label: i18n.T("common.previous", "Previous"), disabled: g.step == 0}).Clicked() && g.step > 0 {
			g.step--
			g.followStep = true
		}
		if g4Btn(c.Key("next"), p, g4B{v: g4Outline, sm: true, label: i18n.T("common.next", "Next"), disabled: g.step == len(g.waves)}).Clicked() && g.step < len(g.waves) {
			g.step++
			g.followStep = true
		}
	})
}
