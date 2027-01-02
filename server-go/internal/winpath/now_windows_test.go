package winpath

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// After Repair Windows' own programs are found again, from a PATH without
// their folders and from one with the names in it unread.
func TestRepair(t *testing.T) {
	for _, path := range []string{`C:\Tools`, `%SystemRoot%\system32;%SystemRoot%;C:\Tools`} {
		t.Setenv("PATH", path)
		if _, err := exec.LookPath("powershell.exe"); err == nil {
			t.Fatalf("PATH %q finds powershell.exe already", path)
		}
		Repair()
		for _, n := range []string{"powershell.exe", "cmd.exe", "tasklist.exe", "curl.exe", "tar.exe"} {
			if _, err := exec.LookPath(n); err != nil {
				t.Errorf("from %q: %s: %v", path, n, err)
			}
		}
		if now := os.Getenv("PATH"); strings.Contains(now, "%") || !strings.Contains(now, `C:\Tools`) {
			t.Errorf("from %q: %q", path, now)
		}
	}
	good := os.Getenv("PATH")
	if Repair(); os.Getenv("PATH") != good {
		t.Errorf("a good PATH changed: %q", os.Getenv("PATH"))
	}
	if p := PowerShell(); !strings.Contains(p, `\`) {
		t.Errorf("PowerShell() = %q", p)
	}
}
