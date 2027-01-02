//go:build !js

package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The browser uses sandboxed frames in place of native WebViews.
type bpgFrame struct{}

func (*bpgFrame) destroy()             {}
func (*App) bpgHideFrames()            {}
func (*App) bpgShowFrames(*ui.Context) {}
func (*App) bpgWebPage(*ui.Context, *theme.Palette, string, string, string, string, bpgThemeSnap) {
}

// webBuild: this is the desktop app (web_js.go is the browser's).
const webBuild = false

// webFileUI is webBuild, overridable by tests so desktop `go test` can
// exercise the browser file menus and download paths directly.
var webFileUI = webBuild

// webDownloadURLHook, set by tests, captures browser download triggers.
var webDownloadURLHook func(url, filename string)

// webDownloadURL triggers a browser download of url as filename (web_js.go).
func webDownloadURL(u, filename string) {
	if webDownloadURLHook != nil {
		webDownloadURLHook(u, filename)
	}
}

// webPrefRead and webPrefWrite keep a prefs file in the page's
// localStorage (web_js.go); the desktop app keeps it on disk instead.
func webPrefRead(name string) ([]byte, bool) { return nil, false }

func webPrefWrite(name string, b []byte) bool { return false }
