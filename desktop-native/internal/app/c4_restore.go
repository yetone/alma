package app

// c4_restore.go: the browser half of lib/dockSession.ts. While the dock is
// open on a bound thread, that workspace's tabs (snapshotBrowserTabs) are
// remembered per thread (300ms coalesced); closing the dock on the thread
// forgets them; the first visit to the thread in a new process seeds the
// workspace's tabs from the record (restoreBrowserTabs) when the record is
// for the thread's workspace and the workspace has no pages of its own.
//
// The record keeps DockSession's browserTabs / activeBrowserTab shape under
// its own key: the rest of the DockSession (dock tab, file, open) is the
// artifact dock's resume.

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	c4SessionsKey     = "alma:c4-browser-sessions"
	c4SessionDebounce = 300 * time.Millisecond
)

// c4SessionTab is one of DockSession.browserTabs.
type c4SessionTab struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Origin string `json:"origin,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
	EnvID  string `json:"envId,omitempty"`
}

// c4Session is a thread's record.
type c4Session struct {
	WorkspaceID      string         `json:"workspaceId"`
	BrowserTabs      []c4SessionTab `json:"browserTabs"`
	ActiveBrowserTab int            `json:"activeBrowserTab"`
	SavedAt          int64          `json:"savedAt"`
}

type c4RestoreState struct {
	touched map[string]bool // threads saved or restored in this process
	// What the last (or pending) save holds.
	sigThread, sigWs string
	sigTabs          []c4SessionTab
	sigActive        int
	saveAt           time.Time
	saveID           string
	openWas          string // the thread the dock was open on last frame
}

func c4ReadSessions() map[string]c4Session {
	return e1C4ReadSessions() // e1_session.go: the dock's records
}

// c4Snapshot is snapshotBrowserTabs: the tabs with a page.
func c4Snapshot(w *bpWs) ([]c4SessionTab, int) {
	tabs := []c4SessionTab{}
	active := -1
	if w == nil {
		return tabs, active
	}
	for _, t := range w.tabs {
		if t.url == "" {
			continue
		}
		if t.id == w.active {
			active = len(tabs)
		}
		tabs = append(tabs, c4SessionTab{URL: t.url, Title: t.title, Origin: t.origin, Pinned: t.pinned, EnvID: t.envID})
	}
	return tabs, active
}

// c4SnapshotIs reports whether c4Snapshot(w) would be tabs, active,
// without building it (every frame while the dock is open).
func c4SnapshotIs(w *bpWs, tabs []c4SessionTab, active int) bool {
	if w == nil {
		return len(tabs) == 0 && active == -1
	}
	i, act := 0, -1
	for _, t := range w.tabs {
		if t.url == "" {
			continue
		}
		if i >= len(tabs) || tabs[i] != (c4SessionTab{URL: t.url, Title: t.title, Origin: t.origin, Pinned: t.pinned, EnvID: t.envID}) {
			return false
		}
		if t.id == w.active {
			act = i
		}
		i++
	}
	return i == len(tabs) && act == active
}

// c4RestoreTabs is restoreBrowserTabs onto w (bpWorkspace already put the
// workspace's pins in): a pinned record tab takes the pin with its URL, a
// pinned one whose pin is gone is left out, the blank tab goes. False when
// the workspace already has pages of its own.
func (a *App) c4RestoreTabs(w *bpWs, rec c4Session) bool {
	if len(rec.BrowserTabs) == 0 {
		return false
	}
	pins := map[string]*bpTab{}
	for _, t := range w.tabs {
		if t.url != "" && !t.pinned {
			return false
		}
		if t.pinned && t.url != "" {
			pins[t.url] = t
		}
	}
	var tabs []*bpTab
	used := map[*bpTab]bool{}
	recTab := make([]*bpTab, len(rec.BrowserTabs))
	for i, r := range rec.BrowserTabs {
		if r.URL == "" {
			continue
		}
		if r.Pinned {
			if p := pins[r.URL]; p != nil && !used[p] {
				used[p] = true
				recTab[i] = p
				tabs = append(tabs, p)
			}
			continue
		}
		t := a.bpBlank(r.EnvID)
		t.url, t.title = r.URL, r.Title
		if r.Origin != "" {
			t.origin = r.Origin
		}
		recTab[i] = t
		tabs = append(tabs, t)
	}
	if len(tabs) == 0 {
		return false
	}
	// Pins the record did not know stay, ahead of the rest.
	var lead []*bpTab
	for _, t := range w.tabs {
		if t.pinned && t.url != "" && !used[t] {
			lead = append(lead, t)
		}
	}
	w.tabs = append(lead, tabs...)
	active := tabs[len(tabs)-1]
	if i := rec.ActiveBrowserTab; i >= 0 && i < len(recTab) && recTab[i] != nil {
		active = recTab[i]
	}
	w.active = active.id
	w.agent = ""
	for _, t := range tabs {
		if t.origin == "agent" && !t.pinned {
			w.agent = t.id
		}
	}
	return true
}

// cancel drops a pending save; the next open frame snapshots afresh, so
// the dropped tabs are saved then.
func (r *c4RestoreState) cancel() {
	if !r.saveAt.IsZero() {
		r.saveAt, r.sigThread = time.Time{}, ""
	}
}

// c4RestoreFirst puts the tabs remembered for own back in the workspace the
// dock is bound to, on the first visit since launch: takeForResume.
func (a *App) c4RestoreFirst(s *artState, own string) {
	r := &a.c4S().restore
	if s.wsID == "" || r.touched[own] {
		return
	}
	if r.touched == nil {
		r.touched = map[string]bool{}
	}
	r.touched[own] = true
	if rec, ok := c4ReadSessions()[own]; ok && rec.WorkspaceID == s.wsID {
		a.c4RestoreTabs(a.bpWorkspace(s.wsID), rec)
	}
}

// c4RestoreFrame runs once per main-window frame (c4Frame).
func (a *App) c4RestoreFrame(c *ui.Context) {
	r := &a.c4S().restore
	if r.touched == nil {
		r.touched = map[string]bool{}
	}
	s := a.artS()
	// The dock's owner: the thread on screen, or the herdr chat's pane
	// ("hd:<host>:<pane>"), whose browser tabs come back the same way.
	own := a.artOwner()
	ready := own != "" && s.wsID != "" && s.threadID == own
	// Closing the dock on the thread it is open for forgets the record; a
	// thread switch (the dock closes for another thread) does not.
	if r.openWas != "" && !s.open && r.openWas == own && s.threadID == own {
		r.touched[own] = true
		r.saveAt, r.sigThread = time.Time{}, "" // reopening saves afresh
		a.e1C4Forget(own)                       // e1_session.go
	}
	r.openWas = ""
	if ready && s.open {
		r.openWas = own
	}
	if !ready {
		r.cancel()
		return
	}
	a.c4RestoreFirst(s, own)
	if !s.open {
		r.cancel()
		return
	}
	w := a.bpS().ws[bpWsKey(s.wsID)]
	now := c.Now()
	if r.sigThread != own || r.sigWs != s.wsID || !c4SnapshotIs(w, r.sigTabs, r.sigActive) {
		r.sigTabs, r.sigActive = c4Snapshot(w)
		r.sigThread, r.sigWs = own, s.wsID
		r.saveAt, r.saveID = now.Add(c4SessionDebounce), own
	}
	if r.saveAt.IsZero() {
		return
	}
	if r.saveID != own {
		r.cancel()
		return
	}
	if now.Before(r.saveAt) {
		c.After(r.saveAt.Sub(now))
		return
	}
	r.saveAt = time.Time{}
	a.e1C4Save(own, s.wsID, r.sigTabs, r.sigActive) // e1_session.go
}
