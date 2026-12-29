package herdr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseVersionOfEachCLI(t *testing.T) {
	for out, want := range map[string]string{
		"2.1.332 (Claude Code)\n": "2.1.332",
		"codex-cli 0.180.0\n":     "0.180.0",
		"opencode v2.5.1":         "2.5.1",
		"0.0.1797912038-g99059a (released 2026-12-22, 3d ago)":        "0.0.1797912038-g99059a",
		"Hermes Agent v0.21.5+5633.gbe5e9f7 (2026.9.24) · upstream b": "0.21.5+5633.gbe5e9f7",
		"devin 3000.17.20 (5f23852263c1)":                             "3000.17.20",
		"\x1b[1mgrok 1.0.116\x1b[0m (abc)":                            "1.0.116",
		"1.11.0":                                                      "1.11.0",
		"unknown":                                                     "",
	} {
		if got := parseVersion(out); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"2.1.332", "2.1.358", true},
		{"2.1.358", "2.1.332", false},
		{"0.9.0", "0.10.0", true},
		{"1.0", "1.0.0", false},
		{"2.5.1", "1.19.6", false},
		{"0.0.1797912038-g99059a", "0.0.1798228844-ge5ef54", true},
		{"0.0.1797912038-g99059a", "0.0.1797912038-gffffff", false},
		{"0.21.5+5633.gbe5e9f7", "1.1.1", true},
		{"", "1.0.0", false},
		{"1.0.0", "", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestCodexVersionLess(t *testing.T) {
	for _, test := range []struct {
		version, other string
		want           bool
	}{
		{"0.180.0-alpha.4", "0.180.0-alpha.5.1", true},
		{"0.180.0-alpha.5.9", "0.180.0-alpha.5.10", true},
		{"0.180.0-alpha.5.1", "0.180.0", true},
		{"0.180.0", "0.180.0-alpha.5.1", false},
		{"0.180.0+build.2", "0.180.0+build.1", false},
	} {
		if got := codexVersionLess(test.version, test.other); got != test.want {
			t.Errorf("codexVersionLess(%q, %q) = %v, want %v", test.version, test.other, got, test.want)
		}
	}
	if codexCLIReady("0.177.4-alpha.1", false) {
		t.Fatal("pre-release below the minimum was accepted")
	}
	if !codexCLIReady("0.177.4+local", false) {
		t.Fatal("build metadata changed the minimum version comparison")
	}
}

// Every agent Alma knows has a name and a way to be updated.
func TestEveryAgentCanBeUpdated(t *testing.T) {
	for _, k := range taskAgents {
		up := agentUpdateOf(k)
		if up == nil || len(up.Args) == 0 || up.Latest == "" || agentNames[k] == "" {
			t.Errorf("%s: %+v %q", k, up, agentNames[k])
		}
	}
}

type updatesRig struct {
	mu      sync.Mutex
	version map[string]string
	runs    []string
	update  func(kind string) error
	pages   []string
	latest  map[string]string
	now     time.Time
	u       *AgentUpdates
	// Codex 共享 daemon 的假状态；默认不支持，这样旧测试不会被新的探测命令影响。
	daemonOn               bool
	daemonRunning          bool
	daemonVersion          string
	daemonSessions         int
	daemonUpdateErr        error
	daemonRuns             []string
	daemonProbeBroken      bool
	daemonUpdateGate       chan struct{}
	daemonKeepStopped      bool
	daemonBlankAfterUpdate bool
}

func (r *updatesRig) lock(f func()) { r.mu.Lock(); defer r.mu.Unlock(); f() }

func newUpdatesRig(t *testing.T, version map[string]string, setup *AgentSetup) *updatesRig {
	t.Helper()
	bin := t.TempDir()
	r := &updatesRig{version: version, latest: map[string]string{}, now: time.Unix(1_800_000_000, 0)}
	for k := range version {
		name := k
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.u = NewAgentUpdates(AgentUpdatesOptions{
		GOOS: runtime.GOOS, Arch: runtime.GOARCH, Setup: setup,
		Installed: func() []string {
			r.mu.Lock()
			defer r.mu.Unlock()
			var out []string
			for _, k := range taskAgents {
				if _, ok := r.version[k]; ok {
					out = append(out, k)
				}
			}
			return out
		},
		Env: func(context.Context) []string { return []string{"PATH=" + bin} },
		Run: func(_ context.Context, _ []string, file string, args []string, log func(string)) error {
			kind := strings.TrimSuffix(filepath.Base(file), ".exe")
			if len(args) >= 3 && args[0] == "app-server" && args[1] == "daemon" {
				r.lock(func() { r.daemonRuns = append(r.daemonRuns, kind+" "+strings.Join(args, " ")) })
				r.mu.Lock()
				on, running, ver, updateErr := r.daemonOn, r.daemonRunning, r.daemonVersion, r.daemonUpdateErr
				broken, gate := r.daemonProbeBroken, r.daemonUpdateGate
				r.mu.Unlock()
				switch args[2] {
				case "version":
					if !on {
						log("error: unrecognized subcommand 'daemon'\n")
						return errors.New("exit status 2")
					}
					if broken {
						log("unexpected transient failure\n")
						return errors.New("exit status 1")
					}
					if !running {
						log("Error: failed to connect to app-server-control socket\n")
						return errors.New("exit status 1")
					}
					log(fmt.Sprintf(`{"status":"running","appServerVersion":%q,"managedCodexVersion":%q}`+"\n", ver, ver))
					return nil
				case "update":
					if updateErr != nil {
						log("permission denied\n")
						return updateErr
					}
					if gate != nil {
						<-gate
					}
					log("daemon updated\n")
					r.lock(func() {
						if r.daemonBlankAfterUpdate {
							r.daemonVersion = ""
						} else {
							r.daemonVersion = r.version["codex"]
						}
						r.daemonRunning = !r.daemonKeepStopped
					})
					return nil
				}
				return errors.New("unsupported daemon command")
			}
			r.lock(func() { r.runs = append(r.runs, kind+" "+strings.Join(args, " ")) })
			if args[0] == "--version" {
				r.lock(func() { log(kind + " " + r.version[kind] + "\n") })
				return nil
			}
			log("Checking for updates\n")
			err := r.update(kind)
			if err != nil {
				log("npm error EACCES: permission denied, mkdir '/usr/lib'\n")
			}
			return err
		},
		Latest: func(_ context.Context, page string) string {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.pages = append(r.pages, page)
			for k, v := range r.latest {
				if up := agentUpdateOf(k); up.Latest == page {
					return v
				}
			}
			return ""
		},
		Now: func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now },
		ActiveCodex: func() int {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.daemonSessions
		},
	})
	return r
}

func (r *updatesRig) line(t *testing.T, kind string) AgentLine {
	t.Helper()
	for _, l := range r.u.Lines(context.Background(), false) {
		if l.Kind == kind {
			return l
		}
	}
	t.Fatalf("no %s in the list", kind)
	return AgentLine{}
}

func (r *updatesRig) wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

func (r *updatesRig) daemonCommands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.daemonRuns...)
}

