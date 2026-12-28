// Package winshell is electron/shellDetector.ts's Windows half: the shell
// Node's tool commands run on win32 (getShellInfo), from the settings'
// general.windowsShell preference, Git Bash found from PATH or its usual
// install folders, niubash's niu.exe likewise, and PowerShell 7 (pwsh.exe)
// before Windows PowerShell 5.1 (G292).
package winshell

import (
	"os"
	"path/filepath"
	"strings"
)

// Info is ShellInfo.
type Info struct {
	Path string
	Args []string
	Type string // "bash" or "powershell"
}

// Env is process.env of the Node child: on Windows its names are
// case-insensitive (PATH reads Path).
type Env func(name string) string

// Exists is fs.existsSync.
type Exists func(path string) bool

// FileExists is fs.existsSync on this machine.
func FileExists(p string) bool { _, err := os.Stat(p); return err == nil }

const (
	pwshExe   = "pwsh.exe"
	legacyExe = "powershell.exe"
)

// Pref is configureWindowsShellPreference's reading of
// general.windowsShell: "powershell", "gitbash", "niubash" or "auto".
func Pref(v any) string {
	if v == "powershell" || v == "gitbash" || v == "niubash" {
		return v.(string)
	}
	return "auto"
}

// pathDirs is env.PATH split at path.delimiter, empty entries dropped.
func pathDirs(env Env) []string {
	var out []string
	for _, d := range strings.Split(env("PATH"), string(os.PathListSeparator)) {
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

// or is `a || b`.
func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// GitBashPath is getWindowsGitBashPath: bin\bash.exe beside the git.exe
// (or git.cmd) found first on PATH, else the usual install folders; ""
// when there is none.
func GitBashPath(env Env, exists Exists) string {
	for _, dir := range pathDirs(env) {
		for _, name := range []string{"git.exe", "git.cmd"} {
			gitPath := filepath.Join(dir, name)
			if !exists(gitPath) {
				continue
			}
			bash := filepath.Join(filepath.Dir(filepath.Dir(gitPath)), "bin", "bash.exe")
			if exists(bash) {
				return bash
			}
		}
	}
	for _, p := range []string{
		filepath.Join(or(env("ProgramFiles"), `C:\Program Files`), "Git", "bin", "bash.exe"),
		filepath.Join(or(env("ProgramFiles(x86)"), `C:\Program Files (x86)`), "Git", "bin", "bash.exe"),
		filepath.Join(env("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	} {
		if p != "" && exists(p) {
			return p
		}
	}
	return ""
}

// NiubashPath is getWindowsNiubashPath: niu.exe on PATH first (an
// installer directory or a Scoop shim), then the installers' usual
// locations; "" when there is none. niubash resolves the winuxcmd tools
// it bundles relative to its own executable, so the bare niu.exe is all
// a spawn needs.
func NiubashPath(env Env, exists Exists) string {
	for _, dir := range pathDirs(env) {
		if c := filepath.Join(dir, "niu.exe"); exists(c) {
			return c
		}
	}
	for _, p := range []string{
		filepath.Join(env("LOCALAPPDATA"), "Programs", "Niubash", "niu.exe"),
		filepath.Join(or(env("ProgramFiles"), `C:\Program Files`), "Niubash", "niu.exe"),
		filepath.Join(or(env("ProgramFiles(x86)"), `C:\Program Files (x86)`), "Niubash", "niu.exe"),
	} {
		if p != "" && exists(p) {
			return p
		}
	}
	return ""
}

// PowerShellPath is getWindowsPowerShellPath: pwsh.exe on PATH, then in
// its install folders, else powershell.exe.
func PowerShellPath(env Env, exists Exists) string {
	for _, dir := range pathDirs(env) {
		if c := filepath.Join(dir, pwshExe); exists(c) {
			return c
		}
	}
	pf := or(env("ProgramFiles"), `C:\Program Files`)
	for _, p := range []string{
		filepath.Join(pf, "PowerShell", "7", pwshExe),
		filepath.Join(pf, "PowerShell", "7-preview", pwshExe),
		filepath.Join(or(env("ProgramFiles(x86)"), `C:\Program Files (x86)`), "PowerShell", "7", pwshExe),
		filepath.Join(env("LOCALAPPDATA"), "Microsoft", "WindowsApps", pwshExe),
	} {
		if p != "" && exists(p) {
			return p
		}
	}
	return legacyExe
}

// IsPwsh is isPwsh: the shell is PowerShell 7+.
func IsPwsh(shellPath string) bool {
	return strings.ToLower(filepath.Base(shellPath)) == pwshExe
}

// Resolve is getShellInfo on win32 for the preference pref (Pref's).
func Resolve(pref string, env Env, exists Exists) Info {
	ps := Info{Path: PowerShellPath(env, exists), Args: []string{"-Command"}, Type: "powershell"}
	if pref == "powershell" {
		return ps
	}
	if pref == "niubash" {
		if niu := NiubashPath(env, exists); niu != "" {
			return Info{Path: niu, Args: []string{"-l", "-c"}, Type: "bash"}
		}
		// niubash preferred but not installed — resolve as "auto" below.
	}
	if bash := GitBashPath(env, exists); bash != "" {
		return Info{Path: bash, Args: []string{"-l", "-c"}, Type: "bash"}
	}
	if pref == "auto" {
		if niu := NiubashPath(env, exists); niu != "" {
			return Info{Path: niu, Args: []string{"-l", "-c"}, Type: "bash"}
		}
	}
	return ps
}
