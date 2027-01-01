package app

// bp_sleep.go: a browser tab off screen lets its page go. Each tab's web
// view is a WebContent process of its own (hundreds of MB, GBs for a heavy
// page), and every tab kept it from its first load until it was closed, in
// every chat it was opened in. After days of use seven pages nobody could
// see held 5 GB and macOS ran out of application memory
// (X: @PZzJMtKm1y73207).
//
// Now a tab not on screen keeps its page only while it is one of the
// bpMaxHiddenViews most recently seen, and for bpHiddenTTL at most. Then
// its view goes and its URL and title stay; showing the tab again loads
// that URL anew (bp_view.go bpBrowserTab), as a browser's discarded tab
// does. Kept whatever their age: the tab on screen, a page playing sound,
// a PiP mirror's tab, a tab a phone watches (k3_iablive.go) and the
// agent's parked page, which c4_agentcap.go caps and lets go once the
// agent leaves it alone for bpHiddenTTL.

import (
	"sort"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	bpMaxHiddenViews = 3
	bpHiddenTTL      = 20 * time.Minute
	bpSleepEvery     = 5 * time.Second
)

type bpSleepState struct {
	next  time.Time   // the next sweep, at the soonest
	wake  time.Time   // the timer's deadline
	timer *time.Timer // a frame for the next deadline, when nothing draws
}

// bpSleepTick runs from bpOverlays, after the panel drew this frame.
func (a *App) bpSleepTick() {
	s := a.bpS()
	now := time.Now()
	if now.Before(s.sleep.next) {
		return
	}
	s.sleep.next = now.Add(bpSleepEvery)
	keep := a.bpAwake()
	var hidden []*bpTab
	for _, w := range s.ws {
		for _, t := range w.tabs {
			if t.view == nil || keep[t] || t.id == w.agent || t.audible {
				continue
			}
			hidden = append(hidden, t)
		}
	}
	sleepers, next := bpSleepers(hidden, now)
	for _, t := range sleepers {
		a.bpSleep(t)
	}
	if due := a.c4AgentIdle(now); !due.IsZero() && (next.IsZero() || due.Before(next)) {
		next = due
	}
	a.bpSleepAt(next)
}

// bpAwake is the tabs whose page stays whatever its age.
func (a *App) bpAwake() map[*bpTab]bool {
	s := a.bpS()
	keep := map[*bpTab]bool{}
	if a.artOwner() != "" { // the thread on screen (or herdr chat): its dock's tab
		if w := s.ws[bpWsKey(a.artS().stripID())]; w != nil {
			if t := w.activeTab(); t != nil {
				keep[t] = true
			}
		}
	}
	for _, it := range s.pip.items {
		if it.tab != nil {
			keep[it.tab] = true
		}
	}
	for _, t := range a.k3Live().watched {
		keep[t] = true
	}
	return keep
}

// bpSleepers picks the hidden tabs to let go: all but the
// bpMaxHiddenViews seen last, and those unseen for bpHiddenTTL. next is
// when the first of the rest is due (zero: none).
func bpSleepers(hidden []*bpTab, now time.Time) (out []*bpTab, next time.Time) {
	sort.SliceStable(hidden, func(i, j int) bool { return hidden[i].seenAt.After(hidden[j].seenAt) })
	for i, t := range hidden {
		due := t.seenAt.Add(bpHiddenTTL)
		if i >= bpMaxHiddenViews || !now.Before(due) {
			out = append(out, t)
			continue
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return out, next
}

// bpSleepAt asks for a frame at t, so a window nobody touches still lets
// its hidden pages go.
func (a *App) bpSleepAt(t time.Time) {
	st := &a.bpS().sleep
	if t.IsZero() || a.win == nil || (st.timer != nil && !st.wake.After(t)) {
		return
	}
	if st.timer != nil {
		st.timer.Stop()
	}
	st.wake = t
	st.timer = time.AfterFunc(time.Until(t)+time.Second, func() {
		a.update(func() {
			st.timer, st.wake, st.next = nil, time.Time{}, time.Time{}
		})
	})
}

// bpSleep lets t's page go, its URL and title kept.
func (a *App) bpSleep(t *bpTab) {
	a.bpDropView(t)
	t.slept = true
}

// The leaf: a tab whose page went here shows a small leaf where its globe
// was, as a browser's sleeping tab does; showing it loads the page again
// and the leaf goes. A tab not loaded since Alma started has no leaf: it
// never slept, and without WebKit (or in a test) no tab ever has a page. The two
// cross over (220ms in, scaled from .9; 150ms out) rather than swap, and a
// strip built with tabs already asleep shows their leaves at once.
var bpILeaf = lucide(`<path d="M11 20A7 7 0 0 1 9.8 6.1C15.5 5 17 4.48 19 2c1 2 2 4.18 2 8 0 5.5-4.78 10-10 10Z"></path><path d="M2 21c0-3 1.85-5.36 5.08-6C9.5 14.52 12 13 13 12"></path>`)

const (
	bpLeafIn  = 220 * time.Millisecond
	bpLeafOut = 150 * time.Millisecond
)

// bpLeafColor: the address bar's lock green (#87ae8d), a shade deeper on
// a light background so a 10px leaf still reads.
func bpLeafColor(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#87ae8d")
	}
	return ui.Hex("#5f9a6c")
}

// bpAsleep: t's page went to sleep and t is not the tab on screen.
func bpAsleep(w *bpWs, t *bpTab) bool {
	return t.slept && t.view == nil && !t.creating && t.id != w.active
}

// bpTabIcon is a tab chip's icon slot: icon, or the leaf while t sleeps.
func bpTabIcon(c *ui.Context, p *theme.Palette, chip ui.Element, w *bpWs, t *bpTab, icon *ui.SVG, fg ui.Color) {
	target, d := float32(0), bpLeafOut
	if bpAsleep(w, t) {
		target, d = 1, bpLeafIn
	}
	k := chip.AnimateWith("asleep", target, d, hdcEaseOut)
	ui.Box(c.Key("ic")).Size(9.75, 9.75).Shrink(0).IgnoreInput(true).Children(func() {
		if k < 1 {
			ic := ui.Icon(c.Key("ic-page"), icon).Size(9.75, 9.75).TextColor(fg)
			if k > 0 {
				ic.Opacity(1 - k)
			}
			if t.loading {
				ic.TransformOrigin(0.5, 0.5).Spinning("spin", time.Second)
			}
		}
		if k > 0 {
			s := .9 + .1*k
			ui.Icon(c.Key("ic-leaf"), bpILeaf).Size(9.75, 9.75).Absolute().Left(0).Top(0).
				TextColor(bpLeafColor(p)).Opacity(k).TransformOrigin(0.5, 0.5).Scale(s, s)
		}
	})
}
