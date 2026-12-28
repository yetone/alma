//go:build windows

package acpsession

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	isWindows          = true
	winCmdLineInitSize = 4096
	winCmdLineMaxSize  = 128 * 1024
)

var runtimeGOOS = runtime.GOOS

// listWindowsProcesses enumerates running Windows processes in-process via
// Win32 CreateToolhelp32Snapshot without spawning powershell.exe or WMI.
func listWindowsProcesses() []ProcessInfo {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	out := make([]ProcessInfo, 0, 256)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == 0 {
			continue
		}
		out = append(out, ProcessInfo{
			Pid:  int(e.ProcessID),
			Ppid: int(e.ParentProcessID),
			Comm: windows.UTF16ToString(e.ExeFile[:]),
		})
	}
	return out
}

// queryWindowsCmdLine queries a single Windows process's command line via
// OpenProcess + NtQueryInformationProcess(ProcessCommandLineInformation).
// Called lazily only for fresh node.exe descendants of an idle ACP candidate.
func queryWindowsCmdLine(pid int) string {
	if pid <= 0 || pid > 0xFFFFFFFF {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint64, winCmdLineInitSize/8)
	for attempt := 0; attempt < 3; attempt++ {
		bufBytes := uint32(len(buf) * 8)
		var retLen uint32
		err := windows.NtQueryInformationProcess(
			h,
			windows.ProcessCommandLineInformation,
			unsafe.Pointer(&buf[0]),
			bufBytes,
			&retLen,
		)
		if err == nil {
			us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
			if us.Length == 0 || us.Buffer == nil {
				return ""
			}
			base := uintptr(unsafe.Pointer(&buf[0]))
			end := base + uintptr(bufBytes)
			ptr := uintptr(unsafe.Pointer(us.Buffer))
			if ptr < base || ptr >= end || uintptr(us.Length) > end-ptr {
				return ""
			}
			raw := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), int(bufBytes))
			off := ptr - base
			return decodeWinUTF16LE(raw[off : off+uintptr(us.Length)])
		}
		if err != windows.STATUS_INFO_LENGTH_MISMATCH &&
			err != windows.STATUS_BUFFER_TOO_SMALL &&
			err != windows.STATUS_BUFFER_OVERFLOW {
			return ""
		}
		need := retLen
		if need <= bufBytes {
			need = bufBytes * 2
		}
		if need > winCmdLineMaxSize {
			return ""
		}
		buf = make([]uint64, (int(need)+7)/8)
	}
	return ""
}

func decodeWinUTF16LE(raw []byte) string {
	n := len(raw) / 2
	if n == 0 {
		return ""
	}
	units := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		u := binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	if len(units) == 0 {
		return ""
	}
	return string(utf16.Decode(units))
}

// osSignal: Windows has no signals or groups; a pid is killed outright.
func osSignal(pid int, _ Signal) error {
	if pid <= 0 {
		return errors.New("no process groups on windows")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

func osOwnPgid() int { return 0 }

func setProcAttr(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

// startedTree is p, just started, and what it starts, in a Job Object as bun's
// (bun/proc_windows.go): kill ends them once, also when p is gone. whole is
// false where Windows gave none.
var startedTree = func(p *os.Process) (kill, release func(), whole bool) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return func() {}, func() {}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		_ = windows.CloseHandle(h)
	}
	return sync.OnceFunc(func() { _ = windows.TerminateJobObject(job, 1) }),
		func() { _ = windows.CloseHandle(job) }, err == nil
}
