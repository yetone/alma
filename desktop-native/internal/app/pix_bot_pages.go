package app

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type botPagesState struct {
	botID   string
	asked   bool
	loading bool
	busy    bool
	err     string
	pages   []api.BotPageSummary
	files   []api.BotWorkspaceFile

	openSlug    string
	openTitle   string
	openContent string
	openRoutine string
	editing     bool

	newOpen    bool
	newSlug    string
	newContent string
}

var pixPageSlugSanitizeRE = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func (a *App) pixCronWebhookRow(c *ui.Context, p *theme.Palette, st *cronState, j api.CronJob) {
	ui.Row(c.Key("wh-"+j.ID)).FillWidth().Padding(8, 0, 2, 0).AlignItems(ui.Center).Gap(8).Children(func() {
		if j.WebhookToken == "" {
			ui.Text(c, "Webhook 触发器").FontSize(12).TextColor(p.MutedForeground)
			ui.Spacer(c)
			if sButton(c.Key("wh-en-"+j.ID), p, btnOutlineSm, "启用 Webhook", false).Clicked() {
				a.pixEnableCronWebhook(st, j.ID)
			}
			return
		}
		ui.Box(c).Padding(2, 7).Radius(999).Background(p.Muted).Children(func() {
			ui.Text(c, "Webhook 已启用").FontSize(11).FontWeight(500).TextColor(p.Foreground.Alpha(0.85))
		})
		ui.Spacer(c)
		if sButton(c.Key("wh-copy-"+j.ID), p, btnOutlineSm, "复制触发地址", false).Clicked() {
			base := ""
			if a.client != nil {
				base = strings.TrimRight(a.client.Base, "/")
			}
			c.WriteClipboard(base + "/api/cron/webhook/" + j.ID + "/" + j.WebhookToken)
			a.showToast("已复制 Webhook 地址（POST 触发）")
		}
		if sButton(c.Key("wh-rot-"+j.ID), p, btnOutlineSm, "重置密钥", false).Clicked() {
			a.pixEnableCronWebhook(st, j.ID)
		}
	})
}

func (a *App) pixEnableCronWebhook(st *cronState, jobID string) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		_, _, err := client.CronEnableWebhook(a.ctx, jobID)
		a.update(func() {
			if err != nil {
				a.showToast("启用 Webhook 失败：" + d6ErrText(err))
				return
			}
			a.showToast("已启用 Webhook 触发器")
			a.cronLoad(st)
		})
	}()
}

func (a *App) pixBotPages(botID string) *botPagesState {
	st := pageState[botPagesState](&a.sw, "pix-pages")
	if st.botID != botID {
		*st = botPagesState{botID: botID}
	}
	if !st.asked && a.client != nil {
		st.asked = true
		a.pixLoadBotPages(st)
	}
	return st
}

func (a *App) pixLoadBotPages(st *botPagesState) {
	client := a.client
	if client == nil || st.loading {
		return
	}
	st.loading = true
	st.err = ""
	botID := st.botID
	go func() {
		res, err := client.BotPages(a.ctx, botID)
		a.update(func() {
			if st.botID != botID {
				return
			}
			st.loading = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if res != nil {
				st.pages = res.Pages
				st.files = res.Files
			}
		})
	}()
}

func (a *App) pixOpenBotPage(st *botPagesState, slug string) {
	client := a.client
	if client == nil {
		return
	}
	botID := st.botID
	go func() {
		pg, err := client.GetBotPage(a.ctx, botID, slug)
		a.update(func() {
			if st.botID != botID {
				return
			}
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if pg != nil {
				st.openSlug = pg.Slug
				st.openTitle = pg.Title
				st.openContent = pg.Content
				st.openRoutine = pg.RoutineID
				st.editing = false
			}
		})
	}()
}

func (a *App) pixSaveBotPage(st *botPagesState, slug, content string) {
	client := a.client
	clean := strings.Trim(pixPageSlugSanitizeRE.ReplaceAllString(strings.TrimSpace(slug), "-"), "-")
	if client == nil || clean == "" || st.busy {
		return
	}
	st.busy = true
	st.err = ""
	botID := st.botID
	go func() {
		sum, err := client.PutBotPage(a.ctx, botID, clean, content)
		a.update(func() {
			if st.botID != botID {
				return
			}
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.newOpen = false
			st.newSlug = ""
			st.newContent = ""
			st.openSlug = clean
			st.openContent = content
			if sum != nil {
				st.openTitle = sum.Title
				st.openRoutine = sum.RoutineID
			}
			st.editing = false
			a.pixLoadBotPages(st)
		})
	}()
}

func (a *App) pixDeleteBotPage(st *botPagesState, slug string) {
	client := a.client
	if client == nil || st.busy {
		return
	}
	st.busy = true
	botID := st.botID
	go func() {
		err := client.DeleteBotPage(a.ctx, botID, slug)
		a.update(func() {
			if st.botID != botID {
				return
			}
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if st.openSlug == slug {
				st.openSlug = ""
				st.openTitle = ""
				st.openContent = ""
				st.openRoutine = ""
			}
			a.pixLoadBotPages(st)
		})
	}()
}

