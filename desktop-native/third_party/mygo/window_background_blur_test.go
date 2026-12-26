package mygo

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/internal/fake"
)

// fakeWindowBackend installs the in-memory backend for the test.
func fakeWindowBackend(t *testing.T) *fake.Backend {
	t.Helper()
	b := fake.New()
	backendOnce = sync.Once{}
	theBackend = b
	backendOnce.Do(func() {})
	return b
}

// SetBackgroundBlur clamps the radius to 0..100 and reaches the backend;
// SetVibrancy reaches it too, and both record what the window got.
func TestBackgroundBlurAndVibrancyFakeBackend(t *testing.T) {
	fakeWindowBackend(t)
	w := newWindow(WindowOptions{
		Title: "glass", Width: 400, Height: 300, Hidden: true,
		BackgroundBlur: 250, Vibrancy: VibrancyGlass,
	}, nil, 0, nil)
	fw, ok := w.native.(*fake.Window)
	if !ok {
		t.Fatalf("native %T, want *fake.Window", w.native)
	}
	if got := fw.Opts.BackgroundBlur; got != 100 {
		t.Errorf("WindowOptions.BackgroundBlur = %d, want clamped 100", got)
	}
	if got := fw.BackgroundBlur(); got != 100 {
		t.Errorf("initial blur = %d, want 100", got)
	}
	if got := fw.Vibrancy(); got != string(VibrancyGlass) {
		t.Errorf("initial vibrancy = %q, want glass", got)
	}
	if got := fw.Opts.Vibrancy; got != string(VibrancyGlass) {
		t.Errorf("WindowOptions.Vibrancy = %q, want glass", got)
	}

	// Clamping at the edges and in the middle.
	for _, tc := range []struct{ in, want int }{{-20, 0}, {0, 0}, {48, 48}, {100, 100}, {101, 100}} {
		w.SetBackgroundBlur(tc.in)
		if got := fw.BackgroundBlur(); got != tc.want {
			t.Errorf("SetBackgroundBlur(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}

	// Live vibrancy changes reach the window.
	w.SetVibrancy(VibrancyNone)
	if got := fw.Vibrancy(); got != "" {
		t.Errorf("SetVibrancy(none) = %q, want empty", got)
	}
	w.SetVibrancy(VibrancyMica)
	if got := fw.Vibrancy(); got != string(VibrancyMica) {
		t.Errorf("SetVibrancy(mica) = %q, want mica", got)
	}
	w.Close()
}
