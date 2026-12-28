package app

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Electron's powerMonitor and powerSaveBlocker, which the server uses and
// its headless shim cannot provide (server-patches/fa6-power-host.patch):
//
//   - the idle time and the window's focus, every fa6PowerEvery, for the
//     phone push's at-the-desk check (server.ts userIsAtDesk: with a shim
//     that always says 0 s idle, no reply ever reached the phone);
//   - lock-screen / unlock-screen / suspend / resume as they happen, for the
//     activity recorder (it closes the session and stops capturing behind
//     the lock screen);
//   - the server's started blockers (screen live holds the display awake
//     while a phone watches), at the capture host's /keep-awake.

var (
	fa6PowerEvery = 5 * time.Second
	// fa6IdleTime is the system's idle time; ok false without the app.
	fa6IdleTime = func() (time.Duration, bool) {
		if !mygo.App.IsReady() {
			return 0, false
		}
		return mygo.Power.IdleTime(), true
	}
	// fa6WakeDisplay lights an asleep display (fa6_wake_*.go).
	fa6WakeDisplay = fa6WakeDisplayNow
	// fa6KeepAwake holds the system (and display) awake until release.
	fa6KeepAwake = func(display bool) (release func()) {
		if !mygo.App.IsReady() {
			return func() {}
		}
		return mygo.Power.KeepAwake("Alma is sharing the screen", display)
	}
	fa6PowerEventsOnce sync.Once
)

type fa6PowerState struct {
	client atomic.Pointer[api.Client] // the server events go to
	mu     sync.Mutex
	cancel context.CancelFunc

	fed        atomic.Int32 // feed posts the server took (e2e)
	awakeCalls atomic.Int32 // /keep-awake requests (e2e)

	awakeMu      sync.Mutex
	awakeRelease func()
	awakeDisplay bool
	awakeSeen    map[string]bool // display blockers already woken for
}

var fa6PowerStates sync.Map // *App -> *fa6PowerState

func (a *App) fa6Power() *fa6PowerState {
	s, _ := fa6PowerStates.LoadOrStore(a, &fa6PowerState{})
	return s.(*fa6PowerState)
}

// fa6PowerStart feeds client's server; called on every backend connect.
func (a *App) fa6PowerStart(client *api.Client) {
	s := a.fa6Power()
	s.client.Store(client)
	ctx, cancel := context.WithCancel(a.ctx)
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel = cancel
	s.mu.Unlock()
	uiStallWatchStart() // ui_stall_watch.go
	if mygo.App.IsReady() {
		fa6PowerEventsOnce.Do(func() {
			for _, ev := range []struct {
				on   func(func()) func()
				name string
			}{
				{mygo.Power.OnLockScreen, "lock-screen"},
				{mygo.Power.OnUnlockScreen, "unlock-screen"},
				{mygo.Power.OnSuspend, "suspend"},
				{mygo.Power.OnResume, "resume"},
			} {
				name := ev.name
				ev.on(func() { go a.fa6PowerEvent(name) })
			}
		})
	}
	go func() {
		for {
			idle, ok := fa6IdleTime()
			if ok {
				win := a.win
				focused := win != nil && !win.IsDestroyed() && win.IsFocused()
				rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
				update := map[string]any{"idleSeconds": idle.Seconds(), "focused": focused}
				slPowerScreen(update) // sl_screen.go: displays + Screen Recording
				err := client.Fa6Power(rctx, update)
				rcancel()
				if err == nil {
					s.fed.Add(1)
				}
				var ae *api.Error
				if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
					log.Printf("power feed: the server has no %s (server-patches/fa6-power-host.patch)", api.Fa6PowerPath)
					<-ctx.Done()
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(fa6PowerEvery):
			}
		}
	}()
}

// fa6PowerEvent tells the server a power event.
func (a *App) fa6PowerEvent(name string) {
	guiActivityPowerEvent(name)
	client := a.fa6Power().client.Load()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	if err := client.Fa6Power(ctx, map[string]any{"event": name}); err != nil {
		log.Printf("power feed: %s: %v", name, err)
	}
}

// fa6KeepAwakeSet holds the system awake while blockers (id ->
// prevent-display-sleep) has any, the display too when one asks for it.
func (a *App) fa6KeepAwakeSet(blockers map[string]bool) {
	s := a.fa6Power()
	s.awakeMu.Lock()
	defer s.awakeMu.Unlock()
	if blockers != nil {
		s.awakeCalls.Add(1)
	}
	want, display := len(blockers) > 0, false
	for _, d := range blockers {
		display = display || d
	}
	if s.awakeRelease != nil && (!want || display != s.awakeDisplay) {
		s.awakeRelease()
		s.awakeRelease = nil
	}
	if want && s.awakeRelease == nil {
		s.awakeRelease, s.awakeDisplay = fa6KeepAwake(display), display
	}
	// A new phone watching the screen also wakes a display that had
	// already gone to sleep: holding it awake would leave it dark.
	seen := map[string]bool{}
	wake := false
	for id, d := range blockers {
		if d {
			seen[id] = true
			wake = wake || !s.awakeSeen[id]
		}
	}
	s.awakeSeen = seen
	if wake {
		fa6WakeDisplay()
	}
}

// fa6KeepAwakeHeld reports whether the app holds the system awake, and
// the display.
func (a *App) fa6KeepAwakeHeld() (held, display bool) {
	s := a.fa6Power()
	s.awakeMu.Lock()
	defer s.awakeMu.Unlock()
	return s.awakeRelease != nil, s.awakeDisplay
}
