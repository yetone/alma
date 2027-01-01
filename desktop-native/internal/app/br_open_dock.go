package app

// Opening a link in the dock's browser: a click with chat.openLinksInApp
// on, the right-click menu's Open in Built-in Browser, an HTML page a chat
// names.
//
// A page is a tab of its chat's workspace, and the dock learns which one
// that is only after it opens or the chat on screen changes: a herdr
// chat's from its folder (artHdBind), a thread's from its row (artBind).
// Asked before, the dock still had the workspace of the chat before, or
// none: the page went there, and the dock came up on its own workspace's
// blank tab until the link was opened a second time. So a link waits with
// its chat until the dock is on that chat's workspace (brLinksFrame), and
// becomes a tab only then.

import (
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	// brLinkWait is how long a link waits for the chat's workspace before
	// it goes to the system browser.
	brLinkWait = 8 * time.Second
	// brLinkWaitFar is how long another computer's localhost waits, which
	// can open nowhere else, before it says that computer can't be reached.
	brLinkWaitFar = 25 * time.Second
	// brLinkSettle is how long it waits for the project's worktrees, which
	// may move the dock to another folder yet (hd_workdir.go).
	brLinkSettle = 2500 * time.Millisecond
	// brLinkTick looks again while a link waits and nothing else draws.
	brLinkTick = 200 * time.Millisecond
)

// brLinkQueue holds the links a dock is yet to open.
type brLinkQueue struct {
	urls    map[string][]string // by the dock's owner (artOwner)
	owner   string              // the one on screen whose links wait
	since   time.Time           // since when
	ticking bool
}

// brOpenInDock opens u in the dock's browser: a tab of the workspace of the
// chat on screen, the dock on its Browser tab. Where that browser can't
// open it, the system's does (brOpenOutside).
func (a *App) brOpenInDock(u string) {
	a = a.artHost()
	s := a.artS()
	if s.hd {
		if sel := a.hdcSelection(); sel != nil && sel.Machine != "" {
			a.brOpenOutside(u) // on a machine of hc's: the dock only reads its files
			return
		}
		// A split's other chat has no dock of its own: the dock is the
		// routed chat's, whichever is being built (artHdShown).
		g := a.hdg()
		over := g.over
		g.over = nil
		defer func() { g.over = over }()
		if sel := a.hdcSelection(); over != nil && sel != nil {
			switch {
			case (over.HostID != sel.HostID || sel.Machine != "") && a.brLocalhost(u):
				// The dock browses through another computer than the link's
				// chat is on: go to that chat, whose dock is on its own.
				a.navigate(herdr.PaneRoute(over.HostID, over.Pane.ID))
			case sel.Machine != "":
				a.brOpenOutside(u)
				return
			}
		}
	}
	owner := a.brDockOwner(s)
	if owner == "" || a.win != nil && !mygo.WebViewAvailable() {
		a.brOpenOutside(u)
		return
	}
	q := &s.links
	if q.urls == nil {
		q.urls = map[string][]string{}
	}
	if len(q.urls[owner]) == 0 {
		q.owner = "" // its wait starts now
	}
	q.urls[owner] = append(q.urls[owner], u)
	a.artOpen(artTabPreview)
	if s.hd && s.hdErr != "" && !s.binding && s.lastCurrent == owner && s.threadID != owner {
		a.artBind(owner) // its computer was out of reach: it may be back
	}
	a.brLinksFrame()
}

// brDockOwner is the chat a dock opened now belongs to (artOwner), the one
// just navigated to included.
func (a *App) brDockOwner(s *artState) string {
	if !s.hd {
		return a.artThread()
	}
	if o := a.artHdAhead(); o != "" {
		return o
	}
	return a.artHdShown()
}

