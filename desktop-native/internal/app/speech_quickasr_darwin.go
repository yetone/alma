package app

import (
	"strconv"
	"strings"
	"syscall"
)

// qaOSSupported: quickasr's binaries are built for macOS 13.3.
func qaOSSupported() bool {
	v, err := syscall.Sysctl("kern.osproductversion")
	return err == nil && qaMacOSSupported(v)
}

func qaMacOSSupported(v string) bool {
	major, rest, _ := strings.Cut(v, ".")
	minor, _, _ := strings.Cut(rest, ".")
	a, _ := strconv.Atoi(major)
	b, _ := strconv.Atoi(minor)
	return a > 13 || a == 13 && b >= 3
}
