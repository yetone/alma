package winshell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEnv is a Node child's process.env; fakeFS the files that exist.
func fakeEnv(m map[string]string) Env { return func(k string) string { return m[k] } }

func fakeFS(paths ...string) Exists {
	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	return func(p string) bool { return set[p] }
}

func TestG292Resolve(t *testing.T) {
	sep := string(os.PathListSeparator)
	gitDir := filepath.Join("D:", "tools", "Git")
	onPath := filepath.Join(gitDir, "cmd")
	bash := filepath.Join(gitDir, "bin", "bash.exe")
	pf := filepath.Join("E:", "Apps")
	pfBash := filepath.Join(pf, "Git", "bin", "bash.exe")
	pwshDir := filepath.Join("F:", "pwsh")
	pwsh := filepath.Join(pwshDir, "pwsh.exe")
	pf7 := filepath.Join(pf, "PowerShell", "7", "pwsh.exe")
	store := filepath.Join("G:", "Local", "Microsoft", "WindowsApps", "pwsh.exe")
	env := map[string]string{"PATH": sep + onPath + sep + sep + pwshDir, "ProgramFiles": pf, "LOCALAPPDATA": filepath.Join("G:", "Local")}

	cases := []struct {
		name  string
		pref  string
		env   map[string]string
		files []string
		want  Info
	}{
		{"git.cmd on PATH", "auto", env, []string{filepath.Join(onPath, "git.cmd"), bash, pwsh},
			Info{Path: bash, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"git without bash falls to ProgramFiles", "gitbash", env, []string{filepath.Join(onPath, "git.exe"), pfBash},
			Info{Path: pfBash, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"powershell preferred", "powershell", env, []string{filepath.Join(onPath, "git.exe"), bash, pwsh},
			Info{Path: pwsh, Args: []string{"-Command"}, Type: "powershell"}},
		{"no git: pwsh 7 install", "auto", map[string]string{"ProgramFiles": pf}, []string{pf7},
			Info{Path: pf7, Args: []string{"-Command"}, Type: "powershell"}},
		{"no git: Store pwsh", "auto", env, []string{store},
			Info{Path: store, Args: []string{"-Command"}, Type: "powershell"}},
		{"nothing: Windows PowerShell", "gitbash", map[string]string{}, nil,
			Info{Path: "powershell.exe", Args: []string{"-Command"}, Type: "powershell"}},
		{"default ProgramFiles", "auto", map[string]string{}, []string{filepath.Join(`C:\Program Files`, "Git", "bin", "bash.exe")},
			Info{Path: filepath.Join(`C:\Program Files`, "Git", "bin", "bash.exe"), Args: []string{"-l", "-c"}, Type: "bash"}},
	}
	for _, c := range cases {
		got := Resolve(c.pref, fakeEnv(c.env), fakeFS(c.files...))
		if got.Path != c.want.Path || got.Type != c.want.Type || strings.Join(got.Args, " ") != strings.Join(c.want.Args, " ") {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestNiubashResolve(t *testing.T) {
	sep := string(os.PathListSeparator)
	// PATH fixtures are drive-less: on POSIX hosts the PATH list separator
	// is ':' and a drive prefix would be split as a separator (the same
	// reason the fixtures in electron/shellDetector.test.ts are drive-less).
	shimDir := filepath.Join("scoop", "shims")
	shimNiu := filepath.Join(shimDir, "niu.exe")
	local := filepath.Join("G:", "Local")
	localNiu := filepath.Join(local, "Programs", "Niubash", "niu.exe")
	pf := filepath.Join("E:", "Apps")
	pfNiu := filepath.Join(pf, "Niubash", "niu.exe")
	gitDir := filepath.Join("tools", "Git")
	bash := filepath.Join(gitDir, "bin", "bash.exe")
	bashInfo := Info{Path: bash, Args: []string{"-l", "-c"}, Type: "bash"}
	psInfo := Info{Path: "powershell.exe", Args: []string{"-Command"}, Type: "powershell"}

	cases := []struct {
		name  string
		pref  string
		env   map[string]string
		files []string
		want  Info
	}{
		{"niubash preferred, Scoop shim on PATH", "niubash",
			map[string]string{"PATH": shimDir}, []string{shimNiu},
			Info{Path: shimNiu, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"niubash preferred, per-user install", "niubash",
			map[string]string{"LOCALAPPDATA": local}, []string{localNiu},
			Info{Path: localNiu, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"niubash preferred, Program Files install", "niubash",
			map[string]string{"ProgramFiles": pf}, []string{pfNiu},
			Info{Path: pfNiu, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"niubash preferred but missing falls back to Git Bash", "niubash",
			map[string]string{"PATH": filepath.Join(gitDir, "cmd")}, []string{filepath.Join(gitDir, "cmd", "git.exe"), bash},
			bashInfo},
		{"niubash preferred but missing, nothing else: PowerShell", "niubash",
			map[string]string{}, nil, psInfo},
		{"auto: Git Bash still wins over niubash", "auto",
			map[string]string{"PATH": filepath.Join(gitDir, "cmd") + sep + shimDir},
			[]string{filepath.Join(gitDir, "cmd", "git.exe"), bash, shimNiu},
			bashInfo},
		{"auto: no Git Bash, niubash before PowerShell", "auto",
			map[string]string{"PATH": shimDir}, []string{shimNiu},
			Info{Path: shimNiu, Args: []string{"-l", "-c"}, Type: "bash"}},
		{"gitbash preferred: niubash is not substituted", "gitbash",
			map[string]string{"PATH": shimDir}, []string{shimNiu}, psInfo},
		{"powershell preferred: niubash is not substituted", "powershell",
			map[string]string{"PATH": shimDir}, []string{shimNiu}, psInfo},
	}
	for _, c := range cases {
		got := Resolve(c.pref, fakeEnv(c.env), fakeFS(c.files...))
		if got.Path != c.want.Path || got.Type != c.want.Type || strings.Join(got.Args, " ") != strings.Join(c.want.Args, " ") {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got := NiubashPath(fakeEnv(map[string]string{}), fakeFS()); got != "" {
		t.Errorf("NiubashPath with nothing installed = %q, want \"\"", got)
	}
}

func TestG292PrefAndPwsh(t *testing.T) {
	for v, want := range map[any]string{"powershell": "powershell", "gitbash": "gitbash", "niubash": "niubash", "auto": "auto", "PowerShell": "auto", nil: "auto", 1.0: "auto"} {
		if got := Pref(v); got != want {
			t.Errorf("Pref(%v) = %q, want %q", v, got, want)
		}
	}
	if !IsPwsh(filepath.Join("x", "PWSH.EXE")) || IsPwsh("powershell.exe") || IsPwsh(filepath.Join("x", "bash.exe")) {
		t.Error("IsPwsh")
	}
}
