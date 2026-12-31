package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func execIn(files ...string) func(string) bool {
	return func(f string) bool {
		for _, x := range files {
			if strings.EqualFold(x, f) {
				return true
			}
		}
		return false
	}
}

// terminal.shell resolves as shellDetector.ts's resolveTerminalShell:
// absolute and ~ paths, bare names on PATH, PATHEXT on Windows; anything
// else falls back (ok false).
func TestTermShellResolve(t *testing.T) {
	unix := envOf(map[string]string{"PATH": "/usr/bin:/opt/homebrew/bin", "HOME": "/Users/u"})
	cases := []struct {
		pref, goos string
		env        func(string) string
		files      []string
		want       string
		ok         bool
	}{
		{"/opt/homebrew/bin/fish", "darwin", unix, []string{"/opt/homebrew/bin/fish"}, "/opt/homebrew/bin/fish", true},
		{"fish", "darwin", unix, []string{"/opt/homebrew/bin/fish"}, "/opt/homebrew/bin/fish", true},
		{"~/bin/nu", "linux", unix, []string{"/Users/u/bin/nu"}, "/Users/u/bin/nu", true},
		{` "/bin/zsh" `, "darwin", unix, []string{"/bin/zsh"}, "/bin/zsh", true},
		{"/nope/zsh", "darwin", unix, nil, "", false},
		{"bin/zsh", "darwin", unix, []string{"/usr/bin/bin/zsh"}, "", false},
		{"   ", "darwin", unix, nil, "", false},
	}
	win := envOf(map[string]string{"Path": `C:\Windows\System32;C:\Program Files\PowerShell\7`, "PATHEXT": ".COM;.EXE;.BAT;.CMD", "USERPROFILE": `C:\Users\u`})
	wfiles := []string{`C:\Program Files\PowerShell\7\pwsh.exe`, `C:\Windows\System32\cmd.exe`, `C:\Program Files\Git\bin\bash.exe`}
	cases = append(cases, []struct {
		pref, goos string
		env        func(string) string
		files      []string
		want       string
		ok         bool
	}{
		{"pwsh", "windows", win, wfiles, `C:\Program Files\PowerShell\7\pwsh.exe`, true},
		{"cmd.exe", "windows", win, wfiles, `C:\Windows\System32\cmd.exe`, true},
		{"cmd", "windows", win, wfiles, `C:\Windows\System32\cmd.exe`, true},
		{`C:\Program Files\Git\bin\bash.exe`, "windows", win, wfiles, `C:\Program Files\Git\bin\bash.exe`, true},
		{`C:\Program Files\Git\bin\bash`, "windows", win, wfiles, `C:\Program Files\Git\bin\bash.exe`, true},
		{"powershell", "windows", win, wfiles, "", false},
	}...)
	for _, c := range cases {
		got, ok := termShellResolve(c.pref, c.env, c.goos, execIn(c.files...))
		if ok != c.ok || !strings.EqualFold(got, c.want) {
			t.Errorf("%s %q = %q, %v; want %q, %v", c.goos, c.pref, got, ok, c.want, c.ok)
		}
	}
}

// The real check: an executable file passes; a folder, a plain file
// (on Unix) or nothing does not.
func TestTermShellIsExec(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "myshell")
	plain := filepath.Join(dir, "notes")
	if err := os.WriteFile(run, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !termShellIsExec(run) {
		t.Error("an executable file failed")
	}
	if termShellIsExec(dir) || termShellIsExec(filepath.Join(dir, "missing")) {
		t.Error("a folder or a missing file passed")
	}
	if runtime.GOOS != "windows" && termShellIsExec(plain) {
		t.Error("a file without an execute bit passed")
	}
	if got, ok := termShellResolve(run, os.Getenv, runtime.GOOS, termShellIsExec); !ok || got != run {
		t.Errorf("resolve(%q) = %q, %v", run, got, ok)
	}
}

// The Shell row sits in User Interface's Advanced fold, collapsed by
// default; a missing shell gets the fallback note, a real one none, and
// the row's reset puts the default back.
func TestTermShellRow(t *testing.T) {
	const note = "Not found or not executable; new terminals use the default shell"
	delete(sAdvOpen, "ui")
	defer delete(sAdvOpen, "ui")
	sh := newSettingsHarness(t, "ui", 4200)
	sh.frames(20)
	if _, shown := sh.tt.Find("Shell"); shown {
		t.Fatal("the Shell row shows with Advanced collapsed")
	}
	if !uiAdvancedAnchors["settings-ui-terminal-shell"] {
		t.Fatal("the Shell row is not an Advanced anchor")
	}
	if err := sh.tt.Click("Advanced"); err != nil {
		t.Fatalf("no Advanced fold: %v (%q)", err, sh.tt.Texts())
	}
	sh.frames(80) // the fold is over
	if _, shown := sh.tt.Find("Shell"); !shown {
		t.Fatalf("no Shell row in Advanced: %q", sh.tt.Texts())
	}
	if sh.tt.HasText(note) {
		t.Fatal("the default shell reads as missing")
	}
	s := &sh.a.sw
	s.set("terminal.shell", "/definitely/not/a/shell")
	sh.frames(5)
	if !sh.tt.HasText(note) {
		t.Fatalf("no fallback note for a missing shell: %q", sh.tt.Texts())
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s.set("terminal.shell", exe)
	sh.frames(5)
	if sh.tt.HasText(note) {
		t.Fatalf("an executable %q reads as missing", exe)
	}
	r, ok := resetNear(sh, "Shell")
	if !ok {
		t.Fatalf("no reset on the Shell row: %q", sh.tt.Texts())
	}
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.frames(5)
	if v := s.str("terminal.shell"); v != "" {
		t.Fatalf("after reset terminal.shell = %q", v)
	}
}
