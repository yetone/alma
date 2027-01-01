//go:build windows

package app

import (
	"strings"

	"golang.org/x/sys/windows"
)

// spRealModelPath is fs.realpathSync.native on Windows, as libuv's
// fs__realpath_handle has it: the final path of an opened handle
// (GetFinalPathNameByHandle with the DOS volume name, symlinks and junctions
// followed, the on-disk case), its \\?\ prefix dropped and \\?\UNC\ turned
// back into \\. filepath.EvalSymlinks does not follow a junction here. A path
// that cannot be resolved is returned unchanged.
func spRealModelPath(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return path
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	s := windows.UTF16ToString(buf)
	switch {
	case strings.HasPrefix(s, `\\?\UNC\`):
		return `\\` + s[len(`\\?\UNC\`):]
	case strings.HasPrefix(s, `\\?\`):
		return s[len(`\\?\`):]
	}
	return s
}