func (r *updatesRig) daemonUpdateCalls() int {
	n := 0
	for _, cmd := range r.daemonCommands() {
		if strings.Contains(cmd, "app-server daemon update ") {
			n++
		}
	}
	return n
}

func TestAgentLinesNameWhatIsNewer(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"claude": "2.1.332", "codex": "0.180.0", "opencode": "2.5.1"}, nil)
	r.latest = map[string]string{"claude": "2.1.358", "codex": "0.180.0"}
	lines := r.u.Lines(context.Background(), false)
	if len(lines) != 3 {
		t.Fatalf("%+v", lines)
	}
	if l := lines[0]; l.Name != "Claude Code" || l.Version != "2.1.332" || l.Latest != "2.1.358" || !l.Update || !l.Installed {
		t.Errorf("claude: %+v", l)
	}
	if l := lines[1]; l.Update {
		t.Errorf("codex is the newest: %+v", l)
	}
	if l := lines[2]; l.Update || l.Version != "2.5.1" {
		t.Errorf("a newest version nobody knows isn't offered: %+v", l)
	}
	// Known for a while: a second look asks nobody.
	runs, pages := len(r.runs), len(r.pages)
	r.u.Lines(context.Background(), false)
	if len(r.runs) != runs || len(r.pages) != pages {
		t.Errorf("asked again: %v %v", r.runs, r.pages)
	}
	r.lock(func() { r.now = r.now.Add(10 * time.Second) })
	r.u.Lines(context.Background(), true)
	if len(r.runs) != 2*runs || len(r.pages) != 2*pages {
		t.Errorf("fresh didn't look again: %v %v", r.runs, r.pages)
	}
}

