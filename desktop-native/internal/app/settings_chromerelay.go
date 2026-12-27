package app

import (
	"errors"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The browser extension: whether it is connected and in which browser, the
// chat's guide to adding it while it isn't (browser_guide.go), and under
// Advanced what hardly anyone needs: the token (the extension reads it from
// its folder), the folder, and a Chromium started with the extension in it.

func init() {
	settingsPages["chromeRelay"] = (*App).settingsChromeRelay
}

type chromeRelayState struct {
	tokenLoaded bool
	tokenBusy   bool
	token       string

	copied                  int // generation of the 2s "Copied" flash; 0 = off
	pathCopied              int
	copyGen                 int
	regenerating, launching bool
	launchError             string
}

// chromeRelayFlash sets *flag for 2s (setCopied(true) … setTimeout).
func (a *App) chromeRelayFlash(st *chromeRelayState, flag *int) {
	st.copyGen++
	gen := st.copyGen
	*flag = gen
	time.AfterFunc(2*time.Second, func() {
		a.update(func() {
			if *flag == gen {
				*flag = 0
			}
		})
	})
}

func (a *App) settingsChromeRelay(c *ui.Context, p *theme.Palette) {
	T := i18n.T
	a.bgdSync()
	status := a.bgd.status
	state := bgdNow(bgdInstall, status, a.bgd.again)
	sgStack(c, func() {
		sGroup(c.Key("cr-status"), p, "", func() {
			lead := ""
			if state == bgdReady { // until then the guide says it
				lead = T("browserGuide.lead", "Alma works in a tab group of its own and leaves your tabs alone.")
			}
			sRow(c, p, T("settings.chromeRelay.title", "Browser Extension"), lead, func() {
				if status == nil {
					return
				}
				dot, label := p.MutedForeground.Alpha(.5), T("settings.chromeRelay.disconnected", "Not connected")
				if status.Connected {
					dot, label = g5Green500, T("settings.chromeRelay.connected", "Connected")
					if status.Browser != "" {
						label = T("browserGuide.connected", "Connected to {{browser}}", "browser", bgdName(status.Browser))
					}
				}
				if status.Outdated {
					dot, label = g5Yellow500, T("browserGuide.outdatedTitle", "Reload the extension once")
				}
				g5Dot(c, dot)
				ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).NoWrap()
			})
		})
		if status != nil && state != bgdReady {
			a.bgdCard(c.Key("cr-guide"), p, nil, "", state, false)
		}
		sAdvanced(c, p, "chromeRelay", nil, func() { a.chromeRelayAdvanced(c, p) })
	})
}

func (a *App) chromeRelayAdvanced(c *ui.Context, p *theme.Palette) {
	st := pageState[chromeRelayState](&a.sw, "chromeRelay")
	T, client := i18n.T, a.client
	if !st.tokenLoaded && !st.tokenBusy && client != nil {
		st.tokenBusy = true
		go func() {
			tok, err := client.ChromeRelayToken(a.ctx)
			a.update(func() {
				st.tokenBusy = false
				st.tokenLoaded = true
				if err == nil {
					st.token = tok
				}
			})
		}()
	}
	if s := a.bgd.status; s != nil && s.ExtensionPath != "" {
		sRow(c.Key("cr-folder"), p, T("settings.chromeRelay.extensionPath", "Extension Folder"), s.ExtensionPath, func() {
			icon, label := siChromeRelayCopy, T("settings.chromeRelay.copy", "Copy")
			if st.pathCopied != 0 {
				icon, label = siChromeRelayCheck, T("settings.chromeRelay.copied", "Copied")
			}
			if g5Button(c.Key("cr-copy-path"), p, g5Btn{v: g5Outline, sm: true, icon: icon, iconGap: 4.875}, label).Clicked() {
				c.WriteClipboard(s.ExtensionPath)
				a.chromeRelayFlash(st, &st.pathCopied)
			}
			if a.ux59Local() && g5Button(c.Key("cr-reveal"), p, g5Btn{v: g5Outline, sm: true}, fileRevealLabel()).Clicked() {
				fileReveal(s.ExtensionPath)
			}
		})
	}
	sRow(c.Key("cr-token"), p, T("settings.chromeRelay.authToken", "Auth Token"), T("settings.chromeRelay.tokenDescription", "The extension reads it from its folder."), func() {
		icon, label := siChromeRelayCopy, T("settings.chromeRelay.copy", "Copy")
		if st.copied != 0 {
			icon, label = siChromeRelayCheck, T("settings.chromeRelay.copied", "Copied")
		}
		if g5Button(c.Key("cr-copy-token"), p, g5Btn{v: g5Outline, sm: true, icon: icon, iconGap: 4.875, disabled: st.token == ""}, label).Clicked() && st.token != "" {
			c.WriteClipboard(st.token)
			a.chromeRelayFlash(st, &st.copied)
		}
		if g5Button(c.Key("cr-regen"), p, g5Btn{v: g5DestructiveOutline, sm: true, icon: siChromeRelayRefreshCw, iconGap: 4.875, spin: st.regenerating,
			disabled: st.regenerating}, T("settings.chromeRelay.regenerate", "Regenerate")).Clicked() && !st.regenerating && client != nil {
			a.g5Confirm(T("settings.chromeRelay.regenerateConfirm", ""), func() {
				st.regenerating = true
				go func() {
					tok, err := client.ChromeRelayRegenerateToken(a.ctx)
					a.update(func() {
						st.regenerating = false
						if err == nil && tok != "" {
							st.token = tok
						}
					})
				}()
			})
		}
	})
	sRowOf(c.Key("cr-launch"), p, sRowSpec{title: T("settings.chromeRelay.launchWithExtension", "Start Chromium with the extension"),
		desc: T("settings.chromeRelay.launchDescription", ""), alert: st.launchError, control: func() {
			if g5Button(c.Key("cr-launch-btn"), p, g5Btn{v: g5Outline, sm: true, icon: siChromeRelayChrome, iconGap: 4.875, spin: st.launching,
				disabled: st.launching || client == nil}, T("settings.chromeRelay.launchChrome", "Start")).Clicked() && !st.launching && client != nil {
				st.launching, st.launchError = true, ""
				go func() {
					err := client.ChromeRelayLaunchChrome(a.ctx)
					a.update(func() {
						st.launching = false
						if err != nil {
							st.launchError = chromeRelayLaunchText(err)
						}
					})
				}()
			}
		}})
}

func chromeRelayLaunchText(err error) string {
	var le *api.ChromeRelayLaunchError
	if errors.As(err, &le) {
		switch le.Code {
		case "LOAD_EXTENSION_UNSUPPORTED":
			return i18n.T("settings.chromeRelay.launchUnsupported", "")
		case "CHROME_NOT_FOUND":
			return i18n.T("settings.chromeRelay.launchNotFound", "")
		}
	}
	return i18n.T("settings.chromeRelay.launchFailed", "")
}
