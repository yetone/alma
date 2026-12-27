package herdrtranscript

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestCodexFinderGolden runs testdata/codexfinder-cases.json, steps and
// finds, and compares each line to testdata/codexfinder-golden.jsonl, which
// electron/herdr/codexfinder.golden.test.ts writes from codex-session.ts
// (HERDR_GOLDEN_UPDATE=1).
func TestCodexFinderGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/codexfinder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := anyList(get(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/codexfinder-golden.jsonl")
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
		ForgetCodexPrompts()
		line := jsonx.NewObject()
		line.Set("name", get(raw, "name"))
		line.Set("out", cfRun(t, dir, csFill(raw, dir, "@HOME@")))
		ForgetCodexPrompts()
		got := strings.ReplaceAll(strings.ReplaceAll(jsonx.MarshalString(line), esc(dir), "@DIR@"), esc(home), "@HOME@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

func cfNum(v any) float64 { f, _ := v.(float64); return f }

func cfBool(v any) bool { b, _ := v.(bool); return b }

func cfProcs(v any) []CodexProcess {
	out := []CodexProcess{}
	for _, p := range anyList(v) {
		out = append(out, CodexProcess{
			PaneID:  csStr(get(p, "paneId")),
			Started: cfNum(get(p, "started")),
			Resume:  csStr(get(p, "resume")),
			Rollout: csStr(get(p, "rollout")),
			Resumed: cfBool(get(p, "resumed")),
			Home:    csStr(get(p, "home")),
			Daemon:  cfBool(get(p, "daemon")),
		})
	}
	return out
}

func cfThreads(v any) []CodexThread {
	out := []CodexThread{}
	for _, r := range anyList(v) {
		out = append(out, CodexThread{
			ID:       csStr(get(r, "id")),
			Cwd:      csStr(get(r, "cwd")),
			Created:  cfNum(get(r, "created")),
			Updated:  cfNum(get(r, "updated")),
			Archived: cfBool(get(r, "archived")),
			Side:     cfBool(get(r, "side")),
		})
	}
	return out
}

func cfPanes(v any) []CodexPane {
	var out []CodexPane
	for _, p := range anyList(v) {
		q := CodexPane{PaneID: csStr(get(p, "pane_id")), Cwd: csStr(get(p, "cwd")), Agent: csStr(get(p, "agent")), Status: csStr(get(p, "agent_status"))}
		if s := get(p, "agent_session"); s != nil {
			q.Session = &CodexPaneSession{Agent: csStr(get(s, "agent")), Value: csStr(get(s, "value"))}
		}
		out = append(out, q)
	}
	return out
}

// cfAllow is the ids a find's mayRename or hooked allows; nil for none given.
func cfAllow(v any) func(string) bool {
	if v == nil {
		return nil
	}
	ids := map[string]bool{}
	for _, id := range csStrs(v) {
		ids[id] = true
	}
	return func(id string) bool { return ids[id] }
}

func cfRun(t *testing.T, dir string, c any) any {
	zone, err := time.LoadLocation(csStr(get(c, "tz")))
	if err != nil {
		t.Fatal(err)
	}
	now := cfNum(get(c, "now"))
	procs, procsErr := []CodexProcess{}, false
	var threads []CodexThread
	threadsErr := false
	var finder *CodexSessionFinder
	mk := func(o any) *CodexSessionFinder {
		files := LocalRolloutFiles
		if pv := get(o, "pending"); pv != nil {
			pending := map[string]bool{}
			for _, p := range csStrs(pv) {
				pending[filepath.Join(dir, p)] = true
			}
			files = &RolloutFiles{
				Join: LocalRolloutFiles.Join,
				List: LocalRolloutFiles.List,
				Stat: LocalRolloutFiles.Stat,
				Meta: func(f string) (*Rollout, bool) {
					if pending[f] {
						return nil, true
					}
					return ReadMeta(f), false
				},
			}
		}
		hs := []string{".codex"}
		if h := get(o, "homes"); h != nil {
			hs = csStrs(h)
		}
		var homes []string
		for _, h := range hs {
			homes = append(homes, filepath.Join(dir, h))
		}
		return NewCodexSessionFinder(CodexSessionFinderDeps{
			Home: dir,
			Now:  func() float64 { return now },
			Processes: func() ([]CodexProcess, error) {
				if procsErr {
					return nil, errors.New("ps")
				}
				return procs, nil
			},
			Threads: func() ([]CodexThread, error) {
				if threadsErr {
					return nil, errors.New("registry")
				}
				return threads, nil
			},
			Files: files,
			Homes: func() []string { return homes },
			Zone:  zone,
		})
	}
	out := []any{}
	for _, step := range anyList(get(c, "steps")) {
		kind := csKeys(step)[0]
		v := get(step, kind)
		switch kind {
		case "write", "append":
			p := filepath.Join(dir, csStr(get(v, "path")))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if kind == "write" {
				if err := os.WriteFile(p, []byte(csStr(get(v, "text"))), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				fh.WriteString(csStr(get(v, "text")))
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
		case "time":
			now = cfNum(v)
		case "procs":
			procsErr = v == "throw"
			if !procsErr {
				procs = cfProcs(v)
			}
		case "threads":
			threadsErr = v == "throw"
			threads = nil
			if v != nil && !threadsErr {
				threads = cfThreads(v)
			}
		case "ps":
			procsErr = false
			procs = ParseCodexPs(csStr(get(v, "text")), ParseLsofRollouts(csStr(get(v, "lsof")), nil), zone)
		case "told":
			NoteCodexPrompt(csStr(get(v, "pane")), csStr(get(v, "text")), cfNum(get(v, "at")))
		case "new":
			finder = mk(v)
		case "find":
			if finder == nil {
				finder = mk(nil)
			}
			panes := cfPanes(get(v, "panes"))
			held := map[string]bool{}
			if h := get(v, "held"); h != nil {
				for _, id := range csStrs(h) {
					held[id] = true
				}
			}
			found := []any{}
			for _, n := range finder.Find(panes, cfAllow(get(v, "mayRename")), cfAllow(get(v, "hooked")), held) {
				found = append(found, n.JSON())
			}
			why := jsonx.NewObject()
			for _, p := range panes {
				if m := finder.Explain(p.PaneID); m != nil {
					why.Set(p.PaneID, m.JSON())
				} else {
					why.Set(p.PaneID, nil)
				}
			}
			o := jsonx.NewObject()
			o.Set("found", found)
			o.Set("why", why)
			out = append(out, o)
		default:
			t.Fatalf("unknown step %s", kind)
		}
	}
	return out
}

func TestCodexSessionFinderNoteLeftAndLeftSession(t *testing.T) {
	home := t.TempDir()
	now := float64(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).UnixMilli())
	writeRollout := func(id string, atMs float64) string {
		ts := time.UnixMilli(int64(atMs)).UTC()
		dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
		meta := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"/w","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
		if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.UnixMilli(int64(atMs))
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	oldPath := writeRollout("old-1", now-60_000)
	f := NewCodexSessionFinder(CodexSessionFinderDeps{
		Home: home,
		Now:  func() float64 { return now },
		Processes: func() ([]CodexProcess, error) {
			return []CodexProcess{{PaneID: "t1", Started: now - 120_000, Rollout: oldPath}}, nil
		},
		Threads: func() ([]CodexThread, error) { return nil, nil },
		Zone:    time.UTC,
	})

	f.NoteLeft("t1", "old-1", now)
	if !f.LeftSession("t1", "old-1") {
		t.Fatalf("expected LeftSession(t1, old-1) to be true")
	}
	// Must not re-attach to old-1 even while the process still holds oldPath open.
	if got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 0 {
		t.Fatalf("expected no match while waiting for new rollout, got %+v", got)
	}
	if !f.LeftSession("t1", "old-1") {
		t.Fatalf("expected LeftSession to persist until new rollout is bound")
	}

	// Once a new rollout starts at/after NoteLeft, Finder binds it and clears LeftSession.
	now += 5_000
	writeRollout("new-2", now)
	got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil)
	if len(got) != 1 || got[0].PaneID != "t1" || got[0].SessionID != "new-2" {
		t.Fatalf("expected new-2 bound, got %+v", got)
	}
	if f.LeftSession("t1", "old-1") {
		t.Fatalf("expected LeftSession cleared after binding new-2")
	}

	// On subsequent polls, even if proc.Rollout still reports oldPath (cached or
	// unclosed fd), switched() must NOT snap t1 back to old-1 (Discord: 阿肥).
	for i := 0; i < 4; i++ {
		now += 100
		if got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w", Session: &CodexPaneSession{Agent: "codex", Value: "new-2"}}}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("poll %d snapped back from new-2 while oldPath open: %+v", i, got)
		}
	}

	// A second /new while oldPath is still open must also never re-attach old-1.
	now += 1_000
	f.NoteLeft("t1", "new-2", now)
	if got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 0 {
		t.Fatalf("expected no re-attach to old-1 after second NoteLeft, got %+v", got)
	}
	now += 5_000
	writeRollout("new-3", now)
	if got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 1 || got[0].SessionID != "new-3" {
		t.Fatalf("expected new-3 bound after second NoteLeft, got %+v", got)
	}
}

func TestCodexSessionFinderNoOscillationWithOpenRolloutAndNewerFolderRollout(t *testing.T) {
	home := t.TempDir()
	now := float64(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).UnixMilli())
	writeRollout := func(id string, atMs float64) string {
		ts := time.UnixMilli(int64(atMs)).UTC()
		dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
		meta := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"/w","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
		if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.UnixMilli(int64(atMs))
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	oldPath := writeRollout("old-1", now-60_000)
	// Another closed/external Codex rollout began later in the same worktree.
	writeRollout("other-2", now-10_000)

	f := NewCodexSessionFinder(CodexSessionFinderDeps{
		Home: home,
		Now:  func() float64 { return now },
		Processes: func() ([]CodexProcess, error) {
			return []CodexProcess{{PaneID: "t1", Started: now - 120_000, Rollout: oldPath}}, nil
		},
		Threads: func() ([]CodexThread, error) { return nil, nil },
		Zone:    time.UTC,
	})

	// Pane is on old-1 and its Codex process genuinely has oldPath open.
	// switched() must stay on old-1 instead of ping-ponging old-1 <-> other-2.
	cur := "old-1"
	for i := 0; i < 6; i++ {
		now += 100
		got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w", Status: "idle", Session: &CodexPaneSession{Agent: "codex", Value: cur}}}, nil, nil, nil)
		if len(got) != 0 {
			t.Fatalf("poll %d unexpectedly switched from %s: %+v", i, cur, got)
		}
	}
}

// A woken `codex resume <id>` whose banner was taken for /new gets its thread
// back; a /new long after the resume still keeps it off (Discord: wawaa).
func TestCodexSessionFinderResumeBannerIsNotNew(t *testing.T) {
	home := t.TempDir()
	base := float64(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).UnixMilli())
	ts := time.UnixMilli(int64(base - 8*3_600_000)).UTC()
	dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-th-1.jsonl")
	meta := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"th-1","cwd":"/w","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
	if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, ts, ts); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		started float64
		want    int
	}{{"woken", base - 4_000, 1}, {"later /new", base - 10*60_000, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			now := base
			f := NewCodexSessionFinder(CodexSessionFinderDeps{
				Home: home,
				Now:  func() float64 { return now },
				Processes: func() ([]CodexProcess, error) {
					return []CodexProcess{{PaneID: "t1", Started: tc.started, Resume: "th-1"}}, nil
				},
				Threads: func() ([]CodexThread, error) { return nil, nil },
				Zone:    time.UTC,
			})
			f.NoteLeft("t1", "th-1", now)
			now += 1_000
			got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil)
			if len(got) != tc.want || (tc.want == 1 && got[0].SessionID != "th-1") {
				t.Fatalf("Find = %+v, want %d match of th-1", got, tc.want)
			}
			if f.LeftSession("t1", "th-1") == (tc.want == 1) {
				t.Fatalf("LeftSession = %v", f.LeftSession("t1", "th-1"))
			}
		})
	}
}

