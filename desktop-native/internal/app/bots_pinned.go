package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	sbPinnedBotsUIKey = "pinnedBots"
	sbBotTileW        = 60
)

func (a *App) sbPinnedBotIDs() []string {
	r := a.rcRoot()
	if r == nil || r.settingsTree == nil {
		return nil
	}
	u, _ := r.settingsTree["ui"].(map[string]any)
	if u == nil {
		return nil
	}
	raw, ok := u[sbPinnedBotsUIKey]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, id := range list {
			add(id)
		}
	case []any:
		for _, item := range list {
			if id, ok := item.(string); ok {
				add(id)
			}
		}
	}
	return out
}

func (a *App) sbBotPinned(id string) bool {
	if id == "" {
		return false
	}
	for i := range a.bots.bots {
		if a.bots.bots[i].ID == id && a.bots.bots[i].IsDefault {
			return false
		}
	}
	return slices.Contains(a.sbPinnedBotIDs(), id)
}

func (a *App) sbBotSetPinned(id string, pinned bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if pinned {
		for i := range a.bots.bots {
			if a.bots.bots[i].ID == id && a.bots.bots[i].IsDefault {
				return
			}
		}
	}
	cur := a.sbPinnedBotIDs()
	if pinned && slices.Contains(cur, id) {
		return
	}
	next := make([]string, 0, len(cur)+1)
	for _, existing := range cur {
		if existing == id {
			continue
		}
		next = append(next, existing)
	}
	if pinned {
		next = append(next, id)
	}
	r := a.rcRoot()
	if r == nil {
		return
	}
	r.sbSaveUI(map[string]any{sbPinnedBotsUIKey: next})
	a.sbTouch()
}

func (a *App) sbPrunePinnedBot(id string) {
	if a.sbBotPinned(id) {
		a.sbBotSetPinned(id, false)
	}
}

func (a *App) sbPinnedBotsListed() []api.BotProfile {
	if !a.persCardShown() {
		return nil
	}
	ids := a.sbPinnedBotIDs()
	if len(ids) == 0 || len(a.bots.bots) == 0 {
		return nil
	}
	byID := make(map[string]api.BotProfile, len(a.bots.bots))
	for _, b := range a.bots.bots {
		if b.Enabled && !b.IsDefault {
			byID[b.ID] = b
		}
	}
	out := make([]api.BotProfile, 0, len(ids))
	for _, id := range ids {
		if b, ok := byID[id]; ok {
			out = append(out, b)
		}
	}
	return out
}

func (a *App) sbUnpinnedBotsListed() []api.BotProfile {
	all := a.sbBotsListed()
	if !a.persCardShown() {
		return all
	}
	pinned := a.sbPinnedBotIDs()
	if len(pinned) == 0 {
		return all
	}
	pinnedSet := make(map[string]bool, len(pinned))
	for _, id := range pinned {
		pinnedSet[id] = true
	}
	out := make([]api.BotProfile, 0, len(all))
	for _, b := range all {
		if !b.IsDefault && pinnedSet[b.ID] {
			continue
		}
		out = append(out, b)
	}
	return out
}

