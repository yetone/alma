package acpsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// acp-session-lifecycle.test.ts, against a fake agent and a fake clock.

type mgrAgent struct {
	pid     int
	mu      sync.Mutex
	cancels []string
	closed  bool
}

func (a *mgrAgent) Pid() int { return a.pid }
func (a *mgrAgent) SessionCancel(id string) {
	a.mu.Lock()
	a.cancels = append(a.cancels, id)
	a.mu.Unlock()
}
func (a *mgrAgent) Close() { a.mu.Lock(); a.closed = true; a.mu.Unlock() }

type mgrRig struct {
	t        *testing.T
	m        *Manager
	mu       sync.Mutex
	now      time.Time
	spawns   []SpawnRequest
	agents   []*mgrAgent
	disposed []string // key, "!" suffix when immediate
	writes   map[string][]TurnState
	removed  []string
	table    []ProcessInfo
	killed   []TurnCommandPlan
	pending  []string
	ctxTurn  [2]string
}

func newRig(t *testing.T) *mgrRig {
	r := &mgrRig{t: t, now: time.Unix(1_700_000_000, 0), writes: map[string][]TurnState{}}
	r.m = NewManager(ManagerDeps{
		Host: fakeHost(t, nil),
		Now:  func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now },
		Spawn: func(req SpawnRequest) (Agent, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.spawns = append(r.spawns, req)
			a := &mgrAgent{pid: 200}
			r.agents = append(r.agents, a)
			return a, nil
		},
		Dispose: func(s *Session, imm bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			k := s.Key
			if imm {
				k += "!"
			}
			r.disposed = append(r.disposed, k)
		},
		ClaudeExecutableEnv: func(string, []string, map[string]*string) map[string]string { return nil },
		ListProcesses:       func() []ProcessInfo { r.mu.Lock(); defer r.mu.Unlock(); return r.table },
		KillTurnCommands: func(p TurnCommandPlan) int {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.killed = append(r.killed, p)
			return len(p.Pids)
		},
		WriteTurnState: func(f string, st TurnState) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.writes[f] = append(r.writes[f], st)
		},
		RemoveTurnFile: func(f string) { r.mu.Lock(); defer r.mu.Unlock(); r.removed = append(r.removed, f) },
		TurnDir:        filepath.Join(t.TempDir(), "alma-acp-turns"),
		APIPort:        "23001",
		OwnPid:         alma,
		TurnContext: func(context.Context) (string, string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.ctxTurn[0], r.ctxTurn[1]
		},
		CancelGrace:       50 * time.Millisecond,
		OnPendingCleanup:  func(tid string) { r.pending = append(r.pending, tid) },
		Log:               func(string, ...any) {},
		DisableAutoReaper: true,
	})
	return r
}

func (r *mgrRig) advance(d time.Duration) { r.mu.Lock(); r.now = r.now.Add(d); r.mu.Unlock() }
func (r *mgrRig) disposedKeys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.disposed...)
}

func (r *mgrRig) session(tid string, cfg ...SessionConfig) *Session {
	r.t.Helper()
	c := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	if len(cfg) > 0 {
		c = cfg[0]
	}
	s, err := r.m.GetOrCreate(tid, "p", c)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestManagerTTLReap(t *testing.T) {
	r := newRig(t)
	r.session("t1")
	r.advance(AcpIdleTTL - time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("early: %v", got)
	}
	r.advance(time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t1:p"}) || r.m.Has("t1", "p") {
		t.Fatalf("reap: %v", got)
	}
	if len(r.removed) != 1 || !reflect.DeepEqual(r.disposedKeys(), []string{"t1:p"}) {
		t.Fatalf("%v %v", r.removed, r.disposed)
	}
}

func TestManagerNeverReapsInFlight(t *testing.T) {
	r := newRig(t)
	s := r.session("t1")
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		r.m.Prompt(context.Background(), s, "sid", func() (any, error) { close(started); <-release; return nil, nil })
		close(done)
	}()
	<-started
	r.advance(AcpIdleTTL * 3)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("reaped mid-prompt: %v", got)
	}
	close(release)
	<-done
	// The settle restarted the clock: still alive right after.
	if !r.m.Has("t1", "p") {
		t.Fatal("reaped on settle")
	}
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 1 {
		t.Fatalf("after: %v", got)
	}
}

