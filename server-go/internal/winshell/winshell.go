// Package winshell is electron/shellDetector.ts's Windows half: the shell
// Node's tool commands run on win32 (getShellInfo), from the settings'
// general.windowsShell preference, Git Bash found from PATH or its usual
// install folders, and PowerShell 7 (pwsh.exe) before Windows PowerShell
// 5.1 (G292).
package winshell

import (
	"os"
	"path/filepath"
	"strings"
)

// Info is ShellInfo.
type Info struct {
	Custom bool
	Path   string
	Args   []string
	Type   string // "bash" or "powershell"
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
// general.windowsShell: "powershell", "gitbash" or "auto".
func Pref(v any) string {
	if v == "powershell" || v == "gitbash" {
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

// Custom validates the resolved Windows executable and the command boundary.
// Keep in step with resolveCustomShell in electron/shellDetector.ts.
func Custom(file, kind string, args []any) (Info, string) {
	bad := Info{Type: "invalid", Custom: true}
	if len(file) < 3 || !filepath.IsAbs(file) || file[1] != ':' || strings.ContainsAny(file, "\x00\r\n\"") || !strings.EqualFold(filepath.Ext(file), ".exe") {
		return bad, "custom shell: choose a trusted Windows .exe by absolute path or PATH name in Settings > General"
	}
	bash := kind == "bash"
	base := strings.ToLower(filepath.Base(file))
	dir := strings.ToLower(filepath.Base(filepath.Dir(file)))
	switch {
	case !bash && kind != "powershell",
		base == "wsl.exe" || base == "fish.exe" || base == "nu.exe" || base == "nushell.exe" || base == "cmd.exe",
		base == "bash.exe" && (!bash || dir == "system32" || dir == "sysnative" || dir == "windowsapps"),
		(base == pwshExe || base == legacyExe) && bash:
		return bad, "custom shell: choose Bash with MSYS-style paths or PowerShell and select the matching syntax"
	}
	// A script or a second command here would escape the approval gate.
	const why = "custom shell: use startup flags followed by -c (Bash) or -Command (PowerShell)"
	if len(args) == 0 {
		return bad, why
	}
	sh := Info{Path: file, Type: kind, Custom: true}
	for i, v := range args {
		arg, _ := v.(string)
		a := strings.ToLower(arg)
		flag := a == "-noprofile" || a == "-nologo" || a == "-noninteractive"
		command := a == "-command" || a == "-c"
		if bash {
			flag = arg == "-l" || arg == "--login" || arg == "--noprofile" || arg == "--norc"
			command = arg == "-c" || arg == "-lc"
		}
		if (i == len(args)-1 && !command) || (i < len(args)-1 && !flag) {
			return bad, why
		}
		sh.Args = append(sh.Args, arg)
	}
	return sh, ""
}

// CustomNote avoids assuming Git Bash drive mappings or PowerShell 7
// chaining for an unfamiliar executable. Named PowerShell uses the usual note.
func CustomNote(custom bool, kind, file string) string {
	if !custom {
		return ""
	}
	if kind == "invalid" {
		return "Windows. Bash is unavailable. Check the custom shell in Settings > General."
	}
	if kind == "bash" {
		return "Windows. Bash runs through a custom shell. Use Bash syntax, &&, /dev/null and MSYS-style drive paths such as /c/Users/."
	}
	if !IsPwsh(file) && !strings.EqualFold(filepath.Base(file), legacyExe) {
		return "Windows. Use PowerShell syntax with ; for chaining and $null for discarded output. Do not assume && or ||."
	}
	return ""
}

// Resolve is getShellInfo on win32 for the preference pref (Pref's).
func Resolve(pref string, env Env, exists Exists) Info {
	ps := Info{Path: PowerShellPath(env, exists), Args: []string{"-Command"}, Type: "powershell"}
	if pref == "powershell" {
		return ps
	}
	if bash := GitBashPath(env, exists); bash != "" {
		return Info{Path: bash, Args: []string{"-l", "-c"}, Type: "bash"}
	}
	return ps
}
