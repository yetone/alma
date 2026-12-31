package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func init() { settingsPages["computer"] = (*App).settingsComputerPix }

type pixNavDef struct {
	id    string
	label string
	icon  *ui.SVG
}

var pixSettingsNav = []pixNavDef{
	{"general", "通用", snCog},
	{"computer", "电脑", pixIMonitor},
	{"secrets", "密码箱", pixILock},
	{"usage", "用量", pixICreditCard},
	{"about", "更新", pixIRefreshCw},
}

func (a *App) pixOpenApps() {
	a.settingsOpen = false
	a.pixUI.botDetailsID = ""
	a.pixUI.newBotOpen = false
	a.pixUI.accountMenuOpen = false
	a.pixUI.newMenuOpen = false
	a.pixUI.appsOpen = true
	if a.win != nil {
		a.win.Invalidate()
	}
}

// pixSettingsBody draws the Grok-Bot 5-tab Settings layout, shared between
// the in-window floating modal and direct SettingsView tests.
func (a *App) pixSettingsBody(c *ui.Context, p *theme.Palette, inModal bool) {
	s := &a.sw
	s.begin(a.swTree())
	if s.tab == "" {
		s.tab = a.settingsTab
	}
	if !a.swTabShown(s.tab) {
		s.tab = "general"
	}
	curLabel := "通用"
	for _, item := range pixSettingsNav {
		if item.id == s.tab {
			curLabel = item.label
			break
		}
	}
	ui.Row(c.Key("pix-set-root")).Fill().AlignItems(ui.Stretch).Children(func() {
		ui.Column(c.Key("pix-set-nav")).Width(196).Shrink(0).Background(p.Sidebar).
			BorderWidth(0, 1, 0, 0).BorderColor(p.Border.Alpha(0.65)).Padding(16, 12, 12, 12).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Padding(2, 8, 10, 8).Children(func() {
				ui.Text(c, "设置").FontSize(14).FontWeight(600).TextColor(p.Foreground)
				ui.Spacer(c)
				ui.Box(c).Padding(1, 5).Radius(5).Border(1, p.Border).Background(p.Background).Children(func() {
					ui.Text(c, "⌘,").FontSize(10.5).TextColor(p.MutedForeground)
				})
			})
			for _, item := range pixSettingsNav {
				active := s.tab == item.id
				b := ui.ButtonBase(c.Key("pix-nav-"+item.id)).FillWidth().Height(34).Padding(0, 10).Radius(8).
					AlignItems(ui.Center).Justify(ui.Start).Gap(9).Label(item.label)
				fg := p.MutedForeground
				switch {
				case active:
					b.Background(p.Muted)
					fg = p.Foreground
				case b.Hovered():
					b.Background(sbHoverFill(p))
					fg = p.Foreground
				}
				b.Children(func() {
					ui.Icon(c, item.icon).Size(15, 15).TextColor(fg)
					weight := 400
					if active {
						weight = 600
					}
					ui.Text(c, item.label).FontSize(13).FontWeight(weight).TextColor(fg).MaxLines(1)
				})
				if b.Clicked() {
					s.tab = item.id
					a.settingsTab = item.id
				}
			}
			ui.Spacer(c)
			ui.Box(c).FillWidth().Padding(10, 11).Radius(10).Background(p.Background).Border(1, p.Border.Alpha(0.75)).Children(func() {
				ui.Text(c, "模型与 Agent 由服务端 Magpie 统一配置，客户端仅按需选用。").FontSize(11).LineHeight(1.45).TextColor(p.MutedForeground)
			})
		})

		ui.Column(c.Key("pix-set-main")).Grow(1).MinWidth(0).Background(p.Background).Children(func() {
			ui.Row(c).Shrink(0).Padding(14, 22, 8, 22).AlignItems(ui.Center).Children(func() {
				ui.Text(c, curLabel).FontSize(20).FontWeight(600).TextColor(p.Foreground)
				ui.Spacer(c)
				if inModal {
					a.pixCloseCircleBtn(c, p, "pix-set-close", func() { a.closeSettings() })
				}
			})
			sc := ui.Scroll(c.Key("settings-content-" + s.tab)).Grow(1)
			if b := sc.Bounds(); b.H > 0 {
				s.pageTop = b.Y
			}
			sc.Children(func() {
				ui.Column(c).Padding(2, 22, 16, 22).Children(func() {
					sgPage(c, func() { a.settingsTabContent(c, p, s.tab) })
				})
			})
		})
	})
}

func (a *App) pixSettingsModal(c *ui.Context, p *theme.Palette) {
	if !a.settingsOpen || a.sw.win != nil {
		return
	}
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-set-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.2)).Label("关闭设置")
	if backdrop.Clicked() {
		a.closeSettings()
		return
	}
	w, h := a.pixModalCardBounds(c, 920, 748)
	ui.Column(c.Key("pix-set-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-set-card")).Width(w).Height(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 52, 0, ui.RGBA(0, 0, 0, 0.18)).Children(func() {
			a.pixSettingsBody(c, p, true)
		})
	})
	a.w7SettingsPluginUI(c, p)
	a.swRevive()
	a.settingsAutosave(c)
}