func TestAgentUpdatesRunOneAfterAnother(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"claude": "2.1.332", "codex": "0.179.0"}, nil)
	r.latest = map[string]string{"claude": "2.1.358", "codex": "0.180.0"}
	gate := map[string]chan struct{}{"claude": make(chan struct{}), "codex": make(chan struct{})}
	r.update = func(kind string) error {
		<-gate[kind]
		r.lock(func() { r.version[kind] = r.latest[kind] })
		return nil
	}
	r.u.Lines(context.Background(), false)
	r.u.Start([]string{"claude", "codex"})
	r.u.Start([]string{"codex"}) // pressed twice
	r.wait(t, "claude updating", func() bool { return r.line(t, "claude").Phase == "updating" })
	if p := r.line(t, "codex").Phase; p != "queued" {
		t.Errorf("codex should wait its turn: %q", p)
	}
	close(gate["claude"])
	r.wait(t, "codex updating", func() bool { return r.line(t, "codex").Phase == "updating" })
	if l := r.line(t, "claude"); l.Version != "2.1.358" || l.Update || l.Phase != "" {
		t.Errorf("claude after its update: %+v", l)
	}
	close(gate["codex"])
	r.wait(t, "codex updated", func() bool { l := r.line(t, "codex"); return l.Phase == "" && l.Version == "0.180.0" })
	n := 0
	for _, run := range r.runs {
		if run == "codex update" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("codex was updated %d times: %v", n, r.runs)
	}
}

func TestFailedUpdateSaysWhy(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"pi": "1.11.0"}, nil)
	r.latest = map[string]string{"pi": "1.12.0"}
	r.update = func(string) error { return errors.New("exit status 243") }
	r.u.Lines(context.Background(), false)
	r.u.Start([]string{"pi"})
	r.wait(t, "failed", func() bool { return r.line(t, "pi").Phase == "failed" })
	l := r.line(t, "pi")
	if l.Code != "permission" || !strings.Contains(l.Error, "permission denied") || !strings.Contains(l.Log, "$ pi update --self") {
		t.Errorf("%+v", l)
	}
	if !l.Update || l.Version != "1.11.0" {
		t.Errorf("it can still be updated: %+v", l)
	}
	r.u.Dismiss("pi")
	if l := r.line(t, "pi"); l.Phase != "" || l.Error != "" {
		t.Errorf("dismissed: %+v", l)
	}
}

// Updated by hand after a failed update: the failure goes with it.
func TestFailureGoesOnceItIsCurrent(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"pi": "1.11.0"}, nil)
	r.latest = map[string]string{"pi": "1.12.0"}
	r.update = func(string) error { return errors.New("exit status 1") }
	r.u.Lines(context.Background(), false)
	r.u.Start([]string{"pi"})
	r.wait(t, "failed", func() bool { return r.line(t, "pi").Phase == "failed" })
	r.lock(func() { r.version["pi"] = "1.12.0"; r.now = r.now.Add(10 * time.Second) })
	r.u.Lines(context.Background(), true)
	if l := r.line(t, "pi"); l.Phase != "" || l.Error != "" || l.Update || l.Version != "1.12.0" {
		t.Errorf("%+v", l)
	}
}

// The build behind a version's numbers is left out of what people read.
func TestShownVersion(t *testing.T) {
	for v, want := range map[string]string{
		"2.1.332": "2.1.332", "0.0.1797912038-g99059a": "0.0.1797912038", "0.0.1798228844-ge5ef54": "0.0.1798228844",
		"0.21.5+5633.gbe5e9f7": "0.21.5", "1.2.0-beta.3": "1.2.0-beta.3", "": "",
	} {
		if got := shownVersion(v); got != want {
			t.Errorf("shownVersion(%q) = %q, want %q", v, got, want)
		}
	}
}

// The two routes: the list, and an update of the kinds named.
func TestAgentUpdateRoutes(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"claude": "2.1.332", "codex": "0.179.0"}, nil)
	r.latest = map[string]string{"claude": "2.1.358", "codex": "0.180.0"}
	r.update = func(kind string) error {
		r.lock(func() { r.version[kind] = r.latest[kind] })
		return nil
	}
	s := &Service{Runtime: &Runtime{AgentUpdates: r.u}}
	ask := func(method, target, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		h := s.agentVersionsRoute
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
			h = s.agentsUpdateRoute
		}
		if err := h(w, req, []byte(body), false); err != nil {
			t.Fatal(err)
		}
		return w.Code, w.Body.String()
	}
	const versions, update = "/api/herdr/agents/versions", "/api/herdr/agents/update"
	if code, got := ask("GET", versions, ""); code != 200 || !strings.Contains(got, `{"agents":[{"kind":"claude","name":"Claude Code","installed":true,`) || !strings.Contains(got, `"version":"2.1.332","latest":"2.1.358","update":true`) {
		t.Fatal(code, got)
	}
	if code, got := ask("POST", update, `{"kinds":[]}`); code != 400 {
		t.Fatal(code, got)
	}
	if code, got := ask("POST", update, `{"kinds":["claude","codex"]}`); code != 200 || !strings.Contains(got, `"phase":"`) {
		t.Fatal(code, got)
	}
	r.wait(t, "both updated", func() bool {
		_, got := ask("GET", versions, "")
		return !strings.Contains(got, `"update":true`) && strings.Contains(got, `"version":"2.1.358"`) && strings.Contains(got, `"version":"0.180.0"`)
	})
	// A session without them says so.
	w := httptest.NewRecorder()
	if err := (&Service{Runtime: &Runtime{}}).agentVersionsRoute(w, httptest.NewRequest("GET", versions, nil), nil, false); err != nil || w.Code != 400 {
		t.Fatal(err, w.Code, w.Body.String())
	}
}

