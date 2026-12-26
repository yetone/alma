//go:build windows

package activityrec

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
)

const maxWindowTitleChars = 4096

// frontmostWindowNative reads the foreground window's process name
// (Get-Process's ProcessName, the image's file name without ".exe") and
// window title in-process via user32.dll; app is "" with no foreground
// window (a desktop switch). A PowerShell started every 3 s compiled its
// Add-Type each time, took longer than the 2.5 s it was given on a busy
// machine and was killed, and the app never changed (Discord: bennyshi2020).
func frontmostWindowNative() (string, string, bool, error) {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return "", "", true, nil
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
		return "", "", true, err
	}
	if pid == 0 {
		return "", "", true, nil
	}
	title := windowText(hwnd)
	if name := processImageName(pid); name != "" {
		return name, title, true, nil
	}
	return processSnapshotName(pid), title, true, nil
}

// windowText reads a window's title bar text directly via GetWindowTextW.
// Across processes Win32 reads the title from the window's internal state
// without sending WM_GETTEXT, so it does not hang on unresponsive apps.
func windowText(hwnd windows.HWND) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	if n == 0 {
		return ""
	}
	bufLen := int(n) + 1
	if bufLen > maxWindowTitleChars+1 {
		bufLen = maxWindowTitleChars + 1
	}
	buf := make([]uint16, bufLen)
	copied, _, _ := procGetWindowTextW.Call(
		uintptr(hwnd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if copied == 0 {
		return ""
	}
	if int(copied) > len(buf) {
		copied = uintptr(len(buf))
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:copied]))
}

func processImageName(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return trimExe(filepath.Base(windows.UTF16ToString(buf[:n])))
}

// processSnapshotName is the name of a process the caller may not open
// (an elevated one), as Get-Process reads it: from the process list.
func processSnapshotName(pid uint32) string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == pid {
			return trimExe(windows.UTF16ToString(e.ExeFile[:]))
		}
	}
	return ""
}

func trimExe(s string) string {
	if strings.EqualFold(filepath.Ext(s), ".exe") {
		return s[:len(s)-4]
	}
	return s
}
