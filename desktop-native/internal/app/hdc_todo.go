package app

// Global collapsible todo list bar pinned above the Herdr chat composer.
// Backed by the session's latest todo state (TodoWrite, update_plan,
// update_steps, omp todo) so tasks remain reachable regardless of scroll
// position or page boundaries.

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdcTodoStats summarizes a todo list for the collapsed header bar.
type hdcTodoStats struct {
	done    int
	total   int
	all     bool
	current *herdr.TodoItem
	sig     string
}

func hdcTodoAnalyze(todos []herdr.TodoItem) hdcTodoStats {
	st := hdcTodoStats{total: len(todos), sig: herdr.TodosSignature(todos)}
	var firstPending *herdr.TodoItem
	for i := range todos {
		switch todos[i].Status {
		case "completed":
			st.done++
		case "in_progress":
			if st.current == nil {
				st.current = &todos[i]
			}
		default:
			if firstPending == nil {
				firstPending = &todos[i]
			}
		}
	}
	if st.current == nil {
		st.current = firstPending
	}
	st.all = st.total > 0 && st.done == st.total
	return st
}

// hdcTodoSyncState updates ps's fold/dismiss state for todos and returns
// whether the global todo bar should be visible.
func hdcTodoSyncState(ps *hdcPaneSt, stats hdcTodoStats) bool {
	if stats.total == 0 {
		ps.todoSeen = false
		ps.todoAll = false
		ps.todoOpen = false
		ps.todoDismissedSig = ""
		return false
	}
	if ps.todoDismissedSig != "" && ps.todoDismissedSig != stats.sig {
		ps.todoDismissedSig = ""
	}
	if !ps.todoSeen {
		ps.todoSeen = true
		ps.todoAll = stats.all
		ps.todoOpen = false // start collapsed so long task lists never jump-steal viewport space
	} else if !ps.todoAll && stats.all {
		ps.todoAll = true
		ps.todoOpen = false // auto-collapse once all tasks finish; user can re-expand anytime
	} else {
		ps.todoAll = stats.all
	}
	return ps.todoDismissedSig != stats.sig
}

func (a *App) hdcTodoBar(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, todos []herdr.TodoItem, working bool) {
	stats := hdcTodoAnalyze(todos)
	shown := hdcTodoSyncState(ps, stats)
	if shown {
		ps.todoKept = todos
	}
	drawTodos := todos
	if len(drawTodos) == 0 {
		drawTodos = ps.todoKept
	}
	drawStats := stats
	if drawStats.total == 0 && len(drawTodos) > 0 {
		drawStats = hdcTodoAnalyze(drawTodos)
	}

	wrap := ui.Column(c.Key("hdc-todo-wrap")).Shrink(0)
	if wrap.LayoutBounds().H > 0 || shown {
		wrap.Margin(0, -6.5, 0, -6.5)
	}
	wrap.Children(func() {
		hdcReveal(c, "hdc-todo", shown, func() {
			if len(drawTodos) == 0 {
				return
			}
			ui.Column(c.Key("hdc-todo-pad")).FillWidth().Padding(2, 6.5, 6.5, 6.5).Children(func() {
				a.hdcTodoCard(c, p, ps, drawTodos, drawStats, working)
			})
		})
	})
}

