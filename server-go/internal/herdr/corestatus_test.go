package herdr

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestClaudeDoneWithBackgroundShell(t *testing.T) {
	dir := t.TempDir()
	ccWrite(t, dir, obj(
		".claude/sessions/100.json", `{"pid":100,"sessionId":"aaaa1111-0000-0000","cwd":"/w/a","status":"idle","statusUpdatedAt":1000000002000}`,
		".claude/projects/-w-a/aaaa1111-0000-0000.jsonl", `{"type":"assistant","message":{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"},"timestamp":"2001-09-09T01:46:41.000Z"}`,
	), nil)
	clock := 1000000005000.0
	now := func() float64 { return clock }
	cc := NewCoreClaude(CoreClaudeDeps{Home: dir, Now: now})
	sessions := NewCoreSessions(CoreSessionsDeps{Home: dir, Claude: cc, Now: now})
	var answer func(string, string)
	s := NewCoreStatus(CoreStatusDeps{Home: dir, Claude: cc, Sessions: sessions, Now: now,
		ReadScreen: func(_ string, f func(string, string)) { answer = f }})
	look := func(at float64, want string) {
		t.Helper()
		term := obj("address", "t1", "pid", 10.0, "foreground", obj("pid", 100.0, "argv", []any{"claude"}, "cwd", "/w/a"),
			"status", obj("app", "claude", "state", "working"), "status_ms", at)
		s.InferStatus([]*jsonx.Object{term})
		if got := CoreStatusOf(term, "claude", false); got != want {
			t.Fatalf("got %s, want %s: %s", got, want, jsonx.MarshalString(term))
		}
		if want == "done" && term.Val("status_ms") != 1000000002000.0 {
			t.Fatalf("completion moved from Claude's idle time: %v", term.Val("status_ms"))
		}
	}
	const started = 1000000000000.0
	const box = "──────────\n❯ \n──────────\n  1 background shell"
	look(started, "working")
	late := answer
	for _, screen := range []string{
		"",
		box + " · esc to interrupt",
		"✻ Thinking… (12s · esc to interrupt)\n" + box,
		box + "\n❯ 1. Yes\n  2. No\nEsc to cancel",
		strings.Replace(box, "❯ ", "❯ draft", 1),
		"The hint says esc to interrupt.\n" + box,
	} {
		clock += 2500
		answer = nil
		look(started, "working")
		if answer == nil {
			t.Fatal("missing screen request")
		}
		if late != nil {
			late("t1", box)
			late = nil
		}
		answer("t1", screen)
	}
	look(started, "done")
	// An unrelated transcript write must not cause another working → done.
	file := filepath.Join(dir, ".claude/projects/-w-a/aaaa1111-0000-0000.jsonl")
	appendTo(t, file, "\n"+`{"type":"user","isSidechain":true}`)
	clock += 2500
	look(started, "done")
	// The next send can reach hc before the session or transcript changes.
	look(clock, "working")
}

