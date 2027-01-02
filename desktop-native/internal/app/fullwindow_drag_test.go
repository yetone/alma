package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Pages that cover the whole window cover its title bar too, so each has to
// move the window itself.

// fwDrags reports whether a press at (x, y) begins moving the window.
func fwDrags(tt *ui.Tester, x, y float32) bool {
	n := tt.WindowDrags()
	tt.Press(x, y)
	tt.Release(x, y)
	tt.Frame()
	return tt.WindowDrags() == n+1
}

// TestOnboardingDragsWindow: the intro moves the window from anywhere but
// its buttons, on the audio check and after it, and Space still works.
func TestOnboardingDragsWindow(t *testing.T) {
	a := c3OnbSetup(t, map[string]any{"dismissed": true})
	onbAsksSound(t, true) // the audio check, on the systems without sound too
	a.cvShowOnboarding()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c.Key("under")).Fill()
		a.cvOnboardingOverlay(c)
	}, 1280, 820)
	tt.Frame()
	tt.Advance(900 * time.Millisecond)
	tt.Frame()
	for _, at := range [][2]float32{{640, 10}, {60, 400}, {640, 312}, {640, 780}} {
		if !fwDrags(tt, at[0], at[1]) {
			t.Errorf("audio check: a press at %v does not move the window", at)
		}
	}
	n := tt.WindowDrags()
	if err := tt.Click("Continue Silently"); err != nil {
		t.Fatal(err)
	}
	if tt.WindowDrags() != n {
		t.Error("a press on a button moved the window")
	}
	o := &a.cvApp().onb
	if o.check != 2 {
		t.Fatalf("check = %d after Continue Silently, want 2", o.check)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	for _, at := range [][2]float32{{640, 10}, {640, 410}, {60, 780}} {
		if !fwDrags(tt, at[0], at[1]) {
			t.Errorf("intro: a press at %v does not move the window", at)
		}
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !o.title {
		t.Error("Space does nothing after the window was moved")
	}
	if err := tt.Click("Skip"); err != nil {
		t.Fatal(err)
	}
	if !o.exiting {
		t.Error("Skip does nothing")
	}
}

// TestInfographicFullscreenDragsWindow: the preview's bar moves the window;
// its body pans the picture instead.
func TestInfographicFullscreenDragsWindow(t *testing.T) {
	old := azIgFS
	t.Cleanup(func() { azIgFS = old })
	azIgFS = &azIgFull{doc: &igDoc{}, dark: true, zoom: 1}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) { a.azIgOverlay(c, theme.Dark()) }, 1280, 820)
	tt.Frame()
	if !fwDrags(tt, 300, 20) {
		t.Error("a press on the bar does not move the window")
	}
	if fwDrags(tt, 640, 500) {
		t.Error("a press on the picture moves the window")
	}
}
