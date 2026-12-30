package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestCoreCall2Golden runs testdata/corecall2-cases.json the way
// electron/herdr/corecall2.golden.test.ts runs it through
// HerdrCoreSource.call, and compares the output to its golden, byte for
// byte.
func TestCoreCall2Golden(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	raw, err := os.ReadFile("testdata/corecall2-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/corecall2-golden.jsonl")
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
		line.Set("out", ccall2Run(dir, raw))
		esc := strings.Trim(jsonx.MarshalString(dir), `"`)
		got := strings.ReplaceAll(jsonx.MarshalString(line), esc, "@DIR@")
		if got != golden[i] {
			t.Errorf("case %d:\n go: %s\n ts: %s", i, got, golden[i])
		}
	}
}

// ccall2HC is the golden's fake hc: terminals whose screens and state change
// as the step says.
type ccall2HC struct {
	mu        sync.Mutex
	c, step   any
	terminals []any
	screens   *jsonx.Object
	gets      map[string]int
	calls     []any
	labels    []string
}

func (h *ccall2HC) find(address string) *jsonx.Object {
	for _, t := range h.terminals {
		if ccGet(t, "address") == address {
			return t.(*jsonx.Object)
		}
	}
	return nil
}

func ccall2Merge(t *jsonx.Object, set any) {
	o := objOf(jsonx.DeepClone(set))
	if o == nil {
		return
	}
	for _, k := range o.Keys() {
		t.Set(k, o.Val(k))
	}
}

func (h *ccall2HC) Call(method string, params any, timeout time.Duration) (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := objOf(jsonx.DeepClone(params))
	ms := float64(timeout.Milliseconds())
	term, _ := strAt(p, "terminal")
	notFound := &RPCError{Code: "not_found", Message: "no terminal " + term}
	switch method {
	case "hello":
		h.calls = append(h.calls, []any{"hello", ms})
		features := ccGet(h.c, "features")
		if features == nil {
			features = []any{"ansi"}
		}
		return obj("features", jsonx.DeepClone(features)), nil
	case "terminal.get":
		h.calls = append(h.calls, []any{"get", ms, term})
		t := h.find(term)
		if t == nil {
			return nil, notFound
		}
		h.gets[term]++
		if a := ccGet(ccGet(h.step, "after"), term); a != nil && float64(h.gets[term]) == ccNum(ccGet(a, "gets")) {
			ccall2Merge(t, ccGet(a, "set"))
		}
		return jsonx.DeepClone(t), nil
	case "terminal.read":
		format := val(p, "format")
		h.calls = append(h.calls, []any{"read", ms, term, val(p, "lines"), format})
		if h.find(term) == nil {
			return nil, notFound
		}
		for _, f := range asList(ccGet(h.step, "readFail")) {
			if f == term {
				return nil, errors.New("read failed")
			}
		}
		if format == "ansi" {
			if a := ccGet(ccGet(h.step, "ansi"), term); a != nil {
				return jsonx.DeepClone(a), nil
			}
			return obj("text", ""), nil
		}
		q := asList(h.screens.Val(term))
		if len(q) == 0 {
			return jsonx.NewObject(), nil
		}
		text := q[0]
		if len(q) > 1 {
			h.screens.Set(term, q[1:])
		}
		return obj("text", text), nil
	case "terminal.keys":
		h.calls = append(h.calls, []any{"keys", ms, term, val(p, "keys")})
		if h.find(term) == nil {
			return nil, notFound
		}
		return obj("ok", true), nil
	case "terminal.send":
		forced := val(p, "force") == true
		if forced {
			h.calls = append(h.calls, []any{"send", ms, term, val(p, "text"), "force"})
		} else {
			h.calls = append(h.calls, []any{"send", ms, term, val(p, "text")})
		}
		// hc types to a blocked program when forced.
		if e := asList(ccGet(h.step, "sendError")); len(e) == 2 && !(forced && ccStr(e[0]) == "blocked") {
			return nil, &RPCError{Code: ccStr(e[0]), Message: ccStr(e[1])}
		}
		return jsonx.DeepClone(ccGet(h.step, "send")), nil
	case "terminal.label":
		h.labels = append(h.labels, jsonx.MarshalString([]any{"label", ms, term, val(p, "labels")}))
		return jsonx.NewObject(), nil
	}
	h.calls = append(h.calls, []any{"unexpected", method})
	return nil, errors.New("unexpected " + method)
}