func (a *App) pixAppsModal(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.appsOpen {
		return
	}
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-apps-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.22)).Label("关闭连接应用")
	if backdrop.Clicked() {
		a.pixUI.appsOpen = false
		return
	}
	w, h := a.pixModalCardBounds(c, 860, 650)
	ui.Column(c.Key("pix-apps-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-apps-card")).Width(w).Height(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 52, 0, ui.RGBA(0, 0, 0, 0.18)).Children(func() {
			ui.Row(c).Shrink(0).Padding(18, 22, 12, 22).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "连接应用").FontSize(18).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, "管理已安装插件并浏览扩展市场，为机器人接入更多工具。").FontSize(12).TextColor(p.MutedForeground)
				})
				ui.Spacer(c)
				a.pixCloseCircleBtn(c, p, "pix-apps-close", func() { a.pixUI.appsOpen = false })
			})
			ui.Scroll(c.Key("pix-apps-scroll")).Grow(1).Children(func() {
				ui.Column(c).Padding(12, 22, 22, 22).Children(func() {
					a.settingsPlugins(c, p)
				})
			})
		})
	})
	a.w7SettingsPluginUI(c, p)
}

// ---- Settings -> 通用 (Grok-Bot reference layout) ----

func (a *App) settingsGeneralPix(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	statusLabel, dotCol, host := a.pixConnStatus(p)
	sub := "EasyTier 内网加密直连"
	if host != "" {
		sub += " · " + host
	}
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// 1. Account Card (Grok-Bot multi-account layout + connection status footer)
		sGroupActs(c.Key("pix-gen-acct"), p, "账号", "桌面端支持多账号", nil, func() {
			sBlock(c.Key("pix-gen-acct-card"), p, func() {
			green := ui.Hex("#16a34a")
			amber := ui.Hex("#d97706")
			if p.Dark {
				green = ui.Hex("#4ade80")
				amber = ui.Hex("#fbbf24")
			}
			au := &a.pixUI.auth
			if au.account != nil {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					a.pixBotCircleAvatar(c, p, nil, 36, "pix-gen-acct-av")
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, au.account.DisplayName).FontSize(13.5).FontWeight(600).TextColor(p.Foreground)
							a.etStatusBadge(c, p, "当前使用", green)
							roleLabel := "成员"
							roleColor := p.MutedForeground
							if a.pixIsAdmin() {
								roleLabel = "管理员"
								roleColor = amber
							}
							a.etStatusBadge(c, p, roleLabel, roleColor)
						})
						ui.Text(c, au.account.Email+" · Pix 账号").FontSize(12).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					})
					if sButton(c.Key("pix-gen-logout"), p, btnOutline, "退出登录", false).Clicked() {
						a.pixAuthLogout()
					}
				})
				for _, sv := range au.saved {
					if strings.EqualFold(sv.Email, au.account.Email) {
						continue
					}
					em := sv.Email
					ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.5)).Margin(6, 0)
					ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Box(c).Size(32, 32).ForceRadius(16).Background(p.Muted).Border(1, p.Border.Alpha(0.7)).
							Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Text(c, pixAccountInitials(sv.DisplayName, sv.Email)).FontSize(11.5).FontWeight(600).TextColor(p.Foreground.Alpha(0.8))
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, em).FontSize(13).FontWeight(500).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
							ui.Text(c, "已保存的未激活账号").FontSize(11.5).TextColor(p.MutedForeground)
						})
						if sButton(c.Key("pix-gen-sw-"+em), p, btnOutline, "切换", false).Clicked() {
							a.pixAuthSwitchAccount(em)
						}
						if sButton(c.Key("pix-gen-rm-"+em), p, btnDanger, "移除", false).Clicked() {
							a.pixAuthRemoveSavedAccount(em)
						}
					})
				}
			} else {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					a.pixBotCircleAvatar(c, p, nil, 36, "pix-gen-conn")
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, "尚未登录邮箱账号").FontSize(13.5).FontWeight(600).TextColor(p.Foreground)
							badgeTxt, badgeCol := "未登录", p.MutedForeground
							if au.cfgLoaded && !au.cfg.SMTPConfigured {
								badgeTxt, badgeCol = "待配置阿里邮 SMTP", amber
							}
							a.etStatusBadge(c, p, badgeTxt, badgeCol)
						})
						ui.Text(c, "服务端连接 · "+statusLabel+"（"+sub+"）").FontSize(12).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					})
					if sButton(c.Key("pix-gen-login"), p, btnPrimary, "邮箱验证码登录", false).Clicked() {
						a.pixAuthOpenAddAccount()
					}
				})
			}
			if a.pixUI.connActionMsg != "" {
				col := dotCol
				if a.pixUI.connActionErr {
					col = p.Destructive
				}
				ui.Text(c, a.pixUI.connActionMsg).FontSize(11.5).TextColor(col).Padding(6, 0, 0, 0)
			}
			ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.6)).Margin(8, 0, 6, 0)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				addBtn := ui.ButtonBase(c.Key("pix-gen-add-acct")).Height(24).Padding(0, 6).Radius(6).
					AlignItems(ui.Center).Gap(4).Label("添加账号")
				if addBtn.Hovered() {
					addBtn.Background(p.Muted)
				}
				addBtn.Children(func() {
					ui.Icon(c, pixIPlus).Size(12, 12).TextColor(p.Foreground.Alpha(0.8))
					ui.Text(c, "添加账号").FontSize(12).FontWeight(500).TextColor(p.Foreground.Alpha(0.85))
				})
				if addBtn.Clicked() {
					a.pixAuthOpenAddAccount()
				}
				ui.Box(c).Width(4)
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Box(c).Size(6, 6).ForceRadius(3).Background(dotCol)
					ui.Text(c, "云端服务端 · "+statusLabel).FontSize(11.5).TextColor(p.MutedForeground)
				})
				ui.Spacer(c)
				netBtn := ui.ButtonBase(c.Key("pix-gen-net")).Height(24).Padding(0, 6).Radius(6).
					AlignItems(ui.Center).Gap(4).Label("管理节点")
				if netBtn.Hovered() {
					netBtn.Background(p.Muted)
				}
				netBtn.Children(func() {
					ui.Text(c, "管理节点").FontSize(11.5).FontWeight(500).TextColor(p.MutedForeground)
				})
				if netBtn.Clicked() {
					s.tab = "computer"
					a.settingsTab = "computer"
				}
			})
			})
		})

		// 2. Appearance Card
		sGroup(c.Key("pix-gen-appearance"), p, "外观", func() {
			cur := themeOf(a.themeSetting)
			sRowOf(c.Key("pix-theme"), p, sRowSpec{
				title: "主题",
				reset: a.resetFor("general.theme"),
				control: func() {
					opts := []selOpt{
						{"system", "跟随系统"},
						{"light", "浅色"},
						{"dark", "深色"},
					}
					if cur == themeSoftDark {
						cur = "dark"
					}
					if v, ok := sSegmented(c, p, "pix-theme-seg", cur, opts); ok {
						a.themeSetting = v
						s.set("general.theme", v)
						a.a2PutTheme(v)
						if a.win != nil {
							a.win.Invalidate()
						}
					}
				},
			})
			accentMode := a.pixBotAccentMode()
			sRow(c.Key("pix-accent"), p, "强调色", "用于单聊 Bot 的消息与卡片着色", func() {
				opts := []selOpt{
					{"bot", "Bot 主题色"},
					{"black", "纯黑"},
				}
				if v, ok := sSegmented(c, p, "pix-accent-seg", accentMode, opts); ok {
					a.pixSetBotAccentMode(v)
				}
			})
			a.generalLanguageRow(c, p)
			spellOn := a.pixSpellCheckOn()
			sRow(c.Key("pix-spell"), p, "输入时检查拼写", "", func() {
				if sSwitch(c, p, "输入时检查拼写", spellOn) {
					a.pixSetSpellCheck(!spellOn)
				}
			})
		})

		// 3. Two-column row: 系统 | Bot 与导入
		ui.Row(c.Key("pix-gen-2col")).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				sGroup(c.Key("pix-gen-sys"), p, "系统", func() {
					a.generalConfirmRows(c, p, false)
					voiceOn := a.pixVoiceDictationOn()
					sRow(c.Key("pix-voice"), p, "语音听写（⌘D）", "", func() {
						if sSwitch(c, p, "语音听写", voiceOn) {
							a.pixSetVoiceDictation(!voiceOn)
						}
					})
				})
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				sGroup(c.Key("pix-gen-bot"), p, "Bot 与导入", func() {
					tz := a.pixRoutineTimezone()
					tzOpts := []selOpt{
						{"Asia/Shanghai", "Asia/Shanghai"},
						{"Asia/Tokyo", "Asia/Tokyo"},
						{"America/Los_Angeles", "America/Los_Angeles"},
						{"America/New_York", "America/New_York"},
						{"Europe/London", "Europe/London"},
						{"UTC", "UTC"},
					}
					sRow(c.Key("pix-tz"), p, "时区", "供定时任务（Routines）使用", func() {
						if v, ok := s.sSelect(c, p, "pix-tz-sel", tz, tzOpts); ok {
							a.pixSetRoutineTimezone(v)
						}
					})
					sRow(c.Key("pix-import"), p, "导入记忆", "从其他 AI 助手迁移", func() {
						if sButton(c.Key("pix-import-btn"), p, btnOutline, "开始导入", false).Clicked() {
							a.pixUI.importOpen = true
							a.pixUI.importCopied = false
						}
					})
				})
			})
		})

		// 4. Auto-review rules card
		enabled, rules := a.pixAutoReview()
		sGroupActs(c, p, "自动审核", "个人规则", func() {
			if sSwitch(c, p, "启用自动审核", enabled) {
				a.pixSaveAutoReview(!enabled, rules)
			}
			addBtn := ui.ButtonBase(c.Key("pix-ar-add")).Height(26).Padding(0, 10).Radius(999).
				Background(p.Foreground).AlignItems(ui.Center).Gap(4).Label("添加规则")
			addBtn.Children(func() {
				ui.Icon(c, pixIPlus).Size(12, 12).TextColor(p.Background)
				ui.Text(c, "添加规则").FontSize(11.5).FontWeight(500).TextColor(p.Background).NoWrap()
			})
			if addBtn.Clicked() {
				a.pixUI.autoRevAddOpen = !a.pixUI.autoRevAddOpen
			}
		}, func() {
			if a.pixUI.autoRevAddOpen {
				submit := func() {
					if a.pixAddAutoReviewRule(a.pixUI.autoRevDraft) {
						a.pixUI.autoRevDraft = ""
						a.pixUI.autoRevAddOpen = false
					}
				}
				ui.Row(c.Key("pix-ar-add-row")).FillWidth().AlignItems(ui.Center).Gap(8).Padding(8, 12).Children(func() {
					in := g3ShellInput(c.Key("pix-ar-in"), p, &a.pixUI.autoRevDraft, "例如：修改生产环境配置前先询问").Label("新规则").Grow(1)
					if in.Submitted() {
						submit()
					}
					if g4Btn(c.Key("pix-ar-ok"), p, g4B{v: g4Primary, label: "添加", disabled: strings.TrimSpace(a.pixUI.autoRevDraft) == ""}).Clicked() {
						submit()
					}
					if g4Btn(c.Key("pix-ar-cancel"), p, g4B{v: g4Outline, label: "取消"}).Clicked() {
						a.pixUI.autoRevAddOpen = false
						a.pixUI.autoRevDraft = ""
					}
				})
			}
			askBg := ui.Hex("#fef3c7")
			askFg := ui.Hex("#b45309")
			allowBg := ui.Hex("#dcfce7")
			allowFg := ui.Hex("#15803d")
			if p.Dark {
				askBg = ui.Hex("#78350f").Alpha(0.5)
				askFg = ui.Hex("#fcd34d")
				allowBg = ui.Hex("#14532d").Alpha(0.5)
				allowFg = ui.Hex("#86efac")
			}
			for _, rule := range rules {
				r := rule
				sgRowRule(c, p)
				row := ui.Row(c.Key("pix-ar-"+r.ID)).FillWidth().MinHeight(34).Padding(4, 14).AlignItems(ui.Center).Gap(8)
				row.Children(func() {
					ui.Text(c, r.Text).FontSize(13).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2)
					pillBg, pillFg, pillText := askBg, askFg, "先询问"
					if r.Action == "allow" {
						pillBg, pillFg, pillText = allowBg, allowFg, "始终允许"
					}
					pb := ui.ButtonBase(c.Key("pix-ar-tog-"+r.ID)).Height(22).Padding(0, 9).Radius(999).
						Background(pillBg).AlignItems(ui.Center).Label(pillText).Tooltip("点击切换：先询问 / 始终允许")
					pb.Children(func() {
						ui.Text(c, pillText).FontSize(11).FontWeight(500).TextColor(pillFg).NoWrap()
					})
					if pb.Clicked() {
						a.pixToggleAutoReviewRule(r.ID)
					}
					if row.Hovered() {
						del := ui.ButtonBase(c.Key("pix-ar-del-"+r.ID)).Size(22, 22).Radius(6).
							Justify(ui.Center).AlignItems(ui.Center).Label("删除规则")
						del.Children(func() {
							ui.Icon(c, pixIClose).Size(12, 12).TextColor(p.MutedForeground)
						})
						if del.Clicked() {
							a.pixDeleteAutoReviewRule(r.ID)
						}
					}
				})
			}
			sgRowRule(c, p)
			ui.Row(c).FillWidth().Padding(6, 14).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "个人规则随服务端多端同步。规则冲突时，先询问 优先。").FontSize(11.5).TextColor(p.MutedForeground)
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("共 %d 条规则", len(rules))).FontSize(11.5).TextColor(p.MutedForeground)
			})
		})
	})
}