// A pane noted leaving a thread its Codex goes on writing gets it back: the
// screen taken for /new was not one (Discord: lingran).
func TestCodexSessionFinderLeftThreadStillWrittenComesBack(t *testing.T) {
	home := t.TempDir()
	now := float64(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).UnixMilli())
	ts := time.UnixMilli(int64(now - 60_000)).UTC()
	dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-old-1.jsonl")
	meta := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"old-1","cwd":"/w","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
	if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	touch := func(at float64) {
		m := time.UnixMilli(int64(at))
		if err := os.Chtimes(p, m, m); err != nil {
			t.Fatal(err)
		}
	}
	touch(now - 1_000)
	f := NewCodexSessionFinder(CodexSessionFinderDeps{
		Home:      home,
		Now:       func() float64 { return now },
		Processes: func() ([]CodexProcess, error) { return []CodexProcess{{PaneID: "t1", Started: now - 120_000}}, nil },
		Threads:   func() ([]CodexThread, error) { return nil, nil },
		Zone:      time.UTC,
	})
	pane := []CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}
	f.NoteLeft("t1", "old-1", now)
	now += 2_000
	touch(now - 500) // the leaving's own last write
	if got := f.Find(pane, nil, nil, nil); len(got) != 0 {
		t.Fatalf("re-attached on the leaving's own write: %+v", got)
	}
	now += 40_000
	touch(now)
	got := f.Find(pane, nil, nil, nil)
	if len(got) != 1 || got[0].PaneID != "t1" || got[0].SessionID != "old-1" {
		t.Fatalf("Find = %+v, want old-1 back", got)
	}
	if f.LeftSession("t1", "old-1") {
		t.Fatal("still noted as left")
	}
}

