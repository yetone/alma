package app

// Settings → Remote Access → Advanced → "Lock the computer again when the
// phone leaves". A computer the phone unlocked is locked again once the
// phone has gone (electron/screen-live.ts scheduleRelock); turned off, it
// stays unlocked, so the agents working on it can keep using the screen
// (X: @JasonLeeForOnly). Read by the server when the re-lock is due
// (electron/screen-relock.ts).

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const screenRelockPath = "screen.relockWhenPhoneLeaves"

// screenRelockRow is the switch, as a titled field of the Advanced fold.
func (a *App) screenRelockRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.relockTitle", "Lock the computer again when the phone leaves")
	ui.Row(c.Key("screen-relock")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).
			Shrink(1).MinWidth(0)
		if sSwitch(c, p, title, s.on(screenRelockPath)) {
			s.flip(screenRelockPath)
		}
	})
}

const screenLockWhenPhoneLeavesPath = "screen.lockWhenPhoneLeaves"

// screenLockWhenPhoneLeavesRow is Advanced's "Lock the computer when the
// phone leaves" switch: the computer is locked when the phone's session
// ends even if the phone did not unlock it (electron/screen-relock.ts;
// off by default).
func (a *App) screenLockWhenPhoneLeavesRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.lockWhenPhoneLeavesTitle", "Lock the computer when the phone leaves")
	desc := i18n.T("settings.mobileRelay.lockWhenPhoneLeavesDescription", "Locks when the screen session ends, even if the phone did not unlock it or you are at the computer.")
	ui.Row(c.Key("screen-lock-when-phone-leaves")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		ui.Column(c).Gap(2).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start)
			ui.Text(c, desc).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Start)
		})
		if sSwitch(c, p, title, s.on(screenLockWhenPhoneLeavesPath)) {
			s.flip(screenLockWhenPhoneLeavesPath)
		}
	})
}

// keepAwakeForPhonesRow is Advanced's "Keep this computer awake for the
// phone" switch (ux22_awake.go).
func (a *App) keepAwakeForPhonesRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.keepAwakeTitle", "Keep this computer awake for the phone")
	ui.Row(c.Key("mr-keep-awake")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).
			Shrink(1).MinWidth(0)
		if sSwitch(c, p, title, s.on(ux22KeepAwakeForPhonesPath)) {
			s.flip(ux22KeepAwakeForPhonesPath)
		}
	})
}