// TestCoreStatusGolden runs testdata/corestatus-cases.json the way
// electron/herdr/corestatus.golden.test.ts runs it through HerdrCoreSource,
// and compares the output to its golden, byte for byte.
func TestCoreStatusGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/corestatus-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/corestatus-golden.jsonl")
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
	for i, raw := range cases {
		dir := filepath.Join(root, "c"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := jsonx.NewObject()
		line.Set("name", ccGet(raw, "name"))
		line.Set("out", cstRun(t, dir, ccFill(raw, dir)))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

func cstRun(t *testing.T, dir string, c any) any {
	ccWrite(t, dir, ccGet(c, "files"), ccGet(c, "mtimes"))
	var step any
	screens := map[string]string{}
	var reads, claudeReads, piReads []string
	var statusReads []func()
	var labels []any
	procAsks := 0
	var ps any
	dead := func(pid float64) bool {
		for _, d := range asList(ccGet(step, "dead")) {
			if ccNum(d) == pid {
				return true
			}
		}
		return false
	}
	label := func(address string, l *jsonx.Object) { labels = append(labels, []any{address, l}) }
	now := func() float64 { return ccNum(ccGet(step, "now")) }
	windows := ccGet(c, "windows") == true
	step = asList(ccGet(c, "steps"))[0]
	cc := NewCoreClaude(CoreClaudeDeps{
		Home:         dir,
		Windows:      windows,
		ConfigDirs:   func() []string { return []string{} },
		AskProcesses: func() { procAsks++ },
		ReadScreen: func(address string) {
			reads = append(reads, address)
			claudeReads = append(claudeReads, address)
		},
		Label: label,
		Alive: func(pid int) bool { return !dead(float64(pid)) },
		Now:   now,
	})
	sessions := NewCoreSessions(CoreSessionsDeps{
		Home:     dir,
		Windows:  windows,
		Claude:   cc,
		Codex:    csCodex{answer: func() any { return ccGet(step, "codex") }, calls: &[]any{}},
		Machines: func() []NamedMachine { return nil },
		ReadPiScreen: func(address string) {
			reads = append(reads, address)
			piReads = append(piReads, address)
		},
		AskStart: func(float64) {},
		Label:    label,
		PidAlive: func(pid float64) bool { return !dead(pid) },
		Now:      now,
	})
	// Made once the clock is the case's: Alma began watching at the first step.
	s := NewCoreStatus(CoreStatusDeps{
		Home:     dir,
		Windows:  windows,
		Claude:   cc,
		Sessions: sessions,
		ReadScreen: func(address string, answer func(string, string)) {
			reads = append(reads, address)
			statusReads = append(statusReads, func() { answer(address, screens[address]) })
		},
		CodexHomes: func() []string { return []string{filepath.Join(dir, ".codex")} },
		Now:        now,
	})
	out := []any{}
	for _, st := range asList(ccGet(c, "steps")) {
		step = st
		if v := ccGet(st, "ps"); v != nil {
			ps = v
			cc.SetProcesses(ccProcesses(v))
		}
		sc := ccGet(st, "screens")
		for _, a := range ccKeys(sc) {
			screens[a] = ccStr(ccGet(sc, a))
		}
		reads, claudeReads, piReads, statusReads, labels, procAsks = []string{}, nil, nil, nil, []any{}, 0
		for _, rel := range asList(ccGet(st, "remove")) {
			os.Remove(filepath.Join(dir, ccStr(rel)))
		}
		ccWrite(t, dir, ccGet(st, "files"), ccGet(st, "mtimes"))
		terminals := []*jsonx.Object{}
		for _, x := range asList(ccGet(st, "terminals")) {
			terminals = append(terminals, x.(*jsonx.Object))
		}
		s.NoticeTitles(terminals)
		s.DropLeftStatus(terminals)
		sessions.FindSessions(terminals)
		s.InferStatus(terminals)
		each := []any{}
		for _, term := range terminals {
			o := jsonx.NewObject()
			o.Set("address", addressOf(term))
			o.Set("status", term.Val("status"))
			o.Set("status_ms", term.Val("status_ms"))
			each = append(each, o)
		}
		// Node's answers come after the look, as the promises settle.
		for _, a := range claudeReads {
			cc.ScreenRead(a, screens[a])
		}
		for _, a := range piReads {
			sessions.PiScreenRead(a, screens[a])
		}
		for _, answer := range statusReads {
			answer()
		}
		if procAsks > 0 {
			cc.SetProcesses(ccProcesses(ps))
		}
		o := jsonx.NewObject()
		o.Set("reads", reads)
		o.Set("labels", labels)
		o.Set("procAsks", float64(procAsks))
		o.Set("terminals", each)
		s.mu.Lock()
		o.Set("turns", ccSorted(s.turns, func(v *statusTurn) any {
			var state any
			if v.state != "" {
				state = v.state
			}
			return []any{v.file, v.mtime, v.size, v.written, v.turn.JSON(), state, v.since}
		}))
		o.Set("transcripts", ccSorted(s.transcripts, func(v transcriptAt) any { return []any{v.file, v.at} }))
		o.Set("asking", ccSorted(s.asking, func(v bool) any { return v }))
		o.Set("readAt", ccSorted(s.screenReadAt, func(v float64) any { return v }))
		o.Set("askedAt", ccSorted(s.screenAskedAt, func(v float64) any { return v }))
		o.Set("titles", ccSorted(s.titles, func(v any) any { return v }))
		s.mu.Unlock()
		out = append(out, o)
	}
	return out
}

// TestCoreStatusMirrorsNode: the parts of core-source.ts this port follows.
func TestCoreStatusMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "core-source.ts")
	for _, want := range []string{
		"const FIRST_SCREEN_AGENTS = new Set(['claude', 'codex']);",
		"const TRANSCRIPT_RECHECK_MS = 60_000;",
		"if (changed && this.shellHidesChildren) void this.refreshProcesses(true);",
		"if (!isShell(t) || !t.foreground?.pid || (t.pid && t.foreground.pid !== t.pid)) continue;",
		"if (!this.processes.size || this.agentUnderShell(t)) continue;",
		"const fresh = agent !== 'codex' || Date.now() - (known?.at ?? 0) < TRANSCRIPT_RECHECK_MS;",
		"if (reported && (reported === 'blocked' || this.agentOf(t) !== 'claude')) continue;",
		"const written = entry?.file === file ? Math.max(st.mtime, now) : st.mtime;",
		"if (state === 'done' && entry.written < this.startedAt) state = 'idle';",
		"else if (state === 'working' && entry.turn.toolPending && now - entry.written > 1_500) {",
		"return (s.status === 'idle' || s.status === 'shell') && s.statusAt ? s.statusAt : null;",
		"if ((this.screenReadAt.get(address) ?? 0) > now - 2_000) return;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("core-source.ts changed: %q gone", want)
		}
	}
}