// A working Codex pane no process speaks for (Windows) whose thread began
// before this server first saw the pane (Alma restarted under it) gets the
// thread it is writing; another pane waiting in the folder, an idle pane, or
// a Codex Alma itself just started on a prompt do not (X: @lingran7031).
func TestCodexSessionFinderWorkingPaneGetsOlderThreadWithoutProcesses(t *testing.T) {
	home := t.TempDir()
	now := float64(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).UnixMilli())
	began := time.UnixMilli(int64(now - 35*60_000)).UTC()
	dir := filepath.Join(home, ".codex", "sessions", began.Format("2006"), began.Format("01"), began.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := `D:\AI work\ANSI`
	p := filepath.Join(dir, "rollout-"+began.Format("2006-01-02T15-04-05")+"-old-1.jsonl")
	meta := `{"timestamp":"` + began.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"old-1","cwd":"D:\\AI work\\ANSI","timestamp":"` + began.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
	if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	touch := func(at float64) {
		m := time.UnixMilli(int64(at))
		if err := os.Chtimes(p, m, m); err != nil {
			t.Fatal(err)
		}
	}
	finder := func(clock *float64) *CodexSessionFinder {
		return NewCodexSessionFinder(CodexSessionFinderDeps{
			Home:      home,
			Now:       func() float64 { return *clock },
			Processes: func() ([]CodexProcess, error) { return nil, nil },
			Threads:   func() ([]CodexThread, error) { return nil, nil },
			Zone:      time.UTC,
		})
	}
	working := CodexPane{PaneID: "hct3s", Agent: "codex", Cwd: cwd, Status: "working"}

	t.Run("working alone", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock)
		got := f.Find([]CodexPane{working}, nil, nil, nil)
		if len(got) != 1 || got[0].PaneID != "hct3s" || got[0].SessionID != "old-1" {
			t.Fatalf("Find = %+v, want old-1 for hct3s", got)
		}
	})
	t.Run("not written since", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock - 120_000)
		if got := f.Find([]CodexPane{working}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("Find = %+v, want none for a thread not written since", got)
		}
	})
	t.Run("idle", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock)
		idle := working
		idle.Status = "idle"
		if got := f.Find([]CodexPane{idle}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("Find = %+v, want none for an idle pane", got)
		}
	})
	t.Run("folder-mate waiting", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock)
		mate := CodexPane{PaneID: "hct3t", Agent: "codex", Cwd: cwd, Status: "working"}
		if got := f.Find([]CodexPane{working, mate}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("Find = %+v, want none with a folder-mate waiting", got)
		}
	})
	t.Run("named folder-mate", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock)
		mate := CodexPane{PaneID: "hct3t", Agent: "codex", Cwd: cwd, Status: "working", Session: &CodexPaneSession{Agent: "codex", Value: "other"}}
		got := f.Find([]CodexPane{working, mate}, nil, nil, nil)
		if len(got) != 1 || got[0].SessionID != "old-1" {
			t.Fatalf("Find = %+v, want old-1 (the folder-mate has its own)", got)
		}
	})
	t.Run("claimed", func(t *testing.T) {
		clock := now
		f := finder(&clock)
		touch(clock)
		mate := CodexPane{PaneID: "hct3t", Agent: "codex", Cwd: cwd, Status: "working", Session: &CodexPaneSession{Agent: "codex", Value: "old-1"}}
		if got := f.Find([]CodexPane{working, mate}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("Find = %+v, want none: another pane shows old-1", got)
		}
	})
	t.Run("Alma started it", func(t *testing.T) {
		defer ForgetCodexPrompts()
		clock := now
		f := finder(&clock)
		touch(clock)
		NoteCodexPrompt("hct3s", "Fix the login race", clock)
		if got := f.Find([]CodexPane{working}, nil, nil, nil); len(got) != 0 {
			t.Fatalf("Find = %+v, want none: Alma started this Codex on a new thread", got)
		}
	})
}

