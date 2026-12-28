package acpsession

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// A process that can't be put in a Job Object is not reported as whole.
func TestStartedTreeWithoutJob(t *testing.T) {
	for _, open := range []bool{true, false} {
		c := exec.Command("cmd.exe", "/c", "exit 0")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if open { // it has ended, and can still be opened
			h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(c.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(h)
		}
		if err := c.Wait(); err != nil {
			t.Fatal(err)
		}
		kill, release, whole := startedTree(c.Process)
		kill()
		release()
		if whole {
			t.Errorf("ended, opened %v: whole", open)
		}
	}
}
