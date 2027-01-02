package herdr

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/winpath"
)

// offPathLine is line, an agent's command its tab's shell said it has no
// such program for, with the folders the program is in put before that
// shell's PATH ("" when this computer doesn't have it either).
//
// A tab's shell can know less than the one Alma looked in: Herdr Core was
// started without $SHELL and its tabs run /bin/sh, which reads no ~/.bashrc;
// or the agent's installer wrote its PATH line after Core had started, in a
// file only a login shell reads (X: @reatlat).
func offPathLine(shell, program, line string) string {
	switch shell {
	case "pwsh", "powershell", "cmd", "nu", "nushell", "xonsh", "elvish":
		return "" // no `env X="…$PATH" program` there
	}
	dirs := programFolders(program, lookedInPath())
	if len(dirs) == 0 {
		return ""
	}
	return "env PATH=" + shellQuote(strings.Join(dirs, ":")) + `:"$PATH" ` + line
}

// lookedInPath is every folder Alma finds this computer's agents in: the
// login shell's PATH and the ones their installers use.
func lookedInPath() string {
	home, _ := os.UserHomeDir()
	host := acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv, Environ: os.Environ, FreshPath: winpath.Now}
	_, more := host.AugmentedAcpPath()
	env := agentLoginEnv.Load()
	if env == nil {
		return more
	}
	return envValue((*env)(context.Background()), "PATH") + ":" + more
}

// programFolders is the folder of pathVal that has program, and the one that
// has what runs it: npm's agents are `#!/usr/bin/env node` scripts, and a
// shell without the one often lacks the other.
func programFolders(program, pathVal string) []string {
	file := resolveOnPath(program, pathVal)
	if !filepath.IsAbs(file) {
		return nil
	}
	dir := filepath.Dir(file)
	dirs := []string{dir}
	if by := envInterpreter(file); by != "" {
		if f := resolveOnPath(by, dir+":"+pathVal); filepath.IsAbs(f) && filepath.Dir(f) != dir {
			dirs = append(dirs, filepath.Dir(f))
		}
	}
	return dirs
}

// envInterpreter is the program a script's `#!/usr/bin/env` line names ("" for
// any other file).
func envInterpreter(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	head, _ := io.ReadAll(io.LimitReader(f, 256))
	first, _, _ := bytes.Cut(head, []byte("\n"))
	rest, ok := strings.CutPrefix(string(first), "#!")
	if !ok {
		return ""
	}
	words := strings.Fields(rest)
	if len(words) < 2 || filepath.Base(words[0]) != "env" {
		return ""
	}
	for _, w := range words[1:] {
		if !strings.HasPrefix(w, "-") && !strings.Contains(w, "=") {
			return w
		}
	}
	return ""
}
