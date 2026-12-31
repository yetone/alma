package app

// Quick Chat's Hummingbird UI (src/pages/QuickChat.tsx HummingbirdAppChip,
// src/components/AccessibilityRequestModal.tsx) and the capture flow that
// feeds it (electron/main.ts kickoffQuickChatCapture). The probe is in
// hb_probe*.go.

import (
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Test seams over the OS probe.
var (
	hbFrontFn    = hbFrontAppOS
	hbTraverseFn = hbTraverseOS
	hbIconFn     = hbAppIconOS
	hbAXGranted  = hbAXGrantedOS
	hbRequestAX  = func() { permRequest("accessibility") } // startFlow: prompt + deeplink + Permiso overlay
	hbPollEvery  = 1500 * time.Millisecond                 // accessibilityPermission.ts's status poll
	// hbAutoModal gates the "needs Accessibility" check after a send (the
	// server's quick-chat-needs-ax-permission ping).
	hbAutoModal = true
)

// hbCaptureThen is showQuickChatWindow / ready-to-show: capture the
// frontmost app while it is still the user's, then show. a is the main
// window's App; show runs on its UI thread. The traversal and the icon
// arrive later and refresh the chip.
func (a *App) hbCaptureThen(show func()) {
	if !hbSupported {
		show()
		return
	}
	hbQc.mu.Lock()
	hbQc.seq++
	seq := hbQc.seq
	hbQc.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.hbCapture(seq)
	}()
	go func() {
		// The front read is bounded (~250ms); the first one may wait for
		// swiftc, so never hold the window back for long.
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
		a.update(show)
	}()
}

// hbCapture is kickoffQuickChatCapture's body (off the UI thread).
func (a *App) hbCapture(seq int) {
	f := hbFrontFn(hbFrontTimeoutMs)
	if hbIsOwnApp(f, os.Getpid()) {
		f = nil // don't capture ourselves
	}
	if !hbSetFront(seq, f) {
		return // superseded
	}
	a.hbRefresh()
	if f == nil {
		return
	}
	go func() {
		if img := hbIconFn(hbDeref(f.AppPath)); img != nil && hbSetIcon(seq, img) {
			a.hbRefresh()
		}
	}()
	if f.Pid == nil || *f.Pid == 0 {
		return
	}
	pid, bundle, u := *f.Pid, hbDeref(f.BundleID), hbDeref(f.URL)
	go func() {
		if t := hbTraverseFn(pid, bundle, u); t != nil && hbSetTraversal(seq, t) {
			a.hbRefresh()
		}
	}()
}

// hbRefresh redraws the Quick Chat window (a is either App).
func (a *App) hbRefresh() {
	if a.qw.quick {
		a.update(func() {})
		return
	}
	if q := a.qw.qc; q != nil && q.app != nil {
		q.app.update(func() {})
	}
}

// hbPlaceholder is the textarea's `Chat with {appName}…` while the
// context is included.
func (a *App) hbPlaceholder(def string) string {
	if s := a.c2QcPlaceholder(); s != "" { // c2_qc.go: no models / none picked
		return s
	}
	if !a.qw.quick || len(a.models) == 0 || a.pickModel() == "" {
		return def
	}
	f, _, _, included := hbSnapshot()
	if included && f != nil && hbDeref(f.AppName) != "" {
		return "Chat with " + *f.AppName + "…"
	}
	return def
}

// hbPayload adds hummingbirdContext to a Quick Chat generate_response
// (never to a steer), and raises the Accessibility modal when the server
// would ping quick-chat-needs-ax-permission for this send.
func (a *App) hbPayload(typ string, payload map[string]any) {
	if !a.qw.quick || typ != "generate_response" {
		return
	}
	f, t, _, included := hbSnapshot()
	if included {
		payload["hummingbirdContext"] = map[string]any{"frontApp": f, "traversal": t}
	}
	if !hbAutoModal || a.settingAt("general.quickChatInjectScreenContext") == false {
		return
	}
	if !included || (f == nil && t == nil) {
		a.x2HbServerProbe() // x2_hbprobe.go: the server probes on its own
		return
	}
	if hbNeedsAx(f, t) {
		a.hbShowAxModal()
	}
}

// hbShowAxModal is onNeedsAccessibilityPermission: open the modal while
// axStatus is not granted, polling the status as accessibility:status-
// changed does.
func (a *App) hbShowAxModal() {
	granted := hbAXGranted()
	hbQc.mu.Lock()
	hbQc.needsAx, hbQc.axDenied = true, !granted
	start := !hbQc.pollActive && !granted
	if start {
		hbQc.pollActive = true
	}
	hbQc.mu.Unlock()
	if start {
		go a.hbPollAX()
	}
}

