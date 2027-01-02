//go:build windows

package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runHere(t *testing.T, dir, command string, seconds int) VerifyOutput {
	t.Helper()
	out, err := RunVerify(context.Background(), dir, VerifySpec{Command: command, TimeoutSec: seconds}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A command reaches cmd with its quotes as they were written (X: @ClanceyPang).
func TestCmdGetsTheQuotesAsWritten(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, map[string]string{"my report.txt": "all done\r\n"})
	for command, want := range map[string]string{
		`findstr /C:"all done" "my report.txt"`:                         "all done",
		`powershell -NoProfile -Command "Write-Output ('a b' + \"c\")"`: "a bc",
		`type "my report.txt" && echo "both"`:                           `"both"`,
		`"%SystemRoot%\System32\findstr.exe" "done" "my report.txt"`:    "all done",
	} {
		if out := runHere(t, dir, command, 60); out.ExitCode != 0 || !strings.Contains(out.FullOutput, want) {
			t.Errorf("%s: exit %d, %q", command, out.ExitCode, out.FullOutput)
		}
	}
	if out := runHere(t, dir, `findstr /C:"not there" "my report.txt"`, 60); out.ExitCode != 1 {
		t.Errorf("exit %d of a check that fails", out.ExitCode)
	}
}

// What the command started goes with it when its time is up.
func TestATimeoutEndsTheWholeTree(t *testing.T) {
	start := time.Now()
	out := runHere(t, t.TempDir(), `ping -n 40 127.0.0.1`, 2)
	if took := time.Since(start); !out.TimedOut || took > 15*time.Second {
		t.Fatalf("timed out %v after %v", out.TimedOut, took)
	}
}

// cmd says that there is no such command in the system's language and code
// page; both the log and the choice of a command have to understand it.
func TestAMissingCommandIsSeenInAnyLanguage(t *testing.T) {
	out := runHere(t, t.TempDir(), `alma-no-such-command --x`, 30)
	if strings.ContainsRune(out.FullOutput, '\uFFFD') || strings.ToValidUTF8(out.FullOutput, "") != out.FullOutput {
		t.Errorf("not readable: %q", out.FullOutput)
	}
	if broken, _ := isBrokenVerifyCommand(out, VerifySpec{}); !broken {
		t.Errorf("exit %d, %q is taken for a check that fails", out.ExitCode, out.FullOutput)
	}
}

func TestDecodeCodepage(t *testing.T) {
	if got := string(decodeCodepage(936, []byte("\xb2\xbb\xca\xc7\xc4\xda\xb2\xbf"))); got != "不是内部" {
		t.Errorf("%q", got)
	}
}

func TestGradleOnWindows(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gradlew"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if p := DetectVerifyPresets(dir); len(p) == 0 || p[0].Verify.Command != `.\gradlew.bat test` {
		t.Errorf("%+v", p)
	}
}
