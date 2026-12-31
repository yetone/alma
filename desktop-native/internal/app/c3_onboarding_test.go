package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func c3OnbSetup(t *testing.T, onboarding map[string]any) *App {
	oldPath, oldAuto := cvLocalPath, cvOnboardingAuto
	local := filepath.Join(t.TempDir(), "local.json")
	cvLocalPath = func() string { return local }
	cvOnboardingAuto = func() bool { return true }
	cvLocal.mu.Lock()
	cvLocal.loaded, cvLocal.m = false, nil
	cvLocal.mu.Unlock()
	t.Cleanup(func() {
		cvLocalPath, cvOnboardingAuto = oldPath, oldAuto
		cvLocal.mu.Lock()
		cvLocal.loaded, cvLocal.m = false, nil
		cvLocal.mu.Unlock()
	})
	return &App{settingsTree: map[string]any{"onboarding": onboarding}}
}

func c3Launched() bool {
	v, _ := cvLocalGet(cvLaunchedKey)
	return v == "true"
}

// noPermRequest fails the test on a request for a macOS permission.
func noPermRequest(t *testing.T) {
	t.Helper()
	old := permRequest
	permRequest = func(key string) { t.Errorf("asked for %s", key) }
	t.Cleanup(func() { permRequest = old })
}

// Start Now leads straight to the home: launched, revealed, and no page
// over it asking for Accessibility and Screen Recording before anything
// was done with them (postmortem 817).
func TestC3OnboardingEndsAtTheHome(t *testing.T) {
	noPermRequest(t)
	a := c3OnbSetup(t, map[string]any{})
	a.cvShowOnboarding()
	a.cvOnbComplete()
	if !c3Launched() || !a.cgReveal().pending || a.cvApp().onb.visible {
		t.Fatalf("launched %v, reveal %v, intro up %v", c3Launched(), a.cgReveal().pending, a.cvApp().onb.visible)
	}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) { a.pjOverlays(c, p) }, 1280, 820)
	tt.Frame()
	if texts := tt.Texts(); len(texts) != 0 {
		t.Fatalf("something covers the home: %q", texts)
	}
}

// A returning user who never saw the old permissions page does not get
// one now either: straight to the fast reveal.
func TestC3OnboardingReturningUser(t *testing.T) {
	noPermRequest(t)
	a := c3OnbSetup(t, map[string]any{"dismissed": true})
	a.cvOnboardingGate()
	if a.cvApp().onb.visible {
		t.Fatal("cinematic replayed for a returning user")
	}
	if r := a.cgReveal(); !c3Launched() || !r.pending || !r.fast {
		t.Fatalf("launched %v, reveal %+v", c3Launched(), *r)
	}
}
