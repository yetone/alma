package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (a *App) pixOpenBotDetails(botID string) {
	if botID == "" {
		if def := a.botDefault(); def != nil {
			botID = def.ID
		} else {
			botID = "alma"
		}
	}
	a.settingsOpen = false
	a.pixUI.appsOpen = false
	a.pixUI.newBotOpen = false
	a.pixUI.accountMenuOpen = false
	a.pixUI.newMenuOpen = false
	a.pixUI.botDetailsID = botID
	if a.pixUI.botDetailsTab == "" {
		a.pixUI.botDetailsTab = "profile"
	}
	st := pageState[botsSettingsState](&a.sw, "bots")
	st.selectedBotID = botID
	st.loadedBotID = ""
	if !a.bots.loaded && !a.bots.loading {
		a.botsRefresh()
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) pixOpenNewBot() {
	a.settingsOpen = false
	a.pixUI.appsOpen = false
	a.pixUI.botDetailsID = ""
	a.pixUI.accountMenuOpen = false
	a.pixUI.newMenuOpen = false
	a.pixUI.newBotOpen = true
	a.pixUI.newBotErr = ""
	a.pixUI.newBotBusy = false
	if a.pixUI.newBotAvatar == "" {
		a.pixUI.newBotAvatar = "p:1"
	}
	if a.pixUI.newBotHarness == "" {
		a.pixUI.newBotHarness = etHarnessAlma
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) pixBotDetailsModal(c *ui.Context, p *theme.Palette) {
	botID := a.pixUI.botDetailsID
	if botID == "" {
		return
	}
	st := pageState[botsSettingsState](&a.sw, "bots")
	a.botsSettingsEnsureDefaults(st)
	if st.selectedBotID != botID {
		st.selectedBotID = botID
		st.loadedBotID = ""
	}
	a.botsSettingsSyncSelected(st)
	bot := a.botByID(botID)
	if bot == nil {
		if a.bots.loaded {
			a.pixUI.botDetailsID = ""
			return
		}
		bot = &api.BotProfile{ID: botID, Slug: botID, Name: "加载中…"}
	}
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-bd-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.22)).Label("关闭详情")
	if backdrop.Clicked() {
		a.pixUI.botDetailsID = ""
		return
	}
	w, h := a.pixModalCardBounds(c, 720, 680)
	card := ui.Column(c.Key("pix-bd-card")).Absolute().
		Left(left).Right(0).Top(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough()
	card.Children(func() {
		box := ui.Column(c.Key("pix-bd-box")).Width(w).Height(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.18))
		box.Children(func() {
			ui.Row(c).Shrink(0).Padding(18, 22, 12, 22).AlignItems(ui.Center).Gap(12).Children(func() {
				a.pixBotCircleAvatar(c, p, bot, 40, "pix-bd")
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, bot.Name).FontSize(17).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
						if bot.IsDefault {
							ui.Box(c).Padding(1, 6).Radius(999).Background(p.Muted).Children(func() {
								ui.Text(c, "主机器人").FontSize(10.5).FontWeight(500).TextColor(p.MutedForeground)
							})
						}
					})
					sub := "@" + bot.Slug
					if extra := strings.TrimSpace(a.botRosterSubText(bot)); extra != "" {
						sub += " · " + extra
					}
					ui.Text(c, sub).FontSize(12).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				})
				a.pixCloseCircleBtn(c, p, "pix-bd-close", func() { a.pixUI.botDetailsID = "" })
			})

			ui.Row(c).Shrink(0).Padding(0, 22, 12, 22).Gap(6).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				tab := a.pixUI.botDetailsTab
				if tab == "" {
					tab = "profile"
				}
				opts := []selOpt{
					{"profile", "基础与灵魂"},
					{"routines", "定时任务"},
					{"memory", "记忆"},
					{"pages", "成果与页面"},
				}
				if v, ok := sSegmented(c, p, "pix-bd-tabs", tab, opts); ok {
					a.pixUI.botDetailsTab = v
				}
				ui.Spacer(c)
				if !bot.IsDefault {
					pinned := a.sbBotPinned(bot.ID)
					pinLabel := "置顶"
					if pinned {
						pinLabel = "取消置顶"
					}
					if sButton(c.Key("pix-bd-pin"), p, btnOutline, pinLabel, false).Clicked() {
						a.sbBotSetPinned(bot.ID, !pinned)
					}
					hidden := a.pixBotHidden(bot.ID)
					hideLabel := "隐藏"
					if hidden {
						hideLabel = "恢复显示"
					}
					if sButton(c.Key("pix-bd-hide"), p, btnOutline, hideLabel, false).Clicked() {
						a.pixSetBotHidden(bot.ID, !hidden)
					}
					if sButton(c.Key("pix-bd-del-btn"), p, btnOutline, "删除", false).Clicked() {
						st.del.ask(*bot)
					}
				}
			})

			ui.Scroll(c.Key("pix-bd-scroll-" + a.pixUI.botDetailsTab)).Grow(1).Children(func() {
				ui.Column(c).Padding(16, 22, 22, 22).Gap(sgCardGap).Children(func() {
					switch a.pixUI.botDetailsTab {
					case "routines":
						a.botsRoutinesSection(c.Key("bd-rt-"+bot.ID), p, st, bot)
					case "memory":
						a.botsMemorySection(c.Key("bd-mem-"+bot.ID), p, st, bot)
						a.botsUserSection(c.Key("bd-user-"+bot.ID), p, st, bot)
					case "pages":
						a.pixBotPagesSection(c.Key("bd-pages-"+bot.ID), p, bot)
					default:
						a.botsProfile(c.Key("bd-prof-"+bot.ID), p, st, bot)
						a.botsPersonality(c.Key("bd-soul-"+bot.ID), p, st, bot)
					}
				})
			})
		})
	})
	a.botDeleteDialog(c, p, "pix-bot-del", &st.del, func(id string) {
		a.botsDelete(st, id)
		if a.pixUI.botDetailsID == id {
			a.pixUI.botDetailsID = ""
		}
	})
	if st.rt != nil {
		a.cronEditDialog(c, p, st.rt)
		a.cronDeleteDialog(c, p, st.rt)
	}
	if st.mem != nil {
		a.botsMemoryNoteDialog(c, p, st.mem)
	}
}