func (a *App) hdcTodoCard(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, todos []herdr.TodoItem, stats hdcTodoStats, working bool) {
	open := ps.todoOpen
	card := ui.Column(c.Key("hdc-todo-card")).FillWidth().Radius(12).
		Border(1, p.Border.Alpha(.7)).Background(p.Background.Alpha(.95)).
		Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, .06)).Clip()
	card.Children(func() {
		// Collapsible summary header row.
		ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Gap(4).Padding(4.875, 6.5).Children(func() {
			toggleLabel := i18n.T("herdr.todo.expand", "Expand task list")
			if open {
				toggleLabel = i18n.T("herdr.todo.collapse", "Collapse task list")
			}
			b := ui.ButtonBase(c.Key("toggle")).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(7.5).
				Padding(3.25, 6.5).Radius(8).Label(toggleLabel).Tooltip(toggleLabel)
			bg := rowHover(p).Alpha(0)
			if b.Hovered() {
				bg = rowHover(p)
			}
			b.Background(bg).Transition(colorFade(hoverDuration))
			b.Children(func() {
				switch {
				case stats.all:
					ui.Icon(c, hdciCircleCheck).Size(13, 13).TextColor(msgGreen(p)).Shrink(0)
				case !open && working && stats.current != nil && stats.current.Status == "in_progress":
					hdcSpin(c, 13, p.Primary)
				default:
					ui.Icon(c, hdciListChecks).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
				}

				summary := i18n.T("herdr.todo.title", "Tasks")
				fg := p.Foreground
				fw := 500
				switch {
				case stats.all:
					summary = i18n.T("herdr.todo.allDone", "All tasks completed")
					fg = p.MutedForeground
					fw = 400
				case !open && stats.current != nil:
					summary = stats.current.Content
					if working && stats.current.Status == "in_progress" && stats.current.ActiveForm != "" {
						summary = stats.current.ActiveForm
					}
					if stats.current.Status != "in_progress" {
						fw = 400
					}
				}
				ui.Text(c.Key("summary"), summary).FontSize(12.5).FontWeight(fw).LineHeight(1.35).
					TextColor(fg).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start)

				// Compact tabular progress pill: completed/total.
				pillBg := p.Muted.Alpha(.75)
				pillFg := p.MutedForeground
				if stats.all {
					pillBg = msgGreen(p).Alpha(.14)
					pillFg = msgGreen(p)
				}
				ui.Row(c.Key("count")).Shrink(0).AlignItems(ui.Center).Padding(1.5, 6.5).Radius(9999).Background(pillBg).Children(func() {
					ui.Text(c, strconv.Itoa(stats.done)+"/"+strconv.Itoa(stats.total)).
						FontSize(11).FontWeight(500).FontFeatures("tnum").TextColor(pillFg).SingleLine()
				})

				chev := ui.Icon(c.Key("chev"), hdciChevronDown).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
				mcChevron(c, chev, open)
			})
			if b.Clicked() {
				ps.todoOpen = !ps.todoOpen
			}

			hideLabel := i18n.T("herdr.todo.hide", "Hide task list")
			hb := ui.ButtonBase(c.Key("hide")).Size(22, 22).Shrink(0).Radius(6).
				Justify(ui.Center).AlignItems(ui.Center).Label(hideLabel).Tooltip(hideLabel)
			hbg, hfg := rowHover(p).Alpha(0), p.MutedForeground.Alpha(.7)
			if hb.Hovered() {
				hbg, hfg = rowHover(p), p.Foreground
			}
			hb.Background(hbg).Transition(colorFade(hoverDuration)).Children(func() {
				ui.Icon(c, hdciX).Size(11.5, 11.5).TextColor(hfg)
			})
			if hb.Clicked() {
				ps.todoDismissedSig = stats.sig
				ps.todoOpen = false
			}
		})

		// Expanded scrollable checklist.
		hdcReveal(c, "hdc-todo-body", open, func() {
			ui.Column(c.Key("body")).FillWidth().Children(func() {
				ui.Box(c.Key("div")).FillWidth().Height(1).Background(p.Border.Alpha(.55))
				ui.Scroll(c.Key("list")).FillWidth().MaxHeight(220).Children(func() {
					ui.Column(c.Key("rows")).FillWidth().Padding(5, 7, 7, 7).Gap(2.5).Children(func() {
						for i, td := range todos {
							row := ui.Row(c.Key(i)).FillWidth().AlignItems(ui.Start).Gap(7.5).Padding(3.5, 5.5).Radius(radiusSm)
							if td.Status == "in_progress" {
								row.Background(p.Foreground.Alpha(.045))
							}
							row.Children(func() {
								ui.Box(c.Key("ic")).Margin(2, 0, 0, 0).Shrink(0).Children(func() {
									switch td.Status {
									case "completed":
										ui.Icon(c, hdciCircleCheck).Size(12.5, 12.5).TextColor(msgGreen(p))
									case "in_progress":
										if working {
											hdcSpin(c, 12.5, p.Primary)
										} else {
											ui.Icon(c, hdciCircleDot).Size(12.5, 12.5).TextColor(p.Primary)
										}
									default:
										ui.Icon(c, hdciCircle).Size(12.5, 12.5).TextColor(p.MutedForeground.Alpha(.55))
									}
								})
								text := td.Content
								fg := p.Foreground.Alpha(.88)
								fw := 400
								if td.Status == "in_progress" {
									fg = p.Foreground
									fw = 500
									if working && td.ActiveForm != "" {
										text = td.ActiveForm
									}
								} else if td.Status == "completed" {
									fg = p.MutedForeground
								}
								tx := ui.Text(c.Key("tx"), text).FontSize(12.5).FontWeight(fw).LineHeight(1.4).
									TextColor(fg).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start)
								if td.Status == "completed" {
									tx.Strikethrough()
								}
							})
						}
					})
				})
			})
		})
	})
}
