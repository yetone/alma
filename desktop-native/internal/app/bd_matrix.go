package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	bdIGrid   = lucide(`<rect x="3" y="3" width="18" height="18" rx="3"/><path d="M3 12h18M12 3v18"/>`)
	bdIDate   = lucide(`<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10h18M8 3v4m8-4v4M8 15h3"/>`)
	bdIUrgent = lucide(`<path d="M12 4v16M5 8l14 8M5 16l14-8"/>`)
)

func bdBlue(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#338ced")
	}
	return ui.Hex("#257de0")
}

func bdMatrixTitle() string { return i18n.T("board.matrix.priorityView", "Priority matrix") }
func bdCollabTitle() string { return i18n.T("board.matrix.collabView", "Collaboration matrix") }
func bdTodayTitle() string  { return i18n.T("board.matrix.todayView", "Today") }
func bdToday() string       { return i18n.T("board.matrix.today", "Today") }

func bdQuadrantName(q int) string {
	switch q {
	case 0:
		return i18n.T("board.matrix.both", "Urgent and important")
	case 1:
		return i18n.T("board.matrix.onlyImportant", "Important, not urgent")
	case 2:
		return i18n.T("board.matrix.onlyUrgent", "Urgent, not important")
	default:
		return i18n.T("board.matrix.neither", "Neither urgent nor important")
	}
}

func bdCollabQuadrantName(q int) string {
	switch q {
	case 0:
		return i18n.T("board.matrix.ready", "Ready to assign")
	case 1:
		return i18n.T("board.matrix.working", "Agent working")
	case 2:
		return i18n.T("board.matrix.needsYou", "Needs your input")
	default:
		return i18n.T("board.matrix.review", "Ready for review")
	}
}

func (a *App) bdViewButton(c *ui.Context, p *theme.Palette, st *bdState, w float32) {
	icon, label := bdIKanban, i18n.T("board.title", "Boards")
	switch {
	case st.collabView():
		icon, label = bdIBot, bdCollabTitle()
	case st.priorityView():
		icon, label = bdIGrid, bdMatrixTitle()
	case st.todayView():
		icon, label = bdICheck, bdTodayTitle()
	}
	b := ui.ButtonBase(c.Key("bd-view")).Height(28).AlignItems(ui.Center).Gap(6).Padding(0, 7).Radius(6).Label(label)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	z6Title(c, p, b, i18n.T("board.matrix.views", "Views")).Children(func() {
		ui.Icon(c, icon).Size(15, 15).TextColor(p.Foreground)
		if w >= 610 {
			ui.Text(c, label).FontWeight(600).FontSize(14).TextColor(p.Foreground).NoWrap()
		}
		ui.Icon(c, bdIChevron).Size(11, 11).TextColor(p.MutedForeground)
	})
	b.Menu(func(m *ui.Menu) {
		if m.Item(bdCollabTitle()).Checked(st.collabView()).Chosen() {
			st.setView(bdViewCollab)
		}
		if m.Item(bdMatrixTitle()).Checked(st.priorityView()).Chosen() {
			st.setView(bdViewPriority)
		}
		if m.Item(bdTodayTitle()).Checked(st.todayView()).Chosen() {
			st.setView(bdViewToday)
		}
		if m.Item(i18n.T("board.title", "Boards")).Checked(!st.matrixView()).Chosen() {
			st.setView(bdViewBoard)
		}
	})
}

func (a *App) bdTimerHeader(c *ui.Context, p *theme.Palette, st *bdState, w float32) {
	t := a.bdClock()
	if t.Key == "" {
		return
	}
	cd := a.bdTimerCard(st)
	running := t.running(t.Key)
	elapsed := t.elapsed(t.Key, time.Now())
	if running {
		c.After(time.Second - elapsed%time.Second + time.Millisecond)
	}
	fg, edge := p.SecondaryFg, p.Border
	if running {
		fg, edge = p.Foreground, bdBlue(p)
	}
	ui.Row(c.Key("bd-timer")).Height(29).MinWidth(0).Shrink(1).Padding(0, 0, 0, 9).Gap(8).Radius(15).AlignItems(ui.Center).Border(1, edge).Children(func() {
		if cd != nil && w > 680 {
			title := ui.ButtonBase(c.Key("task")).MaxWidth(min(220, w*.22)).MinWidth(0).Shrink(1).Label(cd.Title)
			title.Children(func() {
				ui.Text(c, cd.Title).FontSize(12).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			})
			if title.Clicked() {
				a.bdOpenCard(cd.ID)
			}
		}
		ui.Text(c, bdTimeText(elapsed)).FontSize(12).FontWeight(600).TextColor(fg).NoWrap().Shrink(0)
		if bdTimerButton(c, p, running, true) {
			a.bdToggleTimer(t.Key)
		}
	})
}

