package herdr

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeSocket is a herdr (or Herdr Core) on a unix socket: answer gets
// each request line.
func fakeSocket(t *testing.T, path string, answer func(line string) string) net.Listener {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, err := bufio.NewReader(c).ReadString('\n')
				if err == nil {
					c.Write([]byte(answer(line) + "\n"))
				}
			}()
		}
	}()
	return l
}

// shortHome: a socket path past sun_path's 104 bytes fails otherwise.
func shortHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "hp1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	return home
}

func TestProbeUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	home := shortHome(t)
	vars := map[string]string{}
	p := &Probe{Env: func(k string) string { return vars[k] }, Home: home, GOOS: runtime.GOOS}
	if r := p.Check(); r.Online || !r.Missing {
		t.Fatalf("nothing there: %+v", r)
	}
	old := filepath.Join(home, ".config", "herdr", "herdr.sock")
	answer := `{"id":"alma:1","result":{"snapshot":{"workspaces":[]}}}`
	l := fakeSocket(t, old, func(line string) string {
		if !strings.Contains(line, `"method":"session.snapshot"`) {
			return `{"error":{"code":"unknown"}}`
		}
		return answer
	})
	if r := p.Check(); !r.Online || r.Where != old {
		t.Fatalf("old herdr answering: %+v", r)
	}
	for _, a := range []string{`{"id":"alma:1","error":{"code":"x","message":"no"}}`, `{"id":"alma:1","result":{"snapshot":null}}`, `{"id":"alma:1","result":{}}`, `not json`} {
		answer = a
		if r := p.Check(); r.Online || r.Missing {
			t.Fatalf("answer %s: %+v", a, r)
		}
	}
	// A socket file nobody listens on: present, so polled at POLL_MS.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	if r := p.Check(); r.Online || r.Missing {
		t.Fatalf("stale socket: %+v", r)
	}
	os.Remove(old)

	// Herdr Core: hc's Linux layout under XDG_RUNTIME_DIR, then a session
	// folder found by the scan of ~/.local/state/herdr-core.
	vars["XDG_RUNTIME_DIR"] = filepath.Join(home, "run")
	core := filepath.Join(home, "run", "herdr-core", "default.sock")
	coreAnswer := func(line string) string {
		if !strings.Contains(line, `"method":"terminal.list"`) || !strings.Contains(line, `"jsonrpc":"2.0"`) {
			return `{"jsonrpc":"2.0","id":1,"error":{"code":-32601}}`
		}
		return `{"jsonrpc":"2.0","id":1,"result":{"terminals":[]}}`
	}
	cl := fakeSocket(t, core, coreAnswer)
	if r := p.Check(); !r.Online || r.Where != core {
		t.Fatalf("core: %+v", r)
	}
	cl.Close()
	delete(vars, "XDG_RUNTIME_DIR")
	work := filepath.Join(home, ".local", "state", "herdr-core", "work", "work.sock")
	fakeSocket(t, work, coreAnswer)
	if r := p.Check(); !r.Online || r.Where != work {
		t.Fatalf("core session folder: %+v (candidates %v)", r, p.CoreSockets())
	}

	// ALMA_HERDR_SESSION: that session's socket alone, no core.
	vars["ALMA_HERDR_SESSION"] = "ct"
	if r := p.Check(); r.Online || !r.Missing {
		t.Fatalf("named session, nothing there: %+v", r)
	}
	ct := filepath.Join(home, ".config", "herdr", "sessions", "ct", "herdr.sock")
	answer = `{"id":"alma:1","result":{"snapshot":{}}}`
	fakeSocket(t, ct, func(string) string { return answer })
	if r := p.Check(); !r.Online || r.Where != ct {
		t.Fatalf("named session: %+v", r)
	}
}