// ---- Settings -> 电脑 ----

func (a *App) settingsComputerPix(c *ui.Context, p *theme.Palette) {
	localID, localName := a.pixEnsureDeviceIdentity()
	if !a.pixUI.devices.loaded && !a.pixUI.devices.loading && a.client != nil {
		a.pixRefreshDevicesAndComputer()
	}
	ds := &a.pixUI.devices
	harnesses := a.etBotHarnessOptions()
	harnessNames := make([]string, 0, len(harnesses))
	for _, opt := range harnesses {
		harnessNames = append(harnessNames, opt.label)
	}
	magpieCount := 0
	for i := range a.models {
		if a.models[i].ProviderType != "acp" {
			magpieCount++
		}
	}
	green := ui.Hex("#16a34a")
	amber := ui.Hex("#d97706")
	red := ui.Hex("#dc2626")
	if p.Dark {
		green = ui.Hex("#4ade80")
		amber = ui.Hex("#fbbf24")
		red = ui.Hex("#f87171")
	}

	var selfDev *api.PixDevice
	for i := range ds.list {
		if ds.list[i].ID == localID {
			selfDev = &ds.list[i]
			break
		}
	}
	selfName := localName
	selfPolicy := "ask"
	selfOnline := ds.wsConnected || a.connected
	if selfDev != nil {
		selfName = selfDev.Name
		selfPolicy = selfDev.ExecPolicy
		selfOnline = selfDev.Online || ds.wsConnected
	}

	sgStack(c, func() {
		// ---- Section 1: 你的电脑 ----
		sGroup(c.Key("pix-comp-yours"), p, "你的电脑", func() {
			ui.Text(c, "管理接入同一服务的桌面设备，可跨设备修改执行策略、审批并远程运行命令。").
				FontSize(12).LineHeight(1.4).TextColor(p.MutedForeground).Padding(10, 16, 4, 16)

			sBlock(c, p, func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, pixIMonitor).Size(15, 15).TextColor(p.Foreground.Alpha(0.85)).Shrink(0)
					if ds.renamingID == localID {
						g5Input(c.Key("pix-self-rename-in"), p, &ds.renameDraft, "设备名称").Grow(1).MinWidth(120)
						if sButton(c.Key("pix-self-rename-save"), p, btnPrimary, "保存", strings.TrimSpace(ds.renameDraft) == "").Clicked() {
							next := strings.TrimSpace(ds.renameDraft)
							a.pixUpdateDevice(localID, &next, nil)
						}
						if sButton(c.Key("pix-self-rename-cancel"), p, btnOutline, "取消", false).Clicked() {
							ds.renamingID = ""
						}
					} else {
						ui.Text(c, selfName).FontSize(13.5).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						dotColor := red
						statusTxt := "离线"
						if selfOnline {
							dotColor = green
							statusTxt = "在线"
						}
						a.etStatusBadge(c, p, statusTxt, dotColor)
						ui.Row(c).Height(18).Padding(0, 6).Radius(9).Background(p.Muted).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Text(c, "此设备").FontSize(10.5).FontWeight(500).TextColor(p.MutedForeground).NoWrap()
						})
						ui.Spacer(c)
						if sButton(c.Key("pix-self-rename-btn"), p, btnGhost, "重命名", false).Clicked() {
							ds.renamingID = localID
							ds.renameDraft = selfName
						}
						if sButton(c.Key("pix-dev-refresh"), p, btnGhost, "刷新", ds.loading).Clicked() {
							a.pixRefreshDevicesAndComputer()
						}
					}
				})
				ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.45)).Margin(4, 0)
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "在此电脑上运行命令").FontSize(13).FontWeight(500).TextColor(p.Foreground)
						ui.Text(c, "控制云端 Bot 与其他同账号设备是否可在此 Mac 上执行 Shell 命令").FontSize(11.5).TextColor(p.MutedForeground)
					})
					a.pixPolicySeg(c, p, "pix-self-pol", selfPolicy, false, func(pol string) {
						a.pixUpdateDevice(localID, nil, &pol)
					})
				})
				ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.45)).Margin(4, 0)
				selfRouting := selfDev != nil && selfDev.RouteTraffic
				otherRouter := a.pixRoutingDevice()
				if otherRouter != nil && otherRouter.ID == localID {
					otherRouter = nil
				}
				routeDesc := "开启后，Bot 云端电脑的公网请求将使用当前桌面网络与出口 IP（默认屏蔽内网/VPN 地址）"
				if selfRouting {
					routeDesc = fmt.Sprintf("云端浏览器与 Bot 公网请求正通过此电脑出口（本次已拦截 %d 个内网/VPN 地址）", ds.computer.EgressBlockedCount)
				} else if otherRouter != nil {
					routeDesc = "当前由「" + otherRouter.Name + "」路由流量；开启将切换至此电脑"
				}
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "通过此电脑路由流量").FontSize(13).FontWeight(500).TextColor(p.Foreground)
							if selfRouting {
								badgeTxt := "路由中"
								badgeCol := green
								if !selfDev.EgressConnected && !ds.egressConnected {
									badgeTxt = "连接隧道中"
									badgeCol = amber
								}
								a.etStatusBadge(c, p, badgeTxt, badgeCol)
							}
						})
						ui.Text(c, routeDesc).FontSize(11.5).TextColor(p.MutedForeground)
					})
					if sSwitch(c.Key("pix-self-route-sw"), p, "通过此电脑路由流量", selfRouting) {
						a.pixSetDeviceRouteTraffic(localID, !selfRouting)
					}
				})
			})

			if len(ds.pending) > 0 {
				sBlock(c.Key("pix-comp-pending"), p, func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Size(7, 7).ForceRadius(4).Background(amber)
						ui.Text(c, fmt.Sprintf("待审批命令（%d）", len(ds.pending))).FontSize(12.5).FontWeight(600).TextColor(p.Foreground)
					})
					for _, req := range ds.pending {
						r := req
						busy := ds.deciding[r.ExecID]
						ui.Column(c.Key("pix-pend-"+r.ExecID)).FillWidth().Padding(8, 10).Radius(8).
							Background(p.Muted.Alpha(0.55)).Border(1, p.Border.Alpha(0.6)).Gap(6).Children(func() {
							ui.Text(c, r.RequestedBy+" → "+r.DeviceName).FontSize(12).FontWeight(500).TextColor(p.Foreground)
							ui.Text(c, r.Command).FontSize(11.5).TextColor(p.Foreground.Alpha(0.88)).MaxLines(3).Ellipsis("…")
							ui.Row(c).Gap(6).Justify(ui.End).Children(func() {
								if sButton(c.Key("pix-cp-deny-"+r.ExecID), p, btnDanger, "拒绝", busy).Clicked() {
									a.pixDecideDeviceApproval(r.ExecID, "deny")
								}
								if sButton(c.Key("pix-cp-all-"+r.ExecID), p, btnOutline, "始终允许", busy).Clicked() {
									a.pixDecideDeviceApproval(r.ExecID, "always_allow")
								}
								if sButton(c.Key("pix-cp-ok-"+r.ExecID), p, btnPrimary, "仅此次允许", busy).Clicked() {
									a.pixDecideDeviceApproval(r.ExecID, "allow_once")
								}
							})
						})
					}
				})
			}

			sBlock(c.Key("pix-comp-devices"), p, func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("管理设备（%d）", len(ds.list))).FontSize(12.5).FontWeight(600).TextColor(p.Foreground)
					ui.Spacer(c)
					if ds.err != "" {
						ui.Text(c, ds.err).FontSize(11.5).TextColor(red).MaxLines(1).Ellipsis("…")
					}
				})
				if len(ds.list) == 0 {
					ui.Text(c, "当前暂无其他已接入设备；在其他 Mac 上打开并连接 Pix 后会自动出现在这里。").
						FontSize(12).TextColor(p.MutedForeground).Padding(6, 0)
				}
				for idx := range ds.list {
					dev := ds.list[idx]
					isSelf := dev.ID == localID
					if idx > 0 {
						ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.4)).Margin(2, 0)
					}
					ui.Column(c.Key("pix-dev-"+dev.ID)).FillWidth().Gap(6).Padding(4, 0).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							dot := p.MutedForeground.Alpha(0.45)
							stLabel := "离线 · " + pixRelativeTime(dev.LastSeenAt)
							if dev.Online {
								dot = green
								stLabel = "在线"
							}
							ui.Box(c).Size(7, 7).ForceRadius(4).Background(dot).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								if ds.renamingID == dev.ID && !isSelf {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										g5Input(c.Key("pix-rn-"+dev.ID), p, &ds.renameDraft, "设备名称").Width(160)
										if sButton(c.Key("pix-rn-save-"+dev.ID), p, btnPrimary, "保存", strings.TrimSpace(ds.renameDraft) == "").Clicked() {
											next := strings.TrimSpace(ds.renameDraft)
											a.pixUpdateDevice(dev.ID, &next, nil)
										}
										if sButton(c.Key("pix-rn-cancel-"+dev.ID), p, btnOutline, "取消", false).Clicked() {
											ds.renamingID = ""
										}
									})
								} else {
									ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
										ui.Text(c, dev.Name).FontSize(13).FontWeight(500).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
										if isSelf {
											ui.Row(c).Height(16).Padding(0, 5).Radius(8).Background(p.Muted).AlignItems(ui.Center).Children(func() {
												ui.Text(c, "此设备").FontSize(10).TextColor(p.MutedForeground).NoWrap()
											})
										}
										if dev.RouteTraffic {
											ui.Row(c).Height(16).Padding(0, 6).Radius(8).Background(green.Alpha(0.15)).AlignItems(ui.Center).Children(func() {
												ui.Text(c, "出口路由").FontSize(10).FontWeight(500).TextColor(green).NoWrap()
											})
										}
									})
								}
								meta := fmt.Sprintf("%s/%s", dev.Platform, dev.Arch)
								if dev.AppVersion != "" {
									meta += " · v" + dev.AppVersion
								}
								meta += " · " + stLabel
								ui.Text(c, meta).FontSize(11).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							})
							a.pixPolicySeg(c, p, "pix-dp-"+dev.ID, dev.ExecPolicy, false, func(pol string) {
								a.pixUpdateDevice(dev.ID, nil, &pol)
							})
							if dev.Online {
								routeLabel := "设为出口"
								if dev.RouteTraffic {
									routeLabel = "停止路由"
								}
								if sButton(c.Key("pix-dev-route-"+dev.ID), p, btnOutline, routeLabel, false).Clicked() {
									a.pixSetDeviceRouteTraffic(dev.ID, !dev.RouteTraffic)
								}
								cmdLabel := "远程命令"
								if ds.remoteExecDeviceID == dev.ID {
									cmdLabel = "收起"
								}
								if sButton(c.Key("pix-dev-cmd-"+dev.ID), p, btnOutline, cmdLabel, false).Clicked() {
									if ds.remoteExecDeviceID == dev.ID {
										ds.remoteExecDeviceID = ""
									} else {
										ds.remoteExecDeviceID = dev.ID
										ds.remoteErr = ""
										ds.remoteLastLog = nil
									}
								}
							}
							if !isSelf && ds.renamingID != dev.ID {
								if sButton(c.Key("pix-dev-rn-"+dev.ID), p, btnGhost, "重命名", false).Clicked() {
									ds.renamingID = dev.ID
									ds.renameDraft = dev.Name
								}
							}
							if !isSelf && !dev.Online {
								if sButton(c.Key("pix-dev-del-"+dev.ID), p, btnDanger, "移除", false).Clicked() {
									a.pixDeleteDevice(dev.ID)
								}
							}
						})
						if ds.remoteExecDeviceID == dev.ID {
							ui.Column(c.Key("pix-re-"+dev.ID)).FillWidth().Padding(10, 12).Radius(10).
								Background(p.Muted.Alpha(0.5)).Border(1, p.Border.Alpha(0.65)).Gap(8).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									g5Input(c.Key("pix-re-cmd-"+dev.ID), p, &ds.remoteCmdDraft, "输入要在 "+dev.Name+" 上执行的命令，如 uname -a").Grow(1).MinWidth(120)
									g5Input(c.Key("pix-re-cwd-"+dev.ID), p, &ds.remoteCwdDraft, "工作目录（可选）").Width(140)
									runLabel := "运行"
									if ds.remoteBusy {
										runLabel = "执行中…"
									}
									if sButton(c.Key("pix-re-run-"+dev.ID), p, btnPrimary, runLabel, ds.remoteBusy || strings.TrimSpace(ds.remoteCmdDraft) == "").Clicked() {
										a.pixRunRemoteDeviceCommand(dev.ID)
									}
								})
								if ds.remoteErr != "" {
									ui.Text(c, ds.remoteErr).FontSize(11.5).TextColor(red)
								}
								if ds.remoteLastLog != nil && ds.remoteLastLog.DeviceID == dev.ID {
									l := ds.remoteLastLog
									header := "状态：" + pixExecStatusLabel(l.Status)
									if l.ExitCode != nil {
										header += fmt.Sprintf("（退出码 %d）", *l.ExitCode)
									}
									ui.Text(c, header).FontSize(11.5).FontWeight(500).TextColor(p.Foreground.Alpha(0.85))
									if strings.TrimSpace(l.Stdout) != "" {
										ui.Text(c, strings.TrimRight(l.Stdout, "\n")).FontSize(11.5).LineHeight(1.35).TextColor(p.Foreground).MaxLines(8).Ellipsis("…")
									}
									if strings.TrimSpace(l.Stderr) != "" {
										ui.Text(c, strings.TrimRight(l.Stderr, "\n")).FontSize(11.5).LineHeight(1.35).TextColor(amber).MaxLines(6).Ellipsis("…")
									}
									if l.Error != "" {
										ui.Text(c, l.Error).FontSize(11.5).TextColor(red)
									}
								}
							})
						}
					})
				}
			})

			if len(ds.logs) > 0 {
				sFold(c, p, "pix-comp-logs", fmt.Sprintf("最近执行记录（%d）", len(ds.logs)), nil, false, func() {
					sBlock(c, p, func() {
						limit := min(len(ds.logs), 10)
						for i := 0; i < limit; i++ {
							l := ds.logs[i]
							if i > 0 {
								ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.35)).Margin(2, 0)
							}
							ui.Column(c.Key("pix-log-"+l.ID)).FillWidth().Gap(2).Padding(2, 0).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, l.DeviceName).FontSize(12).FontWeight(500).TextColor(p.Foreground)
									ui.Text(c, "· "+l.RequestedBy).FontSize(11).TextColor(p.MutedForeground)
									ui.Spacer(c)
									ui.Text(c, pixExecStatusLabel(l.Status)+" · "+pixRelativeTime(l.CreatedAt)).FontSize(11).TextColor(p.MutedForeground)
								})
								ui.Text(c, l.Command).FontSize(11.5).TextColor(p.Foreground.Alpha(0.88)).MaxLines(2).Ellipsis("…")
							})
						}
					})
				})
			}
		})

		// ---- Section 2: Bot 的电脑 ----
		sGroup(c.Key("pix-comp-bot"), p, "Bot 的电脑", func() {
			ui.Text(c, "服务端托管的云端容器环境，合上笔记本后任务仍会继续运行。").
				FontSize(12).LineHeight(1.4).TextColor(p.MutedForeground).Padding(10, 16, 4, 16)
			sBlock(c, p, func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, pixIMonitor).Size(15, 15).TextColor(p.Foreground.Alpha(0.85)).Shrink(0)
					ui.Text(c, "云端容器").FontSize(13.5).FontWeight(600).TextColor(p.Foreground)
					stLabel, stColor := "连接中", amber
					if a.connected {
						stLabel, stColor = "运行中", green
					} else if a.backendErr != "" {
						stLabel, stColor = "异常", red
					}
					a.etStatusBadge(c, p, stLabel, stColor)
					ui.Spacer(c)
					if ds.computerLoaded && ds.computer.BwrapEnabled {
						ui.Text(c, "bwrap 沙箱隔离").FontSize(11).TextColor(p.MutedForeground)
					}
				})
				capLine := fmt.Sprintf("%d 个模型 · %d 个 Agent（%s）", magpieCount, len(harnesses), strings.Join(harnessNames, " / "))
				if ds.computerLoaded && ds.computer.DiskFreeBytes > 0 {
					capLine = fmt.Sprintf("可用磁盘 %s · 运行 %s · %d 个模型 · %d 个 Agent",
						pixFormatDiskBytes(ds.computer.DiskFreeBytes),
						pixFormatUptime(ds.computer.UptimeSec),
						magpieCount, len(harnesses))
				}
				ui.Text(c, capLine).FontSize(11.5).TextColor(p.MutedForeground)
				ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.45)).Margin(4, 0)

				vncStatusTxt := "未启动"
				vncRunning := ds.computer.VNCRunning || (a.pixUI.vnc.status != nil && a.pixUI.vnc.status.Running)
				vncTakeover := ds.computer.VNCTakeover || (a.pixUI.vnc.status != nil && a.pixUI.vnc.status.Takeover)
				if vncRunning {
					if vncTakeover {
						vncStatusTxt = "已接管"
					} else {
						vncStatusTxt = "运行中"
					}
				}
				sRow(c.Key("pix-comp-vnc"), p, "实时浏览器（VNC 接管）", "共享容器内持久化 Chromium，当前状态："+vncStatusTxt, func() {
					if sButton(c.Key("pix-comp-vnc-open"), p, btnOutline, "打开实时浏览器", false).Clicked() {
						a.pixOpenVNC()
					}
				})
				ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.45)).Margin(4, 0)
				sRow(c.Key("pix-comp-maint"), p, "维护与重置", "重启保留登录态；重置会清空共享浏览器 Cookie 与缓存（不影响机器人与对话）", func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						if sButton(c.Key("pix-comp-restart-br"), p, btnOutline, "重启浏览器", ds.compBusy).Clicked() {
							a.pixRestartCloudBrowser()
						}
						if ds.resetConfirm {
							if sButton(c.Key("pix-comp-reset-yes"), p, btnDestructive, "确认重置", ds.compBusy).Clicked() {
								a.pixResetCloudBrowser()
							}
							if sButton(c.Key("pix-comp-reset-no"), p, btnOutline, "取消", false).Clicked() {
								ds.resetConfirm = false
							}
						} else {
							if sButton(c.Key("pix-comp-reset-br"), p, btnDanger, "重置浏览器环境", ds.compBusy).Clicked() {
								ds.resetConfirm = true
							}
						}
					})
				})
				if ds.compActionMsg != "" {
					mc := p.MutedForeground
					if ds.compActionErr {
						mc = red
					}
					ui.Text(c, ds.compActionMsg).FontSize(11.5).TextColor(mc)
				}
			})
		})

		sFold(c, p, "pix-comp-net", "网络连接与节点配置（EasyTier）", nil, false, func() {
			a.etGeneralConnectionSection(c, p)
		})
		sFold(c, p, "pix-comp-perms", "此 Mac 系统权限", nil, false, func() {
			a.settingsPermissions(c, p)
		})
	})
}