func (h *ccall2HC) Observe(terminal string, history int, timeout time.Duration) (CoreScreenRead, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, []any{"observe", terminal, float64(history), float64(timeout.Milliseconds())})
	o := ccGet(ccGet(h.step, "observe"), terminal)
	if o == nil {
		return CoreScreenRead{}, errors.New("no attach")
	}
	return CoreScreenRead{Data: ccStr(ccGet(o, "data")), Cols: int(ccNum(ccGet(o, "cols"))), Rows: int(ccNum(ccGet(o, "rows")))}, nil
}

func (h *ccall2HC) Type(terminal, data string, cols, rows int, timeout time.Duration) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, []any{"type", terminal, data, float64(cols), float64(rows), float64(timeout.Milliseconds())})
	t := h.find(terminal)
	if t == nil {
		return &RPCError{Code: "not_found", Message: "no terminal " + terminal}
	}
	if e := ccGet(ccGet(h.step, "onType"), terminal); e != nil {
		if s := ccGet(e, "screens"); s != nil {
			h.screens.Set(terminal, jsonx.DeepClone(s))
		}
		ccall2Merge(t, ccGet(e, "set"))
	}
	return nil
}

func ccall2Run(home string, c any) any {
	h := &ccall2HC{c: c, terminals: asList(jsonx.DeepClone(ccGet(c, "terminals")))}
	h.screens = objOf(jsonx.DeepClone(ccGet(c, "screens")))
	if h.screens == nil {
		h.screens = jsonx.NewObject()
	}
	var queue []func()
	var qmu sync.Mutex
	var cmu sync.Mutex
	clock := 1_000_000_000_000.0
	folders := map[string]bool{}
	for _, f := range asList(ccGet(c, "folders")) {
		folders[ccStr(f)] = true
	}
	ttyFg := objOf(ccGet(c, "ttyForeground"))
	src := NewCoreSource(h, CoreSourceOptions{
		Home:             home,
		AppSocket:        filepath.Join(home, "app", "herdr-app.sock"),
		Windows:          ccGet(c, "windows") == true,
		ClaudeConfigDirs: func() []string { return []string{} },
		Processes:        func() (*Processes, error) { return ccProcesses(ccGet(c, "processes")), nil },
		Codex:            csCodex{answer: func() any { return nil }, calls: &[]any{}},
		MachineExec:      func(string, string, int) (MachineResult, error) { return MachineResult{Code: 1}, nil },
		MirrorDir:        filepath.Join(home, "mirror"),
		AskStart:         func(bool, float64) (string, bool) { return "", true },
		TTYForeground: func(pid int) TTYForeground {
			hit := objOf(val(ttyFg, strconv.Itoa(pid)))
			if hit == nil {
				return TTYForeground{}
			}
			prog, _ := strAt(hit, "program")
			return TTYForeground{Program: prog, Shell: hit.Val("shell") == true, Known: hit.Val("known") == true}
		},
		FolderExists: func(folder string) bool { return folders[folder] },
		Go: func(f func()) {
			qmu.Lock()
			queue = append(queue, f)
			qmu.Unlock()
		},
		Alive: func(float64) bool { return true },
		Now: func() float64 {
			cmu.Lock()
			defer cmu.Unlock()
			return clock
		},
		Sleep: func(ms int) {
			cmu.Lock()
			clock += float64(ms)
			cmu.Unlock()
		},
		AppRunning: func() bool { return false },
	})
	settle := func() {
		for {
			qmu.Lock()
			if len(queue) == 0 {
				qmu.Unlock()
				return
			}
			f := queue[0]
			queue = queue[1:]
			qmu.Unlock()
			f()
		}
	}
	out := []any{}
	for _, st := range asList(ccGet(c, "steps")) {
		h.mu.Lock()
		h.step = st
		if v := ccGet(st, "now"); v != nil {
			cmu.Lock()
			clock = ccNum(v)
			cmu.Unlock()
		}
		screens := ccGet(st, "screens")
		for _, k := range ccKeys(screens) {
			h.screens.Set(k, jsonx.DeepClone(ccGet(screens, k)))
		}
		h.gets = map[string]int{}
		h.calls = []any{}
		h.labels = []string{}
		h.mu.Unlock()
		src.Status.mu.Lock()
		for _, a := range asList(ccGet(st, "asked")) {
			src.Status.screenAskedAt[ccStr(a)] = 1
		}
		src.Status.mu.Unlock()
		from := src.now()
		call := asList(ccGet(st, "call"))
		params, _ := jsonx.DeepClone(call[1]).(*jsonx.Object)
		r, err := src.Call(ccStr(call[0]), params, 7*time.Second)
		if err != nil {
			e := jsonx.NewObject()
			if re, ok := asRPCError(err); ok {
				e.Set("code", re.Code)
			}
			e.Set("message", err.Error())
			r = obj("error", e)
		}
		took := src.now() - from
		settle()
		h.mu.Lock()
		// Go alone reads a pi's terminal far back before a message (pisend.go).
		h.calls = slices.DeleteFunc(h.calls, func(c any) bool {
			l := asList(c)
			return len(l) == 5 && l[0] == "read" && l[3] == float64(piBackLines)
		})
		labels := append([]string{}, h.labels...)
		sort.Strings(labels)
		terms := []any{}
		for _, t := range h.terminals {
			terms = append(terms, []any{ccGet(t, "address"), ccGet(ccGet(t, "foreground"), "name")})
		}
		o := obj("r", r, "calls", append([]any{}, h.calls...), "labels", labels, "took", took,
			"core", IsCoreCall(call[1], src.HasAgent), "terminals", terms)
		h.mu.Unlock()
		out = append(out, o)
	}
	return out
}