func (a *App) pixNewBotModal(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.newBotOpen {
		return
	}
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-nb-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.22)).Label("关闭新建机器人")
	if backdrop.Clicked() {
		a.pixUI.newBotOpen = false
		return
	}
	w, h := a.pixModalCardBounds(c, 520, 560)
	ui.Column(c.Key("pix-nb-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-nb-box")).Width(w).MaxHeight(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.18)).Children(func() {
			ui.Row(c).Shrink(0).Padding(16, 20, 12, 20).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Text(c, "新建机器人").FontSize(16).FontWeight(600).TextColor(p.Foreground)
				ui.Spacer(c)
				a.pixCloseCircleBtn(c, p, "pix-nb-close", func() { a.pixUI.newBotOpen = false })
			})
			ui.Scroll(c.Key("pix-nb-scroll")).Grow(1).Children(func() {
				ui.Column(c).Padding(14, 20, 14, 20).Gap(12).Children(func() {
					sGroup(c.Key("nb-av"), p, "头像（线稿猫咪）", func() {
						sBlock(c, p, func() {
							portraits := loadBotPortraits()
							ui.Row(c).Wrap().Gap(8).Children(func() {
								for idx, bm := range portraits {
									val := "p:" + strconv.Itoa(idx+1)
									sel := a.pixUI.newBotAvatar == val
									b := ui.ButtonBase(c.Key("nb-pt-"+val)).Size(42, 42).ForceRadius(21).
										Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).
										Label(botPortraitLabel(idx + 1)).Tooltip(botPortraitLabel(idx + 1))
									if sel {
										b.Border(2, p.Foreground)
									} else {
										b.Border(1, p.Border)
									}
									b.Children(func() {
										ui.Image(c, bm).Size(36, 36).ForceRadius(18)
									})
									if b.Clicked() {
										a.pixUI.newBotAvatar = val
									}
								}
							})
						})
					})
					sGroup(c.Key("nb-basic"), p, "基本信息", func() {
						sRow(c.Key("nb-name"), p, "名称", "", func() {
							g3ShellInput(c.Key("nb-name-in"), p, &a.pixUI.newBotName, "例如：报价助手 / 调研助手").Label("名称").Width(sTextW)
						})
						a.botsCategoryRow(c, p, "nb-cat-in", &a.pixUI.newBotCat)
						harnesses := a.etBotHarnessOptions()
						if a.pixUI.newBotHarness == "" {
							a.pixUI.newBotHarness = etHarnessAlma
						}
						sRow(c.Key("nb-agent"), p, "Agent", "由服务端统一托管", func() {
							if v, ok := a.sw.sSelect(c, p, "nb-harness-sel", a.pixUI.newBotHarness, harnesses); ok {
								a.pixUI.newBotHarness = v
								a.pixUI.newBotModel = a.etBotSwitchHarnessModel(a.pixUI.newBotModel, v)
							}
						})
						modelOpts := a.etBotModelOptsForHarness(a.pixUI.newBotHarness)
						if len(modelOpts) > 0 {
							sRow(c.Key("nb-model"), p, "模型", "服务端 Magpie", func() {
								if v, ok := a.sw.sSelect(c, p, "nb-model-sel", a.pixUI.newBotModel, modelOpts); ok {
									a.pixUI.newBotModel = v
								}
							})
						}
					})
					sGroup(c.Key("nb-soul"), p, "职责与灵魂（SOUL.md，可选）", func() {
						sBlock(c, p, func() {
							g5Textarea(c.Key("nb-soul-in"), p, &a.pixUI.newBotSoul, "写下这个机器人的职责、来源偏好和边界规则…", 84).Label("SOUL.md")
						})
					})
					if a.pixUI.newBotErr != "" {
						ui.Text(c, a.pixUI.newBotErr).FontSize(12).TextColor(p.Destructive)
					}
				})
			})
			ui.Row(c).Shrink(0).Padding(12, 20).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).
				AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
				if g4Btn(c, p, g4B{v: g4Outline, label: "取消", disabled: a.pixUI.newBotBusy}).Clicked() {
					a.pixUI.newBotOpen = false
				}
				disabled := a.pixUI.newBotBusy || strings.TrimSpace(a.pixUI.newBotName) == ""
				if g4Btn(c, p, g4B{v: g4Primary, label: "创建", disabled: disabled}).Clicked() {
					a.pixSubmitNewBot()
				}
			})
		})
	})
}

