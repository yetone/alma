package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// TestQwNtWebToast: in a browser a notification is a toast in the window,
// never a card window, which there fills the page and takes every click
// until it goes (Discord: Chicring). Its button runs the card's click.
func TestQwNtWebToast(t *testing.T) {
	hdnTestGOOS(t, "darwin") // exercise the card path independently of the host OS
	chime, speak, use, inWin, newWin, wins := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtInWindow, qwNtNewWindow, qwNtWindows
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNtInWindow = func() bool { return true }
	made := 0
	qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { made++; return nil }
	qwNtWindows = func(*App) bool { return true }
	qwNt = qwNtManager{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem, qwNtInWindow, qwNtNewWindow, qwNtWindows = chime, speak, use, inWin, newWin, wins
		qwNt = qwNtManager{}
	})
	a := New()
	clicked := false
	a.qwNtNotify(qwNtNotification{Title: "Agent finished", Subtitle: "alma", Message: "Done", OnClick: func() { clicked = true }})
	if made != 0 || len(qwNt.visible)+len(qwNt.queue) != 0 {
		t.Fatalf("a card window on the web: %d made, %d cards", made, len(qwNt.visible)+len(qwNt.queue))
	}
	if len(a.toasts) != 1 {
		t.Fatalf("toasts = %d, want 1", len(a.toasts))
	}
	it := a.toasts[0]
	if it.title != "Agent finished" || it.desc != "alma · Done" || it.action == "" || it.left != qwNtDefaultLife {
		t.Fatalf("toast = %+v", it)
	}
	it.onAction()
	if !clicked {
		t.Fatal("the toast's button does not open what the card opens")
	}

	a.qwNtNotify(qwNtNotification{Title: "Needs you", Message: "Allow?", Sticky: true})
	if it := a.toasts[0]; it.title != "Needs you" || !it.c2Close || it.left < time.Hour || it.action != "" {
		t.Fatalf("sticky toast = %+v", it)
	}
}
