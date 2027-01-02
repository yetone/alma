package app

import (
	"testing"

	"github.com/egoist/mygo"
)

// TestSecondaryWindowsKeepTheirSize: the image viewer, the Gallery, Share
// Conversation and Live Coding open again at the size and place they were
// left at (the viewer came back at 1000×700 for every picture), each under
// a key of its own.
func TestSecondaryWindowsKeepTheirSize(t *testing.T) {
	a := New()
	seen := map[string]string{"main": "main window", "settings": "Settings"}
	for name, o := range map[string]mygo.WindowOptions{
		"image viewer": a.gwLightboxOpts(),
		"gallery":      a.gwGalleryOpts(),
		"share":        a.qwShareOpts(),
		"live coding":  a.gwlOpts(),
	} {
		if o.StateKey == "" {
			t.Errorf("%s: no StateKey, so its size is forgotten when it closes", name)
			continue
		}
		if other := seen[o.StateKey]; other != "" {
			t.Errorf("%s: StateKey %q is the %s's too", name, o.StateKey, other)
		}
		seen[o.StateKey] = name
	}
}
