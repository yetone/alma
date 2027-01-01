package herdr

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// agyScreen is a pane with agy in it: its input box, and its /rewind list
// of the branch's messages with "(current)" under them.
type agyScreen struct {
	*fakeBackend
	mu     sync.Mutex
	rows   []string
	noList bool
	open   bool
	sel    int
	typed  string
	sent   []string
	picked func(row string)
}

func (b *agyScreen) Call(method string, params any, _ time.Duration) (any, error) {
	p, _ := jsonx.AsObject(params)
	b.mu.Lock()
	defer b.mu.Unlock()
	switch method {
	case "pane.send_text":
		text, _ := p.Val("text").(string)
		b.typed += text
		b.sent = append(b.sent, "text "+text)
	case "pane.send_keys":
		for _, k := range asAnyList(p.Val("keys")) {
			key, _ := k.(string)
			b.sent = append(b.sent, key)
			switch {
			case key == "ctrl+u":
				b.typed = ""
			case key == "up" && b.open && b.sel > 0:
				b.sel--
			case key == "escape":
				b.open = false
			case key == "enter" && b.open:
				b.open = false
				if b.picked != nil {
					b.picked(b.rows[b.sel])
				}
			case key == "enter" && b.typed == "/rewind" && !b.noList:
				b.open, b.sel, b.typed = true, len(b.rows)-1, ""
			}
		}
	case "pane.read":
		lines := []string{"agy", "> " + b.typed}
		if b.open {
			lines = append(lines, "", " Rewind Conversation")
			for i, r := range b.rows {
				mark := "  "
				if i == b.sel {
					mark = "❯ "
				}
				lines = append(lines, "  "+mark+r)
			}
		}
		return obj("read", obj("text", strings.Join(lines, "\n"))), nil
	}
	return obj(), nil
}

func (b *agyScreen) keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.sent
	b.sent = nil
	return out
}

