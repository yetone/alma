package app

// The terminal's shell (T3Code #29760): settings terminal.shell is the
// program a new terminal tab runs, "" for the default (the user's $SHELL,
// or on Windows the general.windowsShell choice). The server spawns the
// tabs (shellDetector.ts getTerminalShell) and falls back to the default
// when the path is not an executable there; this side checks the same way
// so the row says so before a tab opens with another shell than asked.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// termShellResolve is resolveTerminalShell (shellDetector.ts): an
// absolute or ~ path that is an executable file, or a bare name found on
// PATH (with PATHEXT on Windows); ok false when it is neither.
func termShellResolve(pref string, getenv func(string) string, goos string, isExec func(string) bool) (string, bool) {
	p := strings.TrimSpace(pref)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if p == "" {
		return "", false
	}
	win := goos == "windows"
	home := getenv("HOME")
	if home == "" {
		home = getenv("USERPROFILE")
	}
	if home != "" && (p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
		p = home + p[1:]
	}
	exts := []string{""}
	if win && termShellExt(p) == "" {
		pe := getenv("PATHEXT")
		if pe == "" {
			pe = ".COM;.EXE;.BAT;.CMD"
		}
		for _, e := range strings.Split(pe, ";") {
			if e != "" {
				exts = append(exts, strings.ToLower(e))
			}
		}
	}
	try := func(f string) (string, bool) {
		for _, e := range exts {
			if isExec(f + e) {
				return f + e, true
			}
		}
		return "", false
	}
	sep, join := "/", func(d, f string) string { return strings.TrimRight(d, "/") + "/" + f }
	if win {
		sep, join = `\`, func(d, f string) string { return strings.TrimRight(d, `\/`) + `\` + f }
	}
	if termShellAbs(p, win) {
		return try(p)
	}
	if strings.Contains(p, "/") || (win && strings.Contains(p, sep)) {
		return "", false // relative to what? The server's cwd is no one's.
	}
	list := getenv("PATH")
	if list == "" && win {
		list = getenv("Path")
	}
	delim := ":"
	if win {
		delim = ";"
	}
	for _, d := range strings.Split(list, delim) {
		if d == "" {
			continue
		}
		if f, ok := try(join(d, p)); ok {
			return f, true
		}
	}
	return "", false
}

// termShellAbs is path.posix/win32.isAbsolute.
func termShellAbs(p string, win bool) bool {
	if !win {
		return strings.HasPrefix(p, "/")
	}
	if strings.HasPrefix(p, `\`) || strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// termShellExt is the extension of p's last element, "" for none.
func termShellExt(p string) string {
	base := p[strings.LastIndexAny(p, `/\`)+1:]
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return base[i:]
	}
	return ""
}

// termShellIsExec is a file this user can run: on Windows a file, on Unix
// a file with an execute bit.
func termShellIsExec(f string) bool {
	st, err := os.Stat(f)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0
}

// termShellDefault is the shell a tab runs with no setting, as the
// server picks it: $SHELL (else /bin/bash), or on Windows the
// general.windowsShell choice's.
func (s *settingsWindow) termShellDefault() string {
	if runtime.GOOS != "windows" {
		if sh := os.Getenv("SHELL"); sh != "" {
			return filepath.Base(sh)
		}
		return "bash"
	}
	switch s.str("general.windowsShell") {
	case "powershell":
		return "PowerShell"
	case "gitbash":
		return "Git Bash"
	case "niubash":
		return "Niubash"
	}
	return ""
}

// termShellCheck is the last value checked and whether it resolved:
// the row checks a value once, not each frame.
var termShellCheck struct {
	v  string
	ok bool
}

// termShellRow is the Shell row of the Advanced fold: a free path or
// name, the default as its placeholder, and when the server runs on this
// computer and the value is not an executable here, the fallback note.
func (a *App) termShellRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	T := i18n.T
	ph := T("settings.ui.terminalShellDefault", "Default")
	if d := s.termShellDefault(); d != "" {
		ph += " (" + d + ")"
	}
	alert := ""
	if v := strings.TrimSpace(s.str("terminal.shell")); v != "" && a.ux59Local() { // ux59_dragout.go: another computer's paths aren't ours to check
		if termShellCheck.v != v {
			_, ok := termShellResolve(v, os.Getenv, runtime.GOOS, termShellIsExec)
			termShellCheck.v, termShellCheck.ok = v, ok
		}
		if !termShellCheck.ok {
			alert = T("settings.ui.terminalShellMissing", "Not found or not executable; new terminals use the default shell")
		}
	}
	a2Mark(c, p, "settings-ui-terminal-shell", sRowOf(c.Key("term-shell"), p, sRowSpec{
		title: T("settings.ui.terminalShell", "Shell"), alert: alert, reset: s.resetFor("terminal.shell"),
		control: func() {
			ui.Column(c).Width(200).Children(func() {
				s.netSInput(c, p, "terminal.shell", ph, false, false)
			})
		}}))
}