func TestIsCoreCall(t *testing.T) {
	started := func(n string) bool { return n == "claude-1" }
	for _, c := range []struct {
		params string
		want   bool
	}{
		{`{"pane_id":"hc:t1"}`, true},
		{`{"workspace_id":"w1"}`, false},
		{`{"tab_id":"hc:tb1"}`, true},
		{`{"target":"claude-1"}`, true},
		{`{"target":"w1:p1"}`, false},
		{`{"target":"hc:t2"}`, true},
		{`{"pane_id":5,"target":7}`, false},
		{`null`, false},
	} {
		p, err := jsonx.Parse([]byte(c.params))
		if err != nil {
			t.Fatal(err)
		}
		if got := IsCoreCall(p, started); got != c.want {
			t.Errorf("IsCoreCall(%s) = %v", c.params, got)
		}
	}
}

// TestCoreCall2MirrorsNode: the parts of core-source.ts this port follows.
func TestCoreCall2MirrorsNode(t *testing.T) {
	src := readNodeSource(t, "core-source.ts")
	for _, want := range []string{
		"const TYPED_RECENTLY_MS = 4_000;",
		"const lines = typeof params.lines === 'number' && params.lines > 0 ? Math.min(Math.floor(params.lines), 20_000) : 0;",
		"const wantsCursor = params.cursor === true && !lines;",
		"if (!lines || r?.complete !== false) return { read: { pane_id: params.pane_id, text: (r?.text ?? '').replace(/\\n$/, '') } };",
		"const drawn = renderRepaintScreen(screen.data, screen.cols, lines ? undefined : screen.rows, lines ? screen.rows : undefined);",
		"if (recent && raw === null && rawKeys(params.keys, false) !== null) {",
		"const seen = await this.client.observe(pane, 0, Math.min(timeoutMs, 2_000)).catch(() => null);",
		"if (raw === null) return this.client.call('terminal.keys', { terminal: pane, keys: params.keys ?? [] }, timeoutMs);",
		"shell_pid: !t.argv?.length || SHELLS.has(programName(t.argv[0])) ? (t.pid ?? undefined) : isShell(t) ? fg?.pid : undefined,",
		"foreground_processes: fg ? [{ pid: fg.pid, argv: fg.argv ?? [], cwd: fg.cwd }] : [],",
		"if (!this.turns.has(address) && this.screenAskedAt.has(address)) {",
		"for (let i = 0; term && isPiAgent(this.agentOf(term)) && i < 3; i++) {",
		"if (screen !== null) screen = await this.closeLimitMenu(address, screen, size, timeoutMs);",
		"if (r && typeof r.text === 'string') r.text = await this.closeLimitMenu(address, r.text, size, timeoutMs);",
		"for (let i = 0; i < 3 && limitMenuOpen(screen); i++) {",
		"if (!(err instanceof HerdrRpcError && err.code === 'blocked')) throw err;",
		"if (!r || typeof r.text !== 'string' || waitsOnPerson(r.text)) throw new HerdrRpcError('agent_blocked', err.message);",
		"sent = (await this.client.call('terminal.send', { terminal: address, text, force: true }, timeoutMs)) as { started?: boolean } | null;",
		"if (term && typedSlashCommand(text)) {",
		"await sleep(TYPED_SLASH_GAP_MS);",
		"return { typed: true };",
		"sent?.started === false ? 0 : SUBMIT_SETTLE_MS",
		"if (pressed) return { ...sent, started: true };",
		"if (!/^[\\w-]+$/.test(kind)) throw new HerdrRpcError('invalid_params', 'kind is required');",
		"if (!this.agentOf(t) && !isShell(t) && unreadForeground(t) && !machineOf(pane) && !this.shellHidesChildren) {",
		"`pane ${coreId(pane)} is not an available shell${runningWhy(t, this.agentOf(t)) || fgWhy || lostFolderWhy(t)}`",
		"const name = agent || programName(t?.foreground?.name || t?.foreground?.argv?.[0] || '');",
		"const why = question ? `: the shell asks \"${question.slice(0, 120)}\"` : !text.trim() ? ': its screen is still blank' : \": its screen hasn't settled at a prompt\";",
		"this.piLaunched.set(pane, { id: session, at: Date.now(), shell: t.foreground?.pid ?? t.pid ?? null, pid: null, held: false });",
		"const missingBefore = commandNotFound(before, kind).length;",
		"const conflictsBefore = argConflict(before).length;",
		"await this.client.type(pane, [kind, ...args].map(shellQuote).join(' ') + '\\r', { cols: t.cols ?? 80, rows: t.rows ?? 24 });",
		"const deadline = Date.now() + (Number(params.timeout_ms) || 30_000);",
		"if (missing.length > missingBefore) throw new HerdrRpcError('agent_not_found', `${kind} isn't installed there: ${missing[missing.length - 1]}`);",
		"if (conflicts.length > conflictsBefore) throw new HerdrRpcError('invalid_args', `${kind} rejected launch arguments (check your shell alias or wrapper): ${conflicts[conflicts.length - 1]}`);",
		"if (now.status?.state || Date.now() - seenAt > 2_500) {",
		"return { agent: { name: params.name ?? null, pane_id: coreId(pane) } };",
		"if (lastScreen !== null) lastScreen = await this.closeGoalPrompt(address, lastScreen, size, timeoutMs);",
		"const GOAL_ASK_MS = 5_000;",
		"const GOAL_ASK_FAR_MS = 1_500;",
		"throw new HerdrRpcError('timeout', `${kind} didn't start` + (last ? `: ${last.slice(0, 200)}` : ''));",
		"if (!question && text.trim() && (still >= 3_000 || (still >= 500 && looksLikeShellPrompt(text)))) {",
		"return isCoreId(p.target) || (typeof p.target === 'string' && started(p.target));",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("core-source.ts changed: %q gone", want)
		}
	}
}