func (a *App) sbBotAvatarTile(c *ui.Context, p *theme.Palette, bot api.BotProfile, pinned bool, size float32, dragList []api.BotProfile) {
	dmID := ""
	if bot.DmThreadID != nil {
		dmID = *bot.DmThreadID
	}
	active := dmID != "" && a.current == dmID
	working := dmID != "" && a.sbThreadWorking(dmID)
	unread := dmID != "" && a.threadUnread(dmID) && !active
	still := c.Preferences().ReduceMotion
	slot := "sb-tile"
	if pinned {
		slot = "sb-pin"
	}
	accent := botAccentColor(bot.Color, ui.Hex(botAvatarDefaultColor))
	bgAlpha := float32(0.16)
	if p.Dark {
		bgAlpha = 0.24
	}

	cell := ui.Column(c.Key("sb-bot-cell-"+bot.ID)).Width(sbBotTileW).Shrink(0).AlignItems(ui.Center).Gap(3)
	cellHov := cell.Hovered()
	cell.Children(func() {
		tile := ui.ButtonBase(c.Key("sb-bot-"+bot.ID)).FillWidth().Radius(radiusXl).Padding(2, 1).
			AlignItems(ui.Center).Justify(ui.Center).Label(bot.Name).Tooltip(bot.Name)
		if !pinned && dragList != nil {
			a.sbBotRowDrag(c, tile, &bot, dragList)
		}
		hov := cellHov || tile.Hovered()
		ring := sbMascotRing(p, active, hov)
		if working && !still {
			ring = p.Border
		}
		tile.Children(func() {
			ui.Column(c).AlignItems(ui.Center).Gap(3).PassThrough().Children(func() {
				rb := ui.Box(c.Key("ring")).Shrink(0).Padding(sbMascotRingGap).
					ForceRadius(size/2+sbMascotRingGap+sbMascotRingWidth).
					Border(sbMascotRingWidth, ring).Transition(colorFade(rowDuration)).PassThrough().Children(func() {
					hasPic := bot.Avatar != nil && botAvatarPicture(*bot.Avatar) != ""
					if hasPic {
						ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).Children(func() {
							botAvatarLive(c.Key("av"), p, bot.Avatar, bot.Color, bot.Slug, size, a.botMoodOf(&bot), slot, true)
						})
					} else if bm := botPortraitFor(bot.Avatar, bot.Slug); bm != nil {
						ui.Box(c).Size(size, size).ForceRadius(size / 2).Clip().Shrink(0).
							Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							ui.Image(c.Key("pt"), bm).Size(size, size).Shrink(0)
						})
					} else {
						ui.Box(c).Size(size, size).ForceRadius(size/2).Clip().Shrink(0).
							Background(accent.Alpha(bgAlpha)).Border(1, accent.Alpha(0.26)).
							Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							botAvatarLive(c.Key("av"), p, bot.Avatar, bot.Color, bot.Slug, size*0.74, a.botMoodOf(&bot), slot, true)
						})
					}
				})
				if working && !still {
					arc := p.Foreground.Alpha(0.85)
					rb.DrawOver(func(pt *ui.Painter, r ui.Rect) {
						sbMascotArc(pt, r, arc)
						pt.AnimationFrameRate(mascotFPS)
					})
				}
				fg := p.MutedForeground
				weight := 400
				if active || hov {
					fg = p.Foreground
				}
				if active {
					weight = 500
				}
				ui.Text(c, bot.Name).FontSize(10.5).LineHeight(1.3).FontWeight(weight).
					TextColor(fg).MaxLines(1).Ellipsis("…").TextAlign(ui.Center).Width(sbBotTileW - 2)
			})
			if unread && !working {
				ui.Box(c).Absolute().Top(3).Right(6).Size(6.5, 6.5).Radius(3.5).
					Background(a.ux26DotColor(p, dmID)).Tooltip(a.ux26DotTip(dmID))
			}
		})
		if tile.Clicked() {
			a.openBotDM(bot.ID)
		}
		tile.ContextMenu(func(m *ui.Menu) {
			if pinned {
				if m.Item("取消置顶").Chosen() {
					a.sbBotSetPinned(bot.ID, false)
				}
			} else {
				if m.Item("置顶到顶部").Chosen() {
					a.sbBotSetPinned(bot.ID, true)
				}
			}
			m.Separator()
			if a.easytierMode {
				if m.Item("打开对话").Chosen() {
					a.openBotDM(bot.ID)
				}
				a.botChatsMenu(m, &bot)
				if m.Item("拉进群聊（新建群聊）…").Chosen() {
					a.botsNewRoomOpen("rooms", bot.ID)
				}
				if m.Item("配置机器人（Agent / 模型 / SOUL.md）…").Chosen() {
					a.botsOpenEditor(bot.ID)
				}
				if !bot.IsDefault {
					m.Separator()
					curCat := botCleanCategory(bot.Category)
					for _, cat := range a.botAllCategories() {
						label := "移至分类：" + cat
						if curCat == cat {
							label = "✓ 分类：" + cat
						}
						if m.Item(label).Chosen() && curCat != cat {
							a.botSetCategory(bot.ID, cat)
						}
					}
					editLabel := "设置分类…"
					if curCat != "" {
						editLabel = "编辑分类…"
					}
					if m.Item(editLabel).Chosen() {
						a.botsOpenCatAssign(bot)
					}
					if curCat != "" {
						if m.Item("移出分类（未分类）").Chosen() {
							a.botSetCategory(bot.ID, "")
						}
					}
					m.Separator()
					if m.Item("删除机器人…").Chosen() {
						a.bots.del.ask(bot)
					}
				}
				return
			}
			if m.Item(i18n.T("settings.bots.openDM", "Open 1:1 DM")).Chosen() {
				a.openBotDM(bot.ID)
			}
			a.botChatsMenu(m, &bot)
			if m.Item(i18n.T("settings.bots.editBotMenu", "Edit bot…")).Chosen() {
				a.botsOpenEditor(bot.ID)
			}
			if m.Item(i18n.T("bots.sidebar.newRoomWith", "New room with @{{slug}}", "slug", bot.Slug)).Chosen() {
				a.botsNewRoomOpen("bots", bot.ID)
			}
			if view, _ := a.botDMViewLabel(); m.Item(view).Chosen() {
				a.botDMSetChatView(!a.botDMChatView())
			}
			a.botsOrderMenu(m)
			if !bot.IsDefault {
				m.Separator()
				if m.Item(i18n.T("settings.bots.deleteBotMenu", "Delete bot…")).Chosen() {
					a.bots.del.ask(bot)
				}
			}
		})
		if hov && !bot.IsDefault {
			pinIcon := sbIPin
			pinColor := p.MutedForeground
			pinTip := "置顶到顶部（与 " + a.brandName() + " 同行）"
			if pinned {
				pinIcon = sbIPinFill
				pinColor = p.Primary
				pinTip = "取消置顶"
			}
			pb := ui.ButtonBase(c.Key("pin-"+bot.ID)).Absolute().Top(0).Right(1).
				Size(18, 18).Radius(9).Background(p.Sidebar).Border(1, p.Border).
				Justify(ui.Center).AlignItems(ui.Center).Label(pinTip).Tooltip(pinTip)
			if pb.Hovered() {
				pb.Background(p.Foreground.Alpha(0.08))
				pinColor = p.Foreground
				if pinned {
					pinColor = p.Primary
				}
			}
			pb.Children(func() {
				ui.Icon(c, pinIcon).Size(10, 10).TextColor(pinColor)
			})
			if pb.Clicked() {
				a.sbBotSetPinned(bot.ID, !pinned)
			}
		}
	})
}
