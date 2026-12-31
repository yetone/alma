package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type pixVNCState struct {
	open         bool
	docked       bool
	status       *api.VNCStatus
	loading      bool
	busy         bool
	err          string
	urlInput     string
	view         *mygo.WebView
	viewLoaded   bool
	viewCreating bool
	viewURL      string
	lastPoll     time.Time
}

func (a *App) pixOpenVNC() {
	a.settingsOpen = false
	a.pixUI.appsOpen = false
	a.pixUI.botDetailsID = ""
	a.pixUI.newBotOpen = false
	a.pixUI.accountMenuOpen = false
	a.pixUI.newMenuOpen = false
	a.pixUI.vnc.open = true
	a.pixUI.vnc.docked = true
	a.pixUI.vnc.err = ""
	a.pixVNCRefresh()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) pixToggleVNCPanel() {
	if a.pixUI.vnc.open {
		a.pixCloseVNC()
		return
	}
	a.pixOpenVNC()
}

func (a *App) pixCloseVNC() {
	a.pixUI.vnc.open = false
	a.pixUI.vnc.docked = false
	a.pixVNCDestroyView()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) pixVNCDestroyView() {
	st := &a.pixUI.vnc
	if st.view != nil {
		v := st.view
		st.view = nil
		st.viewLoaded = false
		st.viewCreating = false
		st.viewURL = ""
		go v.Destroy()
	}
}

func (a *App) pixVNCViewerURL() string {
	base := ""
	if a.client != nil {
		base = strings.TrimRight(a.client.Base, "/")
	}
	path := "/api/vnc/viewer/pix-vnc.html"
	takeover := "0"
	if a.pixUI.vnc.status != nil {
		if a.pixUI.vnc.status.ViewerPath != "" {
			path = a.pixUI.vnc.status.ViewerPath
		}
		if a.pixUI.vnc.status.Takeover {
			takeover = "1"
		}
	}
	return base + path + "?takeover=" + takeover
}

func (a *App) pixVNCRefresh() {
	st := &a.pixUI.vnc
	client := a.client
	if client == nil || st.loading {
		return
	}
	st.loading = true
	st.lastPoll = time.Now()
	go func() {
		res, err := client.VNCStatus(a.ctx)
		a.update(func() {
			st.loading = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.err = ""
			st.status = res
			if res != nil && st.urlInput == "" && res.CurrentURL != "" {
				st.urlInput = res.CurrentURL
			}
			if res != nil && !res.Running {
				a.pixVNCDestroyView()
			} else if res != nil && res.Running && st.open {
				a.pixVNCSyncTakeover(res.Takeover)
			}
		})
	}()
}

func (a *App) pixVNCEnsureView(viewerURL string) {
	st := &a.pixUI.vnc
	if a.win == nil || viewerURL == "" {
		return
	}
	if st.view != nil {
		if st.viewURL != viewerURL && !strings.HasPrefix(st.viewURL, strings.Split(viewerURL, "?")[0]) {
			st.viewURL = viewerURL
			v := st.view
			go func() { _ = v.Page().LoadURL(viewerURL) }()
		}
		return
	}
	if st.viewCreating {
		return
	}
	st.viewCreating = true
	st.viewLoaded = false
	st.viewURL = viewerURL
	win := a.win
	go func() {
		v, err := win.NewWebView(mygo.WebViewOptions{
			Page: mygo.PageOptions{Untrusted: true},
		})
		if err != nil {
			a.update(func() {
				st.viewCreating = false
				st.err = "创建内嵌浏览器视图失败：" + err.Error()
			})
			return
		}
		v.Page().OnDidFinishLoad(func() {
			a.update(func() {
				st.viewLoaded = true
				if st.status != nil {
					a.pixVNCSyncTakeover(st.status.Takeover)
				}
			})
		})
		_ = v.Page().LoadURL(viewerURL)
		a.update(func() {
			st.viewCreating = false
			if !st.open {
				go v.Destroy()
				return
			}
			st.view = v
		})
	}()
}

