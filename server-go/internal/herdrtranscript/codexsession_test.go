package herdrtranscript

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestCodexSessionGolden runs testdata/codexsession-cases.json and compares
// each line to testdata/codexsession-golden.jsonl, which
// electron/herdr/codexsession.golden.test.ts writes from codex-session.ts
// (HERDR_GOLDEN_UPDATE=1).
func TestCodexSessionGolden(t *testing.T) {
	seenMu.Lock()
	previousHomes := seenHomes
	seenHomes = nil
	seenMu.Unlock()
	t.Cleanup(func() {
		seenMu.Lock()
		seenHomes = previousHomes
		seenMu.Unlock()
	})
	raw, err := os.ReadFile("testdata/codexsession-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := anyList(get(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/codexsession-golden.jsonl")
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
	home, _ := os.UserHomeDir()
	esc := func(s string) string { return strings.Trim(jsonx.MarshalString(s), `"`) }
	for i, raw := range cases {
		dir := filepath.Join(root, "c"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := jsonx.NewObject()
		line.Set("name", get(raw, "name"))
		line.Set("out", cxRun(t, dir, home, csFill(raw, dir, "@HOME@")))
		got := strings.ReplaceAll(strings.ReplaceAll(jsonx.MarshalString(line), esc(dir), "@DIR@"), esc(home), "@HOME@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

func cxOr[T any](v *T, f func(*T) any) any {
	if v == nil {
		return nil
	}
	return f(v)
}

func cxAsk(s string, ok bool) any {
	if !ok {
		return nil
	}
	return s
}

func cxProc(o any) CodexProcess {
	return CodexProcess{PaneID: csStr(get(o, "paneId")), Home: csStr(get(o, "home")), Rollout: csStr(get(o, "rollout"))}
}

func cxRun(t *testing.T, dir, home string, c any) any {
	files := get(c, "files")
	for _, rel := range csKeys(files) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(csStr(get(files, rel))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dbs := get(c, "sql")
	for _, rel := range csKeys(dbs) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		db, err := sql.Open("sqlite3", "file:"+p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range csStrs(get(dbs, rel)) {
			if _, err := db.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
	}
	out := []any{}
	switch csStr(get(c, "kind")) {
	case "meta":
		for _, s := range csStrs(get(c, "texts")) {
			out = append(out, cxOr(ParseRolloutMeta(s), func(r *Rollout) any { return r.JSON() }))
		}
	case "firstAsk":
		for _, s := range csStrs(get(c, "texts")) {
			out = append(out, cxAsk(ParseFirstAsk(s)))
		}
	case "command":
		for _, s := range csStrs(get(c, "texts")) {
			var cmd, daemon any
			if p, ok := ParseCodexCommand(s); ok {
				cmd = p.json(false)
			}
			if p, ok := ParseCodexDaemon(s); ok {
				daemon = p.json(false)
			}
			out = append(out, []any{cmd, daemon})
		}
	case "ps":
		zone, err := time.LoadLocation(csStr(get(c, "tz")))
		if err != nil {
			t.Fatal(err)
		}
		rollouts := map[string]string{}
		ro := get(c, "rollouts")
		for _, k := range csKeys(ro) {
			rollouts[k] = csStr(get(ro, k))
		}
		for _, p := range ParseCodexPs(csStr(get(c, "text")), rollouts, zone) {
			out = append(out, p.JSON())
		}
	case "lsof":
		m := ParseLsofRollouts(csStr(get(c, "text")), nil)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		o := jsonx.NewObject()
		for _, k := range keys {
			o.Set(k, m[k])
		}
		return o
	case "read":
		for _, rel := range csStrs(get(c, "read")) {
			p := filepath.Join(dir, rel)
			out = append(out, []any{cxOr(ReadMeta(p), func(r *Rollout) any { return r.JSON() }), cxAsk(ReadFirstAsk(p))})
		}
	case "registry":
		var homes []string
		for _, h := range csStrs(get(c, "homes")) {
			homes = append(homes, filepath.Join(dir, h))
		}
		list := CodexThreadsIn(homes)
		if list == nil {
			return nil
		}
		for _, th := range list {
			out = append(out, th.JSON())
		}
	case "rows":
		for _, r := range anyList(get(c, "rows")) {
			n := func(k string) float64 { f, _ := get(r, k).(float64); return f }
			out = append(out, RegistryThread(csStr(get(r, "id")), csStr(get(r, "cwd")), n("created"), n("updated"), n("archived") != 0, get(r, "source"), get(r, "thread_source")).JSON())
		}
	case "side":
		for _, p := range anyList(get(c, "pairs")) {
			l := anyList(p)
			out = append(out, IsSideThread(l[0], l[1]))
		}
	case "notes":
		for _, step := range anyList(get(c, "notes")) {
			var procs []CodexProcess
			for _, p := range anyList(step) {
				procs = append(procs, cxProc(p))
			}
			NoteCodexHomes(procs)
			homes := []any{}
			for _, h := range CodexHomes(home, home, "", SeenCodexHomes()) {
				homes = append(homes, h)
			}
			out = append(out, homes)
		}
	default:
		t.Fatalf("unknown kind %v", get(c, "kind"))
	}
	return out
}
