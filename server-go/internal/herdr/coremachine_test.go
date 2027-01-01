package herdr

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestCoreMachineGolden runs testdata/coremachine-cases.json step by step
// and compares each line to testdata/coremachine-golden.jsonl, which
// electron/herdr/coremachine.golden.test.ts writes from core-machine.ts
// (HERDR_GOLDEN_UPDATE=1).
func TestCoreMachineGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/coremachine-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/coremachine-golden.jsonl")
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
		line.Set("out", cmRun(t, dir, ccFill(raw, dir)))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

func cmText(v any) string {
	if l, ok := v.([]any); ok {
		parts := make([]string, len(l))
		for i, x := range l {
			parts[i] = ccStr(x)
		}
		return strings.Join(parts, "\n")
	}
	return ccStr(v)
}

func cmNums(v any) []float64 {
	var out []float64
	for _, x := range asList(v) {
		out = append(out, ccNum(x))
	}
	return out
}

func cmStat(s FileStat) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("mtimeMs", s.MtimeMs)
	o.Set("size", s.Size)
	return o
}

func cmClaude(s ClaudeRemoteSession) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("id", s.ID)
	if s.HasCwd {
		o.Set("cwd", s.Cwd)
	} else {
		o.Set("cwd", nil)
	}
	o.Set("dir", s.Dir)
	return o
}

func cmLook(l *MachineLook) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("skew", l.Skew)
	o.Set("home", l.Home)
	codex := []any{}
	for _, p := range l.Codex {
		codex = append(codex, p.JSON())
	}
	o.Set("codex", codex)
	files := func(m *ordMap[string, FileStat]) []any {
		out := []any{}
		m.Each(func(f string, s FileStat) { out = append(out, []any{f, cmStat(s)}) })
		return out
	}
	o.Set("files", files(l.Files))
	claude := []any{}
	l.Claude.Each(func(pid float64, s ClaudeRemoteSession) { claude = append(claude, []any{pid, cmClaude(s)}) })
	o.Set("claude", claude)
	o.Set("realHome", l.RealHome)
	o.Set("tmp", l.Tmp)
	starts := []any{}
	l.PiStarts.Each(func(pid, at float64) { starts = append(starts, []any{pid, at}) })
	o.Set("piStarts", starts)
	sessions := []any{}
	l.PiSessions.Each(func(pid float64, s PiRemoteSession) {
		v := jsonx.NewObject()
		v.Set("id", s.ID)
		if s.TerminalID != "" {
			v.Set("terminalId", s.TerminalID)
		} else {
			v.Set("terminalId", nil)
		}
		v.Set("at", s.At)
		sessions = append(sessions, []any{pid, v})
	})
	o.Set("piSessions", sessions)
	o.Set("piFiles", files(l.PiFiles))
	agy := []any{}
	l.Agy.Each(func(a string, r AgyRemote) {
		v := jsonx.NewObject()
		v.Set("id", r.ID)
		v.Set("root", r.Root)
		agy = append(agy, []any{a, v})
	})
	o.Set("agy", agy)
	panes := []any{}
	for _, a := range l.AgyPanes {
		panes = append(panes, a)
	}
	o.Set("agyPanes", panes)
	return o
}

func cmErr(err error) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("error", err.Error())
	return o
}

func cmCodexPanes(v any) []herdrtranscript.CodexPane {
	var out []herdrtranscript.CodexPane
	for _, p := range asList(v) {
		cp := herdrtranscript.CodexPane{
			PaneID: ccStr(ccGet(p, "pane_id")),
			Cwd:    ccStr(ccGet(p, "cwd")),
			Agent:  ccStr(ccGet(p, "agent")),
			Status: ccStr(ccGet(p, "agent_status")),
		}
		if s, _ := ccGet(p, "agent_session").(*jsonx.Object); s != nil {
			cp.Session = &herdrtranscript.CodexPaneSession{Agent: ccStr(s.Val("agent")), Value: ccStr(s.Val("value"))}
		}
		out = append(out, cp)
	}
	return out
}

