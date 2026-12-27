package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestPaneSourcesGolden: the readers behind the snapshot's pane extras put
// together as HerdrService does (index.ts setPaneExtras, the hub
// listener's checkHeldPi and agy.panes) and their Go port send the same
// snapshots for the same raw ones, for every case in
// testdata/panesources-cases.json (panesources.golden.test.ts writes the
// golden).
func TestPaneSourcesGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	raw, err := os.ReadFile("testdata/panesources-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/panesources-golden.jsonl")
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
		line := obj("name", c.Val("name"), "out", runPaneSourcesCase(t, c, dir))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

type psTimer struct {
	due     float64
	seq     int
	f       func()
	stopped *bool
}

func runPaneSourcesCase(t *testing.T, c *jsonx.Object, dir string) any {
	clock := 1_000_000_000_000.0
	now := func() float64 { return clock }
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{}
	if e, ok := c.Val("claudeEnv").(string); ok && e != "" {
		vars["CLAUDE_CONFIG_DIR"] = filepath.Join(dir, e)
	}
	env := objOf(prWithDir(t, c.Val("env"), dir))
	if env == nil {
		env = jsonx.NewObject()
	}
	calls := []any{}
	rec := func(r ...any) { calls = append(calls, r) }
	read := crAnswerer(prWithDir(t, c.Val("read"), dir))
	procs := crAnswerer(prWithDir(t, c.Val("procs"), dir))
	answer := func(ask func(string) (any, error)) func(string, any, time.Duration) (any, error) {
		return func(method string, params any, timeout time.Duration) (any, error) {
			rec(method, params, float64(timeout.Milliseconds()))
			res, err := ask(jsonx.ToString(routeField(params, "pane_id")))
			var re *RPCError
			if errors.As(err, &re) {
				return nil, errors.New(re.Message)
			}
			return res, err
		}
	}
	// Node's promises and setImmediate: run after the step's own work, in turn.
	var queue []func()
	drain := func() {
		for len(queue) > 0 {
			f := queue[0]
			queue = queue[1:]
			f()
		}
	}
	// setTimeout as vitest's fake timers run it.
	var timers []psTimer
	tclock, seq := 0.0, 0
	lastUsed := map[string]float64{}
	sleep := NewHerdrSleep(filepath.Join(dir, "shared", "sleeping.json"), []string{filepath.Join(dir, "data", "sleeping.json")})
	sleep.Now = now

	state := &HubState{}
	state.SetOnline(true, nil)
	snapshots, statuses := 0, []any{}
	var src *PaneSources
	sent := func(snap *jsonx.Object, changed bool, changes []*jsonx.Object) {
		if changed {
			snapshots++
			src.Snapshot(snap)
		}
		for _, ch := range changes {
			statuses = append(statuses, ch)
		}
	}
	src = NewPaneSources(PaneSourcesOptions{
		Home:       home,
		Getenv:     func(k string) string { return vars[k] },
		GOOS:       "darwin",
		Call:       answer(read),
		CallDirect: answer(procs),
		HasCore:    jsonx.Truthy(c.Val("core")),
		Sleep:      sleep,
		Redecorate: func() {
			if snap, changed, changes, ok := state.Redecorate(clock); ok {
				sent(snap, changed, changes)
			}
		},
		Snapshot: state.Snapshot,
		ClaudeDirs: func() []string {
			rec("claudeDirs")
			out := []string{}
			for _, d := range asAnyList(env.Val("claudeDirs")) {
				out = append(out, filepath.Join(dir, jsonx.ToString(d)))
			}
			return out
		},
		Lsof: func(args ...string) string {
			list := make([]any, len(args))
			for i, a := range args {
				list[i] = a
			}
			rec("lsof", list)
			if s, ok := env.Val("lsof").(string); ok {
				return s
			}
			return ""
		},
		TranscriptPath: func(id string) (string, bool) {
			rec("transcript", id)
			if f, ok := routeField(env, "transcripts", id).(string); ok {
				return filepath.Join(dir, f), true
			}
			return "", false
		},
		LastUsed: func(id string) float64 { return lastUsed[id] },
		AgyLook: func() herdrtranscript.AgyLook {
			rec("agyLook")
			look := herdrtranscript.AgyLook{}
			if conv := objOf(routeField(env, "agyLook", "conversations")); conv != nil {
				for _, k := range conv.Keys() {
					look.Conversations = append(look.Conversations, herdrtranscript.AgyPair{Key: k, Value: jsonx.ToString(conv.Val(k))})
				}
			}
			for _, p := range asAnyList(routeField(env, "agyLook", "panes")) {
				look.Panes = append(look.Panes, jsonx.ToString(p))
			}
			return look
		},
		AgyRecent: func() []herdrtranscript.AgyRecent {
			rec("agyRecent")
			out := []herdrtranscript.AgyRecent{}
			for _, r := range asAnyList(env.Val("agyRecent")) {
				ws := []string{}
				for _, w := range asAnyList(ccGet(r, "workspaces")) {
					ws = append(ws, jsonx.ToString(w))
				}
				at, _ := ccGet(r, "at").(float64)
				out = append(out, herdrtranscript.AgyRecent{ID: jsonx.ToString(ccGet(r, "id")), Workspaces: ws, At: at})
			}
			return out
		},
		Now:          now,
		EnableHealth: true,
		PermissionMode: func(id string, p *jsonx.Object) string {
			if m := sleep.PermissionMode(id); m != "" {
				return m
			}
			agent, _ := p.Val("agent").(string)
			if !SupportsPermissionMode(agent) {
				return ""
			}
			base := ""
			if agent == "pi" {
				base = ReadPiPermissionMode(home, id)
			}
			if base == "" {
				base = DefaultPermissionModeForAgent(agent)
			}
			if agent == "claude" && !jsonx.Truthy(p.Val("sleeping")) {
				if as := objOf(p.Val("agent_session")); as != nil && as.Val("kind") == "id" && jsonx.Truthy(as.Val("value")) {
					mode, file, _, _ := src.Readers.ClaudePermissionMode(id, p)
					if file != "" && mode != "" {
						if base == "ask" {
							if mode == "auto" || mode == "bypass" {
								return mode
							}
						} else if mode == "bypass" {
							return mode
						}
					}
				}
			}
			return base
		},
		Spawn: func(f func()) { queue = append(queue, f) },
		After: func(ms float64, f func()) func() {
			seq++
			stopped := new(bool)
			timers = append(timers, psTimer{due: tclock + ms, seq: seq, f: f, stopped: stopped})
			return func() { *stopped = true }
		},
	})
	state.PaneExtras = src.Extras

	write := func(files *jsonx.Object, ago float64) {
		for _, rel := range files.Keys() {
			file := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for _, l := range asAnyList(files.Val(rel)) {
				b.WriteString(strings.ReplaceAll(jsonx.ToString(l), "@DIR@", dir) + "\n")
			}
			if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			at := time.UnixMilli(int64(clock - ago))
			if err := os.Chtimes(file, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	agoOf := func(o any) float64 {
		n, _ := ccGet(o, "ago").(float64)
		return n
	}
	if f := objOf(c.Val("files")); f != nil {
		write(f, agoOf(c))
	}

	steps := []any{}
	for _, st := range asList(c.Val("steps")) {
		so := objOf(st)
		if n, ok := so.Val("now").(float64); ok {
			clock = n
			continue
		}
		if set := objOf(so.Val("set")); set != nil {
			set = objOf(prWithDir(t, set, dir))
			for _, k := range set.Keys() {
				env.Set(k, set.Val(k))
			}
			continue
		}
		if w := objOf(so.Val("write")); w != nil {
			write(w, agoOf(st))
			continue
		}
		if rm := so.Val("rm"); rm != nil {
			for _, rel := range asAnyList(rm) {
				_ = os.Remove(filepath.Join(dir, jsonx.ToString(rel)))
			}
			continue
		}
		if used := objOf(so.Val("used")); used != nil {
			for _, k := range used.Keys() {
				lastUsed[k], _ = used.Val(k).(float64)
			}
			continue
		}
		if title := so.Val("title"); title != nil {
			a := asAnyList(title)
			src.Turns.Set(jsonx.ToString(a[0]), jsonx.ToString(a[1]), jsonx.ToString(a[2]))
			continue
		}
		calls, snapshots, statuses = []any{}, 0, []any{}
		switch {
		case so.Has("snap"):
			snap, changed, changes := state.Apply(objOf(prWithDir(t, so.Val("snap"), dir)), clock)
			sent(snap, changed, changes)
		case so.Has("redecorate"):
			if snap, changed, changes, ok := state.Redecorate(clock); ok {
				sent(snap, changed, changes)
			}
		case so.Has("advance"):
			target := tclock + so.Val("advance").(float64)
			for {
				sort.SliceStable(timers, func(i, j int) bool {
					if timers[i].due != timers[j].due {
						return timers[i].due < timers[j].due
					}
					return timers[i].seq < timers[j].seq
				})
				if len(timers) == 0 || timers[0].due > target {
					break
				}
				next := timers[0]
				timers = timers[1:]
				if *next.stopped {
					continue
				}
				tclock = next.due
				next.f()
			}
			tclock = target
		default:
			t.Fatalf("unknown step %s", jsonx.MarshalString(st))
		}
		drain()
		sorted := []string{}
		for _, cl := range calls {
			sorted = append(sorted, jsonx.MarshalString(cl))
		}
		sort.Strings(sorted)
		list := []any{}
		for _, s := range sorted {
			list = append(list, s)
		}
		var snap any
		if s := state.Snapshot(); s != nil {
			snap = s
		}
		step := obj("snapshots", float64(snapshots), "statuses", statuses, "snapshot", snap, "calls", list)
		frozen, perr := jsonx.Parse([]byte(jsonx.MarshalString(step)))
		if perr != nil {
			t.Fatal(perr)
		}
		steps = append(steps, frozen)
	}
	return obj("steps", steps)
}

// TestPaneSourcesMirrorsNode: the lines of index.ts this port follows are
// still there (a change to them is a change to port).
func TestPaneSourcesMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "index.ts")
	for _, want := range []string{
		"const held = isPiAgent(pane.agent) ? this.heldPi.get(id) : undefined;",
		"const found = pane.agent === 'agy' ? this.agy.get(id) : undefined;",
		"const ocSince = this.opencodeStarts.since(id, pane.agent);",
		"const grokSince = this.grokStarts.since(id, pane.agent);",
		"private readonly opencodeStarts = new OpencodeTabStarts();",
		"private readonly grokStarts = new OpencodeTabStarts(Date.now(), 15_000, 2_000, 'grok');",
		"void this.checkHeldPi(message.snapshot);",
		".filter(p => p.agent === 'agy' && !this.remoteAddress(p.pane_id))",
		".map(p => ({ id: p.pane_id, cwd: p.foreground_cwd || p.cwd, session: p.agent_session?.value }))",
		"return snap?.panes?.find(p => p.pane_id === paneId) ?? null;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("index.ts no longer has %q", want)
		}
	}
}