// brLinksFrame opens the waiting links of the chat on screen once the dock
// is on its workspace. It runs each frame, after what binds the dock.
func (a *App) brLinksFrame() {
	s := a.artS()
	q := &s.links
	if len(q.urls) == 0 {
		return
	}
	owner := a.brDockOwner(s)
	urls := q.urls[owner]
	if len(urls) == 0 || s.hd && s.lastCurrent != owner {
		q.owner = "" // another chat's: they wait for it to come back
		return
	}
	if !s.open { // closed by hand meanwhile
		delete(q.urls, owner)
		return
	}
	if q.owner != owner {
		q.owner, q.since = owner, time.Now()
	}
	waited := time.Since(q.since)
	switch {
	case s.threadID == owner && !s.binding && a.brDockSettled(s, waited):
		delete(q.urls, owner)
		a.brLinksOpen(s, owner, urls)
	case s.hd && s.hdErr != "" && !s.binding: // its computer is out of reach
		delete(q.urls, owner)
		for _, u := range urls {
			a.brOpenOutside(u)
		}
	case waited > brLinkWait:
		var keep []string
		_, far := a.brLinkFar()
		for _, u := range urls {
			if far && waited <= brLinkWaitFar && a.brLocalhost(u) {
				keep = append(keep, u)
				continue
			}
			a.brOpenOutside(u)
		}
		if len(keep) == 0 {
			delete(q.urls, owner)
			return
		}
		q.urls[owner] = keep
		a.brLinksTick(s)
	default:
		a.brLinksTick(s)
	}
}

// brLinksWaiting is whether a link of the chat on screen waits for the dock:
// it is getting ready, not on a blank page.
func (a *App) brLinksWaiting(s *artState) bool {
	return len(s.links.urls) > 0 && len(s.links.urls[a.brDockOwner(s)]) > 0
}

// brDockSettled is whether the dock, bound to the chat on screen, stays on
// the workspace it has: a herdr chat's may move at once to the worktree
// its agent works in.
func (a *App) brDockSettled(s *artState, waited time.Duration) bool {
	if !s.hd {
		return true // a thread without a workspace has the strip of none
	}
	if s.wsID == "" {
		return s.hdErr != "" // the folder is gone: a strip of the chat's own
	}
	sel := a.hdcSelection()
	if sel == nil || waited > brLinkWait {
		return true
	}
	if a.artHdDir(s, sel) != s.hdCwd {
		return false
	}
	return s.hdTreesWS == s.wsID || waited > brLinkSettle
}

// brLinksOpen makes the links tabs of the workspace the dock is on.
func (a *App) brLinksOpen(s *artState, owner string, urls []string) {
	w := a.bpWorkspace(s.stripID())
	a.c4RestoreFirst(s, owner) // the tabs of the last run come first
	for _, u := range urls {
		a.bpEnsureView(w, a.bpOpenURL(w, u, "user"))
	}
	w.linked = true
	if s.tab != artTabPreview { // a thread's bind puts its own tab back
		a.artSetTab(artTabPreview)
	}
}

func (a *App) brLinksTick(s *artState) {
	if s.links.ticking {
		return
	}
	s.links.ticking = true
	time.AfterFunc(brLinkTick, func() { a.update(func() { s.links.ticking = false }) })
}

// brLinkFar is whether the chat on screen is on another computer, and its
// name.
func (a *App) brLinkFar() (string, bool) {
	sd := a.rcSide()
	if a.artS().hd {
		sd = a.hdcSide()
	}
	return sd.name, sd.remote
}

// brOpenOutside opens a link the dock's browser can't in the system's. The
// localhost of a chat on another computer is that computer's, and would
// open this one's: it says so instead.
func (a *App) brOpenOutside(u string) {
	if name, far := a.brLinkFar(); far && a.brLocalhost(u) {
		a.showError(i18n.T("browser.remoteUnreachable", "Can't browse through {{name}}", "name", name))
		return
	}
	brLinkOpen(u)
}

// brLocalhost is whether u is on the localhost of the chat's computer. A
// page this app's own server has (ap_server.go) is on this one's, whatever
// computer the chat is on.
func (a *App) brLocalhost(u string) bool {
	if !artIsLoopbackURL(u) {
		return false
	}
	srv := apSrvNow()
	return srv == nil || !strings.HasPrefix(u, srv.base+"/")
}

// stripID is the workspace whose browser tabs the dock shows, as
// bpWorkspace takes it. A herdr chat whose folder is gone has none, and
// keeps a strip of its own: the one without a workspace is everybody's.
func (s *artState) stripID() string {
	if s.wsID == "" && s.hd && s.hdErr != "" {
		return s.threadID
	}
	return s.wsID
}
