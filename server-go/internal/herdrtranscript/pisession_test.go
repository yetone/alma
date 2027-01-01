package herdrtranscript

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestPiSessionGolden runs testdata/pisession-cases.json, steps and calls,
// and compares each line to testdata/pisession-golden.jsonl, which
// electron/herdr/pisession.golden.test.ts writes from pi-session.ts
// (HERDR_GOLDEN_UPDATE=1).
func TestPiSessionGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/pisession-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	// omp resolves /work/app before encoding it, including the drive on Windows.
	app, err := filepath.Abs("/work/app")
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.ReplaceAll(raw, []byte("@OMP_APP@"), []byte(PiSessionDirName(app)))
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := anyList(get(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/pisession-golden.jsonl")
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
		t.Run(csStr(get(raw, "name")), func(t *testing.T) {
			dir := filepath.Join(root, "c"+strconv.Itoa(i))
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			line := jsonx.NewObject()
			line.Set("name", get(raw, "name"))
			line.Set("out", psRun(t, dir, csFill(raw, dir, "@HOME@")))
			got := strings.ReplaceAll(strings.ReplaceAll(jsonx.MarshalString(line), esc(dir), "@DIR@"), esc(home), "@HOME@")
			if got != golden[i] {
				t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
			}
		})
	}
}

// psNum is a number as the TS driver writes it: NaN and the infinities by name.
func psNum(f float64) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return f
}

func psFile(f *PiSessionFile) any {
	if f == nil {
		return nil
	}
	o := jsonx.NewObject()
	o.Set("id", f.ID)
	o.Set("at", psNum(f.At))
	o.Set("name", f.Name)
	return o
}

func psAgent(v any) string {
	if a := csStr(get(v, "agent")); a != "" {
		return a
	}
	return "pi"
}

func psClaimed(v any) map[string]bool {
	m := map[string]bool{}
	for _, id := range csStrs(get(v, "claimed")) {
		m[id] = true
	}
	return m
}

func psPanes(v any) []UnnamedPiPane {
	var out []UnnamedPiPane
	for _, p := range anyList(v) {
		out = append(out, UnnamedPiPane{
			PaneID:        csStr(get(p, "pane_id")),
			Agent:         csStr(get(p, "agent")),
			Cwd:           csStr(get(p, "cwd")),
			ForegroundCwd: csStr(get(p, "foreground_cwd")),
			Session:       csStr(get(get(p, "agent_session"), "value")),
			AlmaNamed:     csStr(get(p, "alma_named")),
		})
	}
	return out
}

