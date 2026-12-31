//go:build !windows

package nupdate

// in1Alive: only the Windows helper leaves the marker.
var in1Alive = func(int) bool { return false }