func (a *App) pixSubmitNewBot() {
	client := a.client
	if client == nil || a.pixUI.newBotBusy {
		return
	}
	name := strings.TrimSpace(a.pixUI.newBotName)
	if name == "" {
		a.pixUI.newBotErr = "请输入机器人名称"
		return
	}
	cat := botCleanCategory(a.pixUI.newBotCat)
	if cat != "" {
		a.botAddCategory(cat)
	}
	body := map[string]any{
		"name":   name,
		"avatar": a.pixUI.newBotAvatar,
	}
	if cat != "" {
		body["category"] = cat
	}
	if m := strings.TrimSpace(a.pixUI.newBotModel); m != "" {
		body["model"] = m
	}
	if soul := strings.TrimSpace(a.pixUI.newBotSoul); soul != "" {
		body["soul"] = soul
	}
	a.pixUI.newBotBusy = true
	a.pixUI.newBotErr = ""
	go func() {
		b, err := client.CreateBot(a.ctx, body)
		a.update(func() {
			a.pixUI.newBotBusy = false
			if err != nil {
				a.pixUI.newBotErr = fmt.Sprintf("创建失败：%s", d6ErrText(err))
				return
			}
			a.pixUI.newBotOpen = false
			a.pixUI.newBotName = ""
			a.pixUI.newBotCat = ""
			a.pixUI.newBotSoul = ""
			if b != nil {
				a.botPut(b)
				a.botsChanged()
				a.openBotDM(b.ID)
			} else {
				a.botsChanged()
			}
		})
	}()
}
