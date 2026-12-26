//go:build !windows

package activityrec

// frontmostWindowNative reads nothing here: the probe is PowerShell's (a
// server answering for Windows elsewhere, tests) or xdotool's.
func frontmostWindowNative() (string, string, bool, error) { return "", "", false, nil }