func cmPiPanes(v any) []RemotePiPane {
	var out []RemotePiPane
	for _, p := range asList(v) {
		rp := RemotePiPane{
			PaneID:   ccStr(ccGet(p, "pane_id")),
			Agent:    ccStr(ccGet(p, "agent")),
			Cwd:      ccStr(ccGet(p, "cwd")),
			Pid:      ccNum(ccGet(p, "pid")),
			Launched: ccStr(ccGet(p, "launched")),
			Ext:      ccStr(ccGet(p, "ext")),
			Session:  ccStr(ccGet(ccGet(p, "agent_session"), "value")),
		}
		if l, ok := ccGet(p, "argv").([]any); ok {
			rp.Argv = []string{}
			for _, a := range l {
				rp.Argv = append(rp.Argv, ccStr(a))
			}
		}
		out = append(out, rp)
	}
	return out
}

var (
	cmHeadRe = regexp.MustCompile(`^head -n 1 '(.+)'$`)
	cmCopyRe = regexp.MustCompile(`^f='(.+?)'; .*tail -c \+(\d+) "\$f" \| head -c (\d+)$`)
)

func cmRun(t *testing.T, dir string, c any) []any {
	out := []any{}
	var mu sync.Mutex
	clock := 0.0
	files := map[string]string{}
	look := ""
	var answers []any
	calls := []string{}
	exec := func(_, line string, _ int) (MachineResult, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, line)
		ok := func(b []byte) (MachineResult, error) { return MachineResult{Code: 0, Stdout: b}, nil }
		for _, a := range answers {
			pair := asList(a)
			if !strings.Contains(line, ccStr(pair[0])) {
				continue
			}
			ans := pair[1]
			if msg := ccStr(ccGet(ans, "throw")); msg != "" {
				return MachineResult{}, errors.New(msg)
			}
			code := 0
			if o, _ := ans.(*jsonx.Object); o != nil && o.Has("code") {
				if v := o.Val("code"); v == nil {
					code = -1
				} else {
					code = int(ccNum(v))
				}
			}
			return MachineResult{Code: code, Stdout: []byte(ccStr(ccGet(ans, "text")))}, nil
		}
		if strings.Contains(line, "pgrep codex") {
			return ok([]byte(look))
		}
		if m := cmHeadRe.FindStringSubmatch(line); m != nil {
			f, has := files[m[1]]
			if !has {
				return MachineResult{Code: 1}, nil
			}
			return ok([]byte(f[:strings.IndexByte(f, '\n')+1]))
		}
		if m := cmCopyRe.FindStringSubmatch(line); m != nil {
			f, has := files[m[1]]
			if !has {
				return MachineResult{Code: 3}, nil
			}
			buf := []byte(f)
			from, _ := strconv.Atoi(m[2])
			from--
			n, _ := strconv.Atoi(m[3])
			end := min(from+n, len(buf))
			from = min(from, len(buf))
			var b bytes.Buffer
			b.WriteString(strconv.Itoa(len(buf)) + "\n")
			b.Write(buf[from:end])
			return ok(b.Bytes())
		}
		return MachineResult{Code: 127}, nil
	}
	var machine *RemoteMachine
	for _, step := range asList(ccGet(c, "steps")) {
		kind := ccKeys(step)[0]
		v := ccGet(step, kind)
		switch kind {
		case "machineOf":
			res := []any{}
			for _, a := range asList(v) {
				if m := MachineOf(ccStr(a)); m != "" {
					res = append(res, m)
				} else {
					res = append(res, nil)
				}
			}
			out = append(out, res)
		case "remoteAddress":
			res := []any{}
			for _, p := range asList(v) {
				l := asList(p)
				res = append(res, RemoteAddress(ccStr(l[0]), ccStr(l[1])))
			}
			out = append(out, res)
		case "script":
			agy, _ := ccGet(v, "agy").(bool)
			out = append(out, LookScript(cmNums(ccGet(v, "claude")), cmNums(ccGet(v, "pi")), agy))
		case "parse":
			side := map[string]bool{}
			for _, f := range asList(ccGet(v, "side")) {
				side[ccStr(f)] = true
			}
			l := ParseLook(cmText(ccGet(v, "text")), ccStr(ccGet(v, "machine")), ccNum(ccGet(v, "localNow")), func(f string) bool { return side[f] })
			out = append(out, cmLook(l))
		case "mirrorPath":
			l := asList(v)
			out = append(out, MirrorPath(ccStr(l[0]), ccStr(l[1]), ccStr(l[2])))
		case "look":
			mu.Lock()
			look = cmText(v)
			mu.Unlock()
		case "files":
			mu.Lock()
			for _, f := range ccKeys(v) {
				if s := ccGet(v, f); s == nil {
					delete(files, f)
				} else {
					files[f] = ccStr(s)
				}
			}
			mu.Unlock()
		case "answers":
			mu.Lock()
			answers = asList(v)
			mu.Unlock()
		case "write":
			p := filepath.Join(dir, ccStr(ccGet(v, "path")))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(ccStr(ccGet(v, "text"))), 0o644); err != nil {
				t.Fatal(err)
			}
		case "read":
			b, err := os.ReadFile(filepath.Join(dir, ccStr(v)))
			if err != nil {
				out = append(out, nil)
			} else {
				out = append(out, jsonx.DecodeUTF8(b))
			}
		case "sync":
			if err := SyncCopy(exec, "box", ccStr(ccGet(v, "remote")), filepath.Join(dir, ccStr(ccGet(v, "local")))); err != nil {
				out = append(out, cmErr(err))
			} else {
				out = append(out, "ok")
			}
		case "clock":
			mu.Lock()
			clock = ccNum(v)
			mu.Unlock()
		case "tick":
			mu.Lock()
			clock += ccNum(v)
			mu.Unlock()
		case "machine":
			machine = NewRemoteMachine(ccStr(v), exec, filepath.Join(dir, "mirror"), func() float64 {
				mu.Lock()
				defer mu.Unlock()
				return clock
			}, time.UTC)
		case "refresh":
			agy, _ := ccGet(v, "agy").(bool)
			machine.Refresh(cmNums(ccGet(v, "claude")), cmNums(ccGet(v, "pi")), agy)
			o := jsonx.NewObject()
			o.Set("unreadable", machine.Unreadable())
			o.Set("looked", machine.Looked())
			if h := machine.Home(); h != "" {
				o.Set("home", h)
			} else {
				o.Set("home", nil)
			}
			out = append(out, o)
		case "codexFind":
			var held map[string]bool
			if l := asList(ccGet(v, "held")); l != nil {
				held = map[string]bool{}
				for _, id := range l {
					held[ccStr(id)] = true
				}
			}
			res := []any{}
			for _, n := range machine.Codex.Find(cmCodexPanes(ccGet(v, "panes")), nil, nil, held) {
				o := jsonx.NewObject()
				o.Set("paneId", n.PaneID)
				o.Set("sessionId", n.SessionID)
				res = append(res, o)
			}
			out = append(out, res)
		case "piFind":
			var heldBy func(kind, id string) (string, bool)
			if h, _ := ccGet(v, "held").(*jsonx.Object); h != nil {
				heldBy = func(kind, id string) (string, bool) {
					if !h.Has(kind + ":" + id) {
						return "", false
					}
					return ccStr(h.Val(kind + ":" + id)), true
				}
			}
			res := []any{}
			for _, f := range machine.PiFind(cmPiPanes(ccGet(v, "panes")), heldBy) {
				o := jsonx.NewObject()
				o.Set("paneId", f.PaneID)
				o.Set("value", f.Value)
				if f.By != "" {
					o.Set("by", f.By)
				}
				res = append(res, o)
			}
			out = append(out, res)
		case "piSession":
			l := asList(v)
			if s := machine.PiSession(ccNum(l[0]), ccStr(l[1])); s != "" {
				out = append(out, s)
			} else {
				out = append(out, nil)
			}
		case "claudeSession":
			if s, ok := machine.ClaudeSession(ccNum(v)); ok {
				out = append(out, cmClaude(s))
			} else {
				out = append(out, nil)
			}
		case "agySession":
			if s := machine.AgySession(ccStr(v)); s != "" {
				out = append(out, s)
			} else {
				out = append(out, nil)
			}
		case "transcript":
			f, err := machine.TranscriptPath(ccStr(ccGet(v, "agent")), ccStr(ccGet(v, "id")), ccStr(ccGet(v, "claudeDir")))
			switch {
			case err != nil:
				out = append(out, cmErr(err))
			case f == "":
				out = append(out, nil)
			default:
				out = append(out, f)
			}
		case "mirror":
			f, err := machine.Mirror(ccStr(ccGet(v, "agent")), ccStr(ccGet(v, "id")), ccStr(ccGet(v, "claudeDir")))
			switch {
			case err != nil:
				out = append(out, cmErr(err))
			case f == "":
				out = append(out, nil)
			default:
				b, _ := os.ReadFile(f)
				o := jsonx.NewObject()
				o.Set("file", f)
				o.Set("text", jsonx.DecodeUTF8(b))
				out = append(out, o)
			}
		case "calls":
			mu.Lock()
			res := []any{}
			for _, l := range calls {
				if strings.Contains(l, "pgrep codex") {
					l = "LOOK"
				}
				res = append(res, l)
			}
			calls = calls[:0]
			mu.Unlock()
			out = append(out, res)
		default:
			t.Fatalf("unknown step %s", kind)
		}
	}
	return out
}

