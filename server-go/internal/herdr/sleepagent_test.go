package herdr

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestSleepAgentKeepsTerminalProgram(t *testing.T) {
	calls := []string{}
	before := false
	d := AgentDeps{
		Call: func(method string, params any, timeout time.Duration) (any, error) {
			calls = append(calls, method)
			switch method {
			case "pane.get":
				return obj("pane", obj("pane_id", "hc:t1", "agent", "claude", "agent_session", obj("agent", "claude", "value", "s1"))), nil
			case "pane.process_info":
				return obj("process_info", obj("terminal_has_shell", false, "foreground_process_group_id", 42.0)), nil
			}
			t.Fatalf("unexpected call %s", method)
			return nil, nil
		},
	}
	_, err := SleepAgent(d, "hc:t1", func(PaneLaunch, *jsonx.Object) { before = true })
	if e, ok := err.(*RPCError); !ok || e.Code != "busy" || before || len(calls) != 2 {
		t.Fatalf("error=%v before=%v calls=%v", err, before, calls)
	}
}

func TestSleepAgentRejectsHCShellCommand(t *testing.T) {
	hc := &ccall2HC{
		terminals: []any{obj("address", "t1", "pid", 10.0, "argv", []any{"/bin/bash", "-lc", "claude"}, "foreground", obj("name", "claude", "pid", 20.0, "argv", []any{"claude"}))},
		gets:      map[string]int{},
	}
	src := NewCoreSource(hc, CoreSourceOptions{Home: t.TempDir()})
	before := false
	d := AgentDeps{Call: func(method string, params any, timeout time.Duration) (any, error) {
		if method == "pane.get" {
			return obj("pane", obj("pane_id", "hc:t1", "agent", "claude", "agent_session", obj("agent", "claude", "value", "s1"))), nil
		}
		return src.Call(method, objOf(params), timeout)
	}}
	_, err := SleepAgent(d, "hc:t1", func(PaneLaunch, *jsonx.Object) { before = true })
	if e, ok := err.(*RPCError); !ok || e.Code != "busy" || before {
		t.Fatalf("error=%v before=%v", err, before)
	}
	if len(hc.calls) != 1 || asList(hc.calls[0])[0] != "get" {
		t.Fatalf("expected only terminal.get, got %v", hc.calls)
	}
}

