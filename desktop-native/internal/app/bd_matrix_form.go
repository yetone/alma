package app

import (
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (st *bdState) newTask(q int) {
	if !st.matrixView() || st.planForm.busy {
		return
	}
	if st.collabView() || st.todayView() {
		q = 3 // 工作流和 Today 卡片不隐含优先级。
	}
	plan := st.filters.newPlan(q, time.Now().Format(time.DateOnly))
	st.planForm = bdForm{plan: bdEditPlan(plan), manual: st.todayView()}
	delete(szPaDates, &st.planForm.plan.Date)
	st.planOpen = true
}

func bdPlanFields(c *ui.Context, p *theme.Palette, f *bdPlanForm) {
	ui.Column(c.Key("plan")).Gap(10).FillWidth().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
			for i, item := range []struct {
				label string
				on    *bool
			}{{bdImportant(), &f.Important}, {bdUrgent(), &f.Urgent}} {
				icon := bdIAlert
				if i == 1 {
					icon = bdIUrgent
				}
				if *item.on {
					icon = bdICheck
				}
				b := mgBtn(c.Key(item.label), p, btnOpt{V: btnOutlineSm, Icon: icon, Label: item.label})
				if *item.on {
					b.Background(bdBlue(p).Alpha(.13)).Border(1, bdBlue(p).Alpha(.45))
				}
				if b.Clicked() {
					*item.on = !*item.on
				}
			}
			ui.Text(c, bdQuadrantName(f.quadrant())).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").TextColor(p.SecondaryFg).FontSize(11)
		})
		field := func(title string, fn func()) {
			ui.Column(c.Key(title)).Basis(0).Grow(1).MinWidth(0).Gap(5).Children(func() { bdFieldLabel(c, p, title); fn() })
		}
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			field(i18n.T("board.matrix.date", "Planned date"), func() { szPaDateInput(c, p, &f.Date) })
			field(i18n.T("board.matrix.minutes", "Estimate (min)"), func() { g3Input(c.Key("minutes"), p, &f.minutes, "0").FillWidth() })
		})
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			field(i18n.T("board.matrix.project", "Project"), func() { g3Input(c.Key("project"), p, &f.Project, "Inbox").FillWidth() })
			field(i18n.T("board.matrix.tags", "Tags"), func() {
				g3Input(c.Key("tags"), p, &f.Tags, i18n.T("board.matrix.tagHint", "Separate with commas")).FillWidth()
			})
		})
		if msg := f.validate(); msg != "" {
			g4Xs(c, msg, p.Destructive)
		}
	})
}

func (a *App) bdNewTaskDialog(c *ui.Context, p *theme.Palette) {
	st := a.bdSt()
	f := &st.planForm
	close := func() {
		if !f.busy {
			st.planOpen = false
		}
	}
	valid := func() bool {
		return st.matrixView() && strings.TrimSpace(f.name) != "" && f.plan.validate() == "" && !f.busy
	}
	submit := func() {
		if !valid() {
			return
		}
		f.busy, f.err = true, ""
		board := st.boardID
		body := map[string]any{"title": strings.TrimSpace(f.name), "body": f.body, "manual": f.manual, "plan": f.plan.bdPlan}
		if !f.manual {
			f.putAgent(body)
		}
		a.bdMutateOf(st, http.MethodPost, bdPath(board, "cards"), body, func(cd *bdCard, _ string, err error) {
			f.busy = false
			if st.boardID != board {
				return
			}
			if err != nil {
				f.err = err.Error()
				return
			}
			if cd != nil && !st.filters.match(cd, time.Now().Format(time.DateOnly), false) {
				st.filters = bdFilters{}
			}
			close()
		})
	}
	label := i18n.T("board.matrix.add", "Add task")
	bdDialog(c, p, "bd-plan-new", &st.planPres, st.planOpen, close, 480, func() {
		form := ui.Column(c.Key("fields")).Gap(12).Padding(18, 20, 6, 20)
		form.Children(func() {
			ui.Text(c, label).FontSize(15).FontWeight(600).TextColor(p.Foreground)
			in := g3Input(c.Key("title"), p, &f.name, i18n.T("board.cardTitle", "Title"))
			if g3Mounted(form) {
				in.Focus()
			}
			if in.Submitted() {
				submit()
			}
			ui.Column(c.Key("task-type")).Gap(5).Children(func() {
				bdFieldLabel(c, p, i18n.T("board.taskType", "Task type"))
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, item := range []struct {
						label  string
						manual bool
					}{
						{i18n.T("board.delegate", "Delegate to agent"), false},
						{i18n.T("board.personal", "Personal note"), true},
					} {
						on := f.manual == item.manual
						b := mgBtn(c.Key("type:"+item.label), p, btnOpt{V: btnOutlineSm, Label: item.label})
						if on {
							b.Background(bdBlue(p).Alpha(.13)).Border(1, bdBlue(p).Alpha(.45))
						}
						if b.Clicked() {
							f.manual = item.manual
						}
					}
				})
			})
			if f.manual {
				g4Xs(c, i18n.T("board.matrix.manual", "This task won't run automatically."), p.SecondaryFg)
			} else {
				if board := st.board(); board != nil && board.Parallel > 0 {
					g4Xs(c, i18n.T("board.matrix.autoHint", "Auto-run is on. This task may start as soon as you add it."), p.Foreground)
				} else {
					g4Xs(c, i18n.T("board.matrix.agentHint", "Start the agent from the board when you're ready."), p.SecondaryFg)
				}
				a.bdAgentFields(c, p, "bd-plan", f)
			}
			g3Textarea(c.Key("notes"), p, &f.body, i18n.T("board.cardBody", "Details"), 4)
			bdPlanFields(c, p, &f.plan)
			if f.err != "" {
				g4Xs(c, f.err, p.Destructive)
			}
		})
		g4DlgFooter(c, func() {
			ui.Box(c).Grow(1)
			if g4Btn(c.Key("cancel"), p, g4B{v: g4Ghost, label: i18n.T("common.cancel", "Cancel"), disabled: f.busy}).Clicked() {
				close()
			}
			if g4Btn(c.Key("add"), p, g4B{v: g4Primary, label: label, spin: f.busy, disabled: !valid()}).Clicked() {
				submit()
			}
		})
	})
}