func TestPiSlashBracketedPasteAndPickerClose(t *testing.T) {
	// pi's ModelSelectorComponent and ThinkingSelectorComponent are recognized
	// by PickerOpen (so agent.prompt dismisses them with Esc instead of failing
	// with agent_blocked), while pi's permission dialog is NOT a picker.
	piModelPicker := strings.Join([]string{
		"Only showing models from configured providers.",
		"→ ✓ auto/gemini-4-neon [magpie]",
		"    workbuddy-ai/deepseek-v4.1-flash [magpie]",
		"  Enter to select · Ctrl+S to set as default · Escape/Ctrl+C to cancel",
		"────────────────────────────────────────",
		"~/workspace/projects/alma (main)",
		"0.0%/1.0M (auto)  (magpie) auto/gemini-4-neon • xhigh",
	}, "\n")
	if !PickerOpen(piModelPicker) {
		t.Fatalf("PickerOpen should recognize pi's ModelSelectorComponent above its 3-line footer")
	}
	piApproval := strings.Join([]string{
		" Allow bash?",
		" → Yes",
		"   No",
		" ↑↓ navigate  enter select  escape/ctrl+c cancel",
		"────────────────────────────────────────",
		"~/work/app",
	}, "\n")
	if PickerOpen(piApproval) {
		t.Fatalf("PickerOpen must not treat pi's tool approval dialog as a dismissible picker")
	}

	// agent.prompt on pi closes an open ModelSelectorComponent with Esc and sends
	// one-line slash commands via bracketed paste so argument autocomplete never
	// swallows Enter (Discord: Taichi94).
	cleanScreen := "────────\n> \n────────\n~/work/app"
	hc := &ccall2HC{
		terminals: []any{obj("address", "t1", "cols", 100.0, "rows", 30.0, "foreground", obj("name", "pi", "argv", []any{"pi"}))},
		screens:   obj("t1", []any{piModelPicker, cleanScreen}),
		gets:      map[string]int{},
	}
	src := NewCoreSource(hc, CoreSourceOptions{Home: t.TempDir(), Sleep: func(int) {}})
	res, err := src.Call("agent.prompt", obj("target", "hc:t1", "text", "/thinking high"), time.Second)
	if err != nil {
		t.Fatalf("agent.prompt /thinking high failed: %v", err)
	}
	if val(objOf(res), "typed") != true {
		t.Fatalf("unexpected result: %v", res)
	}
	var typed []string
	for _, c := range hc.calls {
		arr, _ := c.([]any)
		if len(arr) >= 3 && arr[0] == "type" {
			s, _ := arr[2].(string)
			typed = append(typed, s)
		}
	}
	want := []string{"\x1b", "\x1b[200~/thinking high\x1b[201~", "\r"}
	if strings.Join(typed, "|") != strings.Join(want, "|") {
		t.Fatalf("typed = %q, want %q", typed, want)
	}

	// Stuck slash command already in pi's input box is cleared first (\x1b\x15\x0b),
	// and Enter is retried if the box still holds the pasted command.
	stuckScreen := "────────\n/thinking high\n────────\n~/work/app"
	hc2 := &ccall2HC{
		terminals: []any{obj("address", "t1", "cols", 100.0, "rows", 30.0, "foreground", obj("name", "pi", "argv", []any{"pi"}))},
		screens:   obj("t1", []any{stuckScreen, stuckScreen, stuckScreen, cleanScreen}),
		gets:      map[string]int{},
	}
	src2 := NewCoreSource(hc2, CoreSourceOptions{Home: t.TempDir(), Sleep: func(int) {}})
	if _, err := src2.Call("agent.prompt", obj("target", "hc:t1", "text", "/thinking high"), time.Second); err != nil {
		t.Fatalf("stuck slash recovery failed: %v", err)
	}
	var typed2 []string
	for _, c := range hc2.calls {
		arr, _ := c.([]any)
		if len(arr) >= 3 && arr[0] == "type" {
			s, _ := arr[2].(string)
			typed2 = append(typed2, s)
		}
	}
	want2 := []string{"\x1b\x15\x0b", "\x1b[200~/thinking high\x1b[201~", "\r", "\r"}
	if strings.Join(typed2, "|") != strings.Join(want2, "|") {
		t.Fatalf("stuck typed = %q, want %q", typed2, want2)
	}
}