// A spinner turning in an agent's title is no new program: on Windows each
// title change asked for the process list (X: @soidasoidakenvx).
func TestTitleProgramChanged(t *testing.T) {
	same := [][2]any{
		{"⠋ agy", "⠙ agy"},
		{"✳ Fix the login bug", "✶ Fix the login bug"},
		{"Thinking.", "Thinking..."},
		{nil, ""},
	}
	for _, c := range same {
		if TitleProgramChanged(c[0], c[1]) {
			t.Fatalf("%q → %q is a spinner's frame", c[0], c[1])
		}
	}
	changed := [][2]any{
		{"pwsh", "agy"},
		{"C:\\Users\\me\\proj", "✳ Claude Code"},
		{"", "agy"},
	}
	for _, c := range changed {
		if !TitleProgramChanged(c[0], c[1]) {
			t.Fatalf("%q → %q is another program", c[0], c[1])
		}
	}
}

// One process list at a time: an ask while one is under way waits for it
// instead of starting a second PowerShell (X: @soidasoidakenvx).
func TestAskProcessesOneAtATime(t *testing.T) {
	var queue []func()
	lists := 0
	src := NewCoreSource(nil, CoreSourceOptions{
		Windows:   true,
		Processes: func() (*Processes, error) { lists++; return &Processes{}, nil },
		Go:        func(f func()) { queue = append(queue, f) },
	})
	src.askProcesses()
	src.askProcesses()
	src.askProcesses()
	if len(queue) != 1 {
		t.Fatalf("%d lists started while one was under way", len(queue))
	}
	queue[0]()
	src.askProcesses()
	if len(queue) != 2 {
		t.Fatal("a list once the last is done")
	}
	queue[1]()
	if lists != 2 {
		t.Fatalf("lists %d", lists)
	}
}
