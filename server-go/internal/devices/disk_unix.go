//go:build !windows

package devices

import "syscall"

func diskUsage(path string) (free, total uint64, ok bool) {
	if path == "" {
		return 0, 0, false
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, 0, false
	}
	return uint64(fs.Bavail) * uint64(fs.Bsize), uint64(fs.Blocks) * uint64(fs.Bsize), true
}