func psRun(t *testing.T, dir string, c any) any {
	var finder *PiSessionFinder
	out := []any{}
	for _, step := range anyList(get(c, "steps")) {
		kind := csKeys(step)[0]
		v := get(step, kind)
		switch kind {
		case "write", "append":
			p := filepath.Join(dir, csStr(get(v, "path")))
			os.MkdirAll(filepath.Dir(p), 0o755)
			text := strings.Repeat(csStr(get(v, "head")), int(cfNum(get(v, "times")))) + csStr(get(v, "text"))
			if kind == "write" {
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				fh.WriteString(text)
				fh.Close()
			}
			m := time.UnixMilli(int64(cfNum(get(v, "mtime"))))
			if err := os.Chtimes(p, m, m); err != nil {
				t.Fatal(err)
			}
		case "touch":
			m := time.UnixMilli(int64(cfNum(get(v, "mtime"))))
			if err := os.Chtimes(filepath.Join(dir, csStr(get(v, "path"))), m, m); err != nil {
				t.Fatal(err)
			}
		case "rm":
			os.RemoveAll(filepath.Join(dir, csStr(v)))
		case "tmpdir":
			if os.PathSeparator == '\\' {
				t.Setenv("TEMP", csStr(v))
			} else {
				t.Setenv("TMPDIR", csStr(v))
			}
		case "title":
			if s, ok := ompTitle(csStr(get(v, "title")), csStr(get(v, "cwd")), cfBool(get(v, "win"))); ok {
				out = append(out, s)
			} else {
				out = append(out, nil)
			}
		case "ompDir":
			out = append(out, OmpSessionDirName(csStr(get(v, "cwd")), csStr(get(v, "home")), csStr(get(v, "tmp")), cfBool(get(v, "win"))))
		case "piDir":
			out = append(out, PiSessionDirName(csStr(v)))
		case "fileName":
			out = append(out, psFile(PiSessionFileName(csStr(v))))
		case "asPi":
			if !OmpSessionAsPi(csStr(get(v, "agent")), csStr(get(v, "value"))) {
				out = append(out, nil)
				break
			}
			o := jsonx.NewObject()
			for _, k := range csKeys(v) {
				o.Set(k, get(v, k))
			}
			o.Set("agent", "pi")
			out = append(out, o)
		case "sessionsIn":
			fs := PiSessionsIn(csStr(get(v, "home")), csStr(get(v, "cwd")), psAgent(v))
			sort.SliceStable(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })
			list := []any{}
			for _, f := range fs {
				o := jsonx.NewObject()
				o.Set("id", f.ID)
				o.Set("at", psNum(f.At))
				list = append(list, o)
			}
			out = append(out, list)
		case "sessionIn":
			ws := math.Inf(-1)
			if w := get(v, "writtenSince"); w != nil {
				ws = cfNum(w)
			}
			id := PiSessionIn(csStr(get(v, "home")), csStr(get(v, "cwd")), cfNum(get(v, "since")), psClaimed(v), cfBool(get(v, "alone")), ws, psAgent(v))
			if id == "" {
				out = append(out, nil)
			} else {
				out = append(out, id)
			}
		case "touchedSince":
			out = append(out, PiSessionTouchedSince(csStr(get(v, "home")), csStr(get(v, "cwd")), csStr(get(v, "id")), cfNum(get(v, "since")), psAgent(v)))
		case "beganAt", "writtenAt":
			f := PiSessionBeganAt
			if kind == "writtenAt" {
				f = PiSessionWrittenAt
			}
			if at, ok := f(csStr(get(v, "home")), csStr(get(v, "cwd")), csStr(get(v, "id")), psAgent(v)); ok {
				out = append(out, psNum(at))
			} else {
				out = append(out, nil)
			}
		case "activatedAt":
			if at, ok := OmpActivatedAt(filepath.Join(dir, csStr(v))); ok {
				out = append(out, at)
			} else {
				out = append(out, nil)
			}
		case "activatedIn":
			if id, at, ok := OmpActivatedIn(csStr(get(v, "home")), csStr(get(v, "cwd")), cfNum(get(v, "since")), psClaimed(v)); ok {
				o := jsonx.NewObject()
				o.Set("id", id)
				o.Set("at", at)
				out = append(out, o)
			} else {
				out = append(out, nil)
			}
		case "resumes":
			out = append(out, PiResumes(csStrs(v)))
		case "argvSession":
			out = append(out, psFile(PiArgvSession(csStrs(v))))
		case "report":
			out = append(out, PiSessionReport(csStr(get(v, "pane")), csStr(get(v, "session")), cfNum(get(v, "seq")), psAgent(v)))
		case "seq":
			out = append(out, PiReportSeq(cfNum(get(v, "seenAt")), cfNum(get(v, "last"))))
		case "screen":
			out = append(out, PiScreenShowsNewSession(csStr(v)))
		case "held":
			if id, file, ok := HeldPiSession(csStrs(get(v, "files")), csStr(get(v, "home"))); ok {
				o := jsonx.NewObject()
				o.Set("id", id)
				o.Set("file", file)
				out = append(out, o)
			} else {
				out = append(out, nil)
			}
		case "lsof":
			l := ParseLsofFiles(csStr(v))
			list := []any{}
			for _, pid := range l.Pids {
				files := []any{}
				for _, f := range l.Files(pid) {
					files = append(files, f)
				}
				list = append(list, []any{psNum(pid), files})
			}
			out = append(out, list)
		case "new":
			finder = NewPiSessionFinder(csStr(get(v, "home")))
		case "find":
			panes := psPanes(get(v, "panes"))
			now := float64(time.Now().UnixMilli())
			if n := get(v, "now"); n != nil {
				now = cfNum(n)
			}
			found := []any{}
			for _, f := range finder.Find(panes, now) {
				found = append(found, f.JSON())
			}
			seen := jsonx.NewObject()
			for _, p := range panes {
				if at, ok := finder.SeenAt(p.PaneID); ok {
					seen.Set(p.PaneID, at)
				} else {
					seen.Set(p.PaneID, nil)
				}
			}
			o := jsonx.NewObject()
			o.Set("found", found)
			o.Set("seen", seen)
			out = append(out, o)
		default:
			t.Fatalf("unknown step %s", kind)
		}
	}
	return out
}