func TestManagerReuseTouches(t *testing.T) {
	r := newRig(t)
	a := r.session("t1")
	r.advance(AcpIdleTTL - time.Minute)
	if b := r.session("t1"); b != a || len(r.spawns) != 1 {
		t.Fatal("not reused")
	}
	r.advance(2 * time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("reuse did not restart the clock: %v", got)
	}
}

func TestManagerIdleCap(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		r.session(id)
		r.advance(time.Minute)
	}
	r.advance(2 * time.Minute)
	got := r.m.ReapIdle(r.m.d.Now())
	if !reflect.DeepEqual(got, []string{"a:p", "b:p"}) {
		t.Fatalf("cap: %v", got)
	}
	var alive []bool
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		alive = append(alive, r.m.Has(id, "p"))
	}
	if !reflect.DeepEqual(alive, []bool{false, false, true, true, true, true}) {
		t.Fatal(alive)
	}
}

func TestManagerCapSparesFresh(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		r.session(id)
	}
	r.advance(time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("took a just-created agent: %v", got)
	}
}

func TestManagerCancel(t *testing.T) {
	r := newRig(t)
	s := r.session("t1")
	a := r.agents[0]
	// Honoured: the prompt ends on cancel; the session stays.
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	started := make(chan struct{})
	go func() {
		<-started
		cancel()
		time.Sleep(5 * time.Millisecond)
		close(stop)
	}()
	r.m.Prompt(ctx, s, "sid", func() (any, error) { close(started); <-stop; return nil, errors.New("cancelled") })
	time.Sleep(100 * time.Millisecond)
	if !reflect.DeepEqual(a.cancels, []string{"sid"}) || !r.m.Has("t1", "p") || len(r.disposedKeys()) != 0 {
		t.Fatalf("honoured: %v %v", a.cancels, r.disposed)
	}
	// Ignored: the agent keeps the prompt open past the grace → disposed.
	ctx2, cancel2 := context.WithCancel(context.Background())
	hang := make(chan struct{})
	started2 := make(chan struct{})
	go func() { <-started2; cancel2() }()
	go r.m.Prompt(ctx2, s, "sid", func() (any, error) { close(started2); <-hang; return nil, nil })
	deadline := time.Now().Add(2 * time.Second)
	for r.m.Has("t1", "p") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	close(hang)
	if r.m.Has("t1", "p") || !reflect.DeepEqual(r.disposedKeys(), []string{"t1:p"}) {
		t.Fatalf("ignored: %v", r.disposed)
	}
}

func TestManagerQuitAndCleanups(t *testing.T) {
	r := newRig(t)
	r.session("t1")
	r.m.GetOrCreate("t1", "q", SessionConfig{Command: "x", Cwd: "/w"})
	r.m.GetOrCreate("t1", "z", SessionConfig{Command: "x", Cwd: "/w"})
	r.session("t2")
	if n := r.m.CleanupOtherProviders("t1", "p"); n != 2 || !r.m.Has("t1", "p") || r.m.Has("t1", "q") {
		t.Fatal(n)
	}
	r.m.CleanupThread("t1")
	if r.m.Has("t1", "p") || !reflect.DeepEqual(r.pending, []string{"t1"}) {
		t.Fatal("thread cleanup")
	}
	r.m.CleanupAll()
	if got := r.disposedKeys(); !reflect.DeepEqual(got, []string{"t1:q", "t1:z", "t1:p", "t2:p!"}) {
		t.Fatalf("%v", got)
	}
	if len(r.m.Info()) != 0 {
		t.Fatal("left")
	}
}

func TestManagerRecreateOnCwdOrEnv(t *testing.T) {
	r := newRig(t)
	a := r.session("t1")
	b := r.session("t1", SessionConfig{Command: "codex-acp", Cwd: "/other"})
	if a == b || !reflect.DeepEqual(r.disposedKeys(), []string{"t1:p"}) || len(r.spawns) != 2 {
		t.Fatal("cwd change")
	}
	k := "sk"
	c := r.session("t1", SessionConfig{Command: "codex-acp", Cwd: "/other", APIProviderEnv: map[string]*string{"ANTHROPIC_API_KEY": &k}})
	if c == b || len(r.spawns) != 3 {
		t.Fatal("env change")
	}
	k2 := "sk"
	if d := r.session("t1", SessionConfig{Command: "codex-acp", Cwd: "/other", APIProviderEnv: map[string]*string{"ANTHROPIC_API_KEY": &k2}}); d != c {
		t.Fatal("equal env recreated")
	}
}

