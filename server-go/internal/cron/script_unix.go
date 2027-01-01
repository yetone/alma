//go:build !windows

package cron

import (
	"os/exec"
	"syscall"
)

// plainShell is the shell of a service that was given none.
func plainShell(command string) (string, []string) {
	return "/bin/sh", []string{"-c", command}
}

// prepareScript makes the script lead a session of its own, so a kill
// reaches what it started and nothing it runs finds the server's terminal.
func prepareScript(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// scriptTree is the script and what it started: its process group.
type scriptTree struct{ pgid int }

func newScriptTree(cmd *exec.Cmd) *scriptTree { return &scriptTree{pgid: cmd.Process.Pid} }

func (t *scriptTree) signal(sig syscall.Signal) {
	if t.pgid > 1 && t.pgid != syscall.Getpgrp() {
		_ = syscall.Kill(-t.pgid, sig)
	}
}

func (t *scriptTree) terminate() { t.signal(syscall.SIGTERM) }
func (t *scriptTree) kill()      { t.signal(syscall.SIGKILL) }
func (t *scriptTree) release()   {}
