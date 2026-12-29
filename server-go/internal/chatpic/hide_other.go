//go:build !windows

package chatpic

import "os/exec"

func hideWindow(*exec.Cmd) {}