func (a *App) pixVNCSyncTakeover(active bool) {
	st := &a.pixUI.vnc
	if st.view == nil || !st.viewLoaded {
		return
	}
	v := st.view
	go func() {
		_, _ = v.Page().Eval(fmt.Sprintf("window.__pixSetTakeover && window.__pixSetTakeover(%v)", active))
	}()
}

func (a *App) pixVNCStart(takeover bool) {
	st := &a.pixUI.vnc
	client := a.client
	if client == nil || st.busy {
		return
	}
	target := strings.TrimSpace(st.urlInput)
	if target == "" {
		target = "https://www.google.com"
	}
	st.busy = true
	st.err = ""
	go func() {
		res, err := client.VNCStart(a.ctx, target, takeover)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = "启动浏览器失败：" + d6ErrText(err)
				return
			}
			st.status = res
			if res != nil && res.CurrentURL != "" {
				st.urlInput = res.CurrentURL
			}
			if st.open {
				a.pixVNCEnsureView(a.pixVNCViewerURL())
			}
		})
	}()
}

func (a *App) pixVNCStop() {
	st := &a.pixUI.vnc
	client := a.client
	if client == nil || st.busy {
		return
	}
	st.busy = true
	st.err = ""
	a.pixVNCDestroyView()
	go func() {
		res, err := client.VNCStop(a.ctx)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = "停止浏览器失败：" + d6ErrText(err)
				return
			}
			st.status = res
		})
	}()
}

func (a *App) pixVNCNavigate() {
	st := &a.pixUI.vnc
	client := a.client
	target := strings.TrimSpace(st.urlInput)
	if client == nil || target == "" || st.busy {
		return
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "https://" + target
		st.urlInput = target
	}
	st.busy = true
	st.err = ""
	go func() {
		res, err := client.VNCNavigate(a.ctx, target)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = "跳转失败：" + d6ErrText(err)
				return
			}
			st.status = res
			if res != nil && res.Running && st.open {
				a.pixVNCEnsureView(a.pixVNCViewerURL())
			}
		})
	}()
}

func (a *App) pixVNCToggleTakeover() {
	st := &a.pixUI.vnc
	client := a.client
	if client == nil || st.status == nil || !st.status.Running || st.busy {
		return
	}
	next := !st.status.Takeover
	st.busy = true
	st.err = ""
	go func() {
		res, err := client.VNCTakeover(a.ctx, next, "user")
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = "切换控制权失败：" + d6ErrText(err)
				return
			}
			st.status = res
			a.pixVNCSyncTakeover(next)
		})
	}()
}

func (a *App) pixVNCStatusStyle(p *theme.Palette) (dotCol ui.Color, statusText string, running, takeover bool) {
	st := &a.pixUI.vnc
	running = st.status != nil && st.status.Running
	takeover = running && st.status.Takeover
	dotCol = p.MutedForeground.Alpha(0.6)
	statusText = "未启动"
	if running && takeover {
		dotCol = ui.Hex("#d97706")
		if p.Dark {
			dotCol = ui.Hex("#fbbf24")
		}
		statusText = "已接管 · 可操作"
	} else if running {
		dotCol = ui.Hex("#16a34a")
		if p.Dark {
			dotCol = ui.Hex("#4ade80")
		}
		statusText = "运行中 · 观察模式"
	}
	return dotCol, statusText, running, takeover
}

