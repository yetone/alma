package nupdate

import (
	"strings"

	"golang.org/x/sys/windows"
)

// in1Alive reports whether pid is a running PowerShell: the helper, not a
// later process that got its number.
var in1Alive = func(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	if r, err := windows.WaitForSingleObject(h, 0); err != nil || r != uint32(windows.WAIT_TIMEOUT) {
		return false
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(windows.UTF16ToString(buf[:n])), `\powershell.exe`)
}
