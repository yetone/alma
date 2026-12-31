package app

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The backend gets a deadline (X: DgdOahd58462): a server that never came
// up, or never gave the chats, left the sidebar spinning and the model
// picker empty with nothing to say so, until a reboot. Past bkWaitFor
// without a connection and the chat list, the main pane says the server is
// not answering, with Retry (the app starts again, and with it the server:
// sidecar/fa6_claim.go replaces one left over) and the log folder.

const bkWaitFor = 30 * time.Second

// BackendDeadline starts the backend's clock, as the app starts its server.
func (a *App) BackendDeadline() {
	time.AfterFunc(bkWaitFor, func() {
		a.bkOverdue.Store(true)
		a.update(func() {})
	})
}

// bkStuck reports whether the backend is overdue: no connection, or no chat
// list from it yet.
func (a *App) bkStuck() bool {
	return a.backendErr == "" && a.bkOverdue.Load() && (a.client == nil || !a.threadsReady)
}

// bkPanel is the main pane when the server did not start or does not answer.
func (a *App) bkPanel(c *ui.Context, p *theme.Palette) {
	ui.Column(c).Grow(1).Gap(8).Padding(32).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		if a.backendErr != "" {
			title := a.brandReplace(i18n.T("chat.serverDidNotStart", "The Alma server didn't start"))
			if a.easytierMode {
				title = "无法连接到 " + a.brandName() + " 服务端"
			}
			ui.Text(c, title).FontWeight(600).FontSize(textBody)
			ui.Text(c, a.backendErr).Selectable().FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).MaxWidth(560)
		} else {
			title := a.brandReplace(i18n.T("chat.serverNotAnswering", "The Alma server isn't answering"))
			if a.easytierMode {
				title = a.brandName() + " 服务端暂无响应"
			}
			ui.Text(c, title).FontWeight(600).FontSize(textBody)
		}
		ui.Row(c.Key("bk-actions")).Gap(8).Margin(8, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			retryLabel := i18n.T("chat.loadRetry", "Retry")
			logsLabel := i18n.T("settings.general.openLogFolder", "Open log folder")
			if a.easytierMode {
				retryLabel = "重试"
				logsLabel = "打开日志"
			}
			if sButton(c.Key("bk-retry"), p, btnPrimary, retryLabel, false).Shrink(0).Clicked() {
				if a.easytierMode && a.etCtrl != nil && a.etCtrl.Reconnect != nil && a.etCtrl.Config != nil {
					if cfg := a.etCtrl.Config(); cfg != nil {
						a.backendErr = ""
						go func() {
							if err := a.etCtrl.Reconnect(cfg); err != nil {
								a.update(func() { a.SetBackendError(err) })
							}
						}()
					} else {
						mygo.App.Relaunch()
					}
				} else {
					mygo.App.Relaunch()
				}
			}
			if a.easytierMode && sButton(c.Key("bk-netcfg"), p, btnOutline, "网络配置", false).Shrink(0).Clicked() {
				a.showSettings("general", "")
			}
			if sButton(c.Key("bk-logs"), p, btnOutline, logsLabel, false).Shrink(0).Clicked() {
				fa6OpenLogs() // fa6_logs.go
			}
		})
	})
}