func TestManagerSpawnEnvAndTurnFile(t *testing.T) {
	r := newRig(t)
	s := r.session("t1")
	env := r.spawns[0].Env
	if env["ALMA_THREAD_ID"] != "t1" || !strings.Contains(env[TurnFileEnv], "alma-acp-turns") || !strings.HasSuffix(env[TurnFileEnv], ".json") || env[TurnFileEnv] != s.TurnFile {
		t.Fatalf("env: %v", env)
	}
	if env["ALMA_API_URL"] != "http://localhost:23001" {
		t.Fatal(env["ALMA_API_URL"])
	}
	if w := r.writes[s.TurnFile]; len(w) != 1 || w[0] != (TurnState{ThreadID: "t1"}) {
		t.Fatalf("first write: %v", w)
	}
	// A subagent's session runs its commands under the parent thread.
	sub, _ := r.m.GetOrCreate("sub-1", "p", SessionConfig{Command: "codex-acp", Cwd: "/w", RequestThreadID: "parent"})
	if r.spawns[1].Env["ALMA_THREAD_ID"] != "parent" || sub.AlmaThreadID != "parent" {
		t.Fatal(r.spawns[1].Env)
	}
	if sub.TurnFile == s.TurnFile {
		t.Fatal("two threads share a turn file")
	}
	// Each prompt writes its message; the end clears it.
	r.ctxTurn = [2]string{"t1", "m-1"}
	r.m.Prompt(context.Background(), s, "sid", func() (any, error) { return nil, nil })
	want := []TurnState{{ThreadID: "t1"}, {ThreadID: "t1", MessageID: "m-1"}, {ThreadID: "t1"}}
	if got := r.writes[s.TurnFile]; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	r.m.CleanupForProvider("t1", "p")
	if len(r.removed) != 1 || r.removed[0] != s.TurnFile {
		t.Fatalf("removed %v", r.removed)
	}
}

func TestManagerStopKillsTurnCommands(t *testing.T) {
	r := newRig(t)
	r.table = before
	s := r.session("t1")
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	r.m.Prompt(ctx, s, "sid", func() (any, error) {
		// The baseline read runs in the background; let it land.
		time.Sleep(20 * time.Millisecond)
		r.mu.Lock()
		r.table = during
		r.mu.Unlock()
		go func() { cancel(); time.Sleep(20 * time.Millisecond); close(stop) }()
		<-stop
		return nil, nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		n := len(r.killed)
		r.mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.killed) != 1 || !reflect.DeepEqual(sorted(r.killed[0].Pids), []int{300, 301, 302}) || !reflect.DeepEqual(r.killed[0].Groups, []int{300}) {
		t.Fatalf("%+v", r.killed)
	}
}

func TestManagerStopWithoutBaselineKillsNothing(t *testing.T) {
	r := newRig(t)
	s := r.session("t1") // empty ps table: no baseline
	if n := r.m.killTurnCommands(s); n != 0 || len(r.killed) != 0 {
		t.Fatal(n)
	}
}

func TestManagerCommandsAndModels(t *testing.T) {
	r := newRig(t)
	s, _ := r.m.GetOrCreate("t1", "p", SessionConfig{Command: "x", Cwd: "/w", LinkedProviderID: "lp", TargetModelID: "m", PassthroughModelIDs: []string{"a", "b"}})
	var got [][]AvailableCommand
	unsub := r.m.SubscribeCommands("t1", "p", func(c []AvailableCommand) { got = append(got, c) })
	r.m.SetAvailableCommands(s, []AvailableCommand{{Name: "init"}})
	unsub()
	r.m.SetAvailableCommands(s, []AvailableCommand{{Name: "x"}})
	if len(got) != 1 || r.m.AvailableCommands("t1", "p")[0].Name != "x" || len(r.m.AvailableCommands("no", "p")) != 0 {
		t.Fatal(got)
	}
	r.m.SetSessionModel("t1", "p", "opus")
	if s.CurrentModelID() != "opus" || r.m.TargetModelForLinkedProvider("lp") != "m" || !reflect.DeepEqual(r.m.PassthroughModelsForLinkedProvider("lp"), []string{"a", "b"}) {
		t.Fatal("models")
	}
	b, _ := json.Marshal(r.m.Info())
	if !strings.Contains(string(b), `"threadId":"t1"`) {
		t.Fatal(string(b))
	}
}

func TestManagerReapDefersWhileBackgroundProcessesAlive(t *testing.T) {
	r := newRig(t)
	r.table = before
	s := r.session("t1")

	// Prompt 1 starts and leaves a background process running after normal end_turn.
	r.m.Prompt(context.Background(), s, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond) // let sessionBaseline settle
		r.mu.Lock()
		r.table = during // adds sandbox-exec(300) -> zsh(301) -> sleep(302)
		r.mu.Unlock()
		return nil, nil
	})

	// Past AcpIdleTTL: idle reap must defer while the turn-spawned job is alive.
	r.advance(AcpIdleTTL + time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 || !r.m.Has("t1", "p") {
		t.Fatalf("reaped session with active background job: %v", got)
	}

	// Second turn runs and finishes; original background job from turn 1 is still alive.
	r.m.Prompt(context.Background(), s, "sid", func() (any, error) { return nil, nil })
	r.advance(AcpIdleTTL + time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 || !r.m.Has("t1", "p") {
		t.Fatalf("reaped session across turns while turn-1 bg job still alive: %v", got)
	}

	// Once the background job exits, the next reap reclaims the idle agent.
	r.mu.Lock()
	r.table = before
	r.mu.Unlock()
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t1:p"}) || r.m.Has("t1", "p") {
		t.Fatalf("did not reap after bg job exited: %v", got)
	}
}