// pixComputerSidePanel renders the persistent right-hand Bot Computer preview
// panel alongside the chat view when docked.
func (a *App) pixComputerSidePanel(c *ui.Context, p *theme.Palette) {
	st := &a.pixUI.vnc
	if !a.easytierMode || !st.open || !st.docked {
		return
	}
	if st.status != nil && st.status.Running && st.view == nil && !st.viewCreating {
		a.pixVNCEnsureView(a.pixVNCViewerURL())
	}
	if !st.loading && time.Since(st.lastPoll) > 5*time.Second && a.client != nil {
		a.pixVNCRefresh()
	}
	ww, _ := c.Size()
	panelW := min(float32(460), max(float32(360), (ww-240)*0.40))
	dotCol, statusText, running, takeover := a.pixVNCStatusStyle(p)
	egressTxt := "出口：云端直连"
	if r := a.pixRoutingDevice(); r != nil {
		egressTxt = "出口：经「" + r.Name + "」路由"
	}

	ui.Column(c.Key("pix-vnc-side")).Width(panelW).Shrink(0).FillHeight().
		Background(p.Background).BorderWidth(0, 0, 0, 1).BorderColor(p.Border).Children(func() {
		// Header
		ui.Row(c).Shrink(0).Padding(10, 12).Gap(7).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.65)).Children(func() {
			ui.Icon(c, pixIMonitor).Size(14, 14).TextColor(p.Foreground.Alpha(0.85)).Shrink(0)
			ui.Text(c, "Bot 的电脑").FontSize(13).FontWeight(600).TextColor(p.Foreground).NoWrap()
			ui.Row(c).AlignItems(ui.Center).Gap(4).Padding(2, 7).Radius(999).Background(dotCol.Alpha(0.14)).Shrink(0).Children(func() {
				ui.Box(c).Size(6, 6).ForceRadius(3).Background(dotCol)
				ui.Text(c, statusText).FontSize(10.5).FontWeight(500).TextColor(dotCol).NoWrap()
			})
			ui.Spacer(c)
			if g4Btn(c.Key("pix-vnc-expand"), p, g4B{v: g4Outline, label: "放大"}).Clicked() {
				st.docked = false
			}
			a.pixCloseCircleBtn(c, p, "pix-vnc-side-close", func() { a.pixCloseVNC() })
		})
		// URL + Action bar
		ui.Row(c).Shrink(0).Padding(8, 12).Gap(6).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
			in := g3ShellInput(c.Key("pix-vnc-side-url"), p, &st.urlInput, "输入网址…").Label("网址").Grow(1).MinWidth(80)
			if in.Submitted() {
				a.pixVNCNavigate()
			}
			if g4Btn(c.Key("pix-vnc-side-go"), p, g4B{v: g4Outline, label: "前往", disabled: st.busy || strings.TrimSpace(st.urlInput) == ""}).Clicked() {
				a.pixVNCNavigate()
			}
			if running {
				togLabel, togVar := "接管控制", g4Primary
				if takeover {
					togLabel, togVar = "归还给 Bot", g4Outline
				}
				if g4Btn(c.Key("pix-vnc-side-tog"), p, g4B{v: togVar, label: togLabel, disabled: st.busy}).Clicked() {
					a.pixVNCToggleTakeover()
				}
				if g4Btn(c.Key("pix-vnc-side-stop"), p, g4B{v: g4Outline, label: "停止", disabled: st.busy}).Clicked() {
					a.pixVNCStop()
				}
			} else {
				if g4Btn(c.Key("pix-vnc-side-start"), p, g4B{v: g4Primary, label: "启动", disabled: st.busy}).Clicked() {
					a.pixVNCStart(true)
				}
			}
		})
		if st.err != "" {
			ui.Row(c).Shrink(0).Padding(6, 12).Background(p.Destructive.Alpha(0.1)).Children(func() {
				ui.Text(c, st.err).FontSize(11.5).TextColor(p.Destructive)
			})
		}
		// Live Viewport
		ui.Column(c).Grow(1).FillWidth().MinHeight(0).Background(ui.Hex("#0f1115")).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if !running {
				ui.Column(c).MaxWidth(320).Padding(22, 24).Radius(14).Background(p.Card).Border(1, p.Border).
					AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(44, 44).ForceRadius(22).Background(p.Muted).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, pixIMonitor).Size(20, 20).TextColor(p.Foreground.Alpha(0.85))
					})
					ui.Text(c, "实时浏览器预览").FontSize(14.5).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, "常驻右侧边栏观看 Bot 操作，遇到登录或验证码时可一键接管。").
						FontSize(12).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Center)
					btnLabel := "启动并预览"
					if st.busy {
						btnLabel = "正在启动…"
					}
					if g4Btn(c.Key("pix-vnc-side-hero"), p, g4B{v: g4Primary, label: btnLabel, disabled: st.busy}).Clicked() {
						a.pixVNCStart(true)
					}
				})
				return
			}
			if st.view != nil {
				ui.WebView(c.Key("pix-vnc-wv"), st.view).Grow(1).FillWidth()
				return
			}
			ui.Column(c).Padding(18, 22).Radius(12).Background(ui.RGBA(24, 24, 27, 0.9)).
				Border(1, ui.RGBA(255, 255, 255, 0.14)).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "正在连接 noVNC 视频流…").FontSize(12).TextColor(ui.Hex("#a1a1aa"))
			})
		})
		// Footer strip
		ui.Row(c).Shrink(0).Padding(8, 12).Gap(8).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			ui.Text(c, egressTxt).FontSize(11).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if g4Btn(c.Key("pix-vnc-side-ext"), p, g4B{v: g4Outline, label: "外部打开"}).Clicked() {
				openExternal(a.pixVNCViewerURL())
			}
		})
	})
}