// Homebrew's formula is a day behind the release: the update runs, the
// version stays, and the button must not come back until there's more.
func TestUpdateThatKeepsTheVersionIsNotOfferedAgain(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"opencode": "2.5.1"}, nil)
	r.latest = map[string]string{"opencode": "2.6.7"}
	r.update = func(string) error { return nil }
	if !r.line(t, "opencode").Update {
		t.Fatal("not offered")
	}
	r.u.Start([]string{"opencode"})
	r.wait(t, "done", func() bool { l := r.line(t, "opencode"); return l.Phase == "" && !l.Update })
	r.lock(func() { r.latest["opencode"] = "2.6.8"; r.now = r.now.Add(2 * time.Hour) })
	if !r.line(t, "opencode").Update {
		t.Error("a newer one is out and isn't offered")
	}
}

func TestUpdateInstallsWhatIsMissing(t *testing.T) {
	setup, _ := newAgentSetup("darwin", [][]string{nil, {"codex"}}, nil)
	r := newUpdatesRig(t, map[string]string{"claude": "2.1.332"}, setup)
	if l := r.line(t, "codex"); l.Installed || !l.Installable || l.Update {
		t.Errorf("codex: %+v", l)
	}
	r.u.Start([]string{"codex", "devin"})
	r.wait(t, "installed", func() bool {
		return slices.ContainsFunc(setup.States(), func(s AgentInstallState) bool { return s.Kind == "codex" && s.Phase == "installed" })
	})
}

func TestLatestVersionPages(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a/b/releases/latest":
			http.Redirect(w, r, "/a/b/releases/tag/v2.6.7", http.StatusFound)
		case "/pkg/latest":
			w.Write([]byte(`{"name":"pkg","version":"1.12.0"}`))
		default:
			t.Errorf("asked for %s", r.URL.Path)
		}
	}))
	defer s.Close()
	if v := latestVersion(context.Background(), s.URL+"/a/b/releases/latest"); v != "2.6.7" {
		t.Errorf("release page: %q", v)
	}
	if v := latestVersion(context.Background(), s.URL+"/pkg/latest"); v != "1.12.0" {
		t.Errorf("npm: %q", v)
	}
}

func TestRunAgentCLIHasNoTerminalAndNoInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "pi")
	os.WriteFile(cli, []byte("#!/bin/sh\nread answer && echo asked; echo \"$TERM $*\"; echo late >&2\n(sleep 30) &\nexit ${CODE:-0}\n"), 0o755)
	run := func(env ...string) (string, error) {
		var mu sync.Mutex
		var b strings.Builder
		err := runAgentCLI(context.Background(), append([]string{"PATH=/usr/bin:/bin"}, env...), cli, []string{"update"}, func(s string) {
			mu.Lock()
			b.WriteString(s)
			mu.Unlock()
		})
		mu.Lock()
		defer mu.Unlock()
		return b.String(), err
	}
	out, err := run()
	if err != nil || out != "dumb update\nlate\n" {
		t.Errorf("%q %v", out, err)
	}
	if _, err := run("CODE=3"); err == nil {
		t.Error("a CLI that failed counts as updated")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	os.WriteFile(cli, []byte("#!/bin/sh\nsleep 30\n"), 0o755)
	began := time.Now()
	if err := runAgentCLI(ctx, []string{"PATH=/usr/bin:/bin"}, cli, nil, func(string) {}); err == nil || time.Since(began) > 10*time.Second {
		t.Errorf("not stopped: %v after %s", err, time.Since(began))
	}
}

