package app

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// activityPermHarness: the recorder's page on a Mac with the given
// permissions, and what was asked of macOS and of the server.
func activityPermHarness(t *testing.T, asksOS bool, screen string, ax bool) (sh *settingsHarness, asked, served func() []string) {
	t.Helper()
	var mu sync.Mutex
	var os, srv []string
	oldReq, oldAsks := permRequest, activityAsksOS
	activityAsksOS = asksOS
	permRequest = func(key string) { mu.Lock(); os = append(os, key); mu.Unlock() }
	t.Cleanup(func() { permRequest, activityAsksOS = oldReq, oldAsks })
	get := func(l *[]string) func() []string {
		return func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(*l) }
	}
	sh = newSettingsHarnessWith(t, "activity", 2400, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/activity-recorder/permissions":
			axs := "false"
			if ax {
				axs = "true"
			}
			w.Write([]byte(`{"platform":"darwin","screenRecording":"` + screen + `","accessibility":` + axs + `,"openSettingsCapable":true}`))
			return true
		case "/api/activity-recorder/permissions/open":
			mu.Lock()
			srv = append(srv, r.URL.Query().Get("which"))
			mu.Unlock()
		}
		return false
	})
	for i := 0; i < 300 && !strings.Contains(strings.Join(sh.tt.Texts(), "\n"), "macOS permissions"); i++ {
		sh.frames(1)
	}
	return sh, get(&os), get(&srv)
}

func (sh *settingsHarness) waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 300 && !ok(); i++ {
		sh.frames(1)
	}
	if !ok() {
		t.Fatalf("never: %s", what)
	}
}

// The recorder is off until turned on (X: @AnderLu29), and turning it on is
// when macOS is asked for Screen Recording: the first launch no longer is.
func TestActivityToggleAsksForScreenRecording(t *testing.T) {
	sh, asked, served := activityPermHarness(t, true, "denied", false)
	if activityBool(sh.a.activityCfg(), "enabled", true) {
		t.Fatal("the recorder is on by default")
	}
	if got := asked(); len(got) != 0 {
		t.Fatalf("opening the page asked for %v", got)
	}
	st := pageState[activityState](&sh.a.sw, "activity")
	sh.a.activityToggle(st, true)
	sh.waitFor(t, "asked for Screen Recording", func() bool { return len(asked()) > 0 })
	if got := asked(); !slices.Equal(got, []string{"screen_recording"}) || len(served()) != 0 {
		t.Fatalf("asked macOS for %v, the server for %v", got, served())
	}
	sh.waitFor(t, "turned on", func() bool { return !st.toggling })
	sh.a.activityToggle(st, false)
	sh.frames(30)
	if got := asked(); len(got) != 1 {
		t.Fatalf("turning it off asked too: %v", got)
	}
}

// With the permission there, turning it on asks for nothing.
func TestActivityToggleGranted(t *testing.T) {
	sh, asked, _ := activityPermHarness(t, true, "granted", false)
	st := pageState[activityState](&sh.a.sw, "activity")
	sh.a.activityToggle(st, true)
	sh.waitFor(t, "turned on", func() bool { return !st.toggling })
	sh.frames(30)
	if got := asked(); len(got) != 0 {
		t.Fatalf("asked for %v", got)
	}
}

// The rows' buttons ask macOS from the app, which puts Alma in System
// Settings' list; a browser's page has only the server to open it with.
func TestActivityPermRowsAsk(t *testing.T) {
	sh, asked, served := activityPermHarness(t, true, "granted", false)
	sh.click(t, "Open System Settings")
	sh.waitFor(t, "asked for Accessibility", func() bool { return len(asked()) > 0 })
	if got := asked(); !slices.Equal(got, []string{"accessibility"}) || len(served()) != 0 {
		t.Fatalf("asked macOS for %v, the server for %v", got, served())
	}
}

func TestActivityPermRowsInTheBrowser(t *testing.T) {
	sh, asked, served := activityPermHarness(t, false, "granted", false)
	sh.click(t, "Open System Settings")
	sh.waitFor(t, "the server opened it", func() bool { return len(served()) > 0 })
	if got := served(); !slices.Equal(got, []string{"accessibility"}) || len(asked()) != 0 {
		t.Fatalf("the server %v, macOS %v", got, asked())
	}
}

// Another computer's Settings, open on this Mac: its permissions are its
// own, so nothing is asked for here.
func TestActivityPermOfAnotherComputer(t *testing.T) {
	sh, asked, served := activityPermHarness(t, true, "denied", false)
	st := pageState[activityState](&sh.a.sw, "activity")
	sh.a.rc.parent = New()
	sh.a.activityAskScreen()
	sh.a.activityOpenPerm(st, "screen")
	for i := 0; i < 500 && len(served()) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := served(); !slices.Equal(got, []string{"screen"}) || len(asked()) != 0 {
		t.Fatalf("its server %v, this Mac's macOS %v", got, asked())
	}
}

// Start recording in the menu bar asks as well: it never opens the page.
func TestTrayRecordingAsksForScreenRecording(t *testing.T) {
	sh, asked, _ := activityPermHarness(t, true, "denied", false)
	sh.a.menus.sys.recOn = true
	sh.a.menusToggleRecording()
	sh.frames(30)
	if got := asked(); len(got) != 0 {
		t.Fatalf("stopping asked for %v", got)
	}
	sh.a.menus.sys.recOn = false
	sh.a.menusToggleRecording()
	sh.waitFor(t, "asked for Screen Recording", func() bool { return len(asked()) > 0 })
	if got := asked(); !slices.Equal(got, []string{"screen_recording"}) {
		t.Fatalf("asked for %v", got)
	}
}
