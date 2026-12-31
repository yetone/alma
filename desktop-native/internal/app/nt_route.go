package app

import (
	"slices"

	"github.com/egoist/mygo"
)

// A notification is about one thread or one herdr agent. With Settings →
// General's "Keep notifications on screen" on, its card stayed until it
// was clicked or closed: opening that conversation from the sidebar left
// it there, about something already on screen (Discord: jym). Now the
// card goes once the focused main window shows its thread or agent, the
// way it is never raised for one the window already shows.

// hdnRouted is the system notifications (Linux) shown for a route, by
// notification ID; UI thread only.
var hdnRouted = map[string]string{}

// hdnClose removes a system notification by its ID; a test replaces it.
var hdnClose = func(id string) { mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close() }

// qwNtRoute is the Route a notification from a carries: the thread id on
// this computer, scoped to its computer for another computer's chat so
// the same id on two computers cannot put away each other's card.
func (a *App) qwNtRoute(route string) string {
	if route == "" || a.rc.parent == nil {
		return route
	}
	return "rc:" + a.rc.host + ":" + route
}

// qwNtRouteSync runs each frame of the window's front App.
func (a *App) qwNtRouteSync() {
	if len(qwNt.visible) == 0 && len(qwNt.queue) == 0 && len(hdnRouted) == 0 {
		return
	}
	if a.win == nil || !a.win.IsFocused() || a.rcRoot().rcFront() != a {
		return
	}
	if route := a.qwNtRoute(a.cvRoute()); route != "" {
		a.qwNtDismissRoute(route)
	}
}

// qwNtDismissRoute puts away the notifications that open route: the cards
// on screen swipe out, queued ones are dropped, system ones are removed.
func (a *App) qwNtDismissRoute(route string) {
	for id, r := range hdnRouted {
		if r == route {
			delete(hdnRouted, id)
			hdnClose(id)
		}
	}
	// The cards belong to the window that raised them first (qwNtClaim),
	// but any window of this computer showing the conversation puts them
	// away: one opened with New Window left them up (Discord: jym). The
	// owner swipes them out, on its own panel.
	o := qwNt.owner
	if o == nil || (o != a && o != a.rcRoot() && o.nwRoot() != a.rcRoot().nwRoot()) {
		return
	}
	m := &qwNt
	for _, it := range slices.Clone(m.visible) {
		if it.n.Route == route && !it.exiting {
			o.qwNtDismiss(it, it.x)
		}
	}
	kept := m.queue[:0]
	var dropped []*qwNtItem
	for _, it := range m.queue {
		if it.n.Route == route {
			dropped = append(dropped, it)
			continue
		}
		kept = append(kept, it)
	}
	m.queue = kept
	for _, it := range dropped {
		if it.n.OnDismiss != nil {
			it.n.OnDismiss()
			it.n.OnDismiss = nil
		}
	}
}