func TestLoginEnv(t *testing.T) {
	if got := parseLoginEnv("Welcome!\n" + loginEnvMark + "\nPATH=/a:/b\x00NOTE=two\nlines\x00"); !slices.Equal(got, []string{"PATH=/a:/b", "NOTE=two\nlines"}) {
		t.Errorf("%q", got)
	}
	if parseLoginEnv("command not found") != nil || parseLoginEnv(loginEnvMark+"\n") != nil {
		t.Error("an answer without a PATH")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no login shell")
	}
	home := t.TempDir()
	sh := filepath.Join(home, "myshell")
	os.WriteFile(sh, []byte("#!/bin/sh\necho hello\nPATH=/from/zshrc:$PATH; export PATH\neval \"$2\"\n"), 0o755)
	env := LoginEnv("darwin", home, func() []string { return []string{"SHELL=" + sh, "PATH=/usr/bin:/bin", "KEEP=1"} }, func() string { return "/more" }, time.Minute)(context.Background())
	if p := envValue(env, "PATH"); p != "/from/zshrc:/usr/bin:/bin:/more" {
		t.Errorf("PATH %q", p)
	}
	if envValue(env, "KEEP") != "1" {
		t.Errorf("%q", env)
	}
}

func TestParseCodexDaemonVersion(t *testing.T) {
	if d := parseCodexDaemonVersion(`{"status":"running","appServerVersion":"0.177.4","managedCodexVersion":"0.177.4"}` + "\n"); d == nil || !d.Running || d.Version != "0.177.4" {
		t.Fatalf("running: %+v", d)
	}
	if d := parseCodexDaemonVersion("Error: failed to connect to app-server-control.sock\n"); d == nil || d.Running {
		t.Fatalf("not running: %+v", d)
	}
	if d := parseCodexDaemonVersion(`{"status":"not_running"}`); d == nil || d.Running {
		t.Fatalf("json not running: %+v", d)
	}
	if d := parseCodexDaemonVersion("error: unrecognized subcommand 'daemon'\n"); d != nil {
		t.Fatalf("unsupported CLI: %+v", d)
	}
	if !codexDaemonUnsupported("error: unrecognized subcommand 'daemon'\n") || codexDaemonUnsupported("permission denied\n") {
		t.Fatal("unsupported CLI detection is wrong")
	}
}

func TestCodexDaemonProbeFailureIsNotCached(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonProbeBroken = true
	})
	if d := r.line(t, "codex").Daemon; d == nil || d.Code != codexDaemonProbeCode || !strings.Contains(d.Error, "unexpected transient failure") {
		t.Fatalf("broken probe should be visible without caching: %+v", d)
	}
	if err := r.u.StartCodexDaemon(context.Background(), true); !errors.Is(err, errCodexDaemonProbeFailed) {
		t.Fatalf("broken probe error = %v, want errCodexDaemonProbeFailed", err)
	}
	r.lock(func() { r.daemonProbeBroken = false })
	if d := r.line(t, "codex").Daemon; d == nil || d.Version != "0.158.0" {
		t.Fatalf("probe failure was cached: %+v", d)
	}
}

func TestCodexDaemonUpdateVerificationRequiresVersion(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonBlankAfterUpdate = true
	})
	r.line(t, "codex")
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "verification failure", func() bool {
		r.u.mu.Lock()
		defer r.u.mu.Unlock()
		j := r.u.jobs[codexDaemonKind]
		return j.phase == "failed" && j.code == "verify"
	})
}

func TestCodexDaemonUpdateRecoveryRetriesStoppedDaemon(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonKeepStopped = true
	})
	r.line(t, "codex")
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "stopped after failed update", func() bool {
		r.u.mu.Lock()
		defer r.u.mu.Unlock()
		return r.u.jobs[codexDaemonKind].phase == "failed"
	})
	r.lock(func() { r.daemonKeepStopped = false })
	l := r.line(t, "codex")
	if l.Daemon == nil || l.Daemon.Running || l.Daemon.Phase != "failed" || !l.Daemon.CanRetry {
		t.Fatalf("stopped daemon should be retryable: %+v", l.Daemon)
	}
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("retry stopped daemon: %v", err)
	}
	r.wait(t, "daemon recovered", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Running && d.Version == "0.177.4" && d.Phase == ""
	})
}

func TestCodexDaemonFailureClearsAfterManualRecovery(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonUpdateErr = errors.New("exit status 1")
	})
	r.line(t, "codex")
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "failed update", func() bool {
		r.u.mu.Lock()
		defer r.u.mu.Unlock()
		return r.u.jobs[codexDaemonKind].phase == "failed"
	})
	r.lock(func() {
		r.daemonUpdateErr = nil
		r.daemonVersion = "0.177.4"
	})
	if d := r.line(t, "codex").Daemon; d == nil || d.Phase != "" || d.Outdated {
		t.Fatalf("manually recovered daemon retained failure: %+v", d)
	}
	r.u.mu.Lock()
	_, hasJob := r.u.jobs[codexDaemonKind]
	r.u.mu.Unlock()
	if hasJob {
		t.Fatal("resolved daemon failure remained stored")
	}
	r.lock(func() {
		r.daemonRunning = false
		r.now = r.now.Add(agentDaemonTTL + time.Second)
	})
	if d := r.line(t, "codex").Daemon; d == nil || d.Phase == "failed" || d.CanRetry {
		t.Fatalf("ordinary stop revived the old failure: %+v", d)
	}
}

