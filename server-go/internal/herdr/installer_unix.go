//go:build !windows

package herdr

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// installerProcAttr: the installer runs detached, in a session of its own,
// with no terminal to take over or to ask on.
func installerProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// runAgentCLIProcAttr 让智能体 CLI 在独立会话中运行，不接管或弹出终端。
func runAgentCLIProcAttr(cmd *exec.Cmd) {
	installerProcAttr(cmd)
}

// killInstaller is process.kill(-child.pid, 'SIGKILL'): the whole session.
func killInstaller(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) != nil {
		_ = cmd.Process.Kill()
	}
}

// osRelease is Node's os.release().
func osRelease() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return ""
	}
	return unix.ByteSliceToString(u.Release[:])
}
