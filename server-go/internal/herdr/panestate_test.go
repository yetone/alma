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

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestPaneStateGolden: what index.ts keeps of each pane beside herdr's
// snapshot (remoteAddress, heldPi with checkHeldPi, lastActiveMinute) and
// its Go port read the same files and answer the same, for every case in
// testdata/panestate-cases.json (panestate.golden.test.ts writes the
// golden).
func TestPaneStateGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	raw, err := os.ReadFile("testdata/panestate-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/panestate-golden.jsonl")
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
		line := obj("name", c.Val("name"), "out", runPaneStateCase(t, c, dir))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

func runPaneStateCase(t *testing.T, c *jsonx.Object, dir string) any {
	clock := 1_000_000_000_000.0
	now := func() float64 { return clock }
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := []any{}
	redecorates := 0
	env := jsonx.NewObject()
	if e := objOf(prWithDir(t, c.Val("env"), dir)); e != nil {
		env = e
	}
	rec := func(r ...any) { calls = append(calls, r) }
	ask := crAnswerer(prWithDir(t, c.Val("procs"), dir))
	hasCore := jsonx.Truthy(c.Val("core"))
	remote := func(id string) string { return CoreRemoteAddress(hasCore, id) }
	h := &HeldPi{
		CallDirect: func(method string, params any, timeout time.Duration) (any, error) {
			rec(method, params, float64(timeout.Milliseconds()))
			res, err := ask(jsonx.ToString(routeField(params, "pane_id")))
			var re *RPCError
			if errors.As(err, &re) {
				return nil, errors.New(re.Message)
			}
			return res, err
		},
		RemoteAddress: remote,
		Redecorate:    func() { redecorates++ },
		Lsof: func(args ...string) string {
			list := []any{}
			for _, a := range args {
				list = append(list, a)
			}
			rec("lsof", list)
			s, _ := env.Val("lsof").(string)
			return strings.ReplaceAll(s, "@DIR@", dir)
		},
		GOOS:  "darwin",
		Home:  home,
		Now:   now,
		Spawn: func(f func()) { f() },
	}
	la := &LastActive{
		Session: func(id string) any {
			rec("pane", id)
			return routeField(env, "panes", id, "agent_session", "value")
		},
		TranscriptPath: func(id string) (string, bool) {
			rec("transcript", id)
			f, ok := routeField(env, "transcripts", id).(string)
			if !ok {
				return "", false
			}
			return filepath.Join(dir, f), true
		},
		LastUsed: func(id string) float64 {
			n, _ := routeField(env, "used", id).(float64)
			return n
		},
		Now:    now,
		Claude: func(id string) bool { return routeField(env, "formats", id) == "claude" },
	}

	write := func(files *jsonx.Object, ago float64) {
		for _, rel := range files.Keys() {
			file := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			text := strings.ReplaceAll(jsonx.ToString(files.Val(rel)), "@DIR@", dir)
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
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
		if n, ok := ccGet(st, "now").(float64); ok {
			clock = n
			continue
		}
		if set := objOf(ccGet(st, "set")); set != nil {
			set = objOf(prWithDir(t, set, dir))
			for _, k := range set.Keys() {
				env.Set(k, set.Val(k))
			}
			continue
		}
		if w := objOf(ccGet(st, "write")); w != nil {
			write(w, agoOf(st))
			continue
		}
		if rm := ccGet(st, "rm"); rm != nil {
			for _, rel := range asAnyList(rm) {
				_ = os.Remove(filepath.Join(dir, jsonx.ToString(rel)))
			}
			continue
		}
		calls = []any{}
		step := jsonx.NewObject()
		so := objOf(st)
		switch {
		case so.Has("check"):
			h.Check(prWithDir(t, so.Val("check"), dir))
			h.mu.Lock()
			ids := make([]string, 0, len(h.held))
			for id := range h.held {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			out := []any{}
			for _, id := range ids {
				out = append(out, []any{id, obj("id", h.held[id].ID, "file", h.held[id].File)})
			}
			h.mu.Unlock()
			step.Set("out", out)
		case so.Has("active"):
			var out any
			if m, ok := la.Minute(jsonx.ToString(so.Val("active"))); ok {
				out = m
			}
			step.Set("out", out)
		case so.Has("remote"):
			var out any
			if a := remote(jsonx.ToString(so.Val("remote"))); a != "" {
				out = a
			}
			step.Set("out", out)
		default:
			t.Fatalf("unknown step %s", jsonx.MarshalString(st))
		}
		step.Set("calls", calls)
		step.Set("redecorates", float64(redecorates))
		frozen, perr := jsonx.Parse([]byte(jsonx.MarshalString(step)))
		if perr != nil {
			t.Fatal(perr)
		}
		steps = append(steps, frozen)
	}
	return obj("steps", steps)
}

// TestPaneStateMirrorsNode: the lines of index.ts this port follows are
// still there (a change to them is a change to port).
func TestPaneStateMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "index.ts")
	for _, want := range []string{
		"if (!this.core || !isCoreId(paneId)) return null;",
		"return machineOf(address) ? address : null;",
		"if (process.platform === 'win32' || this.heldPiBusy || Date.now() - this.heldPiAt < 10_000) return;",
		"const panes = ((snapshot as { panes?: PaneSession[] } | null)?.panes ?? []).filter(p => isPiAgent(p.agent) && !this.remoteAddress(p.pane_id));",
		"const info = (await this.callDirect('pane.process_info', { pane_id: p.pane_id }, 2_000).catch(() => null)) as {",
		"const fg = (info?.process_info?.foreground_processes ?? []).map(f => Number(f.pid)).filter(n => Number.isInteger(n) && n > 0);",
		"const open = all.length ? await openFilesOf(all) : new Map<number, string[]>();",
		"const ext = readPiPidSession(pid, { terminalId: termId });",
		"found ??= heldPiSession(fg.flatMap(pid => open.get(pid) ?? []));",
		"if (this.heldPi.get(paneId)?.id !== found.id) {",
		"execFile('lsof', ['-nP', '-Fpn', '-p', pids.join(',')], { maxBuffer: 16 * 1024 * 1024, timeout: 5_000 }, (_err, stdout) => resolve(stdout ?? ''))",
		"const key = this.paneSession(paneId)?.agent_session?.value ?? '';",
		"if (!w || w.key !== key || now - w.checked > 60_000) {",
		"const st = fs.statSync(found.transcript.path);",
		"if (found.transcript.format === 'claude') next.at = claudeMoved(w, next);",
		"if (same && same.size === next.size && same.mtime === next.mtime) return same.at;",
		"return claudeMovedAt(next.file!, next.checked) || next.at;",
		"const t = w.at > 0 ? w.at : (this.lastUsed.get(paneId) ?? 0);",
		"return t > 0 ? Math.floor(t / 60_000) * 60_000 : undefined;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("index.ts no longer has %q", want)
		}
	}
}
