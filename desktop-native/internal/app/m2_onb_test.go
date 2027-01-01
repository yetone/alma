package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestM2OnbSpaceAfterChoice: after the audio-check choice, Space moves the
// cinematic on at once (title, subtitle, Start Now), as OnboardingOverlay's
// window keydown listener does — the clicked choice button, gone, must not
// keep the key.
func TestM2OnbSpaceAfterChoice(t *testing.T) {
	a := c3OnbSetup(t, map[string]any{"dismissed": true})
	onbAsksSound(t, true)
	a.cvShowOnboarding()
	view := func(c *ui.Context) {
		ui.Box(c.Key("m2-under")).Fill()
		a.cvOnboardingOverlay(c)
	}
	tt := ui.NewTester(view, 1280, 820)
	tt.Frame()
	tt.Advance(900 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("Continue Silently"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(1000 * time.Millisecond)
	tt.Frame()
	o := &a.cvApp().onb
	for i, want := range []func() bool{func() bool { return o.title }, func() bool { return o.subtitle }, func() bool { return o.button }} {
		tt.Key(0, ui.KeySpace)
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
		if !want() {
			t.Fatalf("Space %d did not advance the stage (muted %v, focus on mute %v, start %v)", i+1, o.muted, tt.Focused("Toggle sound"), tt.Focused("Start Now"))
		}
	}
}