func TestManagerReapIdleCapSparesBackgroundSession(t *testing.T) {
	r := newRig(t)
	r.table = before
	// Give each spawned agent a distinct pid so their trees do not collide.
	nextPid := 200
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.spawns = append(r.spawns, req)
		a := &mgrAgent{pid: nextPid}
		nextPid += 100
		r.agents = append(r.agents, a)
		return a, nil
	}
	baseTable := []ProcessInfo{
		pi(alma, 1, "Alma"),
		pi(200, alma, "codex-acp"),
		pi(201, 200, "codex", 201),
		pi(300, alma, "codex-acp"),
		pi(400, alma, "codex-acp"),
		pi(500, alma, "codex-acp"),
		pi(600, alma, "codex-acp"),
		pi(700, alma, "codex-acp"),
	}
	r.table = baseTable
	sA := r.session("a")
	r.m.Prompt(context.Background(), sA, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond)
		r.mu.Lock()
		r.table = append(slices.Clone(baseTable), pi(250, 201, "/bin/zsh", 250), pi(251, 250, "python3", 250))
		r.mu.Unlock()
		return nil, nil
	})
	r.advance(time.Minute)
	for _, id := range []string{"b", "c", "d", "e", "f"} {
		r.session(id)
		r.advance(time.Minute)
	}
	r.advance(2 * time.Minute)
	// a has a background job; b..f are 5 truly idle sessions (> cap 4), so only b is reaped.
	got := r.m.ReapIdle(r.m.d.Now())
	if !reflect.DeepEqual(got, []string{"b:p"}) {
		t.Fatalf("expected only b:p reaped over cap, got %v", got)
	}
	if !r.m.Has("a", "p") {
		t.Fatal("background session a was evicted by idle cap")
	}
	// Explicit thread cleanup still disposes immediately even with background jobs alive.
	r.m.CleanupThread("a")
	if r.m.Has("a", "p") {
		t.Fatal("CleanupThread must still dispose immediately")
	}
}