func TestAgyRewindAction(t *testing.T) {
	sandboxGit(t)
	dir, home := t.TempDir(), t.TempDir()
	repo := filepath.Join(t.TempDir(), "repo")
	plain := t.TempDir()
	os.MkdirAll(repo, 0o755)
	testGit(t, repo, "init", "-q")
	aTxt := filepath.Join(repo, "a.txt")
	os.WriteFile(aTxt, []byte("one\n"), 0o644)
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-qm", "init")
	file := filepath.Join(home, ".gemini", "antigravity-cli", "brain", agySession, ".system_generated", "logs", "transcript.jsonl")
	writeRows(t, file, agyRows...)
	read := func() string { b, _ := os.ReadFile(aTxt); return string(b) }

	now := isoMs(t, "2026-11-30T10:00:30.000Z")
	cps := NewCheckpoints(filepath.Join(dir, "cp"), nil, func() float64 { return now })
	pane := func(id, cwd string) string {
		return `{"pane_id":"` + id + `","tab_id":"w1:t1","workspace_id":"w1","agent":"agy","agent_status":"idle","cwd":` + jsonx.MarshalString(cwd) + `,"agent_session":{"agent":"agy","kind":"id","value":"` + agySession + `"}}`
	}
	snap := jobj(t, `{"panes":[`+pane("w1:p1", repo)+`,`+pane("w1:p2", plain)+`]}`)
	b := &agyScreen{fakeBackend: snapsClient(snap), rows: []string{"make a.txt", "now b.txt", "(current)"}}
	clock := newFakeClock()
	timers := &runtimeTimers{}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             b,
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return now },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return nil },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
		Checkpoints:     cps,
	})
	var pauseMu sync.Mutex
	var paused []int
	pauses := func() []int { pauseMu.Lock(); defer pauseMu.Unlock(); out := paused; paused = nil; return out }
	r.Calls.Pause = func(ms int) { pauseMu.Lock(); paused = append(paused, ms); pauseMu.Unlock() }
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()
	b.keys()
	pauses()
	reg := router.New("")
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	s.Register(reg)
	post := func(body string) *jsonx.Object {
		t.Helper()
		return routetest.Obj(t, reg, "POST", "/api/herdr/rewind", body, 200)
	}
	wantKeys := func(want ...string) {
		t.Helper()
		if got := b.keys(); !slices.Equal(got, want) {
			t.Fatalf("keys %q, want %q", got, want)
		}
	}

	// The code alone still needs a snapshot.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:0","mode":"code"}`), `{"error":{"code":"no_checkpoint","message":"no snapshot of the code from then"}}`)
	wantKeys()

	// No snapshot from then: agy puts its own edits back, so both still goes.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:0"}`), `{"ok":true,"text":"make a.txt","conversation":true,"code":true}`)
	wantKeys("ctrl+u", "text /rewind", "enter", "up", "up", "enter", "ctrl+u")
	if p := pauses(); !slices.Equal(p, []int{300, 250, 300, 800}) {
		t.Fatal(p)
	}
	// Repeating the same rewind sees the message is already gone instead of
	// driving /rewind again against agy's empty list.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:0"}`), `{"error":{"code":"message_not_found","message":"that message is not in the chat any more"}}`)
	wantKeys()

	// New turns appended after the rewind start a new branch from step 0.
	appendRows(t, file, agyRows...)

	// A snapshot between the first turn and the second message; later ones
	// (the rewind's own) fall outside its window.
	if cp, err := cps.Snapshot(context.Background(), repo); err != nil || cp == nil {
		t.Fatal(cp, err)
	}
	now = isoMs(t, "2026-11-30T10:30:00.000Z")
	edit := func() { os.WriteFile(aTxt, []byte("one\ntwo\n"), 0o644) }
	edit()

	// Both: agy's rewind, then the snapshot for what agy didn't track.
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:2","mode":"both"}`), `{"ok":true,"text":"now b.txt","conversation":true,"code":true}`)
	wantKeys("ctrl+u", "text /rewind", "enter", "up", "enter", "ctrl+u")
	if read() != "one\n" {
		t.Fatal(read())
	}

	// Resending the second turn brings agy:2 back onto the active branch.
	appendRows(t, file, agyRows[2:]...)

	// The conversation alone: agy puts its files back too, and the files
	// as they were before it are put back after it.
	edit()
	now = isoMs(t, "2026-11-30T10:40:00.000Z")
	b.mu.Lock()
	b.picked = func(string) { os.WriteFile(aTxt, []byte("one\n"), 0o644) }
	b.mu.Unlock()
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:2","mode":"conversation"}`), `{"ok":true,"text":"now b.txt","conversation":true,"code":false}`)
	wantKeys("ctrl+u", "text /rewind", "enter", "up", "enter", "ctrl+u")
	if read() != "one\ntwo\n" {
		t.Fatal(read())
	}
	b.mu.Lock()
	b.picked = nil
	b.mu.Unlock()

	appendRows(t, file, agyRows[2:]...)

	// Not where a snapshot can be taken, the conversation can't go alone.
	wantJSON(t, post(`{"pane_id":"w1:p2","message_id":"agy:2","mode":"conversation"}`), `{"error":{"code":"unsupported","message":"agy can only rewind its conversation together with its files here"}}`)
	wantKeys()

	// The list shows another message where that one should be: let go of it.
	b.mu.Lock()
	b.rows = []string{"now b.txt", "make a.txt", "(current)"}
	b.mu.Unlock()
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:2"}`), `{"error":{"code":"rewind_failed","message":"agy's rewind list doesn't show that message where expected"}}`)
	wantKeys("ctrl+u", "text /rewind", "enter", "up", "escape")
	// A failed rewind must not record a ceiling; agy:2 stays rewindable.
	if read() != "one\ntwo\n" {
		t.Fatal(read())
	}
	// A long message, cut on the row.
	b.mu.Lock()
	b.rows = []string{"make a.txt", "now b.t…", "(current)"}
	b.mu.Unlock()
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:2"}`), `{"ok":true,"text":"now b.txt","conversation":true,"code":true}`)
	wantKeys("ctrl+u", "text /rewind", "enter", "up", "enter", "ctrl+u")
	if read() != "one\n" {
		t.Fatal(read())
	}

	appendRows(t, file, agyRows[2:]...)

	// The list never opens: 4 s of looking.
	b.mu.Lock()
	b.noList = true
	b.mu.Unlock()
	pauses()
	wantJSON(t, post(`{"pane_id":"w1:p1","message_id":"agy:2"}`), `{"error":{"code":"rewind_failed","message":"agy's rewind list didn't open"}}`)
	wantKeys("ctrl+u", "text /rewind", "enter")
	if p := pauses(); len(p) != 17 || p[16] != 250 {
		t.Fatal(p)
	}
}