// ---- Import Memory Dialog ----

func (a *App) pixImportMemoryDialog(c *ui.Context, p *theme.Palette) {
	if !a.pixUI.importOpen {
		return
	}
	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-imp-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.25)).Label("关闭导入记忆")
	if backdrop.Clicked() {
		a.pixUI.importOpen = false
		return
	}
	w, _ := a.pixModalCardBounds(c, 520, 440)
	ui.Column(c.Key("pix-imp-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-imp-box")).Width(w).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.18)).Children(func() {
			ui.Row(c).Padding(16, 20, 12, 20).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Icon(c, pixISparkles).Size(16, 16).TextColor(p.Primary)
				ui.Box(c).Width(8)
				ui.Text(c, "导入记忆到 Pix").FontSize(16).FontWeight(600).TextColor(p.Foreground)
				ui.Spacer(c)
				a.pixCloseCircleBtn(c, p, "pix-imp-close", func() { a.pixUI.importOpen = false })
			})
			ui.Column(c).Padding(14, 20).Gap(12).Children(func() {
				ui.Text(c, "1. 复制下方提示词发给其他 AI 助手：").FontSize(12.5).FontWeight(500).TextColor(p.Foreground)
				ui.Column(c).Padding(10, 12).Radius(10).Background(p.Muted.Alpha(0.55)).Border(1, p.Border.Alpha(0.7)).Gap(8).Children(func() {
					ui.Text(c, pixImportMemoryPrompt).FontSize(12).LineHeight(1.45).TextColor(p.Foreground.Alpha(0.88))
					ui.Row(c).Justify(ui.End).Children(func() {
						label := "复制提示词"
						if a.pixUI.importCopied {
							label = "已复制"
						}
						if sButton(c.Key("pix-imp-copy"), p, btnOutline, label, false).Clicked() {
							c.WriteClipboard(pixImportMemoryPrompt)
							a.pixUI.importCopied = true
						}
					})
				})
				ui.Text(c, "2. 将对方回复的记忆摘要粘贴到下方，直接发送给主机器人 Pix：").FontSize(12.5).FontWeight(500).TextColor(p.Foreground)
				g5Textarea(c.Key("pix-imp-paste"), p, &a.pixUI.importPaste, "粘贴其他 AI 助手整理的偏好与记忆…", 110).Label("记忆摘要")
			})
			ui.Row(c).Padding(12, 20).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).
				AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
				if g4Btn(c, p, g4B{v: g4Outline, label: "取消"}).Clicked() {
					a.pixUI.importOpen = false
				}
				txt := strings.TrimSpace(a.pixUI.importPaste)
				if g4Btn(c, p, g4B{v: g4Primary, label: "导入给 Pix", disabled: txt == ""}).Clicked() {
					a.pixUI.importOpen = false
					a.pixUI.importPaste = ""
					a.settingsOpen = false
					a.cmpSendToPixMain("请记住以下从其他 AI 助手导入的我的偏好与背景信息：\n\n"+txt, nil)
				}
			})
		})
	})
}
