package app

import (
	"net/http"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const bdTodayMaxRows = 7

// 只显示当前看板中明确安排在本地今天的个人记录。
func (st *bdState) bdTodayCards(today string) []*bdCard {
	if st.boardID == "" || st.cardsFor != st.boardID {
		return nil
	}
	out := make([]*bdCard, 0)
	for i := range st.cards {
		cd := &st.cards[i]
		if cd.BoardID == st.boardID && cd.Manual && cd.Column != "done" && cd.Plan.Date == today {
			out = append(out, cd)
		}
	}
	return out
}

func (a *App) bdTodayPanel(c *ui.Context, p *theme.Palette, st *bdState, today string) {
	expanded := st.todayExpanded == today
	cards := st.bdTodayCards(today)
	shown := cards
	if !expanded && len(shown) > bdTodayMaxRows {
		shown = shown[:bdTodayMaxRows]
	}

	ui.Scroll(c.Key("bd-today-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		panel := ui.Column(c.Key("bd-today-panel")).FillWidth().MaxWidth(640).AlignSelf(ui.Center).
			Padding(22, 14, 28, 14)
		panel.Children(func() {
			card := ui.Column(c.Key("bd-today-card")).FillWidth().Radius(20).Clip().Background(p.Card).Border(1, p.Border)
			card.Children(func() {
				ui.Row(c.Key("bd-today-heading")).Height(64).Shrink(0).Padding(0, 16).AlignItems(ui.Center).Gap(11).Children(func() {
					ui.Box(c.Key("bd-today-heading-icon")).Size(30, 30).Radius(15).Background(ui.Hex("#a64bc4")).Center().Children(func() {
						ui.Icon(c, bdICheck).Size(17, 17).TextColor(ui.Hex("#302438"))
					})
					ui.Text(c, bdToday()).FontSize(25).FontWeight(700).TextColor(p.Foreground).NoWrap()
					ui.Box(c).Grow(1)
					g := ghostIcon{w: 28, radius: 7, icon: 16, fg: p.SecondaryFg, hoverFg: p.Foreground}
					if g.build(c.Key("bd-today-add"), p, bdIPlus, i18n.T("board.matrix.add", "Add task")).Clicked() {
						st.newTask(3)
					}
				})
				ui.Box(c.Key("bd-today-rule")).FillWidth().Height(1).Shrink(0).Background(p.Border)
				if len(shown) == 0 {
					ui.Column(c.Key("bd-today-empty")).FillWidth().Padding(34, 20).AlignItems(ui.Center).Gap(10).Children(func() {
						ui.Icon(c, bdICheck).Size(20, 20).TextColor(p.MutedForeground)
						ui.Text(c, i18n.T("board.matrix.todayEmpty", "No personal tasks for today")).FontSize(13).TextColor(p.SecondaryFg)
					})
				}
				for _, cd := range shown {
					a.bdTodayRow(c, p, st, cd)
				}
				if hidden := len(cards) - len(shown); hidden > 0 || expanded && len(cards) > bdTodayMaxRows {
					label := i18n.T("board.matrix.showLess", "Show less")
					if !expanded {
						label = i18n.T("board.matrix.more", "+{{count}} more", "count", hidden)
					}
					more := ui.ButtonBase(c.Key("bd-today-more")).Height(47).FillWidth().Padding(0, 20).AlignItems(ui.Center).Label(label)
					more.Children(func() {
						ui.Text(c, label).FontSize(16).FontWeight(500).TextColor(p.SecondaryFg).NoWrap()
					})
					if more.Clicked() {
						if expanded {
							st.todayExpanded = ""
						} else {
							st.todayExpanded = today
						}
					}
				}
			})
		})
	})
}

func (a *App) bdTodayRow(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard) {
	row := ui.Row(c.Key("bd-today-row:"+cd.ID)).Height(54).FillWidth().Shrink(0).Gap(9).Padding(0, 18).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Children(func() {
		complete := ui.ButtonBase(c.Key("complete:"+cd.ID)).Size(27, 38).Center().Shrink(0).Label(i18n.T("board.matrix.complete", "Complete") + " · " + cd.Title)
		complete.Children(func() {
			ui.Box(c).Size(20, 20).Radius(10).Border(2, p.MutedForeground).Center()
		})
		if complete.Clicked() {
			a.bdMutateOf(st, http.MethodPatch, bdPath("cards", cd.ID), map[string]any{"column": "done"}, a.bdPlanResult)
		}

		ui.Box(c.Key("dot:"+cd.ID)).Size(9, 9).Radius(4.5).Shrink(0).Background(bdTodayCardColor(cd))
		main := ui.ButtonBase(c.Key("main:" + cd.ID)).Grow(1).Basis(0).MinWidth(0).FillHeight().AlignItems(ui.Center).Label(cd.Title)
		main.Children(func() {
			ui.Text(c, cd.Title).FontSize(15).FontWeight(500).TextColor(p.Foreground).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
		})
		if main.Clicked() {
			a.bdOpenCard(cd.ID)
		}
	})
}

var bdTodayCardColors = [...]ui.Color{
	ui.Hex("#90b9a7"),
	ui.Hex("#31b7ee"),
	ui.Hex("#9ccd64"),
	ui.Hex("#606ac4"),
	ui.Hex("#2f9faa"),
}

func bdTodayCardColor(cd *bdCard) ui.Color {
	key := strings.TrimSpace(cd.Plan.Project)
	if key == "" {
		key = cd.ID
	}
	index := 0
	for _, b := range []byte(key) {
		index = (index*31 + int(b)) % len(bdTodayCardColors)
	}
	return bdTodayCardColors[index]
}