// TestCoreMachineConcurrentRefresh: callers that arrive while a look is
// under way wait for it instead of asking the machine again.
func TestCoreMachineConcurrentRefresh(t *testing.T) {
	var mu sync.Mutex
	looks := 0
	release := make(chan struct{})
	exec := func(_, line string, _ int) (MachineResult, error) {
		if strings.Contains(line, "pgrep codex") {
			mu.Lock()
			looks++
			mu.Unlock()
			<-release
			return MachineResult{Stdout: []byte("now 1800000000\nhome /h\n")}, nil
		}
		return MachineResult{Code: 127}, nil
	}
	m := NewRemoteMachine("box", exec, t.TempDir(), func() float64 { return 1_800_000_000_000 }, time.UTC)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Refresh(nil, nil, false)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if looks != 1 || m.Home() != "/h" || m.Unreadable() {
		t.Fatalf("looks=%d home=%q unreadable=%v", looks, m.Home(), m.Unreadable())
	}
}

func TestCoreMachineMirrorAgyWithFull(t *testing.T) {
	sid := "7d1c3b52-6a0e-4c4f-9a51-2f3e8d9b0a11"
	remoteDir := "/home/u/.gemini/antigravity-cli/brain/" + sid + "/.system_generated/logs"
	remoteCompact := remoteDir + "/transcript.jsonl"
	remoteFull := remoteDir + "/transcript_full.jsonl"

	fullText := "_spool\n" + strings.Repeat("remote full line\n", 120) + "tail"
	compactBody := `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-15T10:00:01Z","content":"_spool\n<truncated 2040 bytes>\ntail","truncated_fields":["content"]}` + "\n"
	fullBody := `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-15T10:00:01Z","content":` + jsonx.MarshalString(fullText) + `}` + "\n"
	files := map[string]string{
		remoteCompact: compactBody,
		remoteFull:    fullBody,
	}
	copyRe := regexp.MustCompile(`^f='([^']+)'; .*tail -c \+(\d+) "\$f" \| head -c (\d+)$`)
	exec := func(_, line string, _ int) (MachineResult, error) {
		if strings.Contains(line, "/.system_generated/logs/transcript.jsonl") && strings.Contains(line, "ls -t") {
			return MachineResult{Stdout: []byte("N " + remoteCompact + "\n")}, nil
		}
		if m := copyRe.FindStringSubmatch(line); m != nil {
			body, ok := files[m[1]]
			if !ok {
				return MachineResult{Code: 3}, nil
			}
			from, _ := strconv.Atoi(m[2])
			limit, _ := strconv.Atoi(m[3])
			buf := []byte(body)
			start := from - 1
			if start > len(buf) {
				start = len(buf)
			}
			end := start + limit
			if end > len(buf) {
				end = len(buf)
			}
			var out bytes.Buffer
			out.WriteString(strconv.Itoa(len(buf)) + "\n")
			out.Write(buf[start:end])
			return MachineResult{Stdout: out.Bytes()}, nil
		}
		return MachineResult{Code: 127}, nil
	}

	m := NewRemoteMachine("box", exec, t.TempDir(), func() float64 { return 1_800_000_000_000 }, time.UTC)
	local, err := m.Mirror("agy", sid, "")
	if err != nil || local == "" {
		t.Fatalf("Mirror(agy) = %q, err=%v", local, err)
	}
	if _, err := os.Stat(herdrtranscript.AgyFullPath(local)); err != nil {
		t.Fatalf("mirrored transcript_full.jsonl missing beside %s: %v", local, err)
	}
	tr := herdrtranscript.Transcript{Path: local, Format: herdrtranscript.Agy}
	page, err := tr.ReadBefore(-1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Text != fullText {
		t.Fatalf("mirrored agy transcript stayed truncated: %+v", page.Items)
	}
}
