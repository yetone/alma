// Command almaexe is the `alma` command on Windows: alma.exe, which starts
// the bundled bun with the CLI and hands it its own command line, character
// for character.
//
// The command was alma.cmd alone. cmd.exe ends a batch file's arguments at
// the first line break and reads &, |, < and > in them as its own, so an
// agent's message of several lines arrived as its first line, with no error
// (GitHub: alma-releases#1171). alma.cmd stays beside it for a caller that
// names it; PowerShell and cmd.exe take alma.exe first, and Git Bash, which
// looks for no .cmd, finds the command at all.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// targetFile, beside alma.exe, names what it runs: the runtime on one line,
// the CLI on the next (internal/sidecar writes it). Without it alma.exe is
// where it was packaged, in resources\cli\bin.
const targetFile = "alma.target"

func main() {
	exe, err := os.Executable()
	if err != nil {
		fail(err)
	}
	bun, cli, err := target(filepath.Dir(exe))
	if err != nil {
		fail(err)
	}
	code, err := run(bun, cli, argsOf(windows.UTF16PtrToString(syscall.GetCommandLine())))
	if err != nil {
		fail(err)
	}
	os.Exit(code)
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "alma: %v\nalma: start Alma once to set this command up again.\n", err)
	os.Exit(1)
}

// target is the runtime and the CLI that the alma.exe in dir runs.
func target(dir string) (bun, cli string, err error) {
	b, err := os.ReadFile(filepath.Join(dir, targetFile))
	if errors.Is(err, os.ErrNotExist) {
		bun, cli = filepath.Join(dir, "..", "..", "bun", "bun.exe"), filepath.Join(dir, "..", "alma")
	} else if err != nil {
		return "", "", err
	} else if lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"); len(lines) >= 2 {
		bun, cli = lines[0], lines[1]
	}
	for _, p := range []string{bun, cli} {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return "", "", fmt.Errorf("%q is not there", p)
		}
	}
	return bun, cli, nil
}

// argsOf is a command line without the program's name, otherwise as it is.
// The name ends at its closing quote, or at the first space when it has
// none; no escapes count in it.
func argsOf(line string) string {
	if rest, ok := strings.CutPrefix(line, `"`); ok {
		_, rest, _ = strings.Cut(rest, `"`)
		return rest
	}
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		return line[i:]
	}
	return ""
}

// run starts the CLI with args as they were typed and waits for it.
func run(bun, cli, args string) (int, error) {
	// Ctrl+C reaches the CLI too, in the same console: it decides what that
	// means, and this waits for it to end.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	cmd := exec.Command(bun)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + bun + `" "` + cli + `"` + args}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	endTogether(cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return 0, err
		}
	}
	return cmd.ProcessState.ExitCode(), nil
}

// endTogether ends the CLI when this process is killed, as an agent's
// timeout does. What the CLI itself starts is left out: the app it opened
// outlives the command.
func endTogether(pid int) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(p)
	_ = windows.AssignProcessToJobObject(job, p) // job stays open for as long as this runs
}
