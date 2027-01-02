package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// ibxShortcuts are the inbox's keys: ↑ ↓ move, a digit picks an answer and ↩
// sends it, E is done, H puts off, U keeps unread. ⌘Z is the sidebar's undo
// (ux15_keys.go). A key held down moves, and does nothing else twice.
func (a *App) ibxShortcuts(c *ui.Context) {
	if !a.rc.dock && a.palKey(c, "openInbox") && a.ibxOn() {
		a.ibxToggle()
	}
	if a.rc.parent != nil || a.rc.dock || !a.ibxShown() {
		return
	}
	if !a.ibxOn() { // hidden in Features to show, or a server without one
		a.hdsReplace(a.hdsSidePath(!a.hdsShownAlmaOn()))
		return
	}
	s := &a.ibx
	if s.ctx != nil || a.pal.open || a.th.open || a.ps.open || c.TextFocused() {
		return
	}
	once := func(k ui.Key) bool { return c.Shortcut(0, k) && !c.KeyHeld() }
	digit := 0
	for i := 1; i <= 9; i++ {
		if once(ui.Key1 + ui.Key(i-1)) {
			digit = i
		}
	}
	if s.later {
		now := time.Now()
		ps := hdsLaterPresets(now)
		switch {
		case digit > 0 && digit <= len(ps):
			s.later = false
			a.ibxLater(s.cur, ps[digit-1].at)
		case once(ui.KeyH):
			s.later = false
		}
		return
	}
	switch {
	case c.Shortcut(0, ui.KeyUp):
		a.ibxMove(-1)
	case c.Shortcut(0, ui.KeyDown):
		a.ibxMove(1)
	case once(ui.KeyE):
		a.ibxDone()
	case once(ui.KeyU):
		if s.cur.Group == ibxPast {
			a.ibxPutBack(s.cur)
		} else {
			a.ibxKeep(s.sel)
		}
	case once(ui.KeyH):
		if s.sel != "" && !s.elsewhere && s.cur.Later == 0 && s.cur.Group != ibxPast && !a.ibxAway(s.cur.Host) {
			s.later = true
		}
	case once(ui.KeyEnter):
		if s.elsewhere {
			a.ibxAdvance()
		} else if pr := a.ibxPR(); pr != nil && a.ibxAsk() == nil {
			openExternalWeb(pr.URL)
		} else {
			a.ibxSubmit()
		}
	case digit > 0:
		a.ibxDigit(digit)
	}
}

// ibxEscape closes what is open over the inbox, or leaves the card's box.
func (a *App) ibxEscape() bool {
	s := &a.ibx
	switch {
	case a.cvRoute() != ibxRoute:
		return false
	case s.ctx != nil:
		s.ctx = nil
	case s.later:
		s.later = false
	case s.typing:
		s.typing, s.blur = false, true
	default:
		return false
	}
	return true
}

// ibxDigit picks answer n of the question on show.
func (a *App) ibxDigit(n int) {
	s := &a.ibx
	k := a.ibxAsk()
	if k == nil || k.Ask == nil || k.ReadOnly || s.elsewhere || a.ibxAway(k.Host) || len(k.Ask.Questions) == 0 {
		return
	}
	st := a.ibxDraft(k)
	i := min(max(s.q, 0), len(k.Ask.Questions)-1)
	q := k.Ask.Questions[i]
	switch {
	case st.busy != 0:
	case n == ibxOwnAt(q):
		s.own = true
	case n <= len(q.Options):
		ibxTick(st, q, i, n)
		s.see = n
	}
}

// ibxToggle is Open Inbox's key (GitHub: #1668, zzong12): the inbox from
// anywhere, and from it back to what was on screen.
func (a *App) ibxToggle() {
	r := a.rcRoot()
	switch {
	case !a.ibxShown():
		r.hds.sideHold = hdsHoldNone
		r.navigate(ibxRoute)
	case r.canGoBack():
		r.goBack()
	default: // opened on the inbox, with nothing before it
		r.hdsReplace(r.hdsSidePath(!r.hdsShownAlmaOn()))
	}
}