func TestCodexDaemonUpdateBlocksCodexQueueDuringDaemonUpdate(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	gate := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(gate)
		}
	}()
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonUpdateGate = gate
	})
	r.line(t, "codex")
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "daemon updating", func() bool {
		r.u.mu.Lock()
		defer r.u.mu.Unlock()
		return r.u.jobs[codexDaemonKind].phase == "updating"
	})
	r.u.Start([]string{"codex"})
	r.u.mu.Lock()
	phase := r.u.jobs["codex"].phase
	r.u.mu.Unlock()
	if phase != "" {
		t.Fatalf("codex queued behind daemon update: %q", phase)
	}
	s := &Service{Runtime: &Runtime{AgentUpdates: r.u}}
	w := httptest.NewRecorder()
	body := []byte(`{"kinds":["codex"]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/herdr/agents/update", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if err := s.agentsUpdateRoute(w, req, body, false); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "daemon update is under way") {
		t.Fatalf("agents update route during daemon update = %d %s", w.Code, w.Body.String())
	}
	close(gate)
	released = true
	r.wait(t, "daemon update done", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Version == "0.177.4" && d.Phase == ""
	})
}

func TestCodexDaemonLineAndOutdated(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion, r.daemonSessions = true, true, "0.158.0", 2
	})
	l := r.line(t, "codex")
	if l.Daemon == nil || !l.Daemon.Running || l.Daemon.Version != "0.158.0" || l.Daemon.CliVersion != "0.177.4" || !l.Daemon.Outdated || !l.Daemon.CanUpdate || l.Daemon.Sessions != 2 {
		t.Fatalf("outdated daemon: %+v", l.Daemon)
	}
	r.lock(func() {
		r.daemonVersion = "0.177.4"
		r.now = r.now.Add(agentDaemonTTL + time.Second)
	})
	l = r.line(t, "codex")
	if l.Daemon == nil || l.Daemon.Outdated || l.Daemon.CanUpdate {
		t.Fatalf("current daemon: %+v", l.Daemon)
	}

	// CLI 自己仍低于安全版本时，不能拿 --from-cli 把旧版再钉回 daemon。
	oldCLI := newUpdatesRig(t, map[string]string{"codex": "0.170.0"}, nil)
	oldCLI.lock(func() {
		oldCLI.daemonOn, oldCLI.daemonRunning, oldCLI.daemonVersion = true, true, "0.158.0"
	})
	if d := oldCLI.line(t, "codex").Daemon; d == nil || !d.Outdated || d.CanUpdate {
		t.Fatalf("old CLI daemon: %+v", d)
	}

	// CLI 支持 daemon 管理但当前没运行时，只显示未运行，不当作可更新。
	stopped := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	stopped.lock(func() { stopped.daemonOn = true })
	if d := stopped.line(t, "codex").Daemon; d == nil || d.Running || d.Outdated || d.CanUpdate {
		t.Fatalf("stopped daemon: %+v", d)
	}

	// CLI 自己还有新版时，不能先点 daemon 更新，把 daemon 钉到即将过时的版本。
	cliUpdate := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	cliUpdate.latest = map[string]string{"codex": "0.180.0"}
	cliUpdate.lock(func() {
		cliUpdate.daemonOn, cliUpdate.daemonRunning, cliUpdate.daemonVersion = true, true, "0.158.0"
	})
	l = cliUpdate.line(t, "codex")
	if !l.Update || l.Daemon == nil || !l.Daemon.Outdated || l.Daemon.CanUpdate {
		t.Fatalf("CLI update pending: update=%v daemon=%+v", l.Update, l.Daemon)
	}
}

func TestCodexDaemonPrereleaseUpdate(t *testing.T) {
	if !codexDaemonWithCLI(CodexDaemon{Running: true, Version: "0.180.0-alpha.4"}, "0.180.0-alpha.5.1", false).CanUpdate {
		t.Fatal("older daemon pre-release was not updateable")
	}
	if !codexDaemonWithCLI(CodexDaemon{Running: true, Version: "0.177.4-alpha.1"}, "0.177.4", false).Outdated {
		t.Fatal("pre-release below the minimum was treated as current")
	}
	r := newUpdatesRig(t, map[string]string{"codex": "0.180.0-alpha.5.1"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.180.0-alpha.4"
	})
	if d := r.line(t, "codex").Daemon; d == nil || !d.Outdated || !d.CanUpdate {
		t.Fatalf("alpha daemon was not marked outdated: %+v", d)
	}
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "alpha daemon updated", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Version == "0.180.0-alpha.5.1" && !d.Outdated && d.Phase == ""
	})
	stable := newUpdatesRig(t, map[string]string{"codex": "0.180.0-alpha.5.1"}, nil)
	stable.latest = map[string]string{"codex": "0.180.0"}
	if l := stable.line(t, "codex"); !l.Update {
		t.Fatal("stable Codex update was not offered over a pre-release")
	}
}

func TestCodexDaemonUpdateRunsFromCli(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
	})
	if d := r.line(t, "codex").Daemon; d == nil || !d.Outdated {
		t.Fatalf("before update: %+v", d)
	}
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "daemon updated", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Running && d.Version == "0.177.4" && !d.Outdated && d.Phase == ""
	})
	n := 0
	for _, cmd := range r.daemonCommands() {
		if cmd == "codex app-server daemon update --from-cli --yes" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("daemon update ran %d times: %v", n, r.daemonCommands())
	}
}

func TestCodexDaemonUpdateFailsAndRetries(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
		r.daemonUpdateErr = errors.New("exit status 1")
	})
	r.line(t, "codex")
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("StartCodexDaemon: %v", err)
	}
	r.wait(t, "failed", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Phase == "failed"
	})
	if d := r.line(t, "codex").Daemon; d == nil || d.Code != "permission" || !strings.Contains(d.Error, "permission denied") || !strings.Contains(d.Log, "$ codex app-server daemon update --from-cli --yes") {
		t.Fatalf("failure: %+v", d)
	}
	r.lock(func() { r.daemonUpdateErr = nil })
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("retry: %v", err)
	}
	r.wait(t, "retried", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Phase == "" && d.Version == "0.177.4" && !d.Outdated
	})
}

func TestCodexDaemonUpdateRequiresCliUpdateFirst(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.latest = map[string]string{"codex": "0.180.0"}
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
	})
	gate := make(chan struct{})
	r.update = func(kind string) error {
		<-gate
		r.lock(func() { r.version[kind] = r.latest[kind] })
		return nil
	}
	r.line(t, "codex")
	r.u.Start([]string{"codex"})
	r.wait(t, "cli updating", func() bool { return r.line(t, "codex").Phase == "updating" })
	if err := r.u.StartCodexDaemon(context.Background(), true); !errors.Is(err, errCodexDaemonUpdateCodexFirst) {
		t.Fatalf("daemon update during CLI update = %v, want errCodexDaemonUpdateCodexFirst", err)
	}
	if got := r.daemonUpdateCalls(); got != 0 {
		t.Fatalf("daemon update ran during CLI update: %d", got)
	}
	close(gate)
	r.wait(t, "cli updated", func() bool {
		l := r.line(t, "codex")
		return l.Phase == "" && l.Version == "0.180.0"
	})
	l := r.line(t, "codex")
	if l.Daemon == nil || !l.Daemon.Outdated || !l.Daemon.CanUpdate {
		t.Fatalf("daemon should be update-ready after CLI update: %+v", l.Daemon)
	}
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("daemon update after CLI update: %v", err)
	}
	r.wait(t, "both done", func() bool {
		l := r.line(t, "codex")
		return l.Daemon != nil && l.Daemon.Phase == "" && l.Daemon.Version == "0.180.0" && !l.Daemon.Outdated
	})
}

func TestCodexDaemonUpdateRoute(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion, r.daemonSessions = true, true, "0.158.0", 2
	})
	r.line(t, "codex")
	s := &Service{Runtime: &Runtime{AgentUpdates: r.u}}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/herdr/agents/codex-daemon/update", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if err := s.codexDaemonUpdateRoute(w, req, []byte(body), false); err != nil {
			t.Fatal(err)
		}
		return w
	}
	if w := post(`{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "open Codex sessions") {
		t.Fatalf("busy without force: %d %s", w.Code, w.Body.String())
	}
	if got := r.daemonUpdateCalls(); got != 0 {
		t.Fatalf("daemon updated without confirmation: %d", got)
	}
	if w := post(`{"force":true}`); w.Code != http.StatusOK {
		t.Fatalf("forced: %d %s", w.Code, w.Body.String())
	}
	r.wait(t, "forced update done", func() bool {
		d := r.line(t, "codex").Daemon
		return d != nil && d.Phase == "" && d.Version == "0.177.4" && !d.Outdated
	})
	if got := r.daemonUpdateCalls(); got != 1 {
		t.Fatalf("forced daemon update ran %d times", got)
	}
	if w := post(`{"force":true}`); w.Code != http.StatusOK {
		t.Fatalf("already current: %d %s", w.Code, w.Body.String())
	}
	if got := r.daemonUpdateCalls(); got != 1 {
		t.Fatalf("already current daemon restarted: %d", got)
	}

	idle := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	idle.lock(func() {
		idle.daemonOn, idle.daemonRunning, idle.daemonVersion = true, true, "0.158.0"
	})
	idle.line(t, "codex")
	s = &Service{Runtime: &Runtime{AgentUpdates: idle.u}}
	if w := post(`{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "other Codex clients") {
		t.Fatalf("idle without confirmation: %d %s", w.Code, w.Body.String())
	}
	if got := idle.daemonUpdateCalls(); got != 0 {
		t.Fatalf("idle daemon updated without confirmation: %d", got)
	}
	if w := post(`{"force":true}`); w.Code != http.StatusOK {
		t.Fatalf("idle forced: %d %s", w.Code, w.Body.String())
	}
	idle.wait(t, "idle update done", func() bool {
		d := idle.line(t, "codex").Daemon
		return d != nil && d.Phase == "" && d.Version == "0.177.4" && !d.Outdated
	})

	old := newUpdatesRig(t, map[string]string{"codex": "0.170.0"}, nil)
	old.lock(func() {
		old.daemonOn, old.daemonRunning, old.daemonVersion = true, true, "0.158.0"
	})
	old.line(t, "codex")
	s = &Service{Runtime: &Runtime{AgentUpdates: old.u}}
	if w := post(`{"force":true}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "update Codex") {
		t.Fatalf("old CLI: %d %s", w.Code, w.Body.String())
	}
	if got := old.daemonUpdateCalls(); got != 0 {
		t.Fatalf("old CLI queued daemon update: %d", got)
	}

	w := httptest.NewRecorder()
	if err := (&Service{Runtime: &Runtime{}}).codexDaemonUpdateRoute(w, httptest.NewRequest(http.MethodPost, "/api/herdr/agents/codex-daemon/update", strings.NewReader(`{}`)), []byte(`{}`), false); err != nil || w.Code != 400 {
		t.Fatalf("unsupported: %v %d %s", err, w.Code, w.Body.String())
	}
}

