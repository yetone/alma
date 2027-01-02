package app

// The artifact dock's life cycle around its own state (c1):
//
//   - lib/dockSession.ts: per-thread work state (tab, file, browser page)
//     kept while the dock is open there, across a relaunch too, and back
//     on every visit to the thread (artThreadSwitch); dropped when the
//     person closes the dock there.
//   - window-ensure-width / window-restore-auto-width: opening the dock in
//     a window too narrow for it grows the window; an explicit close hands
//     the width back while the window is still exactly as it was left.
//   - setIsOpen(false) clears focus mode.
//   - LAYOUT_RESET_EVENT: the dock and the explorer return to their
//     default widths.

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	c1ArtSessionsKey     = "alma:artifact-dock-sessions" // DOCK_SESSIONS_STORAGE_KEY
	c1ArtMaxSessions     = 100                           // MAX_DOCK_SESSIONS
	c1ArtSessionDebounce = 300 * time.Millisecond
	c1ArtComfortChat     = 560 // COMFORT_CHAT_COLUMN_WIDTH
	c1ArtCollapsedChrome = 190 // COLLAPSED_CHROME_RESERVE
)

// c1ArtBrowserTab is one of a DockSession's browserTabs.
type c1ArtBrowserTab struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Origin string `json:"origin,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
	EnvID  string `json:"envId,omitempty"`
}

// c1ArtDockSession is DockSession.
type c1ArtDockSession struct {
	WorkspaceID      string            `json:"workspaceId"`
	ActiveTab        string            `json:"activeTab"`
	SelectedFilePath *string           `json:"selectedFilePath"`
	Folded           bool              `json:"explorerFolded,omitempty"` // the file had the tab to itself
	BrowserTabs      []c1ArtBrowserTab `json:"browserTabs"`
	ActiveBrowserTab int               `json:"activeBrowserTab"`
	SavedAt          int64             `json:"savedAt"`
}

// c1ArtState is the c1 side of the dock's state.
type c1ArtState struct {
	frame uint64 // artDock's frames, counted by c1ArtFrame
	// dock session
	touched   map[string]bool // threads saved or restored in this process
	saveSig   string          // what the pending/last save holds
	saveAt    time.Time       // when the pending save lands (zero = none)
	saveID    string          // the thread the pending save is for
	resumeTab string          // tab restored before the workspace bound

	// window auto-widen
	widened   bool
	widenFrom mygo.Rectangle
	widenTo   mygo.Rectangle

	// layout reset
	resetSub bool

	// streaming files and presentations (c1_art_stream.go)
	stream c1ArtStream

	// the code view (c1_art_view.go): rows kept built, the Changes tab's
	// highlighted writes
	rowsBuf []int
	diffHL  map[string]*c1ArtDiffHL

	// pptx (c1_art_ppt.go)
	ppt c1ArtPptState
}

var (
	c1ArtStatesMu sync.Mutex
	c1ArtStates   = map[*App]*c1ArtState{}
)

func (a *App) c1Art() *c1ArtState {
	c1ArtStatesMu.Lock()
	defer c1ArtStatesMu.Unlock()
	cs := c1ArtStates[a]
	if cs == nil {
		cs = &c1ArtState{touched: map[string]bool{}}
		c1ArtStates[a] = cs
	}
	return cs
}

// ---- the session store (lib/dockSession.ts) ----

func c1ArtReadSessions() map[string]c1ArtDockSession {
	m := map[string]c1ArtDockSession{}
	if !artPrefGet(c1ArtSessionsKey, &m) || m == nil {
		return map[string]c1ArtDockSession{}
	}
	return m
}

// c1ArtCapSessions is capSessions: the newest max records.
func c1ArtCapSessions(m map[string]c1ArtDockSession, max int) map[string]c1ArtDockSession {
	if len(m) <= max {
		return m
	}
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return m[ids[i]].SavedAt > m[ids[j]].SavedAt })
	out := make(map[string]c1ArtDockSession, max)
	for _, id := range ids[:max] {
		out[id] = m[id]
	}
	return out
}

func (cs *c1ArtState) save(threadID string, rec c1ArtDockSession) {
	cs.touched[threadID] = true
	m := c1ArtReadSessions()
	rec.SavedAt = time.Now().UnixMilli()
	m[threadID] = rec
	artPrefSet(c1ArtSessionsKey, c1ArtCapSessions(m, c1ArtMaxSessions))
}

func (cs *c1ArtState) remove(threadID string) {
	cs.touched[threadID] = true
	m := c1ArtReadSessions()
	if _, ok := m[threadID]; !ok {
		return
	}
	delete(m, threadID)
	artPrefSet(c1ArtSessionsKey, m)
}

// left is the record of the dock left open in a thread, nil when there is
// none; its file and page are back once the workspace is bound. A thread
// with no workspace has neither, and its dock is kept all the same.
func (cs *c1ArtState) left(threadID string) *c1ArtDockSession {
	rec, ok := c1ArtReadSessions()[threadID]
	if threadID == "" || !ok {
		return nil
	}
	delete(cs.touched, threadID)
	return &rec
}

// takeForResume is the record of a thread whose dock is still to be put
// back: on its first visit in this process, and after a switch to it.
func (cs *c1ArtState) takeForResume(threadID string) *c1ArtDockSession {
	if cs.touched[threadID] {
		return nil
	}
	cs.touched[threadID] = true
	rec, ok := c1ArtReadSessions()[threadID]
	if !ok || rec.WorkspaceID == "" {
		return nil
	}
	return &rec
}

// c1ArtResume is initWorkspace's resume: a visit to a thread with a dock
// left open there brings back the tab, the file and the page. It only ever
// opens. artBind calls it once the workspace is bound.
func (a *App) c1ArtResume(threadID, wsID string) {
	if threadID == "" || threadID != a.current {
		return
	}
	cs := a.c1Art()
	rec := cs.takeForResume(threadID)
	if rec == nil || rec.WorkspaceID != wsID {
		return
	}
	s := a.artS()
	_, plug := plpTabPanel(s.tab)
	plug = plug && s.open // a plugin's panel on screen stays (plp_panel.go)
	if !s.open {
		a.artSetOpen(true)
	}
	if artKnownTab(rec.ActiveTab) && !s.featTabHidden(rec.ActiveTab) {
		if plug {
			a.plp.last, a.plp.opened = rec.ActiveTab, "" // what closing it goes back to
		} else {
			s.tab = rec.ActiveTab
		}
	}
	if i := rec.ActiveBrowserTab; len(rec.BrowserTabs) > 0 && s.brw.url == "" {
		if i < 0 || i >= len(rec.BrowserTabs) {
			i = len(rec.BrowserTabs) - 1
		}
		if u := rec.BrowserTabs[i].URL; u != "" {
			s.brw.url, s.brw.address = u, u
		}
	}
	a.c1ArtResumePage(rec)
	a.c1ArtResumeFile(s, rec)
	// What was just restored is also what is saved: no write until it changes.
	cs.saveSig = a.c1ArtSessionSig(s)
}

// c1ArtResumePage puts the page the thread had in front: the threads of one
// project share its browser tabs.
func (a *App) c1ArtResumePage(rec *c1ArtDockSession) {
	w, i := a.bpS().ws[bpWsKey(rec.WorkspaceID)], rec.ActiveBrowserTab
	if w == nil || i < 0 || i >= len(rec.BrowserTabs) {
		return
	}
	want := rec.BrowserTabs[i]
	if t := w.activeTab(); t != nil && t.url == want.URL && t.envID == want.EnvID {
		return
	}
	for _, t := range w.tabs {
		if t.url != "" && t.url == want.URL && t.envID == want.EnvID {
			w.active = t.id
			return
		}
	}
}

// c1ArtResumeFile opens the file the thread had once the tree is in
// (pendingResumeFile: selectFile + revealPath). The threads of one project
// share the Files tab, so the one before may have left another file there.
// An edit under way stays, and so does a file asked for on the way here.
func (a *App) c1ArtResumeFile(s *artState, rec *c1ArtDockSession) {
	st := &s.files
	if st.pending != "" || st.editing {
		return
	}
	file := ""
	if rec.SelectedFilePath != nil {
		file = *rec.SelectedFilePath
	}
	switch {
	case file == "":
		if st.selected != "" {
			a.artCloseFile(s)
		}
		a.artUnfoldOnFiles(s, artTabFiles)
	case file == st.selected:
		s.explorerCollapsed = rec.Folded
	default:
		st.pending, st.pendingKept, st.pendingFolded = file, true, rec.Folded
	}
}

// c1ArtSessionRecord is what the dock shows now.
func (a *App) c1ArtSessionRecord(s *artState) c1ArtDockSession {
	rec := c1ArtDockSession{WorkspaceID: s.wsID, ActiveTab: s.tab, ActiveBrowserTab: -1, BrowserTabs: []c1ArtBrowserTab{}, Folded: s.explorerCollapsed}
	sel := s.files.selected
	if s.files.pending != "" { // put back, and not yet shown: another tab is in front
		sel, rec.Folded = s.files.pending, s.files.pendingFolded
	}
	if sel != "" {
		rec.SelectedFilePath = &sel
	}
	rec.BrowserTabs, rec.ActiveBrowserTab = a.e1DockBrowserTabs(s) // e1_session.go
	return rec
}

func (a *App) c1ArtSessionSig(s *artState) string {
	fold := ""
	if s.explorerCollapsed {
		fold = "folded"
	}
	return s.threadID + "\x00" + s.wsID + "\x00" + s.tab + "\x00" + s.files.selected + "\x00" + fold + "\x00" + s.brw.url
}

// c1ArtSessionFlush saves what the thread being left shows, when its last
// change is still waiting its 300ms.
func (a *App) c1ArtSessionFlush(s *artState) {
	cs := a.c1Art()
	if cs.saveAt.IsZero() || cs.saveID != s.lastCurrent {
		return
	}
	cs.saveAt = time.Time{}
	if s.open && s.threadID == cs.saveID {
		cs.save(cs.saveID, a.c1ArtSessionRecord(s))
	}
}

// c1ArtSessionFrame keeps the record current while the dock is open on a
// bound thread, coalescing writes 300ms (the effect's setTimeout).
func (a *App) c1ArtSessionFrame(c *ui.Context) {
	s := a.artS()
	cs := a.c1Art()
	if !s.open || a.current == "" || s.threadID != a.current {
		cs.saveAt = time.Time{}
		return
	}
	now := c.Now()
	if sig := a.c1ArtSessionSig(s); sig != cs.saveSig || !cs.touched[a.current] {
		cs.saveSig = sig
		cs.saveAt = now.Add(c1ArtSessionDebounce)
		cs.saveID = a.current
		cs.touched[a.current] = true // saving is under way: a later resume must not reopen over it
	}
	if cs.saveAt.IsZero() {
		return
	}
	if cs.saveID != a.current {
		cs.saveAt = time.Time{}
		return
	}
	if now.Before(cs.saveAt) {
		c.After(cs.saveAt.Sub(now))
		return
	}
	cs.saveAt = time.Time{}
	cs.save(a.current, a.c1ArtSessionRecord(s))
}

// ---- open / close (artSetOpen) ----

// c1ArtOpenChanged runs after artSetOpen flips the dock. A close drops the
// thread's session, also before its workspace is known, and hands back the
// width the open took. A thread switch goes another way (artThreadSwitch).
func (a *App) c1ArtOpenChanged(open bool) {
	s := a.artS()
	cs := a.c1Art()
	if open {
		if !a.bpFocusPref() {
			a.c1ArtEnsureWidth()
		}
		return
	}
	// Closing the dock ends focus mode; a thread switch keeps it for the
	// next dock.
	if a.bpFocusPref() {
		a.bpSetFocus(false)
	}
	cs.saveAt = time.Time{}
	id := a.artThread()
	if s.hd || id == "" {
		return
	}
	cs.remove(id)
	cs.saveSig = ""
	if s.threadID == id {
		a.c1ArtRestoreWidth()
	}
}

// ---- window auto-widen (electron/window-auto-widen.ts) ----

// c1ArtWin is what the widen needs of a window (a seam for tests).
type c1ArtWin interface {
	Bounds() mygo.Rectangle
	SetBounds(mygo.Rectangle)
	WorkArea() mygo.Rectangle
	Busy() bool // maximized, full screen or not resizable
}

type c1ArtRealWin struct{ w *mygo.Window }

func (r c1ArtRealWin) Bounds() mygo.Rectangle     { return r.w.Bounds() }
func (r c1ArtRealWin) SetBounds(b mygo.Rectangle) { r.w.SetBounds(b) }
func (r c1ArtRealWin) WorkArea() mygo.Rectangle {
	return mygo.Screen.DisplayMatching(r.w.Bounds()).WorkArea
}
func (r c1ArtRealWin) Busy() bool {
	return r.w.IsMaximized() || r.w.IsFullScreen() || !r.w.IsResizable()
}

// c1ArtTestWins stands in a window for e2e (a.win is nil there).
var c1ArtTestWins = map[*App]c1ArtWin{}

func (a *App) c1ArtWindow() c1ArtWin {
	if w, ok := c1ArtTestWins[a]; ok {
		return w
	}
	if a.win == nil || a.win.IsDestroyed() {
		return nil
	}
	return c1ArtRealWin{a.win}
}

// c1ArtRequiredWidth is windowWidthForDockOpen.
func (a *App) c1ArtRequiredWidth() int {
	occ := a.artSidebarOccupied()
	reserve := float32(c1ArtComfortChat)
	if occ <= 0 {
		reserve += c1ArtCollapsedChrome / 2
	}
	return c1ArtJSRound(float64(occ + reserve + max(a.artS().width, artMinWidth) + a.artPanelW()))
}

func c1ArtJSRound(v float64) int { return int(math.Floor(v + 0.5)) }

// c1ArtPlanWiden is planWidenBounds.
func c1ArtPlanWiden(b, wa mygo.Rectangle, required int) (mygo.Rectangle, bool) {
	target := min(required, wa.Width)
	if target <= b.Width {
		return mygo.Rectangle{}, false
	}
	right := wa.X + wa.Width
	x := max(wa.X, min(b.X, right-target))
	return mygo.Rectangle{X: x, Y: b.Y, Width: target, Height: b.Height}, true
}

// c1ArtSameRect is sameRect (tolerance 2).
func c1ArtSameRect(a, b mygo.Rectangle) bool {
	d := func(x, y int) bool { return x-y <= 2 && y-x <= 2 }
	return d(a.X, b.X) && d(a.Y, b.Y) && d(a.Width, b.Width) && d(a.Height, b.Height)
}

// c1ArtEnsureWidth is window-ensure-width for the dock's required width.
func (a *App) c1ArtEnsureWidth() {
	w := a.c1ArtWindow()
	if w == nil || w.Busy() {
		return
	}
	b := w.Bounds()
	next, ok := c1ArtPlanWiden(b, w.WorkArea(), a.c1ArtRequiredWidth())
	if !ok {
		return
	}
	w.SetBounds(next)
	cs := a.c1Art()
	// A second widen keeps the ORIGINAL size to return to.
	if !cs.widened || !c1ArtSameRect(cs.widenTo, b) {
		cs.widenFrom = b
	}
	cs.widened, cs.widenTo = true, w.Bounds()
}

// c1ArtRestoreWidth is window-restore-auto-width.
func (a *App) c1ArtRestoreWidth() {
	cs := a.c1Art()
	if !cs.widened {
		return
	}
	cs.widened = false
	w := a.c1ArtWindow()
	if w == nil || w.Busy() || !c1ArtSameRect(w.Bounds(), cs.widenTo) {
		return
	}
	w.SetBounds(cs.widenFrom)
}

// ---- layout reset ----

// c1ArtLayoutResetSub subscribes the dock to the layout reset once: the
// dock's live width and the explorer's (not persisted) go back to their
// defaults.
func (a *App) c1ArtLayoutResetSub() {
	cs := a.c1Art()
	if cs.resetSub {
		return
	}
	cs.resetSub = true
	a.cvOnLayoutReset(func(_, panel float32) {
		s := a.artS()
		if panel <= 0 {
			panel = artDefaultWidth
		}
		s.width = panel
		s.widthFromSet = true
		s.explorerW = artExplorerDefault
	})
}

// ---- the per-frame hook ----

// c1ArtFrame runs at the top of artDock each frame.
func (a *App) c1ArtFrame(c *ui.Context) {
	a.c1Art().frame++
	a.c1ArtLayoutResetSub()
	a.c1ArtStreamFrame(c)
	a.c1ArtSessionFrame(c)
}

// c1ArtIsAbs is isAbsoluteFilePath: POSIX, drive letter or UNC.
func c1ArtIsAbs(p string) bool {
	if p == "" {
		return false
	}
	if p[0] == '/' || p[0] == '\\' {
		return true
	}
	return len(p) >= 3 && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z') && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}

func c1ArtNormSlash(p string) string {
	return strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
}

func c1ArtIsWinPath(p string) bool {
	return len(p) >= 3 && p[1] == ':' && p[2] == '/' || strings.HasPrefix(p, "//")
}

// c1ArtRelPath is workspaceRelativePath: abs's path under root ('/'
// separated), "" for the root itself, ok=false outside it.
func c1ArtRelPath(abs, root string) (string, bool) {
	if abs == "" || root == "" {
		return "", false
	}
	a, b := c1ArtNormSlash(abs), c1ArtNormSlash(root)
	if b == "" {
		return "", false
	}
	if c1ArtHasDotDot(a) {
		// "<root>/../x" starts with root's text and lies outside it.
		a = c1ArtCleanAbs(a)
	}
	ac, bc := a, b
	if c1ArtIsWinPath(a) && c1ArtIsWinPath(b) {
		ac, bc = strings.ToLower(a), strings.ToLower(b)
	}
	if ac == bc {
		return "", true
	}
	if strings.HasPrefix(ac, bc+"/") {
		return a[len(b)+1:], true
	}
	return "", false
}

// c1ArtFilePath is selectFile's path: a path inside the workspace opens by
// its relative path; any other opens by its absolute path (an external
// file), a relative one that climbs out of the workspace included.
func (a *App) c1ArtFilePath(path string) string {
	return c1ArtDockPath(path, a.artS().wsPath) // c1_art_dockpath.go
}
