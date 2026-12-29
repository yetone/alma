//go:build !windows

package acpsession

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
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

func hideWindow(*exec.Cmd) {}

func listWindowsProcesses() []ProcessInfo { return nil }

func queryWindowsCmdLine(int) string { return "" }

func queryPOSIXCmdLines(pids []int) map[int]string {
	out := map[int]string{}
	if len(pids) == 0 {
		return out
	}
	seen := make(map[int]bool, len(pids))
	unique := make([]int, 0, len(pids))
	for _, pid := range pids {
		if pid > 0 && !seen[pid] {
			seen[pid] = true
			unique = append(unique, pid)
		}
	}
	const chunkSize = 100
	for i := 0; i < len(unique); i += chunkSize {
		end := i + chunkSize
		if end > len(unique) {
			end = len(unique)
		}
		parts := make([]string, 0, end-i)
		for _, pid := range unique[i:end] {
			parts = append(parts, strconv.Itoa(pid))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		raw, err := exec.CommandContext(ctx, "ps", "-ww", "-o", "pid=,args=", "-p", strings.Join(parts, ",")).Output()
		cancel()
		if err != nil && len(raw) == 0 {
			continue
		}
		for pid, cmd := range ParsePsCmdLines(string(raw)) {
			out[pid] = cmd
		}
	}
	return out
}