func TestCoreCall2DraftClearAndCodexNewSession(t *testing.T) {
	// Different CLI draft is cleared before sending GUI message; matching draft is left alone.
	draftScreen := "● Done.\n──────────\n❯ partial cli draft\n──────────\n  ? for shortcuts"
	sameScreen := "● Done.\n──────────\n❯ fix the bug\n──────────\n  ? for shortcuts"
	hc := &ccall2HC{
		terminals: []any{obj("address", "t1", "cols", 100.0, "rows", 30.0, "foreground", obj("name", "claude", "argv", []any{"claude"}))},
		screens:   obj("t1", []any{draftScreen}),
		gets:      map[string]int{},
		step:      obj("send", obj("started", true)),
	}
	src := NewCoreSource(hc, CoreSourceOptions{Home: t.TempDir(), Sleep: func(int) {}})
	if _, err := src.Call("agent.prompt", obj("target", "hc:t1", "text", "fix the bug"), time.Second); err != nil {
		t.Fatalf("agent.prompt with draft: %v", err)
	}
	var typed []string
	for _, c := range hc.calls {
		if arr, ok := c.([]any); ok && len(arr) >= 3 && arr[0] == "type" {
			typed = append(typed, arr[2].(string))
		}
	}
	if len(typed) != 1 || typed[0] != "\x15\x0b" {
		t.Fatalf("expected clear draft bytes before send, got %q", typed)
	}

	hc.calls = nil
	hc.screens = obj("t1", []any{sameScreen})
	if _, err := src.Call("agent.prompt", obj("target", "hc:t1", "text", "fix the bug"), time.Second); err != nil {
		t.Fatalf("agent.prompt with matching draft: %v", err)
	}
	for _, c := range hc.calls {
		if arr, ok := c.([]any); ok && len(arr) >= 1 && arr[0] == "type" {
			t.Fatalf("should not clear composer already holding outgoing message, got %v", hc.calls)
		}
	}

	// Sending /new to a Codex terminal clears its session label and marks it as left.
	hcCodex := &ccall2HC{
		terminals: []any{obj(
			"address", "t2", "cols", 100.0, "rows", 30.0,
			"foreground", obj("name", "codex", "argv", []any{"codex"}),
			"labels", obj(SessionLabel, "codex:id:old-sess", FoundByLabel, FoundBy),
		)},
		screens: obj("t2", []any{"› \n  gpt-5.4 · 90% left · ~/app"}),
		gets:    map[string]int{},
	}
	srcCodex := NewCoreSource(hcCodex, CoreSourceOptions{
		Home:  t.TempDir(),
		Sleep: func(int) {},
		Go:    func(f func()) { f() },
	})
	if _, err := srcCodex.Call("agent.prompt", obj("target", "hc:t2", "text", "/new"), time.Second); err != nil {
		t.Fatalf("codex /new: %v", err)
	}
	if !srcCodex.CodexLeftSession("t2", "old-sess") {
		t.Fatalf("expected CodexLeftSession(t2, old-sess) to be true")
	}
	if srcCodex.CodexLeftSession("t2", "other-sess") {
		t.Fatalf("expected CodexLeftSession(t2, other-sess) to be false")
	}
	if len(hcCodex.labels) == 0 || !strings.Contains(hcCodex.labels[0], `"alma.session":""`) {
		t.Fatalf("expected terminal.label to clear alma.session, got %v", hcCodex.labels)
	}
}