// The login shell's variables join Alma's, after them.
func TestProbeShellEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix paths")
	}
	home := "/h"
	var shell Env
	p := &Probe{Env: func(string) string { return "" }, Home: home, GOOS: "darwin", Shell: func() Env { return shell }, Exists: func(string) bool { return false }}
	if got := p.OldSockets(); !reflect.DeepEqual(got, []string{"/h/.config/herdr/herdr.sock"}) {
		t.Fatalf("old %v", got)
	}
	sh := map[string]string{"XDG_CONFIG_HOME": "/x", "HERDR_SESSION": "w", "HC_SESSION": "s", "XDG_STATE_HOME": "/st"}
	shell = func(k string) string { return sh[k] }
	if got, want := p.OldSockets(), []string{"/h/.config/herdr/herdr.sock", "/x/herdr/sessions/w/herdr.sock", "/x/herdr/herdr.sock"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("old %v, want %v", got, want)
	}
	want := []string{"/st/herdr-core/s/s.sock", "/st/herdr-core/s.sock", "/h/.local/state/herdr-core/default/default.sock"}
	if got := p.CoreSockets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("core %v, want %v", got, want)
	}
}

// Windows: herdr-core's named pipes, listed and ranked by session as
// core-client.ts does, and the old herdr's pipe named after its path. The
// pipes and calls are fakes; a real pipe needs a Windows run.
func TestProbeWindowsPipes(t *testing.T) {
	vars := map[string]string{"USERNAME": "yeton", "HC_SESSION": "work", "APPDATA": `C:\Users\me\AppData\Roaming`}
	present := map[string]bool{}
	var called []string
	answers := map[string]string{}
	p := &Probe{
		Env:  func(k string) string { return vars[k] },
		Home: `C:\Users\me`,
		GOOS: "windows",
		Pipes: func() []string {
			return []string{"other", "herdr-core-bob-zzz.sock", "herdr-core-yeton-default.sock", "herdr-core-yeton-x.holder.sock", "herdr-core-yeton-work.sock"}
		},
		Exists: func(s string) bool { return present[s] },
		Call: func(s, line string, _ time.Duration) (string, error) {
			called = append(called, s)
			if a, ok := answers[s]; ok {
				return a, nil
			}
			return "", os.ErrNotExist
		},
	}
	want := []string{`\\.\pipe\herdr-core-yeton-work.sock`, `\\.\pipe\herdr-core-yeton-default.sock`, `\\.\pipe\herdr-core-bob-zzz.sock`}
	if got := p.CoreSockets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("core pipes %v, want %v", got, want)
	}
	answers[`\\.\pipe\herdr-core-yeton-default.sock`] = `{"jsonrpc":"2.0","id":1,"result":{"terminals":[]}}`
	r := p.Check()
	if !r.Online || r.Where != `\\.\pipe\herdr-core-yeton-default.sock` {
		t.Fatalf("core pipe: %+v", r)
	}
	if !reflect.DeepEqual(called, want[:2]) {
		t.Fatalf("called %v", called)
	}
	// No pipes listed and no USERNAME: username() names the account
	// running the test, whose pipe is not there either.
	p.Pipes = func() []string { return nil }
	vars["USERNAME"] = ""
	called = nil
	answers = map[string]string{}
	if r := p.Check(); r.Online {
		t.Fatalf("no pipes: %+v", r)
	}
	// The old herdr on Windows listens on the pipe named after its path,
	// beside a .sock file that only holds its pid.
	sock := `C:\Users\me\AppData\Roaming\herdr\herdr.sock`
	if got := p.OldSockets(); got[0] != sock {
		t.Fatalf("old %v", got)
	}
	present[`\\.\pipe\`+sock] = true
	answers[`\\.\pipe\`+sock] = `{"id":"alma:1","result":{"snapshot":{"workspaces":[]}}}`
	called = nil
	if r := p.Check(); !r.Online || r.Where != sock || called[0] != `\\.\pipe\`+sock {
		t.Fatalf("old herdr pipe: %+v, called %v", r, called)
	}
}

func TestLoginShell(t *testing.T) {
	// index.ts readLoginShellEnv's names, in its order.
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "herdr", "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	names := "const names = ['" + strings.Join(loginShellNames, "', '") + "'];"
	if !strings.Contains(string(b), names) {
		t.Fatalf("index.ts lost %s", names)
	}
	for _, want := range []string{"['-ilc', `echo __ALMA_ENV__; ${script}`]", "timeout: 15_000, killSignal: 'SIGKILL', detached: true", "process.env.SHELL || loginShell()"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("readLoginShellEnv changed: %q gone", want)
		}
	}
	if s := loginShellScript(); !strings.HasPrefix(s, `echo __ALMA_ENV__; printf '%s=%s\n' XDG_CONFIG_HOME "$XDG_CONFIG_HOME"; `) {
		t.Fatalf("script %q", s)
	}
	out := "motd __ALMA_ENV__ x\n__ALMA_ENV__\nXDG_CONFIG_HOME=/c\nHERDR_SESSION=bad/one\nHC_SESSION=work.1\nXDG_STATE_HOME=rel\nXDG_RUNTIME_DIR=\nHC_SOCKET= /s.sock \n"
	if got, want := parseLoginShell(out), map[string]string{"XDG_CONFIG_HOME": "/c", "HC_SESSION": "work.1", "HC_SOCKET": "/s.sock"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed %v, want %v", got, want)
	}
	if parseLoginShell("__ALMA_ENV__\nXDG_CONFIG_HOME=\n") != nil {
		t.Fatal("nothing named")
	}
	release := make(chan struct{})
	var gotShell string
	var gotArgs []string
	l := ReadLoginShell(context.Background(), "", func(_ context.Context, shell string, args []string, timeout time.Duration) (string, error) {
		gotShell, gotArgs = shell, args
		<-release
		return "__ALMA_ENV__\nHERDR_SESSION=w\n", nil
	})
	if l.Get() != nil {
		t.Fatal("read before the shell answered")
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for l.Get() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e := l.Get(); e == nil || e("HERDR_SESSION") != "w" {
		t.Fatal("the shell's answer was not kept")
	}
	if gotShell != "/bin/zsh" || len(gotArgs) != 2 || gotArgs[0] != "-ilc" || gotArgs[1] != loginShellScript() {
		t.Fatalf("ran %s %q", gotShell, gotArgs)
	}
	if runtime.GOOS != "windows" {
		// The real runner: a shell that prints what it is asked to.
		out, err := loginShellRun(context.Background(), "/bin/sh", []string{"-c", "echo __ALMA_ENV__; echo HC_SOCKET=/x.sock"}, 5*time.Second)
		if err != nil || parseLoginShell(out)["HC_SOCKET"] != "/x.sock" {
			t.Fatalf("loginShellRun: %q %v", out, err)
		}
		start := time.Now()
		if _, err := loginShellRun(context.Background(), "/bin/sh", []string{"-c", "sleep 30"}, 200*time.Millisecond); err == nil || time.Since(start) > 5*time.Second {
			t.Fatalf("timeout: %v after %v", err, time.Since(start))
		}
	}
}

// hc keeps only USERNAME's ASCII letters and digits in its pipe name, so a
// "first.last" account listens on herdr-core-firstlast-… (Discord: Ray).
func TestCorePipeDottedUser(t *testing.T) {
	vars := map[string]string{"USERNAME": "first.last"}
	env := func(k string) string { return vars[k] }
	want := `\\.\pipe\herdr-core-firstlast-default.sock`
	p := &Probe{Env: env, Home: `C:\Users\first.last`, GOOS: "windows", Pipes: func() []string { return nil }}
	if got := p.CoreSockets(); len(got) != 1 || got[0] != want {
		t.Fatalf("probe %v, want %s", got, want)
	}
	if got := coreSocketCandidates(env, `C:\Users\first.last`, "windows"); len(got) != 1 || got[0] != want {
		t.Fatalf("candidates %v, want %s", got, want)
	}
}