func TestCodexDaemonUpdateRechecksCurrentState(t *testing.T) {
	r := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	r.lock(func() {
		r.daemonOn, r.daemonRunning, r.daemonVersion = true, true, "0.158.0"
	})
	r.line(t, "codex")
	r.lock(func() { r.daemonVersion = "0.177.4" })
	if err := r.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("already current: %v", err)
	}
	if got := r.daemonUpdateCalls(); got != 0 {
		t.Fatalf("stale cache restarted current daemon: %d", got)
	}

	stopped := newUpdatesRig(t, map[string]string{"codex": "0.177.4"}, nil)
	stopped.lock(func() { stopped.daemonOn = true })
	stopped.line(t, "codex")
	if err := stopped.u.StartCodexDaemon(context.Background(), true); err != nil {
		t.Fatalf("stopped daemon: %v", err)
	}
	if got := stopped.daemonUpdateCalls(); got != 0 {
		t.Fatalf("stopped daemon update ran: %d", got)
	}
}

// What this computer really has, for a look by eye:
// ALMA_REAL_AGENTS=1 go test ./internal/herdr -run TestRealAgentVersions -v
func TestRealAgentVersions(t *testing.T) {
	if os.Getenv("ALMA_REAL_AGENTS") == "" {
		t.Skip("reads this computer's own agents")
	}
	home, _ := os.UserHomeDir()
	setup := NewAgentSetup(AgentSetupOptions{GOOS: runtime.GOOS, Arch: runtime.GOARCH})
	u := NewAgentUpdates(AgentUpdatesOptions{
		GOOS: runtime.GOOS, Arch: runtime.GOARCH, Setup: setup,
		Installed: func() []string { return taskAgents },
		Env:       LoginEnv(runtime.GOOS, home, os.Environ, func() string { return "" }, time.Minute),
	})
	began := time.Now()
	for _, l := range u.Lines(context.Background(), false) {
		t.Logf("%-10s %-32s latest %-28s update %v", l.Kind, l.Version, l.Latest, l.Update)
	}
	t.Logf("took %s", time.Since(began).Round(time.Millisecond))
}
