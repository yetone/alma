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

// TestSweepSleepGolden: the sleep sweep and agent exits (index.ts
// sweepSleep, spawnedChats, recheckAwaitingAnswer, recheckGoingOn,
// noteAgentExits; opened.ts pruneOpened) and their Go port make the same
// calls, waits, kills and kicks, and keep the same sleeping chats, spawned
// chats and agents seen, for every case in testdata/sweepsleep-cases.json
// (sweepsleep.golden.test.ts writes the golden).
func TestSweepSleepGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths; backgroundOf lists no processes on Windows")
	}
	raw, err := os.ReadFile("testdata/sweepsleep-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/sweepsleep-golden.jsonl")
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
		line := obj("name", c.Val("name"), "out", runSweepSleepCase(t, c, dir))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

// swTurns is the harness's turns(): a list answers in turn (the last
// again), else the value; none is false.
func swTurns(table func() any) func(id string) bool {
	n := map[string]int{}
	return func(id string) bool {
		a := routeField(table(), id)
		l, ok := a.([]any)
		if !ok {
			return jsonx.Truthy(a)
		}
		if len(l) == 0 {
			return false
		}
		i := n[id]
		n[id] = i + 1
		return jsonx.Truthy(l[min(i, len(l)-1)])
	}
}

func swFileOr(file string) any {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return string(b)
}

func swIn(list any, id string) bool {
	for _, x := range asAnyList(list) {
		if x == id {
			return true
		}
	}
	return false
}