func TestUnreadForegroundHelpers(t *testing.T) {
	pg, tpg, prog, ok := parseTTYForeground("  84553 84553 /bin/zsh\n")
	if !ok || pg != 84553 || tpg != 84553 || prog != "zsh" {
		t.Fatalf("parseTTYForeground idle macOS zsh = (%d,%d,%q,%v)", pg, tpg, prog, ok)
	}
	pg, tpg, prog, ok = parseTTYForeground("  84553 84559 -zsh\n")
	if !ok || pg != 84553 || tpg != 84559 || prog != "zsh" {
		t.Fatalf("parseTTYForeground busy login zsh = (%d,%d,%q,%v)", pg, tpg, prog, ok)
	}
	if _, _, _, ok := parseTTYForeground("  84553    0 /bin/zsh\n"); ok {
		t.Fatalf("tpgid=0 must report not ok")
	}
	if _, _, _, ok := parseTTYForeground("  84553   -1 /bin/zsh\n"); ok {
		t.Fatalf("tpgid=-1 must report not ok")
	}
	if got := parsePsGroupComm("  100 /bin/zsh\n  200 /usr/local/bin/codex\n", 200); got != "codex" {
		t.Fatalf("parsePsGroupComm = %q, want codex", got)
	}
	if got := parsePsGroupComm("  100 /bin/zsh\n", 200); got != "" {
		t.Fatalf("parsePsGroupComm missing = %q, want empty", got)
	}

	for _, s := range []string{"me@mac app % ", "user@box:~/app$ ", "❯ ", "➜  app ", "➜  app git:(main) ", "➜  app git:(main) ✗ "} {
		if !IdleShellPrompt("Last login\n" + s) {
			t.Errorf("IdleShellPrompt(%q) = false, want true", s)
		}
	}
	for _, s := range []string{
		"",
		"Loading nvm",
		"me@mac app % rm -rf /tmp/x",
		"❯ rm -rf /tmp/x",
		"➜  app rm -rf /tmp/x",
		"dquote> ",
		"> ",
		"zsh: correct 'gti' to 'git' [nyae]? ",
		"[oh-my-zsh] Would you like to update? [Y/n] ",
	} {
		if IdleShellPrompt(s) {
			t.Errorf("IdleShellPrompt(%q) = true, want false", s)
		}
	}

	if !unreadForeground(obj("state", "live", "pid", 100.0)) {
		t.Fatalf("missing foreground should be unread")
	}
	if unreadForeground(obj("state", "live", "pid", 100.0, "foreground", obj("pid", 200.0))) {
		t.Fatalf("different foreground pid must not be treated as unread")
	}
	if unreadForeground(obj("state", "exited", "pid", 100.0)) {
		t.Fatalf("exited terminal must not be treated as unread")
	}
	if got := readTTYForeground(0); got.Known {
		t.Fatalf("pid 0 must not be known: %+v", got)
	}
}