func bdTimerButton(c *ui.Context, p *theme.Palette, running, large bool) bool {
	icon, tip := bdIPlay, i18n.T("board.matrix.start", "Start timer")
	if running {
		icon, tip = apIPause, i18n.T("board.matrix.pause", "Pause timer")
	}
	size := float32(24)
	if large {
		size = 29
	}
	b := ui.ButtonBase(c.Key("timer")).Size(size, size).Shrink(0).Center().Radius(size / 2).Label(tip)
	fg := p.SecondaryFg
	if large {
		b.Background(bdBlue(p))
		fg = ui.Hex("#ffffff")
	} else if b.Hovered() || running {
		b.Background(bdBlue(p).Alpha(.14))
		fg = bdBlue(p)
	}
	z6Title(c, p, b, tip).Children(func() { ui.Icon(c, icon).Size(13, 13).TextColor(fg) })
	return b.Clicked()
}

func (a *App) bdMatrix(c *ui.Context, p *theme.Palette, width float32) {
	st := a.bdSt()
	if !st.planOpen && !c.TextFocused() && !a.pal.open && !st.newBoard && !st.settings && !st.switcher && st.detail == "" && !st.delCard && !st.delBoard && c.Shortcut(0, ui.KeyN) {
		st.newTask(3)
	}
	now := time.Now()
	today := now.Format(time.DateOnly)
	c.After(time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).Sub(now))
	running := a.bdRunningID(st)
	if st.todayView() {
		a.bdTodayPanel(c, p, st, today)
		return
	}
	a.bdMatrixFilters(c, p, st, today, running, width)
	if st.filters != (bdFilters{}) {
		ui.Row(c.Key("bd-active-filter")).AlignItems(ui.Center).Padding(0, 14, 6, 14).Gap(8).Children(func() {
			ui.Text(c, st.filters.summary()).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12).TextColor(p.SecondaryFg)
			if g4Btn(c.Key("clear"), p, g4B{v: g4Ghost, sm: true, label: i18n.T("board.matrix.clear", "Clear filters")}).Clicked() {
				st.filters = bdFilters{}
			}
		})
	}
	groups := st.quadrants(today, running)
	if st.filters.done {
		ui.Scroll(c.Key("bd-completed")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 14, 14, 14).Children(func() {
				for _, group := range groups {
					for _, cd := range group.cards {
						a.bdTaskRow(c, p, st, cd, today)
					}
				}
			})
		})
		return
	}
	// 宽窗口平分四格，窄窗口逐格纵向滚动，任务行仍可读。
	const gap = 13
	if width > 0 && width < 640 {
		ui.Scroll(c.Key("bd-stacked")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 10, 14, 10).Gap(gap).Children(func() {
				for q, g := range groups {
					a.bdCell(c, p, st, q, g, today, true)
				}
			})
		})
		return
	}
	ui.Column(c.Key("bd-grid")).Grow(1).MinHeight(0).Padding(0, 14, 14, 14).Gap(gap).Children(func() {
		for r := range 2 {
			ui.Row(c.Key(strconv.Itoa(r))).Basis(0).Grow(1).MinHeight(0).FillWidth().Gap(gap).AlignItems(ui.Stretch).Children(func() {
				for q := 2 * r; q < 2*r+2; q++ {
					a.bdCell(c, p, st, q, groups[q], today, false)
				}
			})
		}
	})
}