func TestManagerReapWindowsDefersAndFormatsLogs(t *testing.T) {
	r := newRig(t)
	r.m.d.Host.GOOS = "windows"
	var logs []string
	r.m.d.Log = func(format string, a ...any) {
		r.mu.Lock()
		logs = append(logs, fmt.Sprintf(format, a...))
		r.mu.Unlock()
	}
	winBase := []ProcessInfo{
		{Pid: 100, Ppid: 1, Comm: "Alma.exe"},
		{Pid: 200, Ppid: 100, Comm: "codex-acp.exe"},
		{Pid: 201, Ppid: 200, Comm: "codex.exe"},
	}
	r.table = winBase
	s := r.session("win-bg")
	r.m.Prompt(context.Background(), s, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond)
		r.mu.Lock()
		r.table = append(slices.Clone(winBase),
			ProcessInfo{Pid: 210, Ppid: 201, Comm: "conhost.exe"},
			ProcessInfo{Pid: 211, Ppid: 201, Comm: `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`},
			ProcessInfo{Pid: 212, Ppid: 201, Comm: `C:\Python311\python.exe`},
			ProcessInfo{Pid: 213, Ppid: 201, Comm: `C:\cargo\cargo.exe`},
			ProcessInfo{Pid: 214, Ppid: 201, Comm: `C:\tools\watch.exe`},
		)
		r.mu.Unlock()
		return nil, nil
	})
	// Not yet eligible for reap -> no defer log.
	r.mu.Lock()
	logs = nil
	r.mu.Unlock()
	r.advance(AcpIdleTTL - time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("unexpected early reap: %v", got)
	}
	if len(logs) != 0 {
		t.Fatalf("unexpected defer log before eligible: %v", logs)
	}
	// Past TTL -> deferred with cross-platform base names and "+1 more" cap.
	r.advance(2 * time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 || !r.m.Has("win-bg", "p") {
		t.Fatalf("windows session reaped with bg processes alive: %v", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "4 background process(es) still running (211 powershell.exe, 212 python.exe, 213 cargo.exe, +1 more)") {
		t.Fatalf("unexpected defer log: %v", logs)
	}
	// Stop on Windows must not try to signal POSIX process groups.
	if killed := r.m.killTurnCommands(s); killed != 0 {
		t.Fatalf("windows killTurnCommands expected 0, got %d", killed)
	}
	// Once only conhost.exe remains, session is reaped.
	r.mu.Lock()
	r.table = append(slices.Clone(winBase), ProcessInfo{Pid: 210, Ppid: 201, Comm: "conhost.exe"})
	r.mu.Unlock()
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"win-bg:p"}) || r.m.Has("win-bg", "p") {
		t.Fatalf("did not reap once only conhost remained: %v", got)
	}
}

