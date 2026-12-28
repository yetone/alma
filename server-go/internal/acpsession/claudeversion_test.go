package acpsession

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// userClaudeHost finds a claude in bin, the first folder Alma looks in, before
// any of this computer's.
func userClaudeHost(t *testing.T) (h Host, bin string, env map[string]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	t.Setenv("ALMA_TEST_CLAUDE", "")
	env = map[string]string{}
	h = fakeHost(t, env)
	bin = filepath.Join(h.Home, ".local", "bin")
	ClearClaudeVersionCache()
	t.Cleanup(ClearClaudeVersionCache)
	return h, bin, env
}

// The version is read anew each time, in the provider's env as its agent runs.
func TestUserClaudeVersion(t *testing.T) {
	h, bin, env := userClaudeHost(t)
	want := func(what string, apiEnv map[string]*string, want string) {
		t.Helper()
		if got := h.UserClaudeVersion(context.Background(), "", nil, apiEnv).Version; got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	cli := filepath.Join(bin, "claude")
	writeExe(t, cli, []byte("#!/bin/sh\n. "+filepath.Join(bin, "current")+"\n")) // as mise's, the same after an upgrade
	for _, v := range []string{"2.1.345", "2.1.358"} {
		writeExe(t, filepath.Join(bin, "current"), []byte("echo ${ALMA_TEST_CLAUDE:-"+v+"}\n"))
		want("upgraded behind a shim", nil, v)
	}
	work := "2.1.400"
	want("chosen by the provider's env", map[string]*string{"ALMA_TEST_CLAUDE": &work}, work)

	want("set on the provider", map[string]*string{"CLAUDE_CODE_EXECUTABLE": &cli}, "")
	empty := ""
	lower := map[string]*string{"claude_code_executable": &empty}
	want("another name here", lower, "2.1.358")
	win := h
	win.GOOS = "windows"
	writeExe(t, cli+".exe", []byte("#!/bin/sh\necho 2.1.358\n"))
	for _, c := range []struct {
		env  map[string]*string
		want string
	}{{nil, "2.1.358"}, {lower, ""}} {
		if got := win.UserClaudeVersion(context.Background(), "", nil, c.env).Version; got != c.want {
			t.Errorf("Windows, %d set: %q", len(c.env), got)
		}
	}
	env["CLAUDE_CODE_EXECUTABLE"] = cli
	want("set for Alma", nil, "")
	delete(env, "CLAUDE_CODE_EXECUTABLE")
	writeExe(t, cli, []byte("#!/bin/sh\nexit 1\n"))
	want("unreadable", nil, "")
}

// A check starts the adapter as the launches do, which remember how.
func TestNoProbeStore(t *testing.T) {
	ClearAcpProbeCaches()
	t.Cleanup(ClearAcpProbeCaches)
	h, _, env := userClaudeHost(t)
	first, second := t.TempDir(), t.TempDir()
	env["PATH"] = first + ":" + second
	check := h
	check.NoProbeStore = true
	is := func(what string, h Host, want string) {
		t.Helper()
		got := h.ResolveAcpSpawn("claude-code-acp", nil).Command
		if want == "npx" && IsNpxCommand(got) { // with its path, where there is one
			return
		}
		if got != filepath.Join(want, ClaudeAdapterPackage) {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	is("no adapter", check, "npx")
	writeExe(t, filepath.Join(second, ClaudeAdapterPackage), []byte("#!/bin/sh\n"))
	is("a check stored none", h, second)
	writeExe(t, filepath.Join(first, ClaudeAdapterPackage), []byte("#!/bin/sh\n"))
	is("another comes first", check, second)
	ClearAcpProbeCaches()
	is("nothing remembered", check, first)
	os.Remove(filepath.Join(first, ClaudeAdapterPackage))
	is("a check stored no command", h, second)
	ClearAcpProbeCaches()
	os.Remove(filepath.Join(second, ClaudeAdapterPackage))
	is("a launch without an adapter", h, "npx")
	writeExe(t, filepath.Join(first, ClaudeAdapterPackage), []byte("#!/bin/sh\n"))
	is("installed since", check, "npx")
}

// The launch runs the user's Claude Code where it is as new as the adapter's,
// and does not ask it for its version again.
func TestWithUserClaude(t *testing.T) {
	h, bin, _ := userClaudeHost(t)
	cli := filepath.Join(bin, "claude")
	writeExe(t, cli, []byte("#!/bin/sh\n: > "+cli+".asked\n"))
	npx := []string{"-y", "acp-extension-claude"}
	probe := func(v string) ClaudeCliProbe { return ClaudeCliProbe{cli, v} }
	if _, ok := h.WithUserClaude("npx", npx, nil, probe("2.1.1")); ok {
		t.Error("older than an adapter not installed yet")
	}
	writeAdapter(t, filepath.Join(h.AcpNpmCacheDir(), "_npx", "aaa"), "2.1.345")
	if _, ok := h.WithUserClaude("npx", npx, nil, probe("2.1.344")); ok {
		t.Error("older than the adapter's")
	}
	codex := []string{"-y", "@agentclientprotocol/codex-acp"}
	if _, ok := h.WithUserClaude("npx", codex, nil, probe("2.1.358")); ok {
		t.Error("another agent")
	}
	key, unset := "k", ""
	env, ok := h.WithUserClaude("npx", npx,
		map[string]*string{"KEY": &key, "CLAUDE_CODE_EXECUTABLE": &unset}, probe("2.1.358"))
	if !ok {
		t.Fatal("newer than the adapter's")
	}
	m := NewManager(ManagerDeps{Host: h})
	if got := m.LaunchEnv("npx", npx, env); got["CLAUDE_CODE_EXECUTABLE"] != cli || got["KEY"] != key {
		t.Errorf("launched with %q, key %q", got["CLAUDE_CODE_EXECUTABLE"], got["KEY"])
	}
	if _, err := os.Stat(cli + ".asked"); err == nil {
		t.Error("the launch asked for the version again")
	}
}

// The test binary, copied as claude and asked for its version: it starts a
// child that holds the named pipe, says the version, and waits or exits.
func init() {
	mode := strings.Fields(os.Getenv("ALMA_TEST_CLAUDE_TREE"))
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if name != "claude" || len(os.Args) != 2 || len(mode) != 2 {
		return
	}
	switch os.Args[1] {
	default:
		return
	case "--version":
		self, _ := os.Executable()
		c := exec.Command(self, "child")
		switch mode[1] {
		case "stdout":
			c.Stdout = os.Stdout
		case "stderr":
			c.Stderr = os.Stderr
		}
		if err := c.Start(); err != nil {
			os.Exit(9)
		}
		_ = os.WriteFile(os.Getenv("ALMA_TEST_PIDS"), []byte(fmt.Sprint(os.Getpid(), " ", c.Process.Pid)), 0o600)
		fmt.Println("2.1.360 (Claude Code)")
		if mode[0] != "waits" {
			code, _ := strconv.Atoi(mode[0])
			os.Exit(code)
		}
	case "child":
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// What claude started ends with the check: when it is done, takes too long or
// Alma quits, also when claude itself is gone and where ps is missing.
func TestUserClaudeVersionStops(t *testing.T) {
	ClearClaudeVersionCache()
	t.Cleanup(ClearClaudeVersionCache)
	h := fakeHost(t, map[string]string{})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "claude"
	if isWindows {
		name = "claude.exe"
	}
	cli := filepath.Join(h.Home, ".local", "bin", name)
	writeExe(t, cli, b)
	if err := exec.Command(cli, "-test.run=^$").Run(); err != nil { // Windows may scan a new program first
		t.Fatal(err)
	}
	if !isWindows {
		t.Setenv("PATH", "")
	}
	alive := func(pid int) bool {
		if isWindows {
			return slices.ContainsFunc(ListProcessesDetailed(), func(p ProcessInfo) bool { return p.Pid == pid })
		}
		if b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); strings.Contains(string(b), ") Z ") {
			return false // ended, not reaped
		}
		p, err := os.FindProcess(pid)
		return err == nil && p.Signal(syscall.Signal(0)) == nil
	}
	pids := func(file string) (out []int) {
		b, _ := os.ReadFile(file)
		for _, f := range strings.Fields(string(b)) {
			pid, _ := strconv.Atoi(f)
			out = append(out, pid)
		}
		return out
	}
	left := func(file string) bool {
		ids := pids(file)
		for i := 0; i < 20 && slices.ContainsFunc(ids, alive); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		out := slices.ContainsFunc(ids, alive)
		for _, pid := range ids {
			if alive(pid) {
				_ = osSignal(pid, SIGKILL)
			}
		}
		return out
	}
	ask := func(ctx context.Context, claude, file string) string {
		env := map[string]*string{"ALMA_TEST_CLAUDE_TREE": &claude, "ALMA_TEST_PIDS": &file}
		return h.UserClaudeVersion(ctx, "", nil, env).Version
	}
	const v, quit, late, launch = "2.1.360", "quit", "late", "launch"
	launchFile := filepath.Join(h.Home, launch) // a launch adds no env of its own
	t.Setenv("ALMA_TEST_CLAUDE_TREE", "0 stderr")
	t.Setenv("ALMA_TEST_PIDS", launchFile)
	chosen := func() string {
		return h.ClaudeCodeExecutableOverrides("npx", []string{ClaudeAdapterPackage}, ClaudeExecutableOptions{})["CLAUDE_CODE_EXECUTABLE"]
	}
	var wg sync.WaitGroup
	for i, c := range []struct{ claude, end, want string }{
		{"waits stdout", quit, ""}, {"0 stdout", quit, ""}, {"0 stderr", quit, ""},
		{"waits stdout", late, ""}, {"1 stdout", late, ""}, {"0 stderr", late, ""},
		{"0 none", "", v}, {"1 none", "", ""}, {"0 stderr", launch, ""}} {
		wg.Go(func() {
			file := filepath.Join(h.Home, fmt.Sprint("pids", i))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			from := make(chan time.Time, 1)
			if c.end != quit {
				from <- time.Now()
			} else {
				go func() {
					for i := 0; i < 400 && len(pids(file)) < 2; i++ {
						time.Sleep(10 * time.Millisecond)
					}
					time.Sleep(300 * time.Millisecond) // for the exit
					from <- time.Now()
					cancel()
				}()
			}
			var got string
			if c.end == launch {
				file, got = launchFile, chosen()
			} else {
				got = ask(ctx, c.claude, file)
			}
			end := time.Now()
			took, least, most := end.Sub(<-from), time.Duration(0), 2*time.Second
			if c.end == late || c.end == launch {
				least, most = 5*time.Second, 20*time.Second
			}
			if got != c.want || took < least || took > most {
				t.Errorf("%+v: %q after %s", c, got, took)
			}
			if alive := left(file); alive || len(pids(file)) != 2 {
				t.Errorf("%+v: still running, or never did: %v", c, pids(file))
			}
		})
		if isWindows {
			wg.Wait() // started together, they wait for its virus scanner
		}
	}
	wg.Wait()

	// The launch remembers that it gave up, and one of a claude that never ends
	// gives up as well.
	again, hangs := filepath.Join(h.Home, "again"), filepath.Join(h.Home, "hangs")
	t.Setenv("ALMA_TEST_CLAUDE_TREE", "0 none")
	t.Setenv("ALMA_TEST_PIDS", again)
	if got := chosen(); got != "" || len(pids(again)) != 0 {
		t.Errorf("launched again with %q, asked %v", got, pids(again))
	}
	ClearClaudeVersionCache()
	t.Setenv("ALMA_TEST_CLAUDE_TREE", "waits stdout")
	t.Setenv("ALMA_TEST_PIDS", hangs)
	from := time.Now()
	got, took := chosen(), time.Since(from)
	if n := len(pids(hangs)); left(hangs) || n != 2 || got != "" || took < 5*time.Second || took > 9*time.Second {
		t.Errorf("launch with one that hangs: %q after %s, %d started", got, took, n)
	}

	// Where they can't all be ended, only a launch still reads the version.
	old := startedTree
	startedTree = func(*os.Process) (kill, release func(), whole bool) { return func() {}, func() {}, false }
	t.Cleanup(func() { startedTree = old })
	ClearClaudeVersionCache()
	t.Setenv("ALMA_TEST_CLAUDE_TREE", "0 none")
	t.Setenv("ALMA_TEST_PIDS", again)
	alone := filepath.Join(h.Home, "alone")
	from = time.Now()
	got, took = ask(context.Background(), "waits stdout", alone), time.Since(from)
	if alive := left(alone); alive || got != "" || took > 2*time.Second {
		t.Errorf("not whole: %q after %s, left %v", got, took, alive)
	}
	if got := chosen(); got != cli {
		t.Errorf("not whole: launched with %q", got)
	}
	left(again)
}
