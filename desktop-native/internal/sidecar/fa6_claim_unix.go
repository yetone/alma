//go:build !windows

package sidecar

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type fa6Listener struct{ port, pid int }

// Supplied by fa6_sockets_darwin.go.
var fa6MacListeners func(int) []fa6Listener

// fa6ListenerPid is the process listening on 127.0.0.1:port, or 0 when
// none or it cannot be told: socket descriptors on macOS, /proc on Linux.
func fa6ListenerPid(port int) int {
	if runtime.GOOS == "darwin" {
		for _, l := range fa6MacListeners(0) {
			if l.port == port {
				return l.pid
			}
		}
		return 0
	}
	if runtime.GOOS == "linux" {
		inodes := fa6ProcListening(func(p int) bool { return p == port })
		if len(inodes) == 0 {
			return 0
		}
		for _, pid := range fa6ProcPids() {
			for _, in := range fa6ProcSockets(pid) {
				if _, ok := inodes[in]; ok {
					return pid
				}
			}
		}
		return 0
	}
	for _, f := range strings.Fields(fa6Lsof("-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t")) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 1 {
			return pid
		}
	}
	return 0
}

// fa6ListenPorts are the TCP ports pid listens on.
func fa6ListenPorts(pid int) []int {
	var ports []int
	if runtime.GOOS == "darwin" {
		for _, l := range fa6MacListeners(pid) {
			if l.pid == pid {
				ports = append(ports, l.port)
			}
		}
		return ports
	}
	if runtime.GOOS == "linux" {
		mine := map[string]bool{}
		for _, in := range fa6ProcSockets(pid) {
			mine[in] = true
		}
		for in, p := range fa6ProcListening(func(int) bool { return true }) {
			if mine[in] {
				ports = append(ports, p)
			}
		}
		return ports
	}
	// -Fn: one "n<address>:<port>" line a socket.
	for _, ln := range strings.Split(fa6Lsof("-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-Fn"), "\n") {
		if !strings.HasPrefix(ln, "n") {
			continue
		}
		if i := strings.LastIndexByte(ln, ':'); i >= 0 {
			if p, err := strconv.Atoi(ln[i+1:]); err == nil && p > 0 {
				ports = append(ports, p)
			}
		}
	}
	return ports
}

func fa6Lsof(args ...string) string {
	lsof := "/usr/sbin/lsof"
	if _, err := os.Stat(lsof); err != nil {
		lsof = "lsof"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, lsof, append([]string{"-nP", "-a"}, args...)...)
	return fa6BoundedLookup(ctx, func() string { out, _ := cmd.Output(); return string(out) })
}

// CommandContext sends a signal at the deadline, but Wait can still block
// inside the kernel. Keep at most one outstanding scan and let its goroutine
// reap it after the kernel releases it. A timed-out scan proves no ownership.
var fa6ScanSlot = make(chan struct{}, 1)

func fa6BoundedLookup[T any](ctx context.Context, lookup func() T) T {
	var zero T
	select {
	case fa6ScanSlot <- struct{}{}:
	case <-ctx.Done():
		return zero
	}
	result := make(chan T, 1)
	go func() {
		defer func() { <-fa6ScanSlot }()
		result <- lookup()
	}()
	select {
	case out := <-result:
		return out
	case <-ctx.Done():
		return zero
	}
}

// fa6ProcListening maps the inodes of listening TCP sockets whose port
// want takes to their ports (/proc/net/tcp{,6}).
func fa6ProcListening(want func(int) bool) map[string]int {
	inodes := map[string]int{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			// sl local_address rem_address st tx:rx tr:when retrnsmt uid timeout inode
			if len(fs) < 10 || fs[3] != "0A" {
				continue
			}
			i := strings.LastIndexByte(fs[1], ':')
			if i < 0 {
				continue
			}
			if p, err := strconv.ParseInt(fs[1][i+1:], 16, 32); err == nil && want(int(p)) {
				inodes["socket:["+fs[9]+"]"] = int(p)
			}
		}
		fh.Close()
	}
	return inodes
}

func fa6ProcPids() []int {
	ents, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// fa6ProcSockets are the "socket:[inode]" links of pid's open files.
func fa6ProcSockets(pid int) []string {
	d := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	ents, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if l, err := os.Readlink(filepath.Join(d, e.Name())); err == nil && strings.HasPrefix(l, "socket:[") {
			out = append(out, l)
		}
	}
	return out
}

// fa6Command is the command line of pid ("" when gone).
func fa6Command(pid int) string {
	out, err := exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func fa6Alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// fa6Terminate stops pid: SIGTERM, and SIGKILL after 5 s.
func fa6Terminate(pid int) {
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && fa6Alive(pid) {
		time.Sleep(100 * time.Millisecond)
	}
	if fa6Alive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		for i := 0; i < 20 && fa6Alive(pid); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
}
