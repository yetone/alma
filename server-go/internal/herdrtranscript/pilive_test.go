package herdrtranscript

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestPiLiveGolden runs testdata/pilive-cases.json, steps and calls, and
// compares each line to testdata/pilive-golden.jsonl, which
// electron/herdr/pilive.golden.test.ts writes from pi-live.ts
// (HERDR_GOLDEN_UPDATE=1).
func TestPiLiveGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/pilive-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := anyList(get(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/pilive-golden.jsonl")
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
	esc := func(s string) string { return strings.Trim(jsonx.MarshalString(s), `"`) }
	for i, raw := range cases {
		dir := filepath.Join(root, "c"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := jsonx.NewObject()
		line.Set("name", get(raw, "name"))
		line.Set("out", plRun(t, dir, csFill(raw, dir, "@HOME@")))
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc(filepath.ToSlash(dir)), "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

// plText is a step's file text: `parts` is [text, times] pairs, else `text`.
func plText(v any) string {
	if parts, ok := get(v, "parts").([]any); ok {
		var b strings.Builder
		for _, p := range parts {
			l := anyList(p)
			b.WriteString(strings.Repeat(csStr(l[0]), int(cfNum(l[1]))))
		}
		return b.String()
	}
	return csStr(get(v, "text"))
}

// plList is every file and folder under dir, sorted, folders with a trailing slash.
func plList(dir string) []any {
	out := []any{}
	var walk func(d, rel string)
	walk = func(d, rel string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			return
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			p := filepath.Join(d, n)
			if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
				out = append(out, rel+n+"/")
				walk(p, rel+n+"/")
			} else {
				out = append(out, rel+n)
			}
		}
	}
	walk(dir, "")
	return out
}

func plPath(s string, ok bool) any {
	return plOpt(filepath.ToSlash(s), ok)
}

func plOpt(s string, ok bool) any {
	if !ok {
		return nil
	}
	return s
}

func plRun(t *testing.T, dir string, c any) []any {
	t.Helper()
	var follow *PiLiveFollow
	out := []any{}
	for _, step := range anyList(get(c, "steps")) {
		o := step.(*jsonx.Object)
		kind := o.Keys()[0]
		v := o.Val(kind)
		home := csStr(get(v, "home"))
		switch kind {
		case "write":
			p := filepath.Join(dir, csStr(get(v, "path")))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(plText(v)), 0o644); err != nil {
				t.Fatal(err)
			}
			if m, ok := get(v, "mtime").(float64); ok {
				at := time.UnixMilli(int64(m))
				if err := os.Chtimes(p, at, at); err != nil {
					t.Fatal(err)
				}
			}
		case "mkdir":
			if err := os.MkdirAll(filepath.Join(dir, csStr(v)), 0o755); err != nil {
				t.Fatal(err)
			}
		case "rm":
			os.RemoveAll(filepath.Join(dir, csStr(v)))
		case "consts":
			r := jsonx.NewObject()
			r.Set("name", PiLiveExtensionName)
			r.Set("marker", PiLiveMarker)
			r.Set("prefix", PiExtLabelPrefix)
			r.Set("ext", PiLiveExtension)
			out = append(out, r)
		case "dirs":
			out = append(out, []any{filepath.ToSlash(PiLiveDir(csStr(v))), filepath.ToSlash(PiSessionsDir(csStr(v)))})
		case "label":
			out = append(out, PiExtLabel(cfNum(v)))
		case "pidOf":
			s, _ := v.(string)
			if pid, ok := PiExtPidOf(s); ok {
				out = append(out, pid)
			} else {
				out = append(out, nil)
			}
		case "parse":
			out = append(out, ParsePiPidSession(csStr(get(v, "raw")), cfNum(get(v, "pid")), cfNum(get(v, "fallbackAt"))).JSON())
		case "read":
			opts := PiPidSessionOpts{Home: home, TerminalID: csStr(get(v, "terminalId"))}
			if f, ok := get(v, "startedAt").(float64); ok {
				opts.StartedAt = &f
			}
			out = append(out, ReadPiPidSession(cfNum(get(v, "pid")), opts).JSON())
		case "prune":
			alive := map[float64]bool{}
			for _, p := range anyList(get(v, "alive")) {
				alive[cfNum(p)] = true
			}
			PruneDeadPiSessions(home, cfNum(get(v, "now")), func(pid float64) bool { return alive[pid] })
			out = append(out, plList(PiSessionsDir(home)))
		case "extDir":
			out = append(out, plPath(PiExtensionsDir(csStr(v))))
		case "sync":
			out = append(out, plPath(SyncPiLiveExtension(cfBool(get(v, "on")), home)))
		case "cat":
			b, err := os.ReadFile(filepath.Join(dir, csStr(v)))
			switch {
			case err != nil:
				out = append(out, nil)
			case decode(b) == PiLiveExtension:
				out = append(out, "EXT")
			default:
				out = append(out, decode(b))
			}
		case "ls":
			out = append(out, plList(filepath.Join(dir, csStr(v))))
		case "idOf":
			out = append(out, plOpt(PiSessionIDOf(csStr(v))))
		case "live":
			l := ReadPiLive(csStr(get(v, "id")), home)
			if l == nil {
				out = append(out, nil)
				break
			}
			r := jsonx.NewObject()
			r.Set("at", l.At)
			r.Set("message", l.Message)
			r.Set("mtimeMs", l.MtimeMs)
			out = append(out, r)
		case "stamp":
			id := csStr(get(v, "id"))
			var m any
			if f, ok := PiLiveMtime(id, home); ok {
				m = f
			}
			out = append(out, []any{plOpt(PiLiveStamp(id, home)), m})
		case "follow":
			follow = NewPiLiveFollow(csStr(get(v, "file")), csStr(get(v, "id")), home)
		case "finished":
			var ids []string
			for _, id := range anyList(v) {
				ids = append(ids, csStr(id))
			}
			follow.Finished(ids)
		case "next":
			items := NextPiLive(follow, func(m *jsonx.Object) []any {
				if content, ok := m.Get("content"); ok {
					return []any{jsonx.MarshalString(content)}
				}
				return []any{nil} // JSON.stringify(undefined)
			})
			if items == nil {
				out = append(out, nil)
			} else {
				out = append(out, items)
			}
		default:
			t.Fatalf("unknown step %s", kind)
		}
	}
	return out
}