// TestSleepPaneGolden: putting a chat to sleep (index.ts sleepPane,
// backgroundOf; restart.ts sleepAgent, launchOf, quit) and its Go port make
// the same calls, waits, kills and kicks, and keep the same sleeping chats,
// for every case in testdata/sleeppane-cases.json
// (sleeppane.golden.test.ts writes the golden).
func TestSleepPaneGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths; backgroundOf lists no processes on Windows")
	}
	raw, err := os.ReadFile("testdata/sleeppane-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/sleeppane-golden.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSuffix(string(goldenRaw), "\n"), "\n")
	if len(golden) != len(cases) {
		t.Fatalf("golden has %d lines, cases %d", len(golden), len(cases))
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, cv := range cases {
		c := objOf(cv)
		dir := filepath.Join(root, "c"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := obj("name", c.Val("name"), "out", runSleepPaneCase(t, c, dir))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

func runSleepPaneCase(t *testing.T, c *jsonx.Object, dir string) any {
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	t.Setenv("ALMA_WORKTREES_DIR", filepath.Join(dir, "worktrees"))
	shared := filepath.Join(dir, "shared")
	dataDir := filepath.Join(dir, "data")
	for _, d := range []string{home, shared, dataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if s, ok := c.Val("sleeping").(string); ok {
		if err := os.WriteFile(filepath.Join(shared, "sleeping.json"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	clock := 1_000_000_000_000.0
	now := func() float64 { return clock }
	logs := []any{}
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	asleep := NewHerdrSleep(filepath.Join(shared, "sleeping.json"), []string{filepath.Join(dataDir, "sleeping.json")})
	asleep.Now = now

	calls, sleeps := []any{}, []any{}
	old := crAnswerer(c.Val("old"))
	snaps := asList(c.Val("snaps"))
	if len(snaps) == 0 {
		snaps = []any{obj("workspaces", []any{}, "panes", []any{})}
	}
	at, kicks := 0, 0
	r := NewCallRouter(dataDir,
		func(method string, params any, timeout time.Duration) (any, error) {
			calls = append(calls, []any{"old", method, params, float64(timeout.Milliseconds())})
			return old(method)
		},
		nil,
		func() (bool, bool) { return true, false },
		func() *jsonx.Object { return objOf(snaps[at]) },
		func() {},
	)
	r.Logf = logf
	lastUsed := jsonx.NewObject()
	agy := objOf(c.Val("agy"))
	s := &SleepCalls{
		Router: r,
		Asleep: asleep,
		Kick: func() {
			kicks++
			at = min(at+1, len(snaps)-1)
		},
		LastUsed: func(id string, when float64) { lastUsed.Set(id, when) },
		Now:      now,
		RandHex:  func() string { return "8" },
		Pause:    func(ms int) { sleeps = append(sleeps, float64(ms)) },
		Logf:     logf,
		Kill:     func(pid float64, sig string) { calls = append(calls, []any{"kill", pid, sig}) },
		Ps: func() string {
			calls = append(calls, []any{"exec", "ps", []any{"-axo", "pid=,ppid=,etime=,command="}})
			out, _ := c.Val("ps").(string) // {$throw}: ps failed
			return out
		},
		SessionOf: func(id string) string {
			v, _ := routeField(agy, id).(string)
			return v
		},
	}

	steps := []any{}
	for _, st := range asList(c.Val("steps")) {
		if n, ok := ccGet(st, "now").(float64); ok {
			clock = n
			continue
		}
		calls, sleeps = []any{}, []any{}
		step := jsonx.NewObject()
		var err error
		switch {
		case ccGet(st, "sleep") != nil:
			if err = s.SleepPane(ccStr(ccGet(st, "sleep"))); err == nil {
				step.Set("slept", ccGet(st, "sleep"))
			}
		case ccGet(st, "launchOf") != nil:
			a := asList(ccGet(st, "launchOf"))
			flags, cwd := LaunchOf(s.agentDeps(), ccStr(a[0]), ccStr(a[1]))
			var dir any
			if cwd != "" {
				dir = cwd
			}
			step.Set("r", obj("flags", strs(flags), "cwd", dir))
		case ccGet(st, "wake") != nil:
			if err = s.WakePane(ccStr(ccGet(st, "wake"))); err == nil {
				step.Set("woke", ccGet(st, "wake"))
			}
		case jsonx.Truthy(ccGet(st, "list")):
		default:
			t.Fatalf("unknown step %s", jsonx.MarshalString(st))
		}
		if err != nil {
			step = crFailure(err)
		}
		step.Set("calls", calls)
		step.Set("sleeps", sleeps)
		step.Set("kicks", float64(kicks))
		step.Set("lastUsed", lastUsed)
		list := []any{}
		for _, e := range asleep.List() {
			list = append(list, e)
		}
		step.Set("sleeping", list)
		// as it was at this step, not as later steps change it
		frozen, perr := jsonx.Parse([]byte(jsonx.MarshalString(step)))
		if perr != nil {
			t.Fatal(perr)
		}
		steps = append(steps, frozen)
	}
	return obj("steps", steps, "logs", logs, "shared", slFilesOf(t, shared))
}

// TestSleepPaneMirrorsNode: the lines of index.ts and restart.ts this port
// follows are still there (a change to them is a change to port).
func TestSleepPaneMirrorsNode(t *testing.T) {
	for name, wants := range map[string][]string{
		"index.ts": {
			"if (this.sleep.has(paneId) || this.waking.has(paneId)) return;",
			"if (this.remoteAddress(paneId)) throw new HerdrRpcError('unsupported', 'chats on another computer stay awake');",
			"if (shown.agent_status === 'working' || shown.agent_status === 'blocked') throw new HerdrRpcError('busy', 'the chat is in use');",
			"?.source === 'alma:held') throw new HerdrRpcError('busy', \"herdr has the agent's session wrong\");",
			"if (left.length) throw new HerdrRpcError('busy', `the agent still runs ${left.map(p => p.command.slice(0, 60)).join('; ')}`);",
			"terminal_title: shown.terminal_title_stripped || null,",
			"if (waited >= 8_000) throw new HerdrRpcError('quit_timeout', \"the agent didn't quit\");",
			"console.log(`[herdr] ${paneId} is asleep`);",
			"const info = (await this.callDirect('pane.process_info', { pane_id: paneId }, 3_000).catch(() => null)) as {",
			".map(p => Number(p.pid)).filter(pid => Number.isInteger(pid) && pid > 0);",
			"execFile('ps', ['-axo', 'pid=,ppid=,etime=,command='], { maxBuffer: 16 * 1024 * 1024, timeout: 5_000 }, (err, stdout) =>",
			"return backgroundWork(parsePs(out), fg);",
			"sessionOf: id => this.agySessionOf(id),",
		},
		"restart.ts": {
			"const agent = pane.agent === 'omp' ? 'omp' : (pane.agent_session?.agent ?? pane.agent ?? undefined);",
			"return (agent === 'agy' ? deps.sessionOf?.(pane.pane_id, agent) : undefined) ?? pane.agent_session?.value;",
			"if (!pane.agent || !isResumable(agent)) throw new HerdrRpcError('unsupported_agent', `${agent ?? 'this agent'} can't be opened again later`);",
			"const launch: PaneLaunch = { agent, session, flags: keptFlags(agent, leader?.argv ?? []), cwd: leader?.cwd || pane.foreground_cwd || null };",
			"before?.({ ...launch, agent_session: { ...(agent === 'agy' ? { agent: 'agy', kind: 'id' } : pane.agent_session), value: session } });",
			"if (group && group !== proc?.shell_pid) await quit(deps, paneId, group, proc?.shell_pid);",
			"return !!p && (p.foreground_process_group_id === (p.shell_pid ?? shell) || p.foreground_process_group_id !== group);",
			"return { flags: keptFlags(agent, leader?.argv ?? []), cwd: leader?.cwd || null };",
			"deps.kill(-group, s);",
		},
	} {
		src := readNodeSource(t, name)
		for _, want := range wants {
			if !strings.Contains(src, want) {
				t.Errorf("%s no longer has %q", name, want)
			}
		}
	}
}
