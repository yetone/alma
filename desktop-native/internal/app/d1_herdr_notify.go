package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// d1HerdrNotifyRows are GeneralSettings' herdr agent notification rows
// (ce7e9fa3): switches bound to general.herdrNotifications and
// general.notificationSound, both on by default, then the Lead child
// mute (lead_mute.go).
func (s *settingsWindow) d1HerdrNotifyRows(c *ui.Context, p *theme.Palette) {
	T := i18n.T
	s.toggleRow(c, p, "settings-general-chat-notifications", "general.chatNotifications",
		T("herdr.notify.chat", "Notify when a chat finishes"), "", false)
	s.toggleRow(c, p, "settings-general-herdr-notifications", "general.herdrNotifications",
		T("herdr.notify.setting", "Notify when an agent asks or finishes"), "", false)
	s.toggleRow(c, p, "settings-general-notification-sound", "general.notificationSound",
		T("herdr.notify.sound", "Notification sound"), "", false)
	// Notification Center instead of the card (hdn_notify.go); how long
	// a banner stays is then macOS's, so the card's own switch goes.
	if hdnGOOS == "darwin" {
		s.toggleRow(c, p, "settings-general-system-notifications", "general.systemNotifications",
			T("herdr.notify.system", "Use macOS notifications"), "", false)
	}
	if !(hdnGOOS == "darwin" && s.on("general.systemNotifications")) {
		s.toggleRow(c, p, "settings-general-notifications-stay", "general.notificationsStay",
			T("herdr.notify.stay", "Keep notifications on screen"), "", false)
	}
	// lead_mute.go: desktop notifications and phone pushes alike.
	s.toggleRow(c, p, "settings-general-mute-lead-children", leadMutePath,
		T("herdr.notify.muteLeadChildren", "Mute Lead child threads"), "", false)
	if s.on(leadMutePath) {
		s.toggleRow(c, p, "settings-general-lead-child-needs-you", leadNeedsYouPath,
			T("herdr.notify.leadChildNeedsYou", "Still notify when a child needs me"),
			T("herdr.notify.leadChildNeedsYouDesc", "Approvals, questions and errors"), false)
	}
}

// d1ChatNotificationsEnabled is the saved general.chatNotifications, default
// on: desktop notifications when a regular Alma chat reply finishes in the
// background (Discord: watsonldac).
func (a *App) d1ChatNotificationsEnabled() bool {
	g, _ := a.rcRoot().settingsTree["general"].(map[string]any)
	if g == nil {
		return true
	}
	v, ok := g["chatNotifications"].(bool)
	return !ok || v
}

// d1HerdrNotificationsEnabled is herdrNotificationsEnabled: the saved
// general.herdrNotifications, default on. The settings window writes
// a.settingsTree on save, so every window obeys it at once.
func (a *App) d1HerdrNotificationsEnabled() bool {
	g, _ := a.settingsTree["general"].(map[string]any)
	if g == nil {
		return true
	}
	v, ok := g["herdrNotifications"].(bool)
	return !ok || v
}

// d1NotificationSoundEnabled is the saved general.notificationSound,
// default on: the chime a notification card plays as it appears.
func (a *App) d1NotificationSoundEnabled() bool {
	g, _ := a.settingsTree["general"].(map[string]any)
	if g == nil {
		return true
	}
	v, ok := g["notificationSound"].(bool)
	return !ok || v
}

// d1NotificationsStay is the saved general.notificationsStay, default
// off: every notification card stays until it is clicked or closed,
// instead of leaving after 5s (Discord: Sloan).
func (a *App) d1NotificationsStay() bool {
	g, _ := a.settingsTree["general"].(map[string]any)
	v, _ := g["notificationsStay"].(bool)
	return v
}
