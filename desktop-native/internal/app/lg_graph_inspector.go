package app

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The selector stays in reach above the scroll, even with 63 prerequisites
// or when the next node is outside the canvas. The form is keyed by node so
// its caret, text undo and scroll belong to the node they were used on.
func (a *App) lgGraphInspector(c *ui.Context, p *theme.Palette, s *api.LegionSquad, g *lgGraphEditor) {
	if len(g.graph.Nodes) == 0 {
		ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).Padding(sgStep16).Children(func() {
			sDesc(c, p, i18n.T("legion.graph.empty", "Add a node to begin."), 0).TextAlign(ui.Center)
		})
		return
	}
	selected := g.selected
	node := g.node(selected)
	opts := make([]selOpt, 0, len(g.graph.Nodes))
	for i, n := range g.graph.Nodes {
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = n.ID
		}
		text := strconv.Itoa(i+1) + ". " + hdcClip(title, 30)
		if u := lgGraphUnit(s, n.UnitID); u != nil {
			text += " · " + lgCallsign(u.Callsign)
		}
		opts = append(opts, selOpt{n.ID, text})
	}
	ui.Row(c.Key("node-nav")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(sgIconX).Padding(sgStep12, sgStep16, 0, sgStep16).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			a.sw.selState("lg-graph-node").hint = i18n.T("legion.graph.pickNode", "Pick a node")
			if id, ok := a.sw.sSelect(c, p, "lg-graph-node", g.selected, opts); ok {
				g.selectNode(id)
			}
		})
		if node != nil {
			del := ghostIcon{w: iconBtn, icon: iconSize, radius: radiusMd, fg: p.MutedForeground, hoverFg: p.Destructive}
			if del.build(c.Key("delete"), p, bdITrash, i18n.T("legion.graph.deleteNode", "Delete node")).Clicked() {
				g.remove(selected)
			}
		}
	})
	if node == nil || selected != g.selected {
		return
	}

	n := *node
	ui.Scroll(c.Key("node-fields-" + n.ID)).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(sgStackY).Padding(sgStep16).Children(func() {
			field := func(key, label, hint string, value *string, limit int) {
				ui.Column(c.Key(key)).FillWidth().Gap(sgTitleGap).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(sgIconX).Children(func() {
						sLabel(c, p, label).Grow(1)
						if count := utf8.RuneCountInString(*value); count >= limit*9/10 {
							fg := p.MutedForeground
							if count > limit {
								fg = p.Destructive
							}
							g4Xs(c, strconv.Itoa(count)+"/"+strconv.Itoa(limit), fg).FontFeatures("tnum")
						}
					})
					var in ui.Element
					if key == "title" {
						in = g3Input(c.Key("in"), p, value, hint)
					} else {
						in = g3Textarea(c.Key("in"), p, value, hint, 6).Lines(2, 6)
					}
					if in.FillWidth().Label(label).Changed() {
						g.edit(n, key)
					}
				})
			}

			field("title", i18n.T("legion.graph.roleTitle", "Role title"), i18n.T("legion.graph.roleHint", "e.g. API reviewer"), &n.Title, 120)
			ui.Column(c.Key("unit")).FillWidth().Gap(sgTitleGap).Children(func() {
				sLabel(c, p, i18n.T("legion.graph.member", "Squad member"))
				members := lgGraphMemberOptions(s, g, n)
				if len(members) == 0 {
					sDesc(c, p, i18n.T("legion.graph.needsMember", "Add another member to the squad first."), 0)
					return
				}
				current := n.UnitID
				if !slices.ContainsFunc(members, func(o selOpt) bool { return o.value == current }) {
					current = ""
				}
				a.sw.selState("lg-graph-member").hint = i18n.T("legion.graph.pickMember", "Pick a member")
				if id, ok := a.sw.sSelect(c, p, "lg-graph-member", current, members); ok && id != current {
					n.UnitID, n.Agent = id, ""
					g.edit(n, "")
				}
			})
			u := lgGraphUnit(s, n.UnitID)
			if u != nil {
				a.lgGraphAgent(c, p, g, &n, u)
			}
			field("task", i18n.T("legion.graph.task", "Task"), i18n.T("legion.graph.taskHint", "What should this member do?"), &n.Task, 4000)
			field("deliverable", i18n.T("legion.graph.deliverable", "Deliverable"), i18n.T("legion.graph.deliverableHint", "What should they hand in?"), &n.Deliverable, 4000)
			ui.Row(c.Key("swarm")).FillWidth().AlignItems(ui.Center).Gap(sgInlineX).Children(func() {
				label := i18n.T("legion.graph.allowSwarm", "Allow Swarm")
				caption := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(sgTextY).Children(func() {
					sLabel(c, p, label)
					sDesc(c, p, i18n.T("legion.graph.swarmHint", "When the agent supports it"), 0)
				})
				if sSwitch(c, p, label, n.Swarm) || caption.Clicked() {
					n.Swarm = !n.Swarm
					g.edit(n, "")
				}
			})
			lgGraphDependencies(c, p, g, n, opts, u != nil && u.Role == "cmd")
		})
	})
}

