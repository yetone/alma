package app

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The staged reveal after the onboarding cinematic (contexts/reveal/
// RevealProvider.tsx). While the cinematic plays the main window's parts
// sit at opacity 0 (hideAllImmediately); when it ends each part fades in
// (transition-opacity ease-out) on its own timer: the sidebar layer, then
// the chrome buttons, then the content (title strip, page) and the thread's
// messages, then the thread composer.
//
// Every normal launch runs it too: App.tsx mounts RevealProvider with
// initialRevealed={false}, so the window starts with every part at 0 until
// loadOnboardingState decides (fr_reveal.go: frRevealBootCheck,
// frRevealStartFast). Both use RevealProvider's FAST_* timing, 1.4s in all;
// its SLOW_* one kept a new user in front of an empty page for 4s after
// Start Now (postmortem 865).

type cgRevealStage int

const (
	cgRevSidebar cgRevealStage = iota
	cgRevButtons
	cgRevContent
	cgRevInput
)

// RevealProvider's FAST_* timing: every delay 50ms, every fade 300ms.
const (
	frRevDelayFast = 50 * time.Millisecond
	frRevFadeFast  = 300 * time.Millisecond
)

// frRevealBootAuto is whether a new main window starts hidden, waiting for
// the launch reveal. Off under go test: shots expect a settled window, and
// a test drives the reveal itself (e2e_fr_test.go).
var frRevealBootAuto = func() bool { return !testing.Testing() }

type cgRevealState struct {
	hidden  bool      // hideAllImmediately: every stage at 0 until start
	start   time.Time // startReveal; zero while hidden or done
	pending bool      // start at the next frame (its time is c.Now())
	boot    time.Time // waiting for the launch gate since (zero: not waiting)
}

var (
	cgRevealMu     sync.Mutex
	cgRevealStates = map[*App]*cgRevealState{}
)

func (a *App) cgReveal() *cgRevealState {
	cgRevealMu.Lock()
	defer cgRevealMu.Unlock()
	st := cgRevealStates[a]
	if st == nil {
		// A remote chat (rc_host.go) draws into a window already shown:
		// the launch gate runs on this computer's App only, so its chat
		// sat at opacity 0 for frRevealBootGrace and then faded in — a
		// blank window on every first switch to another computer.
		st = &cgRevealState{hidden: a.rc.parent == nil && frRevealBootAuto()}
		if st.hidden {
			st.boot = time.Now()
		}
		cgRevealStates[a] = st
	}
	return st
}

// cgRevealHide is hideAllImmediately.
func (a *App) cgRevealHide() {
	*a.cgReveal() = cgRevealState{hidden: true}
}

// cgRevealAt is when stage starts fading in, after startReveal, for the
// given step delay and fade.
func cgRevealAt(stage cgRevealStage, delay, fade time.Duration) time.Duration {
	switch stage {
	case cgRevSidebar:
		return delay
	case cgRevButtons:
		return delay + fade + delay
	case cgRevContent:
		return delay + 2*(fade+delay)
	}
	return delay + 3*(fade+delay)
}

// cgRevealFade sets e's opacity for stage while a reveal runs, and asks
// for the frames it needs.
func (a *App) cgRevealFade(c *ui.Context, e ui.Element, stage cgRevealStage) ui.Element {
	st := a.cgReveal()
	if !st.hidden {
		return e
	}
	now := c.Now()
	a.frRevealBootCheck(c, st, now)
	if st.pending {
		st.pending, st.start = false, now
	}
	if st.start.IsZero() {
		return e.Opacity(0)
	}
	const delay, fade = frRevDelayFast, frRevFadeFast
	end := cgRevealAt(cgRevInput, delay, fade) + fade
	el := now.Sub(st.start)
	if el >= end {
		st.hidden = false // isRevealing: false
		return e
	}
	el -= cgRevealAt(stage, delay, fade)
	switch {
	case el < 0:
		e.Opacity(0)
		c.After(-el)
	case el < fade:
		e.Opacity(twEaseOut(float32(el) / float32(fade)))
		c.AnimationFrame()
	default:
		c.After(end - (el + cgRevealAt(stage, delay, fade)))
	}
	return e
}

// cgRevealSkip is skipReveal: every part shown at once.
func (a *App) cgRevealSkip() {
	*a.cgReveal() = cgRevealState{}
}
