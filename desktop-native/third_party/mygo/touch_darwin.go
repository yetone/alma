//go:build darwin

package mygo

import "github.com/egoist/mygo/internal/darwin"

// SetTouchScrolling enables direct touchscreen input for subsequently
// created native UI windows on macOS 27 and later. Call before opening
// windows and set NSIsTouchNative in the application's Info.plist.
// By default MyGo leaves touch emulation to the system.
func SetTouchScrolling(enabled bool) { darwin.SetTouchScrolling(enabled) }

// HasTouchScreen reports whether a connected macOS display accepts direct
// multi-touch input. Trackpads and mice do not count. Call after WhenReady.
func HasTouchScreen() bool {
	needsApp("HasTouchScreen")
	return onMainValue(darwin.HasTouchScreen)
}