func (a *App) hbPollAX() {
	for {
		time.Sleep(hbPollEvery)
		g := hbAXGranted()
		hbQc.mu.Lock()
		changed := hbQc.axDenied == g
		hbQc.axDenied = !g
		if g {
			hbQc.needsAx, hbQc.opening = false, false
		}
		stop := g || !hbQc.needsAx
		if stop {
			hbQc.pollActive = false
		}
		hbQc.mu.Unlock()
		if changed {
			a.hbRefresh()
		}
		if stop {
			return
		}
	}
}

// ---- the chip ----

func hbToggleIncluded() {
	hbQc.mu.Lock()
	hbQc.excluded = !hbQc.excluded
	hbQc.mu.Unlock()
}

// hbChip is HummingbirdAppChip, above the composer.
func (a *App) hbChip(c *ui.Context, p *theme.Palette) {
	if !a.qw.quick {
		return
	}
	f, t, icon, included := hbSnapshot()
	if f == nil || hbDeref(f.AppName) == "" {
		return
	}
	const lh = 1.25 // leading-tight
	border, bg := p.Border, p.Muted.Alpha(0.4)
	if !included {
		border, bg = p.Border.Alpha(0.4), ui.Color{}
	}
	chip := ui.Row(c.Key("hb-chip")).Margin(3.25, 6.5, 3.25, 6.5).Gap(6.5).AlignItems(ui.Center).
		Radius(radiusMd).Border(1, border).Background(bg).Padding(4.875, 6.5, 4.875, 6.5).
		Transition(colorFade(hoverDuration))
	if !included {
		chip.Opacity(0.6)
	}
	chip.Children(func() {
		if icon != nil {
			ui.Image(c, icon).Size(16.25, 16.25).Shrink(0).Radius(radiusXs).Fit(ui.Cover)
		} else {
			ui.Box(c).Size(16.25, 16.25).Shrink(0).Radius(radiusXs).Background(p.Muted)
		}
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(4.875).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, *f.AppName).FontSize(textXs).LineHeight(lh).FontWeight(500).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
				if sub := hbChipSubtitle(f); sub != "" {
					ui.Text(c, "· "+sub).FontSize(textXs).LineHeight(lh).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
				}
				if t != nil && t.Source == "ax" && t.Content != "" {
					ui.Text(c, "·✓").FontSize(textXs).LineHeight(lh).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
				}
			})
			if sel := hbChipSelection(f); sel != "" {
				full := strings.TrimSpace(*f.FocusedElement.TextSelection)
				ui.Text(c, sel).FontSize(textXs).LineHeight(lh).TextColor(p.MutedForeground.Alpha(0.8)).
					MaxLines(1).Ellipsis("…").MinWidth(0).Tooltip(full)
			}
		})
		label, tip, glyph := "Exclude app context", "Exclude this context from the next message", hbIEye
		if !included {
			label, tip, glyph = "Include app context", "Include this context", hbIEyeOff
		}
		b := ui.ButtonBase(c.Key("hb-toggle")).Padding(3.25, 3.25, 3.25, 3.25).Radius(radiusXs).Shrink(0).
			Label(label).Tooltip(tip)
		hov := b.Hovered()
		fg, hbg := p.MutedForeground, ui.Color{}
		if hov {
			fg, hbg = p.Foreground, p.Muted
		}
		b.Background(fadeColor(b, "bg", hbg, hoverDuration))
		b.Children(func() { ui.Icon(c, glyph).Size(11.375, 11.375).TextColor(fadeColor(b, "fg", fg, hoverDuration)) })
		if b.Clicked() {
			hbToggleIncluded()
		}
	})
}

// ---- AccessibilityRequestModal (appName "QuickChat") ----

var (
	hbZinc50   = ui.Hex("#fafafa")
	hbZinc100  = ui.Hex("#f4f4f5")
	hbZinc200  = ui.Hex("#e4e4e7")
	hbZinc400  = ui.Hex("#9f9fa9")
	hbZinc500  = ui.Hex("#71717b")
	hbBlue200  = ui.Hex("#bedbff")
	hbBlue400  = ui.Hex("#84a0c2")
	hbBlue500  = ui.Hex("#7089b0")
	hbWhite10  = ui.RGBA(255, 255, 255, 0.1)
	hbModalBg  = ui.RGBA(28, 28, 30, 0.94)
	hbModalDim = ui.RGBA(0, 0, 0, 0.35)
)