// What Alma typed into a new Codex pane names its thread among several begun
// in one folder with no processes to tell them apart (Windows): the
// handoff's and a lead thread's Codex (X: @lingran7031).
func TestCodexSessionFinderToldPromptWithoutProcesses(t *testing.T) {
	defer ForgetCodexPrompts()
	home := t.TempDir()
	now := float64(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).UnixMilli())
	cwd := `D:\AI work\ANSI`
	write := func(id, ask string, at float64) {
		ts := time.UnixMilli(int64(at)).UTC()
		dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
		body := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"D:\\AI work\\ANSI","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n" +
			`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"user_message","message":` + strconv.Quote(ask) + `}}` + "\n"
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		m := time.UnixMilli(int64(at))
		if err := os.Chtimes(p, m, m); err != nil {
			t.Fatal(err)
		}
	}
	clock := now
	f := NewCodexSessionFinder(CodexSessionFinderDeps{
		Home:      home,
		Now:       func() float64 { return clock },
		Processes: func() ([]CodexProcess, error) { return nil, nil },
		Threads:   func() ([]CodexThread, error) { return nil, nil },
		Zone:      time.UTC,
	})
	a := CodexPane{PaneID: "hct3s", Agent: "codex", Cwd: cwd, Status: "working"}
	b := CodexPane{PaneID: "hct3t", Agent: "codex", Cwd: cwd, Status: "working"}
	if got := f.Find([]CodexPane{a, b}, nil, nil, nil); len(got) != 0 {
		t.Fatalf("Find = %+v before any thread", got)
	}
	NoteCodexPrompt("hct3s", "This conversation continues one handed off from 「直接放置可冲断」", clock)
	NoteCodexPrompt("hct3t", "只读监听现场网关与 PLC", clock)
	clock += 5_000
	write("thread-b", "只读监听现场网关与 PLC", clock-2_000)
	write("thread-a", "This conversation continues one handed off from 「直接放置可冲断」", clock-1_000)
	got := f.Find([]CodexPane{a, b}, nil, nil, nil)
	want := map[string]string{"hct3s": "thread-a", "hct3t": "thread-b"}
	if len(got) != 2 {
		t.Fatalf("Find = %+v, want %v", got, want)
	}
	for _, n := range got {
		if want[n.PaneID] != n.SessionID {
			t.Fatalf("Find = %+v, want %v", got, want)
		}
	}
}