func pixFormatBytes(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *App) pixBotPagesSection(c *ui.Context, p *theme.Palette, bot *api.BotProfile) {
	st := a.pixBotPages(bot.ID)
	count := ""
	if len(st.pages) > 0 {
		count = fmt.Sprintf("%d", len(st.pages))
	}
	sGroupActs(c, p, "持久页面（Pages）", count, func() {
		if sActText(c.Key("pg-refresh"), p, btnGhost, siProvRefreshCw, "刷新", st.loading) {
			a.pixLoadBotPages(st)
		}
		if sActText(c.Key("pg-new"), p, btnGhost, pixIPlus, "新建页面", st.newOpen) {
			st.newOpen = !st.newOpen
			if st.newContent == "" {
				st.newContent = "# 新页面\n\n在这里记录持续更新的报告、看板或跟踪清单。"
			}
		}
	}, func() {
		if st.err != "" {
			ui.Text(c, st.err).FontSize(12).TextColor(p.Destructive).Padding(6, 12)
		}
		if st.newOpen {
			sBlock(c, p, func() {
				ui.Column(c).Gap(8).Children(func() {
					g3ShellInput(c.Key("pg-new-slug"), p, &st.newSlug, "页面标识（如 weekly-report）").Label("页面标识")
					g5Textarea(c.Key("pg-new-body"), p, &st.newContent, "输入 Markdown 内容（可选 <!-- routine: jobId --> 关联定时任务）", 120).Label("页面内容")
					ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
						if g4Btn(c.Key("pg-new-cancel"), p, g4B{v: g4Outline, label: "取消"}).Clicked() {
							st.newOpen = false
						}
						disabled := st.busy || strings.TrimSpace(st.newSlug) == ""
						if g4Btn(c.Key("pg-new-save"), p, g4B{v: g4Primary, label: "保存页面", disabled: disabled}).Clicked() {
							a.pixSaveBotPage(st, st.newSlug, st.newContent)
						}
					})
				})
			})
		}
		if st.openSlug != "" {
			sBlock(c, p, func() {
				ui.Column(c).Gap(10).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, st.openTitle).FontSize(14).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
						if st.openRoutine != "" && a.client != nil {
							if sButton(c.Key("pg-run-rt"), p, btnOutlineSm, "运行关联任务", false).Clicked() {
								rid := st.openRoutine
								go func() {
									err := a.client.CronRun(a.ctx, rid)
									a.update(func() {
										if err != nil {
											a.showToast("触发失败：" + d6ErrText(err))
										} else {
											a.showToast("已触发关联定时任务")
										}
									})
								}()
							}
						}
						editLabel := "编辑"
						if st.editing {
							editLabel = "预览"
						}
						if sButton(c.Key("pg-edit-tog"), p, btnOutlineSm, editLabel, false).Clicked() {
							st.editing = !st.editing
						}
						if sButton(c.Key("pg-copy"), p, btnOutlineSm, "复制", false).Clicked() {
							c.WriteClipboard(st.openContent)
							a.showToast("已复制页面内容")
						}
						if sButton(c.Key("pg-del"), p, btnOutlineSm, "删除", st.busy).Clicked() {
							a.pixDeleteBotPage(st, st.openSlug)
						}
						if sButton(c.Key("pg-close"), p, btnGhost, "关闭", false).Clicked() {
							st.openSlug = ""
						}
					})
					if st.editing {
						g5Textarea(c.Key("pg-ed-body"), p, &st.openContent, "Markdown 内容", 180).Label("编辑页面")
						ui.Row(c).Justify(ui.End).Children(func() {
							if g4Btn(c.Key("pg-ed-save"), p, g4B{v: g4Primary, label: "保存修改", disabled: st.busy}).Clicked() {
								a.pixSaveBotPage(st, st.openSlug, st.openContent)
							}
						})
					} else {
						ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(p.Muted.Alpha(0.4)).Border(1, p.Border.Alpha(0.6)).Children(func() {
							ui.Text(c, st.openContent).FontSize(12.5).LineHeight(1.55).TextColor(p.Foreground).Selectable()
						})
					}
				})
			})
		}
		switch {
		case st.loading && len(st.pages) == 0:
			sLoadingRow(c, p)
		case len(st.pages) == 0 && !st.newOpen:
			sEmptyRow(c, p, "暂无持久页面", "让机器人在对话中把报告/看板保存为页面，或点击右上角“新建页面”。")
		}
		for _, pg := range st.pages {
			pgItem := pg
			sub := pgItem.Excerpt
			if sub == "" {
				sub = pgItem.Slug + ".md"
			}
			if pgItem.RoutineID != "" {
				sub = "已关联定时任务 · " + sub
			}
			row := sItemRow(c, p, "pg-"+pgItem.Slug, sItem{
				icon: luFolder,
				name: pgItem.Title,
				sub:  sub,
				acts: func(op float32) {
					if sItemAct(c.Key("open"), p, hdsIPencil, "打开", op) {
						a.pixOpenBotPage(st, pgItem.Slug)
					}
					if sItemDel(c.Key("del"), p, luTrash2, "删除", op) {
						a.pixDeleteBotPage(st, pgItem.Slug)
					}
				},
			})
			if row.Clicked() {
				a.pixOpenBotPage(st, pgItem.Slug)
			}
		}
	})

	fileCount := ""
	if len(st.files) > 0 {
		fileCount = fmt.Sprintf("%d", len(st.files))
	}
	sGroup(c.Key("bd-lib-files"), p, "工作区成果文件"+func() string {
		if fileCount == "" {
			return ""
		}
		return " · " + fileCount
	}(), func() {
		if len(st.files) == 0 {
			sEmptyRow(c, p, "暂无成果文件", "机器人在专属工作区生成的报告、表格或脚本会汇总在这里。")
			return
		}
		for _, f := range st.files {
			fi := f
			row := sItemRow(c, p, "lib-"+fi.RelPath, sItem{
				icon: luFolder,
				name: fi.Name,
				sub:  fmt.Sprintf("%s · %s", fi.RelPath, pixFormatBytes(fi.Size)),
			})
			if row.Clicked() {
				c.WriteClipboard(fi.RelPath)
				a.showToast("已复制文件路径：" + fi.RelPath)
			}
		}
	})
}
