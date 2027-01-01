//go:build !windows

package turns

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

const bashNativeSupported = true

// The shell leads its own session and process group, as spawn's detached
// (libuv: setsid()) makes it, so a kill reaches what it started and nothing
// it runs (ssh, ps, a password prompt) finds the server's controlling tty.
func bashSysProcAttr(bashSpawn) *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

func bashAfterStart(*os.Process) {}

// bashPathEntry: the CLI directory as $PATH holds it.
func bashPathEntry(dir string) string { return dir }

// bashEnvList: execve takes the entries as given.
func bashEnvList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// bashKillTree is killProcessTree: the group, else the process.
func bashKillTree(p *os.Process, sig syscall.Signal) {
	if p == nil {
		return
	}
	if p.Pid > 1 && p.Pid != syscall.Getpgrp() {
		if err := syscall.Kill(-p.Pid, sig); err == nil {
			return
		}
	}
	_ = p.Signal(sig)
}

// bashSignalName: Node's close signal ("SIGTERM"), "" for a normal exit.
func bashSignalName(ps *os.ProcessState) string {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	if n := unix.SignalName(ws.Signal()); n != "" {
		return n
	}
	return ws.Signal().String()
}

// nodeNormalize is path.normalize (POSIX): a trailing slash survives.
func nodeNormalize(p string) string {
	c := filepath.Clean(p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return c
}

func bashPathInWorkspace(target, root string) bool {
	if strings.ContainsAny(target, "$~") {
		return false
	}
	abs := target
	if !filepath.IsAbs(target) {
		abs = filepath.Join(root, target) // path.resolve
	}
	nt := nodeNormalize(abs)
	nw := nodeNormalize(root)
	return strings.HasPrefix(nt, nw+"/") || nt == nw
}

// bashAppPath: exec.Command's own lookup is posix_spawnp's here.
func bashAppPath(bashSpawn) string { return "" }

// bashWinCertain: on POSIX Go is always sure.
func bashWinCertain(*nodebridge.TurnNativeBash, string, string) bool { return true }

// bashWinWhy: nothing to say on POSIX.
func bashWinWhy(*nodebridge.TurnNativeBash, string, string, []string) string { return "" }

// bashPathIsAbs is path.posix.isAbsolute.
func bashPathIsAbs(p string) bool { return strings.HasPrefix(p, "/") }

func rtkHideWindow(*exec.Cmd) {}

func rtkIsSigillErr(err error) bool {
	ee, ok := err.(*exec.ExitError)
	if !ok {
		return false
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGILL {
		return true
	}
	return ee.ExitCode() == rtkSigillCode
}
