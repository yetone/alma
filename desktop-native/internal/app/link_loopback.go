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
// "" for this one. A pane on a further machine (`hc machine`) is neither's:
// its localhost can't be reached this way.
func (a *App) hdcLinkHost() string {
	if a.ibxShown() { // the open row's words
		return a.rcRoot().ibx.cur.Host
	}
	sel := a.hdcSelection()
	if sel == nil || !sel.Remote || sel.Machine != "" {
		return ""
	}
	return sel.HostID
}

// mxLinkHost is the other computer an Alma chat drawn by a is on, "" for
// this one.
func (a *App) mxLinkHost() string {
	if a.rcRemote() {
		return a.rc.host
	}
	return ""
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

// linkOpener opens the links of a conversation on the computer host.
func linkOpener(host string) func(u string) {
	return func(u string) { openCodeURL(linkFrom(host, u)) }
}
