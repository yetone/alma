package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The launch-time reveal, startReveal(true) (contexts/reveal/
// RevealProvider.tsx FAST_* timing): the main window opens with every part
// hidden (RevealProvider initialRevealed={false}); loadOnboardingState
// then either plays the cinematic (hideAllImmediately) or, for a returning
// user, runs this fast reveal. Its catch path reveals fast too, so a
// settings load that fails never leaves the window blank.

// frRevealBootGrace is how long the window may wait for the launch gate
// before it reveals anyway (settings never arriving, a gate that never
// runs): Electron's catch path, for failures native reports only by log.
const frRevealBootGrace = 4 * time.Second

// frRevealStartFast is startReveal(true): every part re-hidden, then the
// 50ms/300ms staged fade from the next frame.
func (a *App) frRevealStartFast() {
	st := a.cgReveal()
	*st = cgRevealState{hidden: true, pending: true, fast: true}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// frRevealSettingsFailed is loadOnboardingState's catch: a returning user
// is assumed and the window revealed fast.
func (a *App) frRevealSettingsFailed() {
	if st := a.cgReveal(); !st.boot.IsZero() {
		a.frRevealStartFast()
	}
}

// frRevealBootCheck reveals a window still waiting for the launch gate
// once the backend is known to be down or the gate is overdue.
func (a *App) frRevealBootCheck(c *ui.Context, st *cgRevealState, now time.Time) {
	if st.boot.IsZero() {
		return
	}
	if left := frRevealBootGrace - now.Sub(st.boot); a.backendErr == "" && left > 0 {
		c.After(left)
		return
	}
	*st = cgRevealState{hidden: true, pending: true, fast: true}
}
