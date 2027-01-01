package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// System notifications, as origin's electron/notifications-linux.ts: on
// Linux every notification goes to the desktop's notification daemon
// (freedesktop D-Bus: mako, swaync, dunst, GNOME Shell, KDE Plasma …),
// which keeps the user's theme and do-not-disturb, instead of the floating
// card; ALMA_NATIVE_NOTIFICATIONS=0 keeps the card, as origin's escape
// hatch does. macOS uses the card unless chosen in Settings. Windows
// uses system balloons for ordinary notifications, keeping cards for
// actions, sticky alerts and notifications kept on screen.
//
// What goes to the system keeps its buttons and its stack: the
// notification's actions (and, where the click has no label of its own,
// the CTA) are actions of the notification — a UNNotificationCategory on
// macOS, org.freedesktop.Notifications actions on Linux; Windows balloons
// have the click alone — and a herdr agent's alerts share a group per
// computer (threadIdentifier on macOS), one per pane replacing the last.

// hdnUseSystem tells whether notifications go to the system whatever the
// settings say: on Linux.
var hdnUseSystem = func() bool {
	return runtime.GOOS == "linux" && os.Getenv("ALMA_NATIVE_NOTIFICATIONS") != "0"
}

// hdnGOOS is runtime.GOOS; a test replaces it.
var hdnGOOS = runtime.GOOS

// hdnSystemChosen tells whether Settings > General > Use macOS
// notifications sends them to Notification Center instead of the card
// (Discord: royce). Off by default; macOS only.
func (a *App) hdnSystemChosen() bool {
	if hdnGOOS != "darwin" {
		return false
	}
	g, _ := a.settingsTree["general"].(map[string]any)
	v, _ := g["systemNotifications"].(bool)
	return v
}

var hdnErrUnsupported = errors.New("notifications are not supported")

// hdnShow shows a system notification; a test replaces it.
var hdnShow = func(opts mygo.NotificationOptions, onClick func(), onAction func(string)) error {
	if !mygo.NotificationsSupported() {
		return hdnErrUnsupported
	}
	n := mygo.NewNotification(opts)
	n.OnClick(onClick)
	n.OnAction(onAction)
	return n.Show()
}

// hdnCTAAction is the action the CTA becomes where the click has no label.
const hdnCTAAction = "alma.cta"

// hdnSpec is where a notification goes among the others: its ID (one
// shown with the same ID is replaced) and its group.
type hdnSpec struct {
	ID, Group string
}

// hdnOptions is the system notification n becomes, on goos.
func hdnOptions(n qwNtNotification, spec hdnSpec, goos string) mygo.NotificationOptions {
	opts := mygo.NotificationOptions{ID: spec.ID, Title: n.Title, Subtitle: n.Subtitle, Body: n.Message, Group: spec.Group}
	if goos == "linux" {
		// linuxNotificationOptions: the title and the message; the daemon
		// draws the subtitle as part of the body.
		opts.Subtitle = ""
	}
	if n.Status != nil && n.Status.Label != "" && goos != "linux" {
		opts.Body = n.Status.Label + " · " + opts.Body
	}
	// Windows balloons support the click alone, without action buttons.
	if goos == "windows" {
		return opts
	}
	// Linux's default action is labelled "Open" already: the click.
	if n.CTA != "" && goos != "linux" {
		opts.Actions = append(opts.Actions, mygo.NotificationAction{ID: hdnCTAAction, Title: n.CTA})
	}
	for _, act := range n.Actions {
		opts.Actions = append(opts.Actions, mygo.NotificationAction{ID: act.ID, Title: act.Label})
	}
	return opts
}

// hdnSystem hands n to the system when notifications go there, reporting
// whether it did. Its handlers run on the UI thread, as the card's do.
func (a *App) hdnSystem(n qwNtNotification, spec hdnSpec) bool {
	if ntSaysNothing(n) {
		return true // nothing to say: swallowed, no card either
	}
	if n.cardOnly {
		return false
	}
	windows := hdnGOOS == "windows" && os.Getenv("ALMA_NATIVE_NOTIFICATIONS") != "0" && qwNtWindows(a) && len(n.Actions) == 0 && !n.Sticky && !a.d1NotificationsStay()
	chosen := !hdnUseSystem() && (a.hdnSystemChosen() || windows)
	if !hdnUseSystem() && !chosen {
		return false
	}
	if windows {
		// Each balloon owns a tray icon. Reusing an ID lets an older
		// balloon's timeout remove the newer one from the tray registry.
		qwNt.seq++
		spec.ID = fmt.Sprintf("windows:%d", qwNt.seq)
	} else if spec.ID == "" && n.Route != "" {
		spec.ID = "route:" + n.Route
	}
	if n.Route != "" {
		hdnRouted[spec.ID] = n.Route // nt_route.go
	}
	opts := hdnOptions(n, spec, hdnGOOS)
	// The daemon's own sound is the desktop's default: the notification
	// goes silent and Alma rings its chime (qw_nt_chime.go), as the card
	// does, and only when Settings > General's switch is on.
	opts.Silent = true
	chime, route, qq := a.d1NotificationSoundEnabled(), n.Route, a.qq2006ThemeActive(gwmDark)
	onClick := func() {
		a.update(func() {
			if n.OnClick != nil {
				n.OnClick()
			}
		})
	}
	onAction := func(id string) {
		a.update(func() {
			if id == hdnCTAAction {
				if n.OnClick != nil {
					n.OnClick()
				}
				return
			}
			if n.OnAction != nil {
				n.OnAction(id)
			}
		})
	}
	// Show waits for the system (on macOS for the user's permission): not
	// on the UI thread.
	go func() {
		err := hdnShow(opts, onClick, onAction)
		if err == nil && chime {
			if qq {
				a.onUI(func() { a.qq2006CardChime(route) }) // qq2006_events.go
			} else {
				qwNtChime()
			}
		}
		if err != nil && chosen {
			// System delivery failed: show one card without retrying.
			n.cardOnly = true
			a.update(func() {
				delete(hdnRouted, spec.ID)
				a.qwNtNotify(n)
			})
			return
		}
		if err != nil && n.OnDismiss != nil {
			a.update(n.OnDismiss)
		}
	}()
	return true
}

// hdnAlertSpec is a herdr alert's place: one per pane, grouped by
// computer.
func hdnAlertSpec(al herdr.Alert) hdnSpec {
	host, pane, ok := herdr.AgentsRoute(al.Path)
	if !ok {
		return hdnSpec{}
	}
	return hdnSpec{ID: "herdr:" + host + ":" + pane, Group: "herdr:" + host}
}
