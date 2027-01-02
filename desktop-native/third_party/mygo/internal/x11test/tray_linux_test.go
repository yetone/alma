//go:build linux && x11real

// Package x11test runs real windows under a window manager:
//
//	xvfb-run sh -c 'xfwm4 & sleep 2; go test -tags x11real -count=1 -v ./internal/x11test'
package x11test

import (
	"os"
	"testing"
	"time"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var window *mygo.Window

// The app runs on the main goroutine, the tests beside it.
func TestMain(m *testing.M) {
	code := 1
	mygo.App.WhenReady(func() {
		window = mygo.NewWindow(mygo.WindowOptions{Title: "x11test", Width: 400, Height: 300,
			Content: ui.View(func(c *ui.Context) { ui.Text(c, "here") })})
		go func() {
			time.Sleep(time.Second)
			code = m.Run()
			os.Exit(code)
		}()
	})
	_ = mygo.App.Run()
	os.Exit(code)
}

func on[T any](fn func() T) T {
	ch := make(chan T, 1)
	mygo.RunOnMain(func() { ch <- fn() })
	return <-ch
}

func shown() [2]bool {
	return on(func() [2]bool { return [2]bool{window.IsVisible(), window.IsMinimized()} })
}

// A window that goes to the tray when it is minimized comes back when it
// is shown, and stays: GTK showed it minimized again, which hid it again
// (yetone/alma-releases#1142).
func TestMinimizedToTrayComesBack(t *testing.T) {
	hides := 0
	off := on(func() func() { return window.OnMinimize(func() { hides++; window.Hide() }) })
	defer on(func() bool { off(); return true })
	for i := 1; i <= 3; i++ {
		on(func() bool { window.Minimize(); return true })
		for end := time.Now().Add(5 * time.Second); shown()[0]; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Skip("this window manager doesn't minimize")
			}
		}
		time.Sleep(300 * time.Millisecond)
		on(func() bool { window.Show(); return true })
		time.Sleep(time.Second)
		if s := shown(); !s[0] || s[1] {
			t.Fatalf("time %d: a second after it was shown: visible %v, minimized %v, hidden %d times", i, s[0], s[1], hides)
		}
	}
	if n := on(func() int { return hides }); n != 3 {
		t.Fatalf("hidden %d times for 3 minimizes", n)
	}
}
