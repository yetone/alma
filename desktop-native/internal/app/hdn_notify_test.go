package app

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdnOptions(t *testing.T) {
	n := qwNtNotification{Title: "Fix the build", Subtitle: "Tab 1 · api · mac1", Message: "All green.", CTA: "Open",
		Status:  &n1NtStatus{Label: "Finished", Tone: "done"},
		Actions: []qwNtAction{{ID: "ok", Label: "OK"}}}
	spec := hdnSpec{ID: "herdr:h1:p1", Group: "herdr:h1"}
	mac := hdnOptions(n, spec, "darwin")
	if mac.ID != spec.ID || mac.Group != spec.Group || mac.Subtitle != n.Subtitle || mac.Body != "Finished · All green." {
		t.Fatalf("darwin options: %+v", mac)
	}
	if len(mac.Actions) != 2 || mac.Actions[0] != (mygo.NotificationAction{ID: hdnCTAAction, Title: "Open"}) || mac.Actions[1].ID != "ok" {
		t.Fatalf("darwin actions: %+v", mac.Actions)
	}
	if win := hdnOptions(n, spec, "windows"); len(win.Actions) != 0 {
		t.Fatalf("Windows balloon has unsupported actions: %+v", win.Actions)
	}
	lx := hdnOptions(n, spec, "linux")
	// linuxNotificationOptions: title and message; the daemon's "Open" is the click.
	if lx.Subtitle != "" || lx.Body != "All green." || len(lx.Actions) != 1 || lx.Actions[0].ID != "ok" || lx.Group != "herdr:h1" {
		t.Fatalf("linux options: %+v", lx)
	}
}

func TestHdnAlertSpec(t *testing.T) {
	spec := hdnAlertSpec(herdr.Alert{Path: herdr.PaneRoute("remote:ab12", "w1:p2")})
	if spec.ID != "herdr:remote:ab12:w1:p2" || spec.Group != "herdr:remote:ab12" {
		t.Fatalf("spec: %+v", spec)
	}
	if s := hdnAlertSpec(herdr.Alert{Path: "/chat/x"}); s != (hdnSpec{}) {
		t.Fatalf("non-agent path: %+v", s)
	}
}

func hdnTestGOOS(t *testing.T, goos string) {
	t.Helper()
	old := hdnGOOS
	hdnGOOS = goos
	t.Cleanup(func() { hdnGOOS = old })
}

func TestHdnWindowsNotifications(t *testing.T) {
	hdnTestGOOS(t, "windows")
	use, show, routed, windows, onMain, newWin, area := hdnUseSystem, hdnShow, hdnRouted, qwNtWindows, qwNtOnMain, qwNtNewWindow, qwNtWorkArea
	qwNtOnMain = func(_ *App, fn func()) { fn() }
	qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { return nil }
	qwNtWorkArea = func() mygo.Rectangle { return mygo.Rectangle{Width: 1920, Height: 1040} }
	t.Cleanup(func() {
		hdnUseSystem, hdnShow, hdnRouted, qwNtWindows, qwNtOnMain, qwNtNewWindow, qwNtWorkArea = use, show, routed, windows, onMain, newWin, area
		qwNt = qwNtManager{}
	})
	hdnUseSystem = func() bool { return false }
	hdnRouted = map[string]string{}
	for _, tc := range []struct {
		name     string
		actions  []qwNtAction
		sticky   bool
		stay     bool
		headless bool
		disabled bool
		card     bool
		err      error
	}{
		{name: "reply"},
		{name: "environment opt out", disabled: true, card: true},
		{name: "headless", headless: true, card: true},
		{name: "failure", err: hdnErrUnsupported},
		{name: "approval", actions: []qwNtAction{{ID: "allow", Label: "Allow"}}, card: true},
		{name: "sticky", sticky: true, card: true},
		{name: "keep on screen", stay: true, card: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ALMA_NATIVE_NOTIFICATIONS", "")
			if tc.disabled {
				t.Setenv("ALMA_NATIVE_NOTIFICATIONS", "0")
			}
			qwNt = qwNtManager{}
			hdnRouted = map[string]string{}
			qwNtWindows = func(*App) bool { return !tc.headless }
			a := New()
			a.settingsTree = map[string]any{"general": map[string]any{"notificationsStay": tc.stay, "notificationSound": false}}
			posted := make(chan func(), 1)
			a.post = func(fn func()) { posted <- fn }
			shown := make(chan func(), 1)
			hdnShow = func(o mygo.NotificationOptions, click func(), _ func(string)) error {
				if o.ID == "" || o.Title != "Alma" || o.Body != "Done" || len(o.Actions) != 0 {
					t.Errorf("Windows options: %+v", o)
				}
				shown <- click
				return tc.err
			}
			clicks := 0
			id := a.qwNtNotify(qwNtNotification{Title: "Alma", Message: "Done", Route: "thread", CTA: "Open conversation",
				Actions: tc.actions, Sticky: tc.sticky, OnClick: func() { clicks++ }})
			if tc.card {
				if id == "" || qwNtTop() == nil || qwNtTop().id != id || qwNtTop().kept != tc.stay {
					t.Fatal("expected a card with the requested lifetime")
				}
				return
			}
			if id != "" || len(qwNt.visible)+len(qwNt.queue) != 0 {
				t.Fatal("ordinary Windows notification created a card before system delivery")
			}
			select {
			case click := <-shown:
				if tc.err == nil {
					click()
				}
			case <-time.After(2 * time.Second):
				t.Fatal("no system notification")
			}
			select {
			case update := <-posted:
				update()
			case <-time.After(2 * time.Second):
				t.Fatal("no click or fallback posted")
			}
			if tc.err != nil {
				if len(hdnRouted) != 0 {
					t.Fatalf("failed delivery left stale routes: %v", hdnRouted)
				}
				if len(qwNt.visible) != 1 || len(qwNt.queue) != 0 || !qwNtTop().n.cardOnly || clicks != 0 {
					t.Fatal("failed delivery must fall back to exactly one card without retrying")
				}
			} else if clicks != 1 || len(qwNt.visible)+len(qwNt.queue) != 0 {
				t.Fatalf("clicks = %d, want one click and no card", clicks)
			}
		})
	}
}