func (a *App) pixVNCModal(c *ui.Context, p *theme.Palette) {
	st := &a.pixUI.vnc
	if !st.open || st.docked {
		return
	}
	if st.status != nil && st.status.Running && st.view == nil && !st.viewCreating {
		a.pixVNCEnsureView(a.pixVNCViewerURL())
	}
	if !st.loading && time.Since(st.lastPoll) > 5*time.Second && a.client != nil {
		a.pixVNCRefresh()
	}

	left, _, _ := a.pixModalArea(c)
	backdrop := ui.ButtonBase(c.Key("pix-vnc-backdrop")).Absolute().Left(left).Top(0).Right(0).Bottom(0).
		Background(ui.RGBA(0, 0, 0, 0.24)).Label("关闭实时浏览器")
	if backdrop.Clicked() {
		a.pixCloseVNC()
		return
	}

	w, h := a.pixModalCardBounds(c, 1060, 740)
	dotCol, statusText, running, takeover := a.pixVNCStatusStyle(p)

	ui.Column(c.Key("pix-vnc-wrap")).Absolute().Left(left).Right(0).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
		ui.Column(c.Key("pix-vnc-card")).Width(w).Height(h).Radius(16).
			Background(p.Background).Border(1, p.Border).Clip().
			Shadow(0, 18, 52, 0, ui.RGBA(0, 0, 0, 0.2)).Children(func() {
			// Control toolbar
			ui.Row(c).Shrink(0).Padding(12, 16).Gap(8).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.65)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(3, 9).Radius(999).Background(dotCol.Alpha(0.14)).Shrink(0).Children(func() {
					ui.Box(c).Size(6.5, 6.5).ForceRadius(3.5).Background(dotCol)
					ui.Text(c, statusText).FontSize(11.5).FontWeight(500).TextColor(dotCol).NoWrap()
				})
				in := g3ShellInput(c.Key("pix-vnc-url"), p, &st.urlInput, "输入网址，如 https://github.com").Label("网址").Grow(1)
				if in.Submitted() {
					a.pixVNCNavigate()
				}
				if g4Btn(c.Key("pix-vnc-go"), p, g4B{v: g4Outline, label: "前往", disabled: st.busy || strings.TrimSpace(st.urlInput) == ""}).Clicked() {
					a.pixVNCNavigate()
				}
				if running {
					togLabel := "接管控制"
					togVariant := g4Primary
					if takeover {
						togLabel = "归还给 Bot"
						togVariant = g4Outline
					}
					if g4Btn(c.Key("pix-vnc-tog"), p, g4B{v: togVariant, label: togLabel, disabled: st.busy}).Clicked() {
						a.pixVNCToggleTakeover()
					}
					if g4Btn(c.Key("pix-vnc-ext"), p, g4B{v: g4Outline, label: "外部打开"}).Clicked() {
						openExternal(a.pixVNCViewerURL())
					}
					if g4Btn(c.Key("pix-vnc-stop"), p, g4B{v: g4Outline, label: "停止", disabled: st.busy}).Clicked() {
						a.pixVNCStop()
					}
				} else {
					if g4Btn(c.Key("pix-vnc-start-top"), p, g4B{v: g4Primary, label: "启动", disabled: st.busy}).Clicked() {
						a.pixVNCStart(true)
					}
				}
				if g4Btn(c.Key("pix-vnc-dock"), p, g4B{v: g4Outline, label: "停靠右侧"}).Clicked() {
					st.docked = true
				}
				a.pixCloseCircleBtn(c, p, "pix-vnc-close", func() { a.pixCloseVNC() })
			})

			if st.err != "" {
				ui.Row(c).Shrink(0).Padding(8, 16).Background(p.Destructive.Alpha(0.1)).Children(func() {
					ui.Text(c, st.err).FontSize(12).TextColor(p.Destructive)
				})
			}

			// Viewer body
			ui.Column(c).Grow(1).FillWidth().MinHeight(0).Background(ui.Hex("#0f1115")).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				if !running {
					ui.Column(c).MaxWidth(420).Padding(28, 32).Radius(16).Background(p.Card).Border(1, p.Border).
						AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Box(c).Size(54, 54).ForceRadius(27).Background(p.Muted).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, pixIMonitor).Size(24, 24).TextColor(p.Foreground.Alpha(0.85))
						})
						ui.Text(c, "云端实时浏览器（VNC 接管）").FontSize(16).FontWeight(600).TextColor(p.Foreground)
						ui.Text(c, "在服务端容器中启动持久化 Chromium。当机器人遇到需要登录、二次验证或验证码的网站时，可在此直接接管操作。").
							FontSize(12.5).LineHeight(1.55).TextColor(p.MutedForeground).TextAlign(ui.Center)
						if st.status != nil && !st.status.Available {
							ui.Text(c, "服务端缺少依赖："+strings.Join(st.status.MissingBins, ", ")).FontSize(11.5).TextColor(p.Destructive)
						}
						btnLabel := "启动并接管浏览器"
						if st.busy {
							btnLabel = "正在启动…"
						}
						if g4Btn(c.Key("pix-vnc-hero-start"), p, g4B{v: g4Primary, label: btnLabel, disabled: st.busy}).Clicked() {
							a.pixVNCStart(true)
						}
					})
					return
				}
				if st.view != nil {
					ui.WebView(c.Key("pix-vnc-wv"), st.view).Grow(1).FillWidth()
					return
				}
				ui.Column(c).Padding(24, 28).Radius(14).Background(ui.RGBA(24, 24, 27, 0.9)).
					Border(1, ui.RGBA(255, 255, 255, 0.14)).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, fmt.Sprintf("实时浏览器运行中（%d×%d）", st.status.Width, st.status.Height)).FontSize(14).FontWeight(600).TextColor(ui.Hex("#f4f4f5"))
					if st.status.CurrentURL != "" {
						ui.Text(c, st.status.CurrentURL).FontSize(12).TextColor(ui.Hex("#a1a1aa")).MaxLines(1)
					}
					ui.Text(c, "正在连接 noVNC 视频流…").FontSize(11.5).TextColor(ui.Hex("#a1a1aa"))
				})
			})

			// Footer guidance
			ui.Row(c).Shrink(0).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Text(c, "登录 Cookie 持久保存在当前账号的容器目录内，该账号的机器人通过 CDP 共享此浏览器；操作完成后点击「归还给 Bot」即可继续任务。").
					FontSize(11.5).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
		})
	})
}