func TestRecoverUnreadShellSymlinkCwdAndGuards(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real-proj")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realCanon, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link-proj")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	// Symlink cwd recovers when hc reports the canonical realpath after cd --.
	hc := &ccall2HC{
		terminals: []any{obj("address", "t1", "pid", 100.0, "state", "live", "argv", []any{"zsh"}, "cwd", linkDir, "cols", 100.0, "rows", 30.0)},
		screens:   obj("t1", []any{"me@mac app % "}),
		gets:      map[string]int{},
		step: obj(
			"onType", obj("t1", obj("set", obj("foreground", obj("name", "zsh", "pid", 100.0, "argv", []any{"-zsh"}, "cwd", realCanon)))),
			"after", obj("t1", obj("gets", 3.0, "set", obj("foreground", obj("name", "claude", "pid", 200.0, "argv", []any{"claude"}), "status", obj("state", "idle")))),
		),
	}
	var clock float64 = 1_000_000
	src := NewCoreSource(hc, CoreSourceOptions{
		Home:          t.TempDir(),
		Now:           func() float64 { return clock },
		Sleep:         func(ms int) { clock += float64(ms) },
		TTYForeground: func(int) TTYForeground { return TTYForeground{Program: "zsh", Shell: true, Known: true} },
	})
	if _, err := src.Call("agent.start", obj("pane_id", "hc:t1", "kind", "claude", "name", "c1"), 5*time.Second); err != nil {
		t.Fatalf("symlink cwd recovery failed: %v", err)
	}
	var typed []string
	for _, c := range hc.calls {
		if arr, ok := c.([]any); ok && len(arr) >= 3 && arr[0] == "type" {
			typed = append(typed, arr[2].(string))
		}
	}
	if len(typed) != 2 || typed[0] != "cd -- "+shellQuote(linkDir)+"\r" || typed[1] != "claude\r" {
		t.Fatalf("unexpected typed commands: %q", typed)
	}

	// Control characters in cwd or non-POSIX shell argv are never typed.
	for _, bad := range []*jsonx.Object{
		obj("address", "t2", "pid", 100.0, "state", "live", "argv", []any{"zsh"}, "cwd", "/tmp/bad\nrm -rf /", "cols", 100.0, "rows", 30.0),
		obj("address", "t3", "pid", 100.0, "state", "live", "argv", []any{"nu"}, "cwd", realDir, "cols", 100.0, "rows", 30.0),
	} {
		addr, _ := strAt(bad, "address")
		hc2 := &ccall2HC{
			terminals: []any{bad},
			screens:   obj(addr, []any{"me@mac app % "}),
			gets:      map[string]int{},
		}
		src2 := NewCoreSource(hc2, CoreSourceOptions{
			Home:          t.TempDir(),
			Sleep:         func(int) {},
			TTYForeground: func(int) TTYForeground { return TTYForeground{Program: "zsh", Shell: true, Known: true} },
			FolderExists:  func(string) bool { return true },
		})
		if _, err := src2.Call("agent.start", obj("pane_id", "hc:"+addr, "kind", "claude"), 5*time.Second); err == nil {
			t.Fatalf("expected refusal for %s", addr)
		}
		for _, c := range hc2.calls {
			if arr, ok := c.([]any); ok && len(arr) >= 1 && arr[0] == "type" {
				t.Fatalf("must not type for %s, got %v", addr, hc2.calls)
			}
		}
	}
}
