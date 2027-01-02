//go:build !darwin

package mygo

// SetTouchScrolling selects the macOS direct-touch adapter. Other
// platforms keep their own input handling.
func SetTouchScrolling(enabled bool) {}

// HasTouchScreen reports macOS direct-touch support. It returns false
// on other platforms.
func HasTouchScreen() bool { return false }