func TestManagerReapHelperAndMCPOnlyBoundedCronAndHelperDescendants(t *testing.T) {
	r := newRig(t)
	nextPid := 200
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.spawns = append(r.spawns, req)
		a := &mgrAgent{pid: nextPid}
		nextPid += 100
		r.agents = append(r.agents, a)
		return a, nil
	}
	cmdLines := map[int]string{}
	r.m.d.ListProcessCmdLines = func(pids []int) map[int]string {
		r.mu.Lock()
		defer r.mu.Unlock()
		out := map[int]string{}
		for _, pid := range pids {
			if cl := cmdLines[pid]; cl != "" {
				out[pid] = cl
			}
		}
		return out
	}

	mcpCfg := ConvertMCPServers([]MCPServer{
		{Name: "wigolo", Enabled: true, Config: map[string]any{"command": "/opt/homebrew/bin/npx", "args": []any{"-y", "wigolo"}}},
		{Name: "pytool", Enabled: true, Config: map[string]any{"command": "/Users/me/.venv/bin/python", "args": []any{"/Users/me/mcp/tool.py", "--stdio"}}},
	})
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w", MCPServers: mcpCfg}

	// 1) Helper + idle MCP only session is reclaimed on TTL.
	r.table = []ProcessInfo{pi(alma, 1, "Alma"), pi(200, alma, "codex-acp"), pi(201, 200, "codex", 201)}
	sTTL := r.session("ttl-helper", cfg)
	r.m.Prompt(context.Background(), sTTL, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond)
		r.mu.Lock()
		r.table = append(r.table,
			pi(210, 201, "codex-code-mode-host", 210),
			pi(211, 201, "npm exec wigolo", 211),
			pi(212, 211, "sh", 211),
			pi(213, 212, "node", 211),
			pi(214, 201, "python", 214),
		)
		cmdLines[211] = "npm exec wigolo"
		cmdLines[212] = "sh -c wigolo"
		cmdLines[213] = "/opt/homebrew/bin/node /Users/me/.npm/_npx/1/node_modules/.bin/wigolo"
		cmdLines[214] = "/Users/me/.venv/bin/python /Users/me/mcp/tool.py --stdio"
		r.mu.Unlock()
		return nil, nil
	})
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"ttl-helper:p"}) || r.m.Has("ttl-helper", "p") {
		t.Fatalf("helper/MCP-only session should reap at TTL, got %v", got)
	}

	// 2) Active turn + helper-descendant user job survive while 12 one-minute cron runs remain bounded.
	r.mu.Lock()
	r.table = []ProcessInfo{pi(alma, 1, "Alma")}
	cmdLines = map[int]string{}
	r.mu.Unlock()
	addTree := func(rootPid int) {
		r.mu.Lock()
		r.table = append(r.table, pi(rootPid, alma, "codex-acp"), pi(rootPid+1, rootPid, "codex", rootPid+1))
		r.mu.Unlock()
	}
	addHelpers := func(rootPid int) {
		r.mu.Lock()
		r.table = append(r.table,
			pi(rootPid+10, rootPid+1, "codex-code-mode-host", rootPid+10),
			pi(rootPid+11, rootPid+1, "npm exec wigolo", rootPid+11),
			pi(rootPid+12, rootPid+1, "python", rootPid+12),
		)
		cmdLines[rootPid+11] = "npm exec wigolo"
		cmdLines[rootPid+12] = "/Users/me/.venv/bin/python /Users/me/mcp/tool.py --stdio"
		r.mu.Unlock()
	}

	// Active turn (pid 300).
	addTree(300)
	sActive := r.session("active-turn", cfg)
	activeStarted := make(chan struct{})
	activeRelease := make(chan struct{})
	activeDone := make(chan struct{})
	go func() {
		r.m.Prompt(context.Background(), sActive, "sid", func() (any, error) {
			time.Sleep(15 * time.Millisecond)
			addHelpers(300)
			close(activeStarted)
			<-activeRelease
			return nil, nil
		})
		close(activeDone)
	}()
	<-activeStarted

	// Helper-descendant user job (pid 400).
	addTree(400)
	sChild := r.session("helper-child-job", cfg)
	r.m.Prompt(context.Background(), sChild, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond)
		addHelpers(400)
		r.mu.Lock()
		r.table = append(r.table, pi(420, 410, "python3", 410))
		cmdLines[420] = "python3 /Users/me/work/monitor.py"
		r.mu.Unlock()
		return nil, nil
	})

	maxLive := 0
	for i := 0; i < 12; i++ {
		pid := 500 + i*100
		addTree(pid)
		s := r.session(fmt.Sprintf("cron-%d", i), cfg)
		r.m.Prompt(context.Background(), s, "sid", func() (any, error) {
			time.Sleep(10 * time.Millisecond)
			addHelpers(pid)
			return nil, nil
		})
		r.advance(time.Minute)
		r.m.ReapIdle(r.m.d.Now())
		if n := len(r.m.Info()); n > maxLive {
			maxLive = n
		}
	}
	if maxLive > 2+AcpMaxIdleSessions+2 {
		t.Fatalf("repeated isolated runs exceeded bound: maxLive=%d", maxLive)
	}
	if !r.m.Has("active-turn", "p") || !r.m.Has("helper-child-job", "p") {
		t.Fatal("active turn or helper-descendant job was reaped")
	}

	r.advance(AcpMinIdleForCap)
	r.m.ReapIdle(r.m.d.Now())
	cronAlive := 0
	for _, info := range r.m.Info() {
		if strings.HasPrefix(info.ThreadID, "cron-") {
			cronAlive++
		}
	}
	if cronAlive > AcpMaxIdleSessions {
		t.Fatalf("cron sessions over cap: %d > %d", cronAlive, AcpMaxIdleSessions)
	}

	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	var remaining []string
	for _, info := range r.m.Info() {
		remaining = append(remaining, info.ThreadID)
	}
	slices.Sort(remaining)
	if !reflect.DeepEqual(remaining, []string{"active-turn", "helper-child-job"}) {
		t.Fatalf("after TTL expected only active-turn and helper-child-job, got %v", remaining)
	}
	close(activeRelease)
	<-activeDone
}