func (a *App) bdCell(c *ui.Context, p *theme.Palette, st *bdState, q int, group bdQuadrant, today string, stacked bool) {
	title := bdQuadrantName(q)
	if st.collabView() {
		title = bdCollabQuadrantName(q)
	}
	box := ui.Column(c.Key("bd-quadrant-"+strconv.Itoa(q))).MinWidth(0).Radius(9).Clip().Padding(0, 7, 6, 7).Background(p.Card).Border(1, p.Border).Label(title)
	if stacked {
		box.FillWidth().Shrink(0).MinHeight(92)
	} else {
		box.Basis(0).Grow(1).MinHeight(0)
	}
	// “等你处理”来自真实对话，不能靠拖入卡片制造阻塞，或意外地启动任务。
	if !st.collabView() || q != 2 {
		if _, over := ui.DragOver[bdDrag](box); over {
			box.BorderColor(bdBlue(p)).Background(bdBlue(p).Alpha(.07))
		}
		if drag, ok := ui.Drop[bdDrag](box); ok {
			if cd := st.card(drag.id); cd != nil && st.cardsFor == st.boardID {
				a.bdMatrixDrop(st, cd, q)
			}
		}
	}
	box.Children(func() {
		ui.Row(c.Key("heading")).Height(42).Shrink(0).Padding(0, 3, 0, 9).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12).FontWeight(600).TextColor(p.Foreground)
			if group.minutes > 0 {
				ui.Text(c, bdEstimate(group.minutes)).TextColor(p.SecondaryFg).FontSize(11.5).NoWrap().Shrink(0)
			}
			ui.Icon(c, bdICheck).Size(13, 13).TextColor(p.SecondaryFg).Shrink(0)
			ui.Text(c, strconv.Itoa(len(group.cards))).FontSize(11.5).TextColor(p.SecondaryFg).NoWrap().Shrink(0)
			g := ghostIcon{w: 26, radius: 6, icon: 16, fg: p.SecondaryFg, hoverFg: p.Foreground}
			if (!st.collabView() || q == 0) && g.build(c.Key("add"), p, bdIPlus, i18n.T("board.matrix.add", "Add task")+" · "+title).Clicked() {
				st.newTask(q)
			}
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
		rows := func() {
			ui.Column(c.Key("rows")).FillWidth().Children(func() {
				for _, cd := range group.cards {
					if st.collabView() {
						a.bdCollabRow(c, p, st, cd)
					} else {
						a.bdTaskRow(c, p, st, cd, today)
					}
				}
			})
		}
		if stacked {
			rows()
		} else {
			ui.Scroll(c.Key("list")).Grow(1).MinHeight(0).FillWidth().Children(rows)
		}
	})
}

func (a *App) bdMatrixDrop(st *bdState, cd *bdCard, q int) {
	if st.priorityView() {
		if cd.Plan.quadrant() != q {
			next := cd.Plan
			next.move(q)
			a.bdPatchPlan(st, cd.ID, map[string]any{"urgent": next.Urgent, "important": next.Important})
		}
		return
	}
	if !st.collabView() || q == bdCollabQuadrant(cd) || st.acting != "" {
		return
	}
	switch q {
	case 0:
		a.bdMove(cd.ID, "todo", len(st.column("todo")))
	case 1:
		if cd.Column == "review" {
			a.bdDockSendBack(st, cd.ID)
		} else if cd.Column == "todo" {
			a.bdStartTask(st, cd)
		} else if pane := bdDockChat(cd); pane != "" {
			a.hdsOpenPane(st.host, pane)
		}
	case 3:
		a.bdMove(cd.ID, "review", len(st.column("review")))
	}
}

// 对已有对话的任务沿用列移动规则，避免无意中又开一个对话。
func (a *App) bdStartTask(st *bdState, cd *bdCard) {
	if st.acting != "" {
		return
	}
	if cd.Manual && bdDockChat(cd) == "" {
		a.bdRunCard(st, cd.ID)
		return
	}
	st.acting = "start"
	a.bdMutateOf(st, http.MethodPatch, bdPath("cards", cd.ID), map[string]any{"column": "doing"}, func(card *bdCard, startErr string, err error) {
		st.acting = ""
		a.bdPlanResult(card, startErr, err)
	})
}

func (a *App) bdRunCard(st *bdState, id string) {
	if st.acting != "" {
		return
	}
	st.acting = "run"
	a.bdMutateOf(st, http.MethodPost, bdPath("cards", id, "run"), map[string]any{}, func(_ *bdCard, _ string, err error) {
		st.acting = ""
		if err != nil {
			a.pushToast(toastError, i18n.T("board.toast.startFailed", "Couldn't start the card: {{error}}", "error", err.Error()), "")
		}
	})
}

