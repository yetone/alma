package app

import (
	"net/url"
	"strings"
)

// A link to localhost in a conversation on another computer is that
// computer's localhost: a dev server the agent started there. This
// computer's browser would look for it here, so it is given the address of
// a port of ours that reaches it (rc_loopback.go), as the terminal's links
// and the dock's browser already go through that computer
// (X: @Hikamous_desu). Links to anywhere else stay as they are.

// hdcLinkHost is the other computer the open agent conversation runs on,
// "" for this one: a paired computer, or a machine in Herdr Core's mesh.
func (a *App) hdcLinkHost() string {
	sel := a.hdcSelection()
	if a.ibxShown() { // the open row's words
		it := &a.rcRoot().ibx.cur
		sel = &hdcSel{HostID: ibxHostID(it.Host), Remote: it.Host != "", Machine: hdPaneMachine(it.Open.Pane)}
	}
	if sel != nil && sel.Machine != "" {
		// rcNetOpenFn finds the way to a machine by its id once this ran.
		if _, err := a.artHdClient(a.artSFor(true), sel); err != nil {
			return ""
		}
	}
	return sel.computer()
}

// mxLinkHost is the other computer an Alma chat drawn by a is on, "" for
// this one.
func (a *App) mxLinkHost() string {
	return a.rcComputer()
}

// shownLinkHost is the other computer the conversation on screen is on,
// for what only knows the link: its right-click menu.
func (a *App) shownLinkHost() string {
	if a.rcRemote() || (a.current != "" && a.sideHd == "") {
		return a.mxLinkHost()
	}
	return a.hdcLinkHost()
}

// linkFrom is u, a link in a conversation on the computer host, as this
// computer's browser can open it.
func linkFrom(host, u string) string {
	if host == "" || !artIsLoopbackURL(u) {
		return u
	}
	// "Serving on http://0.0.0.0:8788": every address of that computer,
	// its loopback too.
	if p, err := url.Parse(u); err == nil && p.Hostname() == "0.0.0.0" {
		p.Host = strings.Replace(p.Host, "0.0.0.0", "127.0.0.1", 1)
		u = p.String()
	}
	return rcLoopbackURL(host, u)
}

// linkOpener opens the links of a conversation on the computer host, in
// the system browser.
func linkOpener(host string) func(u string) {
	return func(u string) { brLinkOpen(linkFrom(host, u)) }
}
