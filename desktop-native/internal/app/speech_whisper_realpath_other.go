//go:build !windows

package app

import "path/filepath"

// spRealModelPath is fs.realpathSync.native: realpath(3), the same links
// filepath.EvalSymlinks follows. A path that cannot be resolved is returned
// unchanged.
func spRealModelPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}
