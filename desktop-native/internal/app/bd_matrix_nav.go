package app

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func bdImportant() string { return i18n.T("board.matrix.important", "Important") }
func bdUrgent() string    { return i18n.T("board.matrix.urgent", "Urgent") }
func (f bdFilters) summary() string {
	var labels []string
	if f.done {
		labels = append(labels, bdColumnTitle("done"))
	}
	if f.today {
		labels = append(labels, bdToday())
	}
	if f.important {
		labels = append(labels, bdImportant())
	}
	if f.urgent {
		labels = append(labels, bdUrgent())
	}
	if f.doing {
		labels = append(labels, bdColumnTitle("doing"))
	}
	for _, s := range []string{f.project, f.tag, f.query} {
		if s != "" {
			labels = append(labels, s)
		}
	}
	return strings.Join(labels, "  ·  ")
}

type bdPlanCounts struct {
	today, important, urgent, doing, done int
	projects, tags                        map[string]int
}

func (st *bdState) planCounts(today, running string) bdPlanCounts {
	counts := bdPlanCounts{projects: map[string]int{"Inbox": 0}, tags: map[string]int{}}
	if st.cardsFor != st.boardID {
		return counts
	}
	for i := range st.cards {
		cd := &st.cards[i]
		if cd.Column == "done" {
			counts.done++
			continue
		}
		if cd.Plan.Date == today {
			counts.today++
		}
		if cd.Plan.Important {
			counts.important++
		}
		if cd.Plan.Urgent {
			counts.urgent++
		}
		if cd.Column == "doing" || running == cd.ID {
			counts.doing++
		}
		counts.projects[cd.Plan.project()]++
		for _, tag := range cd.Plan.tags() {
			counts.tags[tag]++
		}
	}
	return counts
}

// 筛选放在看板内，左侧仍能直接切换 Agent 和工作区。
func (a *App) bdMatrixFilters(c *ui.Context, p *theme.Palette, st *bdState, today, running string, width float32) {
	f := &st.filters
	ui.Row(c.Key("bd-filters")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(7).Padding(0, 14, 10, 14).Children(func() {
		g3Input(c.Key("search"), p, &f.query, i18n.T("common.search", "Search")).Grow(1).Basis(0).MinWidth(0).MaxWidth(260)
		if width >= 640 {
			fg := p.SecondaryFg
			if f.today {
				fg = p.Primary
			}
			if g4Btn(c.Key("today"), p, g4B{v: g4Ghost, sm: true, label: bdToday(), icon: bdIDate, fg: fg}).Clicked() {
				f.today = !f.today
			}
		}
		label := i18n.T("board.matrix.filters", "Filters")
		filter := g4Btn(c.Key("filters"), p, g4B{v: g4Outline, sm: true, label: label, icon: bdIChevron})
		filter.Menu(func(m *ui.Menu) {
			counts := st.planCounts(today, running)
			toggle := func(name string, count int, on *bool) {
				if m.Item(name + "  ·  " + strconv.Itoa(count)).Checked(*on).Chosen() {
					*on = !*on
					f.done = false
				}
			}
			toggle(bdToday(), counts.today, &f.today)
			toggle(bdImportant(), counts.important, &f.important)
			toggle(bdUrgent(), counts.urgent, &f.urgent)
			toggle(bdColumnTitle("doing"), counts.doing, &f.doing)
			byName := func(title string, names map[string]int, selected *string) {
				if len(names) == 0 {
					return
				}
				m.Submenu(title, func(sub *ui.Menu) {
					for _, name := range slices.Sorted(maps.Keys(names)) {
						if sub.Item(name).Checked(*selected == name).Chosen() {
							if *selected == name {
								*selected = ""
							} else {
								*selected = name
							}
							f.done = false
						}
					}
				})
			}
			byName(i18n.T("board.matrix.projects", "Projects"), counts.projects, &f.project)
			byName(i18n.T("board.matrix.tags", "Tags"), counts.tags, &f.tag)
		})
		ui.Box(c).Grow(1)
		v := g4Outline
		if f.done {
			v = g4Primary
		}
		if g4Btn(c.Key("completed"), p, g4B{v: v, sm: true, icon: bdICheck, label: bdColumnTitle("done")}).Clicked() {
			*f = bdFilters{done: !f.done}
		}
	})
}