// Only the squad's first commander can take a node. The commander works
// in the lead chat, once, with no incoming dependencies.
func lgGraphMemberOptions(s *api.LegionSquad, g *lgGraphEditor, n api.LegionGraphNode) []selOpt {
	members := make([]selOpt, 0, len(s.Slots))
	for _, sl := range s.Slots {
		u := sl.Unit
		if u == nil {
			continue
		}
		if u.Role == "cmd" {
			n.UnitID, n.Agent = sl.UnitID, ""
			if g.unitError(n) != "" {
				continue
			}
		}
		members = append(members, selOpt{sl.UnitID, lgCallsign(u.Callsign) + " · " + lgRole(u.Role)})
	}
	return members
}

// A different agent starts on its own default model. The unit and the
// member's other nodes keep their model and effort.
func (a *App) lgGraphAgent(c *ui.Context, p *theme.Palette, g *lgGraphEditor, n *api.LegionGraphNode, u *api.LegionUnit) {
	ui.Column(c.Key("agent")).FillWidth().Gap(sgTitleGap).Children(func() {
		sLabel(c, p, i18n.T("legion.unit.agent", "Agent"))
		agent, model := lgAgent(u.Agent), u.Model
		if m, ok := a.lgACP(u.Agent, model); ok {
			agent = lgACPName(m)
			model = strings.TrimPrefix(model, m.ProviderID+":")
		}
		if u.Role == "cmd" {
			g4Sm(c, agent, p.MutedForeground)
		} else {
			opts := []selOpt{{"", i18n.T("legion.graph.inheritAgent", "Member default · {{agent}}", "agent", agent)}}
			opts = append(opts, lgAgentOpts()...)
			if v, ok := netSNativeSelect(c, p, "lg-graph-agent", n.Agent, opts); ok && v != n.Agent {
				n.Agent = v
				g.edit(*n, "")
			}
		}
		if model == "" || n.Agent != "" && n.Agent != u.Agent {
			model = i18n.T("legion.unit.modelDefault", "The agent's default")
		}
		sDesc(c, p, i18n.T("legion.unit.model", "Model")+" · "+model, 0).SingleLine().Ellipsis("…").Tooltip(model)
	})
}

func lgGraphDependencies(c *ui.Context, p *theme.Palette, g *lgGraphEditor, n api.LegionGraphNode, opts []selOpt, commander bool) {
	ui.Column(c.Key("dependencies")).FillWidth().Gap(sgTextY).Children(func() {
		sLabel(c, p, i18n.T("legion.graph.dependencies", "Dependencies"))
		switch {
		case commander:
			sDesc(c, p, i18n.T("legion.graph.commanderHint", "The commander starts at the root."), 0)
		case len(opts) == 1:
			sDesc(c, p, i18n.T("legion.graph.onlyNode", "Add another node to set a dependency."), 0)
		default:
			sDesc(c, p, i18n.T("legion.graph.waitAll", "Wait for all selected nodes to pass review."), 0)
		}
		incoming := make(map[string]bool)
		for _, e := range g.graph.Edges {
			if e.To == n.ID {
				incoming[e.From] = true
			}
		}
		for i, o := range opts {
			if o.value == n.ID {
				continue
			}
			on := incoming[o.value]
			if commander && !on {
				continue
			}
			row := ui.ButtonBase(c.Key(o.value)).FillWidth().MinHeight(26).Justify(ui.Start).AlignItems(ui.Center).Gap(sgCheckX).Radius(radiusMd).Label(o.label)
			if row.Hovered() {
				row.Background(p.Foreground.Alpha(.04))
				w, _ := c.MeasureText(0, ui.Span{Text: o.label, Size: textSm})
				if w > row.Bounds().W-sgCheckBox-sgCheckX || strings.Contains(o.label, "…") {
					row.Tooltip(g.graph.Nodes[i].Title)
				}
			}
			row.Transition(colorFade(hoverDuration)).Children(func() {
				sCheckMark(c, p, on, row.Pressed())
				ui.Text(c, o.label).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			if row.Clicked() {
				if on {
					g.disconnect(o.value, n.ID)
				} else {
					g.connect(o.value, n.ID)
				}
			}
		}
	})
}
