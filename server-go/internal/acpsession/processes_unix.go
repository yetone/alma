//go:build !windows

package acpsession

import (
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
)

const isWindows = false

var runtimeGOOS = runtime.GOOS

func osSignal(pid int, sig Signal) error {
	s := syscall.SIGTERM
	if sig == SIGKILL {
		s = syscall.SIGKILL
	}
	return syscall.Kill(pid, s)
}

func osOwnPgid() int { return syscall.Getpgrp() }

// As for ACP agents, keep the group addressable after its leader exits.
func setProcAttr(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// startedTree is p, started with setProcAttr, and what it starts: kill ends
// them once, also when p is gone. whole is false where it can't reach them all.
var startedTree = func(p *os.Process) (kill, release func(), whole bool) {
	return sync.OnceFunc(func() { _ = syscall.Kill(-p.Pid, syscall.SIGKILL) }), func() {}, true
}

func listWindowsProcesses() []ProcessInfo { return nil }

func queryWindowsCmdLine(int) string { return "" }
