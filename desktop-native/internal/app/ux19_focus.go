package app

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// F6 and ⇧F6 move the keyboard focus between the parts of the window, as
// T3Code's workspace.focusNext / focusPrevious: the sidebar's thread list,
// the composer, and the dock when it is open. ⌘F6 does the same from
// inside the terminal, which takes the plain F-keys for its shell.

type f6State struct {
	inSide, inDock bool // where the focus was in the last frame
	inCmp          bool
	sideReq        string // the thread row that takes it
	cmpReq         bool   // the composer takes it
	tabReq         bool   // the dock's chosen tab takes it
}

const (
	f6Sidebar = "sidebar"
	f6Content = "content"
	f6Panel   = "panel"
)

// ux19Regions are the parts F6 steps through, in the window's order.
func (a *App) ux19Regions() []string {
	var r []string
	if a.sidebarShown && !a.ibxShown() && a.sidebarMode != "project" && a.sidebarMode != "gtd" && !a.hdsSidebarOn() && len(a.sbRows()) > 0 {
		r = append(r, f6Sidebar)
	}
	r = append(r, f6Content)
	if a.artOwner() != "" && a.artS().open { // a thread's dock, or a herdr chat's
		r = append(r, f6Panel)
	}
	return r
}

// ux19FocusRegion is F6 (d 1) and ⇧F6 (d -1).
func (a *App) ux19FocusRegion(d int) {
	regs := a.ux19Regions()
	cur := f6Content
	switch {
	case a.f6.inSide:
		cur = f6Sidebar
	case a.f6.inDock:
		cur = f6Panel
	}
	i := slices.Index(regs, cur)
	if i < 0 {
		i = slices.Index(regs, f6Content)
	}
	n := len(regs)
	switch regs[((i+d)%n+n)%n] {
	case f6Sidebar:
		rows := a.sbRows()
		at := 0
		for j, ti := range rows {
			if t := a.sbThread(ti); t != nil && t.ID == a.current {
				at = j
				break
			}
		}
		if t := a.sbThread(rows[at]); t != nil {
			a.f6.sideReq = t.ID
			if row := a.sbSimpleAt(t.ID); row >= 0 {
				a.threadList.ScrollIntoView(row)
			}
		}
	case f6Content:
		a.chatComposerFocus()
	case f6Panel:
		if s := a.artS(); s.tab == artTabTerminal && s.term.active != "" {
			s.term.focusReq = true
		} else {
			a.f6.tabReq = true
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// ux19FocusKeys reads F6 and ⇧F6, and ⌘F6 and ⌘⇧F6.
func (a *App) ux19FocusKeys(c *ui.Context) {
	if a.pal.open || a.th.open || a.ps.open {
		return
	}
	for _, m := range []ui.Modifiers{0, ui.Cmd} {
		if c.Shortcut(m, ui.KeyF6) {
			a.ux19FocusRegion(1)
		}
		if c.Shortcut(m|ui.Shift, ui.KeyF6) {
			a.ux19FocusRegion(-1)
		}
	}
}