func TestHdnWindowsDistinctIDs(t *testing.T) {
	hdnTestGOOS(t, "windows")
	t.Setenv("ALMA_NATIVE_NOTIFICATIONS", "")
	use, show, closeFn, windows, routed := hdnUseSystem, hdnShow, hdnClose, qwNtWindows, hdnRouted
	t.Cleanup(func() {
		hdnUseSystem, hdnShow, hdnClose, qwNtWindows, hdnRouted = use, show, closeFn, windows, routed
		qwNt = qwNtManager{}
	})
	hdnUseSystem = func() bool { return false }
	qwNtWindows = func(*App) bool { return true }
	hdnRouted = map[string]string{}
	shown := make(chan string, 2)
	hdnShow = func(o mygo.NotificationOptions, _ func(), _ func(string)) error {
		shown <- o.ID
		return nil
	}
	closed := map[string]int{}
	hdnClose = func(id string) { closed[id]++ }
	a := &App{settingsTree: map[string]any{"general": map[string]any{"notificationSound": false}}}
	for _, spec := range []hdnSpec{{}, {ID: "herdr:h:p"}} {
		var ids [2]string
		for i := range ids {
			if !a.hdnSystem(qwNtNotification{Title: "Done", Route: "thread"}, spec) {
				t.Fatal("not routed to Windows")
			}
			select {
			case ids[i] = <-shown:
			case <-time.After(2 * time.Second):
				t.Fatal("not shown")
			}
		}
		if ids[0] == "" || ids[1] == "" || ids[0] == ids[1] || len(hdnRouted) != 2 {
			t.Errorf("spec %q: Windows notifications need distinct IDs, got %q, routes %v", spec.ID, ids, hdnRouted)
		}
		a.qwNtDismissRoute("thread")
		if len(hdnRouted) != 0 || len(closed) != 2 || closed[ids[0]] != 1 || closed[ids[1]] != 1 {
			t.Errorf("dismiss route: closed %v, remaining %v", closed, hdnRouted)
		}
		clear(closed)
	}
}

