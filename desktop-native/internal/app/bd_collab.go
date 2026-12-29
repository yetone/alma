package app

import (
	"net/http"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 协作矩阵行保留在窄窗口中也能直接操作的入口。
func (a *App) bdCollabRow(c *ui.Context, p *theme.Palette, st *bdState, cd *bdCard) {
	row := ui.Row(c.Key("collab:"+cd.ID)).Height(54).FillWidth().Shrink(0).Gap(8).Padding(0, 5).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Children(func() {
		if cd.NeedsYou {
			ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(hdsOrange500)
		} else if _, status, ok := bdStatus(cd); ok {
			bdStatusMark(c, p, status, "collab:"+cd.ID)
		} else {
			ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(bdCollabAgentColor(bdCollabAgent(cd)))
		}
		main := ui.ButtonBase(c.Key("main:" + cd.ID)).Grow(1).Basis(0).MinWidth(0).FillHeight().Column().AlignItems(ui.Stretch).Justify(ui.Center).Gap(2).Label(cd.Title)
		main.Children(func() {
			ui.Text(c, cd.Title).FontSize(13).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…")
			label := bdColumnTitle(cd.Column)
			if status, _, ok := bdStatus(cd); ok {
				label = status
			} else if cd.Manual {
				label = i18n.T("board.personal", "Personal")
			}
			ui.Text(c, label).FontSize(10.5).TextColor(p.SecondaryFg).SingleLine().Ellipsis("…")
		})
		if main.Clicked() {
			a.bdOpenCard(cd.ID)
		}
		g := ghostIcon{w: 26, radius: 6, icon: 14, fg: p.SecondaryFg, hoverFg: p.Foreground}
		if cd.Column == "todo" {
			label := i18n.T("board.start", "Start")
			if cd.Manual {
				label = i18n.T("board.matrix.delegate", "Run with agent")
			}
			if g.build(c.Key("start:"+cd.ID), p, bdIPlay, label).Clicked() {
				if cd.Manual {
					a.bdRunCard(st, cd.ID)
				} else {
					a.bdStartTask(st, cd)
				}
			}
		}
		if chat := bdDockChat(cd); chat != "" {
			if g.build(c.Key("chat:"+cd.ID), p, bdIChat, i18n.T("board.openChat", "Open chat")).Clicked() {
				a.hdsOpenPane(st.host, chat)
			}
		}
		if cd.Column == "review" && g.build(c.Key("accept:"+cd.ID), p, bdICheck, i18n.T("board.accept", "Accept")).Clicked() {
			a.bdMutateOf(st, http.MethodPatch, bdPath("cards", cd.ID), map[string]any{"column": "done"}, a.bdPlanResult)
		}
	})
	ui.Box(c.Key("rule:" + cd.ID)).Height(1).FillWidth().Shrink(0).Background(p.Border.Alpha(.7))
}

func bdCollabAgent(cd *bdCard) string {
	if s := strings.TrimSpace(cd.Agent); s != "" {
		return s
	}
	if cd.Chat != nil {
		if s := strings.TrimSpace(cd.Chat.Agent); s != "" {
			return s
		}
	}
	return "self"
}

func bdCollabAgentColor(owner string) ui.Color {
	switch strings.ToLower(owner) {
	case "self":
		return ui.Hex("#9e4bc1")
	case "claude":
		return ui.Hex("#a8d9c0")
	case "codex":
		return ui.Hex("#2da6e8")
	case "pi":
		return ui.Hex("#9bcf62")
	default:
		return ui.Hex("#5f75cf")
	}
}
