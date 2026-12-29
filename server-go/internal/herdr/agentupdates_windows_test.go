//go:build windows

package herdr

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRunAgentCLIProcAttrHidesConsoleWindow(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	runAgentCLIProcAttr(cmd)
	a := cmd.SysProcAttr
	if a == nil || !a.HideWindow || a.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("SysProcAttr = %+v, want HideWindow and CREATE_NO_WINDOW", a)
	}
}