func (a *App) bdTaskRow(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard, today string) {
	key := st.timerKey(cd.ID)
	clock := a.bdClock()
	running := clock.running(key)
	done := cd.Column == "done"
	row := ui.Row(c.Key("task:"+cd.ID)).Height(47).FillWidth().Shrink(0).Gap(5).AlignItems(ui.Center).Padding(0, 5).Radius(5)
	if running {
		row.Background(bdBlue(p).Alpha(.16))
	} else if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.ContextMenu(func(m *ui.Menu) { a.bdCardMenu(m, st, cd.ID) })
	row.Children(func() {
		action := bdColumnTitle("done")
		if done {
			action = i18n.T("board.matrix.reopen", "Reopen task")
		}
		check := ui.ButtonBase(c.Key("complete")).Center().Size(24, 30).Shrink(0).Label(action + " · " + cd.Title)
		edge := p.MutedForeground
		if check.Hovered() {
			edge = bdBlue(p)
		}
		check.Children(func() {
			ui.Box(c).Size(16, 16).Radius(4).Border(1.4, edge).Center().Children(func() {
				if done || check.Hovered() {
					ui.Icon(c, bdICheck).Size(12, 12).TextColor(edge)
				}
			})
		})
		if check.Clicked() {
			column := "done"
			if done {
				column = "todo"
			}
			a.bdMutateOf(st, http.MethodPatch, bdPath("cards", cd.ID), map[string]any{"column": column}, a.bdPlanResult)
		}
		main := ui.ButtonBase(c.Key("open")).Grow(1).Basis(0).MinWidth(0).FillHeight().Column().AlignItems(ui.Stretch).Justify(ui.Center).Gap(2).Label(cd.Title)
		main.Drag(bdDrag{cd.ID})
		if main.Dragging() {
			main.Opacity(.45)
		}
		main.Children(func() {
			ui.Text(c, cd.Title).FontSize(13).LineHeight(1.3).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, bdIFolder).Size(11, 11).Shrink(0).TextColor(p.SecondaryFg)
				parts := []string{cd.Plan.project()}
				if cd.NeedsYou {
					parts = append(parts, i18n.T("board.needsYou", "Needs you"))
				} else if running {
					parts = append(parts, bdColumnTitle("doing"))
				} else if !cd.Manual || cd.Column != "todo" {
					parts = append(parts, bdColumnTitle(cd.Column))
				}
				parts = append(parts, cd.Plan.tags()...)
				if cd.Error != "" {
					ui.Icon(c, bdIAlert).Size(11, 11).TextColor(p.Destructive)
				}
				ui.Text(c, strings.Join(parts, "  ·  ")).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").FontSize(10.5).TextColor(p.SecondaryFg).TextAlign(ui.Start)

			})
		})
		if main.Clicked() {
			a.bdOpenCard(cd.ID)
		}
		if !done && bdTimerButton(c, p, running, false) {
			a.bdToggleTimer(key)
		}
		estimate := "–"
		if cd.Plan.Minutes > 0 {
			estimate = bdEstimate(cd.Plan.Minutes)
		}
		spent := clock.elapsed(key, time.Now())
		b := ui.ButtonBase(c.Key("estimate")).Column().AlignItems(ui.End).Justify(ui.Center).Padding(0, 4).MinWidth(36).Height(38).Radius(5).Shrink(0).Label(i18n.T("board.matrix.minutes", "Estimate (min)"))
		if b.Hovered() {
			b.Background(rowHover(p))
		}
		b.Children(func() {
			ui.Text(c, estimate).FontSize(12).TextColor(p.SecondaryFg).NoWrap()
			if spent > 0 {
				ui.Text(c, bdTimeText(spent)).FontSize(10).TextColor(p.SecondaryFg).NoWrap()
			}
		})
		if b.Clicked() {
			a.bdOpenCard(cd.ID)
		}
		date := cd.Plan.Date
		fg := p.SecondaryFg
		if date == today {
			date = bdToday()
		} else if date != "" {
			if date < today && !done {
				fg = p.Destructive
			}
			if strings.HasPrefix(date, today[:5]) {
				date = date[5:]
			}
		}
		cal := ui.ButtonBase(c.Key("date")).Column().Center().Height(39).MinWidth(36).Shrink(0).Radius(5).Label(i18n.T("board.matrix.date", "Planned date"))
		if cal.Hovered() {
			cal.Background(rowHover(p))
		}
		cal.Children(func() {
			ui.Icon(c, bdIDate).Size(14, 14).TextColor(fg)
			if date != "" {
				ui.Text(c, date).FontSize(10).TextColor(fg).NoWrap()
			}
		})
		if cal.Clicked() {
			a.bdOpenCard(cd.ID)
		}
	})
	ui.Box(c.Key("rule:" + cd.ID)).Height(1).FillWidth().Shrink(0).Background(p.Border.Alpha(.7))
}
