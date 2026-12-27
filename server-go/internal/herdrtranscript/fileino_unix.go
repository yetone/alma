//go:build !windows

package herdrtranscript

import (
	"os"
	"syscall"
)

// StatForFollow captures the file identity for later comparison with os.SameFile.
func StatForFollow(path string) (os.FileInfo, error) { return os.Stat(path) }

// fileIno is fs.Stats.ino.
func fileIno(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
