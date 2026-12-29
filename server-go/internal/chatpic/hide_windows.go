//go:build windows

package chatpic

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps ffmpeg from flashing a console window when run from the app.
func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
