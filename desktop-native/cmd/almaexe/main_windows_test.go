package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArgsOf(t *testing.T) {
	for line, want := range map[string]string{
		`alma`:                                "",
		`alma  room post`:                     "  room post",
		`"C:\Program Files\alma.exe" a "b c"`: ` a "b c"`,
		`"C:\x\alma.exe"`:                     "",
		"alma\tx":                             "\tx",
	} {
		if got := argsOf(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// almaDir is a folder on PATH with alma.exe and alma.target, which point at
// a bun and a stand-in CLI under a path with spaces.
func almaDir(t *testing.T, script string) string {
	t.Helper()
	bun, err := exec.LookPath("bun.exe")
	if err != nil {
		t.Skip("no bun on PATH")
	}
	cli := filepath.Join(t.TempDir(), "Program Files", "alma")
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "alma.exe"), ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, targetFile), []byte(bun+"\r\n"+cli+"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The batch file beside it, as it is installed: alma.exe has to win.
	if err := os.WriteFile(filepath.Join(dir, "alma.cmd"), []byte("@echo off\r\n\""+bun+"\" \""+cli+"\" %*\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
	return dir
}

const sayArgs = "console.log('args:' + JSON.stringify(process.argv.slice(2)))\n"

// What a message really holds comes through each shell whole.
func TestArgumentsArriveWhole(t *testing.T) {
	dir := almaDir(t, sayArgs)
	ps := func(script string) *exec.Cmd {
		return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	}
	url := "https://x.com/search?q=a&src=typed_query&f=top"
	for name, c := range map[string]struct {
		cmd  *exec.Cmd
		want []string
	}{
		"several lines":      {ps("alma room post r1 \"第一行：`n第二行 | done <ok>`n`nlast\""), []string{"room", "post", "r1", "第一行：\n第二行 | done <ok>\n\nlast"}},
		"a web address":      {ps(`alma browser open "` + url + `"`), []string{"browser", "open", url}},
		"percent and caret":  {ps(`alma x "100% ^ !a!" ''`), []string{"x", "100% ^ !a!"}}, // PowerShell 5.1 drops the empty one itself
		"cmd.exe":            {exec.Command("cmd", "/c", "alma", "x", "two words"), []string{"x", "two words"}},
		"started on its own": {exec.Command(filepath.Join(dir, "alma.exe"), "a\nb", `say "hi" \`, ""), []string{"a\nb", `say "hi" \`, ""}},
	} {
		out, err := c.cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
			continue
		}
		var got []string
		if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(string(out)), "args:")), &got); err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
		} else if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// As it is packaged, and under a name the system's code page cannot write:
// with no alma.target it finds its runtime and the CLI by their places. Git
// Bash, which knows no .cmd, runs it as `alma`.
func TestInItsPackage(t *testing.T) {
	dir := almaDir(t, sayArgs)
	b, _ := os.ReadFile(filepath.Join(dir, targetFile))
	lines := strings.Split(string(b), "\r\n")
	res := filepath.Join(t.TempDir(), "张三 ñ", "resources")
	for from, to := range map[string]string{lines[0]: "bun/bun.exe", lines[1]: "cli/alma", filepath.Join(dir, "alma.exe"): "cli/bin/alma.exe"} {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		to = filepath.Join(res, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(res, "cli", "bin")
	want := `args:["a\nb"]`
	if out, err := exec.Command(filepath.Join(bin, "alma.exe"), "a\nb").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
		t.Errorf("%v: %s", err, out)
	}
	bash := filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
	if _, err := os.Stat(bash); err != nil {
		t.Skip("no Git Bash")
	}
	cmd := exec.Command(bash, "-c", "alma $'a\\nb'")
	cmd.Env = append(os.Environ(), "PATH="+bin+";"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
		t.Errorf("Git Bash: %v: %s", err, out)
	}
}

// Its input, output and exit status are the CLI's.
func TestStreamsAndStatus(t *testing.T) {
	dir := almaDir(t, "const t = require('fs').readFileSync(0, 'utf8'); console.log('got ' + t); console.error('oops'); process.exit(7)\n")
	cmd := exec.Command(filepath.Join(dir, "alma.exe"))
	cmd.Stdin = strings.NewReader("一二")
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	_ = cmd.Run()
	if code := cmd.ProcessState.ExitCode(); code != 7 || out.String() != "got 一二\n" || errs.String() != "oops\n" {
		t.Fatalf("exit %d, %q, %q", code, out.String(), errs.String())
	}
}

// Killing alma.exe ends the CLI, and leaves what the CLI started alone.
func TestKilledTogether(t *testing.T) {
	mark := t.TempDir()
	t.Setenv("MARK", mark)
	// The CLI writes "cli" for as long as it lives, and starts one that
	// writes "kid" the same way.
	beat := "const fs = require('fs'); let n = 0; setInterval(() => fs.writeFileSync(process.env.MARK + '/' + NAME, String(++n)), 50);"
	dir := almaDir(t, "require('child_process').spawn(process.execPath, ['-e', "+quoted("const NAME = 'kid'; setTimeout(() => process.exit(), 6000);"+beat)+"], { detached: true, stdio: 'ignore' }).unref(); const NAME = 'cli'; setTimeout(() => process.exit(), 20000);"+beat)
	cmd := exec.Command(filepath.Join(dir, "alma.exe"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(mark, name)); return string(b) }
	for deadline := time.Now().Add(20 * time.Second); read("cli") == "" || read("kid") == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the CLI did not start")
		}
	}
	time.Sleep(200 * time.Millisecond) // the job takes the CLI right after its start
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	time.Sleep(300 * time.Millisecond)
	cli, kid := read("cli"), read("kid")
	time.Sleep(500 * time.Millisecond)
	if read("cli") != cli {
		t.Error("the CLI goes on after alma.exe was killed")
	}
	if read("kid") == kid {
		t.Error("what the CLI started was killed too")
	}
	time.Sleep(6 * time.Second) // the kid ends by itself, before its folder goes
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }

// Alma moved or was removed: it says what is missing.
func TestTargetGone(t *testing.T) {
	dir := almaDir(t, sayArgs)
	if err := os.WriteFile(filepath.Join(dir, targetFile), []byte(`C:\gone\bun.exe`+"\n"+`C:\gone\alma`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join(dir, "alma.exe"), "x").CombinedOutput()
	if err == nil || !strings.Contains(string(out), `gone\\bun.exe`) {
		t.Fatalf("%v: %s", err, out)
	}
}