func TestHdnSystemRoutesClicksAndActions(t *testing.T) {
	hdnTestGOOS(t, "linux")
	oldUse, oldShow, oldChime := hdnUseSystem, hdnShow, qwNtChime
	defer func() { hdnUseSystem, hdnShow, qwNtChime = oldUse, oldShow, oldChime }()
	rang := make(chan struct{}, 2)
	qwNtChime = func() { rang <- struct{}{} }
	var mu sync.Mutex
	var got mygo.NotificationOptions
	var click func()
	var act func(string)
	shown := make(chan struct{}, 1)
	hdnUseSystem = func() bool { return true }
	hdnShow = func(o mygo.NotificationOptions, c func(), a func(string)) error {
		mu.Lock()
		got, click, act = o, c, a
		mu.Unlock()
		shown <- struct{}{}
		return nil
	}
	a := &App{}
	var clicks, okActs int
	n := qwNtNotification{Title: "t", Message: "m", CTA: "Open", Actions: []qwNtAction{{ID: "ok", Label: "OK"}},
		OnClick:  func() { clicks++ },
		OnAction: func(id string) { okActs++ }}
	if !a.hdnSystem(n, hdnSpec{ID: "x", Group: "g"}) {
		t.Fatal("not routed to the system")
	}
	select {
	case <-shown:
	case <-time.After(2 * time.Second):
		t.Fatal("not shown")
	}
	mu.Lock()
	defer mu.Unlock()
	// The daemon stays quiet; Alma rings its own chime.
	if got.ID != "x" || got.Group != "g" || !got.Silent {
		t.Fatalf("options: %+v", got)
	}
	select {
	case <-rang:
	case <-time.After(2 * time.Second):
		t.Fatal("no chime")
	}
	click()
	act(hdnCTAAction)
	act("ok")
	if clicks != 2 || okActs != 1 {
		t.Fatalf("clicks %d, actions %d", clicks, okActs)
	}
	// Settings > General > Notification sound off: still silent, no chime.
	mu.Unlock()
	a.settingsTree = map[string]any{"general": map[string]any{"notificationSound": false}}
	a.hdnSystem(n, hdnSpec{ID: "y"})
	<-shown
	mu.Lock()
	if !got.Silent {
		t.Fatalf("options: %+v", got)
	}
	select {
	case <-rang:
		t.Fatal("chimed with the sound off")
	case <-time.After(100 * time.Millisecond):
	}
	hdnUseSystem = func() bool { return false }
	if a.hdnSystem(n, hdnSpec{}) {
		t.Fatal("routed while the card is in use")
	}
}

// TestHdnMacOSByChoice: on macOS the card stays the default; Settings >
// General > Use macOS notifications hands them to Notification Center, and
// one macOS refuses (not allowed in System Settings) shows as the card
// instead of being lost (Discord: royce).
func TestHdnMacOSByChoice(t *testing.T) {
	use, show, goos, chime, speak, newWin, wins := hdnUseSystem, hdnShow, hdnGOOS, qwNtChime, qwNtSpeak, qwNtNewWindow, qwNtWindows
	t.Cleanup(func() {
		hdnUseSystem, hdnShow, hdnGOOS, qwNtChime, qwNtSpeak, qwNtNewWindow, qwNtWindows = use, show, goos, chime, speak, newWin, wins
		qwNt = qwNtManager{}
	})
	hdnUseSystem = func() bool { return false }
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { return nil }
	qwNtWindows = func(*App) bool { return true }
	qwNt = qwNtManager{}
	var fail error
	shown := make(chan struct{}, 4)
	hdnShow = func(mygo.NotificationOptions, func(), func(string)) error {
		shown <- struct{}{}
		return fail
	}
	a := New()
	n := qwNtNotification{Title: "Agent finished", Message: "Done"}

	hdnGOOS = "darwin"
	if a.hdnSystem(n, hdnSpec{}) {
		t.Fatal("macOS sent to Notification Center without the switch")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"systemNotifications": true}}
	hdnGOOS = "windows"
	sticky := n
	sticky.Sticky = true
	if a.hdnSystem(sticky, hdnSpec{}) {
		t.Fatal("the macOS switch moved a sticky Windows notification off the card")
	}
	hdnGOOS = "darwin"
	if !a.hdnSystem(n, hdnSpec{}) {
		t.Fatal("the switch is on but the card was used")
	}
	<-shown
	if c := len(qwNt.visible) + len(qwNt.queue); c != 0 {
		t.Fatalf("shown twice: %d cards", c)
	}

	fail = mygo.ErrNotificationsDenied
	a.qwNtNotify(n)
	<-shown
	deadline := time.Now().Add(2 * time.Second)
	for len(qwNt.visible)+len(qwNt.queue) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c := len(qwNt.visible) + len(qwNt.queue); c != 1 {
		t.Fatalf("denied by macOS: %d cards, want 1", c)
	}
	select {
	case <-shown:
		t.Fatal("the fallback card went to the system again")
	case <-time.After(50 * time.Millisecond):
	}
}