func TestAgyRewindUpdatesCeilingAndStream(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	plain := t.TempDir()
	file := filepath.Join(home, ".gemini", "antigravity-cli", "brain", agySession, ".system_generated", "logs", "transcript.jsonl")
	writeRows(t, file, agyRows...)

	now := isoMs(t, "2026-11-30T10:02:00.000Z")
	cps := NewCheckpoints(filepath.Join(dir, "cp"), nil, func() float64 { return now })
	snap := jobj(t, `{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"agy","agent_status":"idle","cwd":`+jsonx.MarshalString(plain)+`,"agent_session":{"agent":"agy","kind":"id","value":"`+agySession+`"}}]}`)
	b := &agyScreen{fakeBackend: snapsClient(snap), rows: []string{"make a.txt", "now b.txt", "(current)"}}
	clock := newFakeClock()
	timers := &runtimeTimers{}
	r := NewRuntime(RuntimeOptions{
		DataDir:         dir,
		Old:             b,
		NoCore:          true,
		Hub:             HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Home: home, Clock: clock},
		Now:             func() float64 { return now },
		After:           timers.after,
		Every:           timers.everyMs,
		Getenv:          func(string) string { return "" },
		Home:            home,
		Lsof:            noLsof,
		ClaudeProcesses: noClaudes,
		ClaudeDirs:      func() []string { return nil },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o SessionNamersOptions) SessionNamersOptions { return o },
		Checkpoints:     cps,
	})
	r.Calls.Pause = func(int) {}
	r.Calls.Ps = func() string { return "" }
	r.Calls.Kill = func(float64, string) {}
	r.Start()
	t.Cleanup(r.Stop)
	clock.Advance(2e9)
	r.Listener.Wait()

	reg := router.New("")
	s := &Service{
		DataDir: dir,
		Hub:     newHub().hub,
		Runtime: r,
		Transcript: func(_ context.Context, pane string) (string, string, string, string, bool, error) {
			f := r.Transcripts.For(pane)
			return f.Path, f.Format, f.SessionID, f.Code, true, nil
		},
	}
	s.Register(reg)

	// Open a live chat stream before rewinding.
	var msgs []string
	stream, closed := s.OpenChatStream("w1:p1", "", func(m *jsonx.Object) { msgs = append(msgs, jsonx.MarshalString(m)) })
	if closed != nil {
		t.Fatalf("open stream: %+v", closed)
	}
	t.Cleanup(stream.Stop)
	if cl := stream.Tick(); cl != nil {
		t.Fatalf("initial tick closed: %+v", cl)
	}
	msgs = nil

	// Rewind 1: back to before agy:2 (2nd turn). Without waiting for agy's
	// SQLite index, the stream emits session_changed and routes drop agy:2.
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/rewind", `{"pane_id":"w1:p1","message_id":"agy:2","mode":"both"}`, 200),
		`{"ok":true,"text":"now b.txt","conversation":true,"code":true}`)
	if got := b.keys(); !slices.Equal(got, []string{"ctrl+u", "text /rewind", "enter", "up", "enter", "ctrl+u"}) {
		t.Fatalf("rewind 1 keys = %q", got)
	}
	wantClose(t, stream.Tick(), 1000, "transcript replaced")
	if !slices.Equal(msgs, []string{`{"type":"session_changed","session_id":"` + agySession + `"}`}) {
		t.Fatalf("stream msgs after rewind 1 = %v", msgs)
	}
	page1 := routetest.Obj(t, reg, "GET", "/api/herdr/chat?pane=w1:p1", "", 200)
	if page1.Val("session_id") != agySession+"~c2" {
		t.Fatalf("chat session_id after rewind 1 = %v", page1.Val("session_id"))
	}
	if items := asAnyList(objOf(page1.Val("page")).Val("items")); len(items) != 2 {
		t.Fatalf("chat items after rewind 1 = %d, want 2", len(items))
	}
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/chat/turns?pane=w1:p1", "", 200),
		`{"session_id":"`+agySession+`~c2","turns":[{"id":"agy:0","text":"make a.txt"}]}`)

	// Rewind 2: back to before agy:0 (1st turn). Because points already
	// reflects rewind 1, back is 1 (one Up key, matching agy's /rewind list),
	// and the ceiling drops to c0 so the chat clears even though agy stops
	// streaming without lowering step_count.
	b.mu.Lock()
	b.rows = []string{"make a.txt", "(current)"}
	b.mu.Unlock()
	end1 := sizeOf(t, file)
	msgs = nil
	stream2, closed := s.OpenChatStream("w1:p1", end1, func(m *jsonx.Object) { msgs = append(msgs, jsonx.MarshalString(m)) })
	if closed != nil {
		t.Fatalf("open stream2: %+v", closed)
	}
	t.Cleanup(stream2.Stop)
	msgs = nil

	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/rewind", `{"pane_id":"w1:p1","message_id":"agy:0","mode":"both"}`, 200),
		`{"ok":true,"text":"make a.txt","conversation":true,"code":true}`)
	if got := b.keys(); !slices.Equal(got, []string{"ctrl+u", "text /rewind", "enter", "up", "enter", "ctrl+u"}) {
		t.Fatalf("rewind 2 keys = %q", got)
	}
	wantClose(t, stream2.Tick(), 1000, "transcript replaced")
	if !slices.Equal(msgs, []string{`{"type":"session_changed","session_id":"` + agySession + `"}`}) {
		t.Fatalf("stream2 msgs after rewind 2 = %v", msgs)
	}

	// A stale index row from rewind 1 (count 2, mtime + 10s) must not raise
	// the c0 ceiling back up.
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	tr := &herdrtranscript.Transcript{Path: file, Format: herdrtranscript.Agy}
	if moved, err := tr.AgyIndexed(&herdrtranscript.AgyIndex{Count: 2, At: float64(st.ModTime().UnixMilli() + 10_000)}, nil); err != nil || moved {
		t.Fatalf("stale AgyIndexed raised c0 ceiling: moved=%v err=%v", moved, err)
	}

	page0 := routetest.Obj(t, reg, "GET", "/api/herdr/chat?pane=w1:p1", "", 200)
	if page0.Val("session_id") != agySession+"~c0" {
		t.Fatalf("chat session_id after rewind 2 = %v", page0.Val("session_id"))
	}
	if items := asAnyList(objOf(page0.Val("page")).Val("items")); len(items) != 0 {
		t.Fatalf("chat items after rewind 2 = %d, want 0", len(items))
	}
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/chat/turns?pane=w1:p1", "", 200),
		`{"session_id":"`+agySession+`~c0","turns":[]}`)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/rewind/points?pane=w1:p1", "", 200),
		`{"supported":true,"conversation":true,"code":false,"agent":"agy","points":[]}`)

	// Clicking rewind again on agy:0 fails immediately with message_not_found
	// and never types /rewind into agy's now-empty conversation.
	wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/rewind", `{"pane_id":"w1:p1","message_id":"agy:0","mode":"both"}`, 200),
		`{"error":{"code":"message_not_found","message":"that message is not in the chat any more"}}`)
	if got := b.keys(); len(got) != 0 {
		t.Fatalf("unexpected keys after rewind to 0: %q", got)
	}
}

func TestAgyRewindNodeSource(t *testing.T) {
	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"if (!tree && !(agent === 'agy' && wantChat)) throw new HerdrRpcError('no_checkpoint', 'no snapshot of the code from then');",
		"if (wantChat && !(isResumable(agent) || agent === 'agy')) throw new HerdrRpcError('unsupported_agent', `${agent ?? 'this agent'} can't be rewound`);",
		"const keep = mode === 'conversation' && cwd ? await this.checkpoints.snapshot(cwd) : null;",
		"if (mode === 'conversation' && !keep) throw new HerdrRpcError('unsupported', \"agy can only rewind its conversation together with its files here\");",
		"await this.agyRewind(paneId, found.points.length - found.index, point.text);",
		"const step = agyPointStep(point.id);",
		"if (step !== null) found.transcript.agyRewoundTo(step);",
		"if (keep) await this.checkpoints.restore(cwd!, keep.tree);",
		"else if (tree && cwd) await this.checkpoints.restore(cwd, tree);",
		"await this.call('pane.send_text', { pane_id: paneId, text: '/rewind' });",
		"for (let waited = 0; waited < 4_000 && row === null; waited += 250) {",
		"if (!row || !agyRowMatches(row, text)) {",
		"await pause(800);",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}