func runSweepSleepCase(t *testing.T, c *jsonx.Object, dir string) any {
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
	spawnedFile := filepath.Join(dataDir, "spawned-chats.json")
	seenFile := filepath.Join(dataDir, "agents-seen.json")
	for file, k := range map[string]string{filepath.Join(shared, "sleeping.json"): "sleeping", spawnedFile: "spawned", seenFile: "seen"} {
		if s, ok := c.Val(k).(string); ok {
			if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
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
	s := &SleepCalls{
		Router: r,
		Asleep: asleep,
		Kick: func() {
			kicks++
			at = min(at+1, len(snaps)-1)
		},
		Now:     now,
		RandHex: func() string { return "8" },
		Pause:   func(ms int) { sleeps = append(sleeps, float64(ms)) },
		Logf:    logf,
		Kill:    func(pid float64, sig string) { calls = append(calls, []any{"kill", pid, sig}) },
		Ps: func() string {
			calls = append(calls, []any{"exec", "ps", []any{"-axo", "pid=,ppid=,etime=,command="}})
			out, _ := c.Val("ps").(string)
			return out
		},
		SessionOf: func(string) string { return "" },
	}

	env := jsonx.NewObject()
	if e := objOf(c.Val("env")); e != nil {
		env = e.Clone()
	}
	envOf := func(k string) any { return env.Val(k) }
	waits := swTurns(func() any { return envOf("waits") })
	goes := swTurns(func() any { return envOf("goesOn") })
	inEnv := func(k string) func(string) bool { return func(id string) bool { return swIn(envOf(k), id) } }
	w := &SleepSweep{
		Calls:       s,
		Exits:       NewAgentExits(seenFile),
		SpawnedFile: spawnedFile,
		Prefs: func() SleepPrefs {
			p := envOf("prefs")
			num := func(k string) float64 { f, _ := routeField(p, k).(float64); return f }
			return SleepPrefs{
				SleepEnabled: jsonx.Truthy(routeField(p, "sleep_enabled")),
				ReapEnabled:  jsonx.Truthy(routeField(p, "reap_enabled")),
				SleepMinutes: num("sleep_minutes"),
				ReapMinutes:  num("reap_minutes"),
			}
		},
		Online: func() bool { return envOf("online") != false },
		MaySweep: func() bool {
			calls = append(calls, []any{"maySweep"})
			return envOf("maySweep") != false
		},
		Follow: func(id string) *FollowState {
			f := objOf(routeField(envOf("follows"), id))
			if f == nil {
				return nil
			}
			st := &FollowState{}
			st.StartedAt, _ = f.Val("startedAt").(float64)
			if a, ok := f.Val("activeAt").(float64); ok {
				st.ActiveAt = &a
			}
			return st
		},
		LastActive: func(p *jsonx.Object) (float64, bool) {
			id, _ := p.Val("pane_id").(string)
			ms, ok := routeField(envOf("lastActive"), id).(float64)
			return ms, ok
		},
		Viewed:     inEnv("viewers"),
		Closing:    inEnv("closing"),
		Restarting: inEnv("restarting"),
		AtTerminal: inEnv("atTerminal"),
		WaitsOnAnswer: func(id string) bool {
			calls = append(calls, []any{"waits", id})
			return waits(id)
		},
		GoesOn: func(id string) bool {
			calls = append(calls, []any{"goesOn", id})
			return goes(id)
		},
		Draft: s.HasDraft,
		Warnf: logf,
	}

	steps := []any{}
	for _, st := range asList(c.Val("steps")) {
		if n, ok := ccGet(st, "now").(float64); ok {
			clock = n
			continue
		}
		if n, ok := ccGet(st, "snap").(float64); ok {
			at = int(n)
			continue
		}
		if set := objOf(ccGet(st, "set")); set != nil {
			for _, k := range set.Keys() {
				env.Set(k, set.Val(k))
			}
			continue
		}
		calls, sleeps = []any{}, []any{}
		step := jsonx.NewObject()
		switch {
		case jsonx.Truthy(ccGet(st, "sweep")):
			step.Set("n", float64(w.Sweep()))
		case jsonx.Truthy(ccGet(st, "exits")):
			step.Set("n", float64(w.NoteExits()))
		case jsonx.Truthy(ccGet(st, "list")):
		default:
			t.Fatalf("unknown step %s", jsonx.MarshalString(st))
		}
		step.Set("calls", calls)
		step.Set("sleeps", sleeps)
		step.Set("kicks", float64(kicks))
		list := []any{}
		for _, e := range asleep.List() {
			list = append(list, e)
		}
		step.Set("sleeping", list)
		step.Set("spawned", swFileOr(spawnedFile))
		step.Set("seen", swFileOr(seenFile))
		// as it was at this step, not as later steps change it
		frozen, perr := jsonx.Parse([]byte(jsonx.MarshalString(step)))
		if perr != nil {
			t.Fatal(perr)
		}
		steps = append(steps, frozen)
	}
	return obj("steps", steps, "logs", logs, "shared", slFilesOf(t, shared))
}

// TestSweepSleepMirrorsNode: the lines of index.ts and opened.ts this port
// follows are still there (a change to them is a change to port).
func TestSweepSleepMirrorsNode(t *testing.T) {
	for name, wants := range map[string][]string{
		"index.ts": {
			"if (this.sleepSweeping || !this.hub.isOnline() || !this.maySweep()) return 0;",
			"if (!prefs.sleep_enabled && !prefs.reap_enabled) return 0;",
			"await this.recheckAwaitingAnswer();",
			"await this.recheckGoingOn();",
			"await this.recheckSleepDrafts();",
			"sleepMs: prefs.sleep_enabled ? prefs.sleep_minutes * 60_000 : null,",
			"reapMs: prefs.reap_enabled ? prefs.reap_minutes * 60_000 : null,",
			"spawned: new Set(this.spawnedChats(snapshot, now)),",
			"followed: (id: string) => !!this.watches.get(id),",
			"idleMs: rule.sleepMs ?? Infinity,",
			"idleMsOf: p => sleepLimit(p.pane_id, rule),",
			"perSweep: 4,",
			"followKeepsAwake(this.watches.get(p.pane_id), now) ||",
			"!!this.remoteAddress(p.pane_id) ||",
			"this.viewers.has(p.pane_id) ||",
			"this.atTerminal(p.pane_id) ||",
			"this.closing.has(p.pane_id) ||",
			"this.waking.has(p.pane_id) ||",
			"this.sleep.has(p.pane_id) ||",
			"this.awaitingAnswer.has(p.pane_id) ||",
			"this.goingOn.has(p.pane_id) ||",
			"this.sleepDrafts.has(p.pane_id) ||",
			"this.sleepBusy.has(p.pane_id),",
			"for (const [id, at] of this.sleepBusy) if (now - at >= SLEEP_BUSY_RETRY_MS) this.sleepBusy.delete(id);",
			"export const SLEEP_BUSY_RETRY_MS = 10 * 60_000;",
			"if (await this.waitsOnAnswer(c.pane.pane_id)) {",
			"if (await this.goesOn(c.pane.pane_id)) {",
			"if (await this.hasDraft(c.pane.pane_id)) {",
			"this.sleepDrafts.add(c.pane.pane_id);",
			"if (err instanceof HerdrRpcError && err.code === 'busy') {",
			"this.sleepBusy.set(c.pane.pane_id, now);",
			"console.log(`[herdr] ${c.pane.pane_id} stays awake for now: ${err.message}`);",
			"this.sleepBusy.delete(c.pane.pane_id);",
			"console.warn(`[herdr] sleep ${c.pane.pane_id}:`, err instanceof Error ? err.message : err);",
			"if (n) console.log(`[herdr] put ${n} idle chat${n === 1 ? '' : 's'} to sleep`);",
			"for (const id of [...this.awaitingAnswer]) if (!(await this.waitsOnAnswer(id))) this.awaitingAnswer.delete(id);",
			"for (const id of [...this.goingOn]) if (!(await this.goesOn(id))) this.goingOn.delete(id);",
			"if (!panes.length) return readOpened(this.spawnedFile);",
			"for (const id of this.spawnedMissing.keys()) if (ids.has(id)) this.spawnedMissing.delete(id);",
			"else if (now - since > 5 * 60_000) {",
			"console.warn('[herdr] spawned chats:', err instanceof Error ? err.message : err);",
			"if (this.exitsChecking || !this.hub.isOnline()) return 0;",
			"if (!this.maySweep()) return 0;",
			"p => !this.remoteAddress(p.pane_id)",
			"id => this.sleep.has(id) || this.sleepOps.has(id) || this.waking.has(id) || this.closing.has(id) || this.restarting.has(id),",
			"id => this.atTerminal(id)",
			"if (!seen || !isResumable(seen.agent)) continue;",
			"const launch = await launchOf((m, q, t) => this.callDirect(m, q, t), n.pane_id, seen.agent).catch(() => null);",
			"if (launch) this.exits.setLaunch(n.pane_id, n.session, launch);",
			"if (this.sleep.has(e.pane_id)) continue;",
			"console.log(`[herdr] ${e.pane_id}'s ${e.agent} quit by itself; asleep on ${e.agent_session.value}`);",
			"this.exits = new AgentExits(session ? null : path.join(options.dataDir, 'agents-seen.json'));",
		},
		"opened.ts": {
			"return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string' && x !== '') : [];",
			"const tmp = `${file}.${process.pid}.tmp`;",
			"if (left.length !== ids.length) write(file, left);",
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