// hbModal is the in-window permission modal: it dims only Quick Chat.
func (a *App) hbModal(c *ui.Context, p *theme.Palette) {
	if !a.qw.quick {
		return
	}
	hbQc.mu.Lock()
	open, opening := hbQc.needsAx && hbQc.axDenied, hbQc.opening
	hbQc.mu.Unlock()
	if !open {
		return
	}
	const appName = "QuickChat"
	ww, _ := c.Size()
	root := ui.Box(c.Key("hb-modal")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
		AlignItems(ui.Center).Justify(ui.Center)
	frost(root, p, true, 8, hbModalDim)
	root.Children(func() {
		w := min(440, ww-26)
		card := ui.Column(c.Key("hb-card")).Width(w).AlignItems(ui.Center).Gap(13).Radius(13).Border(1, hbWhite10).
			Padding(19.5, 19.5, 19.5, 19.5).Shadow(0, 25, 50, -12, ui.RGBA(0, 0, 0, 0.25))
		frost(card, p, true, 28, hbModalBg)
		card.Children(func() {
			ui.Image(c, theme.AlmaIcon()).Size(52, 52).Shrink(0)
			ui.Column(c).Gap(4.875).AlignItems(ui.Center).FillWidth().Children(func() {
				ui.Text(c, i18n.T("a11yRequest.title", "Enable {{appName}} Live Context", "appName", appName)).
					FontSize(13).LineHeight(1.5).FontWeight(600).TextColor(hbZinc50).TextAlign(ui.Center).Wrap()
				ui.Text(c, i18n.T("a11yRequest.subtitle", "")).FontSize(13).LineHeight(1.375).TextColor(hbZinc400).
					TextAlign(ui.Center).Wrap().FillWidth()
			})
			ui.Row(c).FillWidth().Radius(9.75).Border(1, hbWhite10).Background(ui.RGBA(255, 255, 255, 0.05)).Clip().
				Padding(9.75, 9.75, 9.75, 9.75).Gap(9.75).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(29.25, 29.25).Shrink(0).Radius(6.5).Background(hbBlue500.Alpha(0.15)).
					InsetShadow(0, 0, 0, 1, ui.RGBA(114, 138, 175, 0.25)).Center().Children(func() {
					ui.Icon(c, hbIAccessibility).Size(16.25, 16.25).TextColor(hbBlue400)
				})
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, i18n.T("a11yRequest.permissionName", "Accessibility")).FontSize(textSm).LineHeight(1.25).
						FontWeight(500).TextColor(hbZinc100)
					ui.Text(c, i18n.T("a11yRequest.permissionDesc", "", "appName", appName)).FontSize(11).LineHeight(1.25).
						TextColor(hbZinc400).Wrap()
				})
				b := ui.ButtonBase(c.Key("hb-allow")).Radius(999).Padding(4.875, 11.375, 4.875, 11.375).Shrink(0).
					AlignItems(ui.Center).Gap(3.25)
				bg, fg := hbBlue500, ui.Hex("#ffffff")
				if opening {
					bg, fg = hbBlue500.Alpha(0.3), hbBlue200
					b.Disabled(true)
				} else if b.Hovered() {
					bg = hbBlue400
				}
				b.Background(fadeColor(b, "bg", bg, hoverDuration))
				b.Children(func() {
					if opening {
						ui.Icon(c, hbIExternalLink).Size(9.75, 9.75).TextColor(fg)
						ui.Text(c, i18n.T("a11yRequest.opening", "Opening…")).FontSize(textXs).LineHeight(lhXs).FontWeight(600).TextColor(fg)
					} else {
						ui.Text(c, i18n.T("a11yRequest.allow", "Allow")).FontSize(textXs).LineHeight(lhXs).FontWeight(600).TextColor(fg)
					}
				})
				if !opening && b.Clicked() {
					hbQc.mu.Lock()
					hbQc.opening = true
					hbQc.mu.Unlock()
					go a.c3PermFrom(b.Bounds(), hbRequestAX) // c3_permlaunch.go: start-flow with sourceFrame
				}
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, i18n.T("a11yRequest.completeInSettings", "Complete in System Settings.")).FontSize(11).LineHeight(1.5).TextColor(hbZinc500)
				d := ui.ButtonBase(c.Key("hb-later")).Label(i18n.T("a11yRequest.maybeLater", "Maybe later"))
				fg := hbZinc400
				if d.Hovered() {
					fg = hbZinc200
				}
				d.Children(func() {
					ui.Text(c, i18n.T("a11yRequest.maybeLater", "Maybe later")).FontSize(11).LineHeight(1.5).TextColor(fadeColor(d, "fg", fg, hoverDuration))
				})
				if d.Clicked() {
					hbQc.mu.Lock()
					hbQc.needsAx = false
					hbQc.mu.Unlock()
				}
			})
		})
	})
	_ = p
}
