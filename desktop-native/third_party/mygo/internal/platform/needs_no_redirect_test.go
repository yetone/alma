package platform

import "testing"

// NeedsNoRedirect keeps the Windows redirect-bitmap decision in one
// place: material windows, flyouts and transparent surfaces behave as
// before, and native UI marked BackdropReady opens ready for a live
// material switch (the Settings window) when system backdrops and
// DirectComposition are available.
func TestNeedsNoRedirect(t *testing.T) {
	cases := []struct {
		name         string
		opts         WindowOptions
		hiddenTitle  bool
		backdrops    bool
		composition  bool
		wantRedirect bool
	}{
		{
			name:         "settings-like solid native UI ready for backdrop on Win11+composition",
			opts:         WindowOptions{Surface: true, BackdropReady: true},
			hiddenTitle:  true,
			backdrops:    true,
			composition:  true,
			wantRedirect: true,
		},
		{
			name:        "settings-like solid without composition stays liable to redirect",
			opts:        WindowOptions{Surface: true, BackdropReady: true},
			hiddenTitle: true,
			backdrops:   true,
			composition: false,
		},
		{
			name:        "solid native UI not marked ready keeps its bitmap",
			opts:        WindowOptions{Surface: true},
			hiddenTitle: true,
			backdrops:   true,
			composition: true,
		},
		{
			name:        "older Windows without system backdrops keeps its bitmap",
			opts:        WindowOptions{Surface: true, BackdropReady: true},
			hiddenTitle: true,
			backdrops:   false,
			composition: true,
		},
		{
			name:         "webview with vibrancy on Win11",
			opts:         WindowOptions{Vibrancy: "glass"},
			backdrops:    true,
			composition:  false,
			wantRedirect: true,
		},
		{
			name:        "webview with vibrancy needs composition under a hidden title bar",
			opts:        WindowOptions{Vibrancy: "glass"},
			hiddenTitle: true,
			backdrops:   true,
			composition: false,
		},
		{
			name:         "webview with background blur on Win11",
			opts:         WindowOptions{BackgroundBlur: 48},
			backdrops:    true,
			composition:  false,
			wantRedirect: true,
		},
		{
			name:         "transparent surface uses composition",
			opts:         WindowOptions{Surface: true, Transparent: true},
			backdrops:    false,
			composition:  true,
			wantRedirect: true,
		},
		{
			name:        "transparent surface without composition",
			opts:        WindowOptions{Surface: true, Transparent: true},
			backdrops:   true,
			composition: false,
		},
		{
			name:         "flyout uses composition",
			opts:         WindowOptions{Flyout: &Flyout{}, Surface: true},
			backdrops:    false,
			composition:  true,
			wantRedirect: true,
		},
		{
			name:        "plain opaque window",
			opts:        WindowOptions{},
			backdrops:   true,
			composition: true,
		},
	}
	for _, c := range cases {
		got := NeedsNoRedirect(&c.opts, c.hiddenTitle, c.backdrops, c.composition)
		// wantRedirect true means NeedsNoRedirect (no redirection bitmap).
		if got != c.wantRedirect {
			t.Errorf("%s: NeedsNoRedirect = %v, want %v", c.name, got, c.wantRedirect)
		}
	}
}