func TestManagerPersistentDeferralDiagnostic(t *testing.T) {
	r := newRig(t)
	nextPid := 200
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		a := &mgrAgent{pid: nextPid}
		nextPid += 100
		r.agents = append(r.agents, a)
		return a, nil
	}
	var logs []string
	r.m.d.Log = func(format string, a ...any) {
		r.mu.Lock()
		logs = append(logs, fmt.Sprintf(format, a...))
		r.mu.Unlock()
	}
	baseTable := []ProcessInfo{
		pi(alma, 1, "Alma"),
		pi(200, alma, "codex-acp"),
		pi(201, 200, "codex", 201),
		pi(300, alma, "codex-acp"),
		pi(301, 300, "codex", 301),
	}
	r.table = baseTable
	s1 := r.session("stuck-1")
	s2 := r.session("stuck-2")
	r.m.Prompt(context.Background(), s1, "sid", func() (any, error) { time.Sleep(10 * time.Millisecond); return nil, nil })
	r.m.Prompt(context.Background(), s2, "sid", func() (any, error) { time.Sleep(10 * time.Millisecond); return nil, nil })
	r.mu.Lock()
	r.table = append(slices.Clone(baseTable),
		ProcessInfo{Pid: 250, Ppid: 201, Pgid: 250, Comm: "python3", CmdLine: "python3 --token=supersecret monitor.py"},
		ProcessInfo{Pid: 350, Ppid: 301, Pgid: 350, Comm: "python3", CmdLine: "python3 worker.py"},
	)
	logs = nil
	r.mu.Unlock()

	r.advance(AcpIdleTTL + time.Minute)
	r.m.ReapIdle(r.m.d.Now()) // pass 1
	r.advance(time.Minute)
	r.m.ReapIdle(r.m.d.Now()) // pass 2
	for _, l := range logs {
		if strings.Contains(l, "Persistently deferred") {
			t.Fatalf("unexpected early persistent warning: %s", l)
		}
	}

	r.mu.Lock()
	logs = nil
	r.mu.Unlock()
	r.advance(time.Minute)
	r.m.ReapIdle(r.m.d.Now()) // pass 3 -> persistent diagnostic
	var persistent []string
	for _, l := range logs {
		if strings.Contains(l, "Persistently deferred") {
			persistent = append(persistent, l)
		}
	}
	if len(persistent) != 2 {
		t.Fatalf("expected 2 persistent warnings, got %v", persistent)
	}
	if !strings.Contains(persistent[0], "deferred 3 passes over 120s, 2 idle session(s) deferred") ||
		!strings.Contains(persistent[0], "pid=250 ppid=201 pgid=250 parentPgid=201 comm=python3") ||
		strings.Contains(persistent[0], "supersecret") {
		t.Fatalf("unexpected persistent diagnostic: %s", persistent[0])
	}

	// Pass 4 is throttled.
	r.mu.Lock()
	logs = nil
	r.mu.Unlock()
	r.advance(time.Minute)
	r.m.ReapIdle(r.m.d.Now())
	for _, l := range logs {
		if strings.Contains(l, "Persistently deferred") {
			t.Fatalf("persistent warning was not throttled on pass 4: %s", l)
		}
	}
}

func TestManagerReapDiscoversCodexConfigTomlMCPServers(t *testing.T) {
	r := newRig(t)
	codexDir := filepath.Join(r.m.d.Host.Home, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("[mcp_servers.wigolo]\ncommand = \"npx\"\nargs = [\"-y\", \"wigolo\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.m.d.ListProcessCmdLines = func(pids []int) map[int]string {
		return map[int]string{210: "npm exec wigolo"}
	}
	base := []ProcessInfo{pi(alma, 1, "Alma"), pi(200, alma, "codex-acp"), pi(201, 200, "codex", 201)}
	r.table = base
	s := r.session("toml-mcp")
	r.m.Prompt(context.Background(), s, "sid", func() (any, error) {
		time.Sleep(15 * time.Millisecond)
		r.mu.Lock()
		r.table = append(slices.Clone(base), pi(210, 201, "npm exec wigolo", 210), pi(211, 201, "codex-code-mode-host", 211))
		r.mu.Unlock()
		return nil, nil
	})
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"toml-mcp:p"}) || r.m.Has("toml-mcp", "p") {
		t.Fatalf("session with config.toml MCP server should reap at TTL, got %v", got)
	}
}