// A fresh `codex --no-daemon` tab sitting at an empty prompt must not bind to
// an older session updated in the same folder by another client, while still
// binding once it creates its own rollout or opens/resumes a session (#373).
func TestCodexSessionFinderEmptyNoDaemonTabIgnoresOlderActiveSession(t *testing.T) {
	now := float64(time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC).UnixMilli())
	writeRollout := func(t *testing.T, home, id string, beganMs, writtenMs float64) string {
		t.Helper()
		ts := time.UnixMilli(int64(beganMs)).UTC()
		dir := filepath.Join(home, ".codex", "sessions", ts.Format("2006"), ts.Format("01"), ts.Format("02"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollout-"+ts.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
		meta := `{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"/w","timestamp":"` + ts.Format(time.RFC3339Nano) + `","originator":"codex-tui"}}` + "\n"
		if err := os.WriteFile(p, []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.UnixMilli(int64(writtenMs))
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	const otherID = "01a18dc8-bc13-7761-8ba1-d864c3c68b4d"
	otherBegan := now - 11*3_600_000
	tabStarted := now - 30_000

	t.Run("ParseCodexCommand records --no-daemon", func(t *testing.T) {
		p, ok := ParseCodexCommand("/opt/homebrew/bin/codex --no-daemon TERM=xterm HC_TERMINAL_ID=t1 HOME=/u")
		if !ok || p.PaneID != "t1" || p.Resume != "" || p.Resumed || !strings.Contains(jsonx.MarshalString(p.JSON()), `"noDaemon":true`) {
			t.Fatalf("ParseCodexCommand(--no-daemon) = %+v (%s), %v", p, jsonx.MarshalString(p.JSON()), ok)
		}
		if pEnv, ok := ParseCodexCommand("/opt/homebrew/bin/codex FOO=--no-daemon HC_TERMINAL_ID=t1"); !ok || strings.Contains(jsonx.MarshalString(pEnv.JSON()), `"noDaemon"`) {
			t.Fatalf("env FOO=--no-daemon must not set noDaemon: %s, %v", jsonx.MarshalString(pEnv.JSON()), ok)
		}
	})

	for _, withRegistry := range []bool{false, true} {
		name := "rollout files"
		if withRegistry {
			name = "registry"
		}
		t.Run("empty --no-daemon tab stays unbound/"+name, func(t *testing.T) {
			home := t.TempDir()
			writeRollout(t, home, otherID, otherBegan, now-1_000)
			clock := now
			psLine := "  501 " + time.UnixMilli(int64(tabStarted)).UTC().Format("Mon Jan _2 15:04:05 2006") +
				"     /opt/homebrew/bin/codex --no-daemon TERM=xterm HC_TERMINAL_ID=t1 HOME=/u\n"
			procs := ParseCodexPs(psLine, nil, time.UTC)
			var threads []CodexThread
			if withRegistry {
				threads = []CodexThread{{ID: otherID, Cwd: "/w", Created: otherBegan, Updated: now - 1_000}}
			}
			f := NewCodexSessionFinder(CodexSessionFinderDeps{
				Home:      home,
				Now:       func() float64 { return clock },
				Processes: func() ([]CodexProcess, error) { return procs, nil },
				Threads:   func() ([]CodexThread, error) { return threads, nil },
				Zone:      time.UTC,
			})
			if got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 0 {
				t.Fatalf("empty --no-daemon tab unexpectedly bound to %+v", got)
			}

			// Once the user sends a first message and creates a new rollout, it binds.
			clock = now + 10_000
			writeRollout(t, home, "own-new", clock-1_000, clock-1_000)
			got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil)
			if len(got) != 1 || got[0].PaneID != "t1" || got[0].SessionID != "own-new" {
				t.Fatalf("Find after first message = %+v, want own-new", got)
			}
		})
	}

	t.Run("interactive /resume in --no-daemon binds once rollout is opened", func(t *testing.T) {
		home := t.TempDir()
		otherPath := writeRollout(t, home, otherID, otherBegan, now-1_000)
		psLine := "  501 " + time.UnixMilli(int64(tabStarted)).UTC().Format("Mon Jan _2 15:04:05 2006") +
			"     /opt/homebrew/bin/codex --no-daemon TERM=xterm HC_TERMINAL_ID=t1 HOME=/u\n"
		procs := ParseCodexPs(psLine, map[string]string{"501": otherPath}, time.UTC)
		f := NewCodexSessionFinder(CodexSessionFinderDeps{
			Home:      home,
			Now:       func() float64 { return now },
			Processes: func() ([]CodexProcess, error) { return procs, nil },
			Threads:   func() ([]CodexThread, error) { return nil, nil },
			Zone:      time.UTC,
		})
		got := f.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil)
		if len(got) != 1 || got[0].SessionID != otherID {
			t.Fatalf("Find with open resumed rollout = %+v, want %s", got, otherID)
		}
	})

	t.Run("explicit --no-daemon resume still binds", func(t *testing.T) {
		home := t.TempDir()
		writeRollout(t, home, otherID, otherBegan, now-1_000)
		psExplicit := "  502 " + time.UnixMilli(int64(tabStarted)).UTC().Format("Mon Jan _2 15:04:05 2006") +
			"     /opt/homebrew/bin/codex --no-daemon resume " + otherID + " HC_TERMINAL_ID=t1\n"
		fExplicit := NewCodexSessionFinder(CodexSessionFinderDeps{
			Home:      home,
			Now:       func() float64 { return now },
			Processes: func() ([]CodexProcess, error) { return ParseCodexPs(psExplicit, nil, time.UTC), nil },
			Threads:   func() ([]CodexThread, error) { return nil, nil },
			Zone:      time.UTC,
		})
		if got := fExplicit.Find([]CodexPane{{PaneID: "t1", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 1 || got[0].SessionID != otherID {
			t.Fatalf("Find explicit resume = %+v, want %s", got, otherID)
		}

		psLast := "  503 " + time.UnixMilli(int64(tabStarted)).UTC().Format("Mon Jan _2 15:04:05 2006") +
			"     /opt/homebrew/bin/codex --no-daemon resume --last HC_TERMINAL_ID=t2\n"
		fLast := NewCodexSessionFinder(CodexSessionFinderDeps{
			Home:      home,
			Now:       func() float64 { return now },
			Processes: func() ([]CodexProcess, error) { return ParseCodexPs(psLast, nil, time.UTC), nil },
			Threads:   func() ([]CodexThread, error) { return nil, nil },
			Zone:      time.UTC,
		})
		if got := fLast.Find([]CodexPane{{PaneID: "t2", Agent: "codex", Cwd: "/w"}}, nil, nil, nil); len(got) != 1 || got[0].SessionID != otherID {
			t.Fatalf("Find resume --last = %+v, want %s", got, otherID)
		}
	})
}
