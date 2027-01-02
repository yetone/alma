package herdr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// fakeRex is a Rex server on a Unix socket, as far as Alma uses one: the
// shapes are those of API revision 7's help and of recorded answers.
type fakeRex struct {
	t      *testing.T
	socket string
	srv    *http.Server

	mu       sync.Mutex
	sessions []*fakeRexSession
	calls    []string
	writes   map[string]string // block: all typed into it
	events   []string          // block.event keys
	n        int
	conns    []*websocket.Conn

	made       map[string]*jsonx.Object // creates, by idempotency_key
	dropCreate bool                     // the next one's answer is lost
}

type fakeRexSession struct {
	id, label string
	windows   []*fakeRexWindow
}

type fakeRexWindow struct {
	id, label string
	blocks    []*fakeRexBlock
}

type fakeRexBlock struct {
	id, creator, title, name, cwd, state, app string
	argv                                      []string
	pid                                       float64
	lines                                     []string
	typed                                     string
	records                                   []any // program_status, in place of state's
	cols, rows                                float64
}

func newFakeRex(t *testing.T) *fakeRex {
	dir, err := os.MkdirTemp("", "rx") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	r := &fakeRex{t: t, socket: filepath.Join(dir, "s.sock"), writes: map[string]string{}}
	r.sessions = []*fakeRexSession{{id: "session:1", label: "alma", windows: []*fakeRexWindow{
		{id: "window:1", label: "Window b7cf4eb1", blocks: []*fakeRexBlock{
			{id: "block:1", creator: rexTerminal, title: "✳ Fix it", name: "2.1.327", argv: []string{"claude"}, cwd: "/w", state: "working", app: "claude-code", pid: 11, lines: []string{"hi"}},
			{id: "block:web", creator: "com.superlogical.browser"},
		}},
		{id: "window:2", label: "logs", blocks: []*fakeRexBlock{
			{id: "block:2", creator: rexTerminal, title: "zsh", name: "zsh", argv: []string{"-zsh"}, cwd: "/w", pid: 12, lines: []string{"~ %"}},
		}},
	}}}
	r.start()
	t.Cleanup(r.stop)
	return r
}

func (r *fakeRex) start() {
	l, err := net.Listen("unix", r.socket)
	if err != nil {
		r.t.Fatal(err)
	}
	r.srv = &http.Server{Handler: http.HandlerFunc(r.serve)}
	go r.srv.Serve(l)
}

func (r *fakeRex) stop() {
	r.srv.Close()
	r.mu.Lock()
	for _, c := range r.conns {
		c.CloseNow()
	}
	r.conns = nil
	r.mu.Unlock()
	os.Remove(r.socket)
}

func (r *fakeRex) serve(w http.ResponseWriter, req *http.Request) {
	c, err := websocket.Accept(w, req, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
	if err != nil || req.URL.Path != "/api/control" || c.Subprotocol() != "rex.control.v1" {
		return
	}
	defer c.CloseNow()
	ctx := context.Background()
	_, b, err := c.Read(ctx)
	if v, _ := jsonx.Parse(b); err != nil || strVal(objOf(v), "type") != "hello" {
		return
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1","limits":{"max_message_bytes":1048576},"api_revision":24}`))
	r.mu.Lock()
	r.conns = append(r.conns, c)
	r.mu.Unlock()
	attached := false
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		v, _ := jsonx.Parse(b)
		m := objOf(v)
		method := strVal(m, "method")
		out := obj("type", "response", "id", m.Val("id"))
		var res *jsonx.Object
		if method == "session.attach_all" {
			attached, res = true, obj()
		} else if !attached {
			err = &RPCError{Code: "conflict", Message: "not attached"}
		} else {
			res, err = r.handle(method, objOf(m.Val("payload")))
		}
		if e, ok := asRPCError(err); ok {
			out.Set("error", obj("code", e.Code, "message", e.Message, "status", 400.0))
		} else {
			out.Set("payload", res)
		}
		c.Write(ctx, websocket.MessageText, jsonx.Marshal(out))
	}
}

func (r *fakeRex) event(block, name string, payload *jsonx.Object) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msg := obj("type", "event", "payload", obj("type", "session_event", "payload", obj("session_id", "session:1", "event",
		obj("type", "block_event", "payload", obj("block_id", block, "creator_name", rexTerminal, "name", name, "payload", payload)))))
	for _, c := range r.conns {
		c.Write(context.Background(), websocket.MessageText, jsonx.Marshal(msg))
	}
}

func (r *fakeRex) block(id string) (*fakeRexSession, *fakeRexBlock) {
	for _, s := range r.sessions {
		for _, w := range s.windows {
			for _, b := range w.blocks {
				if b.id == id {
					return s, b
				}
			}
		}
	}
	return nil, nil
}

func (r *fakeRex) newWindow(p *jsonx.Object) (*fakeRexWindow, *jsonx.Object) {
	b := objOf(objOf(p.Val("layout")).Val("block"))
	if strVal(b, "flavor") != rexShell {
		r.t.Errorf("flavor %v", b)
	}
	r.n++
	n := fmt.Sprint(100 + r.n)
	w := &fakeRexWindow{id: "window:" + n, label: strVal(p, "window_label"), blocks: []*fakeRexBlock{
		{id: "block:" + n, creator: rexTerminal, name: "zsh", argv: []string{"-zsh"}, cwd: strVal(objOf(b.Val("options")), "cwd"), pid: float64(100 + r.n), lines: []string{"~ %"}}}}
	return w, obj("window_id", w.id, "block_ids", []any{w.blocks[0].id})
}

func (r *fakeRex) handle(method string, p *jsonx.Object) (*jsonx.Object, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, method+" "+jsonx.MarshalString(p))
	missing := &RPCError{Code: "session_not_found", Message: "no such session"}
	var ses *fakeRexSession
	for _, s := range r.sessions {
		if s.id == strVal(p, "session_id") {
			ses = s
		}
	}
	if term, ok := strings.CutPrefix(method, rexTerminal+"."); ok {
		in, b := r.block(strVal(p, "block_id"))
		if ses == nil || in != ses {
			return nil, &RPCError{Code: "not_found", Message: "no such block"}
		}
		return r.terminal(b, term, objOf(p.Val("args")))
	}
	switch method {
	case "server.status":
		return obj("api_revision", 24.0), nil
	case "session.list":
		list := []any{}
		for _, s := range r.sessions {
			list = append(list, obj("session_id", s.id, "label", s.label))
		}
		return obj("sessions", list), nil
	case "session.create":
		key := strVal(p, "idempotency_key")
		if was := r.made[key]; was != nil {
			return was, nil
		}
		r.n++
		w, made := r.newWindow(objOf(p.Val("initial_windows").([]any)[0]))
		s := &fakeRexSession{id: fmt.Sprint("session:", 100+r.n), label: strVal(p, "label"), windows: []*fakeRexWindow{w}}
		r.sessions = append(r.sessions, s)
		out := obj("session_id", s.id, "initial_windows", []any{made})
		if r.made = map[string]*jsonx.Object{key: out}; r.dropCreate {
			r.dropCreate = false
			for _, c := range r.conns {
				c.CloseNow()
			}
		}
		return out, nil
	}
	if ses == nil {
		return nil, missing
	}
	switch method {
	case "session.view":
		windows := []any{}
		for _, w := range ses.windows {
			blocks := []any{}
			for _, b := range w.blocks {
				blocks = append(blocks, obj("block_id", b.id, "label", "shell", "creator_name", b.creator))
			}
			windows = append(windows, obj("window_id", w.id, "label", w.label, "focused_block_id", w.blocks[0].id,
				"layers", []any{obj("layer_id", "layer:1", "kind", "tiled", "blocks", blocks)}))
		}
		return obj("revision", 3.0, "session_id", ses.id, "label", ses.label, "windows", windows), nil
	case "session.new_window":
		w, made := r.newWindow(p)
		ses.windows = append(ses.windows, w)
		return made, nil
	case "session.close_window":
		ses.windows = slices.DeleteFunc(ses.windows, func(w *fakeRexWindow) bool { return w.id == strVal(p, "window_id") })
	case "session.set_window_label":
		for _, w := range ses.windows {
			if w.id == strVal(p, "window_id") {
				w.label = strVal(p, "label")
			}
		}
	case "session.set_label":
		ses.label = strVal(p, "label")
	case "session.destroy":
		r.sessions = slices.DeleteFunc(r.sessions, func(s *fakeRexSession) bool { return s == ses })
	case "session.move_window", "session.move":
	case "block.event":
		e := objOf(p.Val("event"))
		if strVal(e, "type") == "paste" {
			// As into an agent's box, which asks for brackets.
			r.writes[strVal(p, "block_id")] += "\x1b[200~" + strVal(objOf(e.Val("payload")), "text") + "\x1b[201~"
			break
		}
		r.events = append(r.events, strVal(objOf(e.Val("payload")), "key"))
	default:
		return nil, &RPCError{Code: "method_not_found", Message: method}
	}
	return obj(), nil
}

func (r *fakeRex) terminal(b *fakeRexBlock, method string, args *jsonx.Object) (*jsonx.Object, error) {
	switch method {
	case "process":
		p := obj("pid", b.pid, "name", b.name, "cwd", b.cwd)
		return obj("child", obj("pid", 10.0, "name", "zsh", "argv0", "-zsh"), "foreground", p), nil
	case "title":
		return obj("title", b.title), nil
	case "pwd":
		return obj("pwd", "file:///w"), nil
	case "size":
		if b.cols > 0 {
			return obj("columns", b.cols, "rows", b.rows), nil
		}
		return obj("columns", 80.0, "rows", 3.0), nil
	case "resize":
		b.cols, b.rows = args.Val("columns").(float64), args.Val("rows").(float64)
		return obj(), nil
	case "program_status":
		if b.records != nil {
			return obj("records", b.records), nil
		}
		if b.state == "" {
			return obj("records", []any{}), nil
		}
		return obj("records", []any{obj("state", b.state, "app", b.app, "kind", "")}), nil
	case "format":
		text := strings.Join(b.lines, "\r\n")
		budget := int(args.Val("max_bytes").(float64))
		if len(text) > budget {
			return obj("content", text[:budget], "id", 7.0, "total", float64(len(text)), "eof", false), nil
		}
		return obj("content", text, "total", float64(len(text)), "eof", true), nil
	case "blob_read":
		text := strings.Join(b.lines, "\r\n")
		return obj("id", 7.0, "data", text[int(args.Val("offset").(float64)):], "eof", true), nil
	case "write":
		data := strVal(args, "data")
		r.writes[b.id] += data
		b.typed += data
		if strings.HasSuffix(b.typed, "\r") {
			if line := strings.TrimSpace(b.typed); strings.Contains(line, "claude") && b.state == "" {
				b.name, b.argv, b.state, b.app, b.pid = "2.1.327", []string{"claude"}, "idle", "claude-code", b.pid+1000
			} else if strings.HasSuffix(line, " dima") && b.state == "" {
				b.name, b.argv, b.state, b.app, b.pid = "dima", []string{"dima"}, "idle", "", b.pid+1000
			} else if strings.Contains(line, "env PATH=") && b.state == "" {
				b.name, b.argv, b.state, b.app, b.pid = "opencode", []string{"opencode"}, "idle", "", b.pid+1000
			} else if strings.HasSuffix(line, " opencode") {
				b.lines = append(b.lines, "zsh: command not found: opencode", "~ %")
			} else if strings.Contains(line, "nosuch") {
				b.lines = append(b.lines, "zsh: command not found: nosuch", "~ %")
			}
			b.typed = ""
		}
		return obj(), nil
	}
	return nil, &RPCError{Code: "method_not_found", Message: method}
}

func (r *fakeRex) has(call string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.calls, func(c string) bool { return strings.HasPrefix(c, call) })
}

// besideRex is the old herdr with r beside it.
func besideRex(t *testing.T, r *fakeRex, old Backend) *RexBackend {
	env := func(k string) string {
		if k == "ALMA_REX_SOCKET" {
			return "unix://" + r.socket
		}
		return ""
	}
	b, ok := WithRex(old, env, "/home/me", "linux").(*RexBackend)
	if !ok {
		t.Fatal("no Rex")
	}
	b.rex.sleep = func(time.Duration) { time.Sleep(time.Millisecond) }
	b.rex.argvOf = func(pid int) []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, s := range r.sessions {
			for _, w := range s.windows {
				for _, x := range w.blocks {
					if int(x.pid) == pid {
						return x.argv
					}
				}
			}
		}
		return nil
	}
	t.Cleanup(b.Close)
	return b
}

func herdrWith(snap func(b *fakeBackend) (*jsonx.Object, error)) *fakeBackend {
	return &fakeBackend{socket: "/nowhere/herdr.sock", sockets: []string{"/nowhere/herdr.sock"}, snap: snap}
}

func herdrGone(*fakeBackend) (*jsonx.Object, error) {
	return nil, errors.New("connect: no such file or directory")
}

func herdrOne(*fakeBackend) (*jsonx.Object, error) {
	return obj("version", "0.9", "workspaces", []any{obj("workspace_id", "w1")}, "tabs", []any{obj("tab_id", "w1:t1")},
		"panes", []any{obj("pane_id", "w1:p1")}, "layouts", []any{}), nil
}

func idsIn(snap *jsonx.Object, list, key string) string {
	var out []string
	for _, x := range objsIn(snap.Val(list)) {
		out = append(out, strVal(x, key))
	}
	return strings.Join(out, " ")
}

func mustCall(t *testing.T, b *RexBackend, method string, params *jsonx.Object) *jsonx.Object {
	t.Helper()
	v, err := b.Call(method, params, 10*time.Second)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return objOf(v)
}

func TestRexSessionsStandBesideHerdrs(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrOne))
	snap, err := b.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := idsIn(snap, "workspaces", "workspace_id"); got != "w1 rx:session:1" {
		t.Fatal(got)
	}
	if got := idsIn(snap, "panes", "pane_id"); got != "w1:p1 rx:block:1 rx:block:2" {
		t.Fatalf("only terminals are panes: %s", got)
	}
	if snap.Val("version") != "0.9" {
		t.Fatalf("herdr's version stays: %v", snap.Val("version"))
	}
	panes, tabs := objsIn(snap.Val("panes")), objsIn(snap.Val("tabs"))
	claude, shell := panes[1], panes[2]
	if claude.Val("agent") != "claude" || claude.Val("agent_status") != "working" || claude.Val("cwd") != "/w" || claude.Val("terminal_title_stripped") != "Fix it" {
		t.Fatalf("%v", claude)
	}
	if shell.Val("agent") != nil || shell.Val("agent_status") != "unknown" {
		t.Fatalf("%v", shell)
	}
	if tabs[1].Val("label") != "" || tabs[2].Val("label") != "logs" {
		t.Fatalf("Rex's own window names aren't names: %v", tabs)
	}
	// None of it is herdr's to move into Herdr Core.
	if n := LegacyCount(snap); n != 0 {
		t.Fatalf("%d Rex panes counted as herdr's", n)
	}
}

func TestRexAloneAndHerdrAlone(t *testing.T) {
	r := newFakeRex(t)
	old := herdrWith(herdrGone)
	b := besideRex(t, r, old)
	snap, err := b.Snapshot(context.Background())
	if err != nil || snap.Val("version") != "rex" {
		t.Fatal(snap, err)
	}
	if b.Answers("w1:p1") || !b.Answers("rx:block:1") {
		t.Fatal("herdr's chats aren't closed because herdr is off")
	}
	if !slices.Contains(b.Sockets(), r.socket) {
		t.Fatal("the hub has Rex's socket to read")
	}
	b.SetSocket(r.socket)
	if old.Socket() == r.socket {
		t.Fatal("herdr's client moved to Rex's socket")
	}
	r.stop()
	old.snap = herdrOne
	if snap, err = b.Snapshot(context.Background()); err != nil || idsIn(snap, "panes", "pane_id") != "w1:p1" {
		t.Fatal(snap, err)
	}
	if b.Answers("rx:block:1") || !b.Answers("w1:p1") {
		t.Fatal("Rex is off")
	}
	r.start()
	if snap, err = b.Snapshot(context.Background()); err != nil || idsIn(snap, "workspaces", "workspace_id") != "w1 rx:session:1" {
		t.Fatal("Rex back: ", snap, err)
	}
}

func TestNoRexLeavesHerdrAsItWas(t *testing.T) {
	old := herdrWith(herdrOne)
	for _, env := range []map[string]string{{"ALMA_REX": "0"}} {
		if b := WithRex(old, func(k string) string { return env[k] }, "/h", "linux"); b != Backend(old) {
			t.Fatal("turned off")
		}
	}
	if b := WithRex(old, func(string) string { return "" }, "/h", "windows"); b != Backend(old) {
		t.Fatal("not on Windows")
	}
	b := WithRex(old, func(k string) string { return map[string]string{"ALMA_REX_SOCKET": "/nowhere/rex.sock"}[k] }, "/h", "linux").(*RexBackend)
	snap, err := b.Snapshot(context.Background())
	if want, _ := herdrOne(nil); err != nil || jsonx.MarshalString(snap) != jsonx.MarshalString(want) {
		t.Fatal(snap, err)
	}
	if got := b.Sockets(); len(got) != 1 {
		t.Fatal(got)
	}
}

func TestRexScreen(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	r.mu.Lock()
	_, x := r.block("block:1")
	x.lines = nil
	for i := range 40_000 {
		x.lines = append(x.lines, fmt.Sprintf("line %d", i))
	}
	x.lines = append(x.lines, "\x1b[0m\x1b[31mred\x1b[3Cgap\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", "é", "")
	r.mu.Unlock()
	text := func(p *jsonx.Object) string {
		p.Set("pane_id", "rx:block:1")
		return strVal(objOf(mustCall(t, b, "pane.read", p).Val("read")), "text")
	}
	if got := text(obj("source", "visible", "format", "ansi")); got != "\x1b[0m\x1b[31mred   gaplink\né" {
		t.Fatalf("%q", got)
	}
	if got := strings.Split(text(obj("lines", 1000.0)), "\n"); len(got) != 999 || got[0] != "line 39003" {
		t.Fatalf("%d %q", len(got), got[0])
	}
}

func TestRexKeysAndText(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	mustCall(t, b, "pane.send_text", obj("pane_id", "rx:block:2", "text", "ls"))
	mustCall(t, b, "pane.send_keys", obj("pane_id", "rx:block:2", "keys", []any{"enter"}))
	mustCall(t, b, "pane.send_keys", obj("pane_id", "rx:block:2", "keys", []any{"up", "ctrl+c"}))
	if r.writes["block:2"] != "ls\r\x03" || !slices.Equal(r.events, []string{"arrow_up"}) {
		t.Fatalf("%q %v", r.writes["block:2"], r.events)
	}
	if _, err := b.Call("pane.read", obj("pane_id", "rx:block:9"), time.Second); err == nil || err.(*RPCError).Code != "pane_not_found" {
		t.Fatal(err)
	}
}

func TestRexWorkspaceFromFirstToLast(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrOne))
	b.Snapshot(context.Background())
	made := mustCall(t, b, "workspace.create", obj("cwd", "~/proj", "backend", "rex"))
	ws := WorkspaceIDOf(made)
	pane := strVal(objOf(made.Val("root_pane")), "pane_id")
	if !isRexID(ws) || !isRexID(pane) || !r.has(`session.create {"label":"proj","initial_windows":[{"layout":{"block":{"flavor":"com.superlogical.terminal.shell","options":{"cwd":"/home/me/proj"}}}}],"idempotency_key":"alma-`) {
		t.Fatal(made, r.calls)
	}
	started := mustCall(t, b, "agent.start", obj("pane_id", pane, "kind", "claude", "name", "claude-7", "args", []any{"--resume", "it's"}))
	if objOf(started.Val("agent")).Val("pane_id") != pane {
		t.Fatal(started)
	}
	if got, want := r.writes[fromRexID(pane)], `HERDR_PANE_ID=`+shellQuote(pane)+` claude --resume 'it'\''s'`+"\r"; got != want {
		t.Fatalf("%q want %q", got, want)
	}
	if _, err := b.Call("agent.start", obj("pane_id", pane, "kind", "codex"), time.Second); err == nil || !strings.Contains(err.Error(), "not an available shell") {
		t.Fatal(err)
	}
	// By its name, as herdr takes it; what was typed ends in Enter.
	r.writes = map[string]string{}
	sent := mustCall(t, b, "agent.prompt", obj("target", "claude-7", "text", "two\nlines"))
	if objOf(sent.Val("agent")).Val("pane_id") != pane || r.writes[fromRexID(pane)] != "\x1b[200~two\nlines\x1b[201~\r" {
		t.Fatalf("%v %q", sent, r.writes)
	}
	mustCall(t, b, "agent.prompt", obj("target", pane, "text", "/model opus"))
	if !strings.HasSuffix(r.writes[fromRexID(pane)], "\r/model opus\r") {
		t.Fatalf("a command is typed: %q", r.writes)
	}
	tab := mustCall(t, b, "tab.create", obj("workspace_id", ws, "label", "two"))
	tabID := strVal(objOf(tab.Val("tab")), "tab_id")
	mustCall(t, b, "tab.rename", obj("tab_id", tabID, "label", "three"))
	snap, _ := b.Snapshot(context.Background())
	if tabs := objsIn(snap.Val("tabs")); tabs[len(tabs)-1].Val("label") != "three" {
		t.Fatal(tabs)
	}
	mustCall(t, b, "tab.move", obj("tab_id", tabID, "insert_index", 0.0))
	if !r.has(`session.move_window {"session_id":"` + fromRexID(ws) + `","window_id":"` + fromRexID(tabID) + `","before_window_id":`) {
		t.Fatal(r.calls)
	}
	mustCall(t, b, "tab.close", obj("tab_id", tabID))
	mustCall(t, b, "workspace.close", obj("workspace_id", ws))
	snap, _ = b.Snapshot(context.Background())
	if got := idsIn(snap, "workspaces", "workspace_id"); got != "w1 rx:session:1" {
		t.Fatal(got)
	}
}

func TestRexAgentNotInstalledAndNoAgent(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	_, err := b.Call("agent.start", obj("pane_id", "rx:block:2", "kind", "nosuch"), 10*time.Second)
	if e, ok := asRPCError(err); !ok || e.Code != "agent_not_found" {
		t.Fatal(err)
	}
	r.writes = map[string]string{}
	if _, err := b.Call("agent.prompt", obj("target", "rx:block:2", "text", "rm -rf x"), time.Second); err == nil || len(r.writes) != 0 {
		t.Fatalf("a message is never typed into a shell: %v %q", err, r.writes)
	}
}

// An agent slow to come up is waited for while what was typed still runs, as
// in Herdr Core (postmortem/883), and not for longer than the caller waits.
func TestRexSlowStart(t *testing.T) {
	for _, c := range []struct {
		name    string
		argv    []string // in front until the agent is up
		up      time.Duration
		timeout time.Duration
		ok      bool
		took    time.Duration // at most
	}{
		{"still on its way after 45 s", []string{"sh", "/home/me/bin/prepare"}, 60 * time.Second, agentStartCallMS * time.Millisecond, true, 64 * time.Second},
		{"back at the shell", []string{"-zsh"}, 60 * time.Second, agentStartCallMS * time.Millisecond, false, 46 * time.Second},
		{"never up", []string{"sh", "/home/me/bin/prepare"}, time.Hour, agentStartCallMS * time.Millisecond, false, 76 * time.Second},
		{"the caller waits less", []string{"sh", "/home/me/bin/prepare"}, time.Hour, 50 * time.Second, false, 50 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newFakeRex(t)
			b := besideRex(t, r, herdrWith(herdrGone))
			begin := time.Unix(1_800_000_000, 0)
			clock := begin
			b.rex.now = func() time.Time { return clock }
			b.rex.sleep = func(d time.Duration) {
				clock = clock.Add(d)
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.writes["block:2"] == "" {
					return
				}
				_, x := r.block("block:2")
				x.name, x.argv, x.pid = c.argv[0], c.argv, 900
				if clock.Sub(begin) >= c.up {
					x.name, x.argv, x.state, x.app, x.pid = "2.1.327", []string{"claude"}, "idle", "claude-code", 901
				}
			}
			// pi: the fake brings claude up at once.
			_, err := b.Call("agent.start", obj("pane_id", "rx:block:2", "kind", "pi"), c.timeout)
			if c.ok != (err == nil) {
				t.Fatal(err)
			}
			if e, ok := asRPCError(err); err != nil && (!ok || e.Code != "timeout") {
				t.Fatal(err)
			}
			if took := clock.Sub(begin); took > c.took || took < 40*time.Second {
				t.Fatalf("took %v", took)
			}
		})
	}
}

// What a blocked program waits for, in Rex's words (OSC 7501's kinds).
func TestRexBlockedKinds(t *testing.T) {
	root := func(kv ...any) *jsonx.Object { return obj(append([]any{"app", "claude-code"}, kv...)...) }
	for _, c := range []struct {
		name         string
		records      []any
		status, kind any
	}{
		{"an approval", []any{root("state", "blocked", "kind", "permission")}, "blocked", "approve"},
		{"no word of what", []any{root("state", "blocked")}, "blocked", "approve"},
		{"a question", []any{root("state", "blocked", "kind", "question")}, "blocked", "ask"},
		{"a login is no yes or no", []any{root("state", "blocked", "kind", "auth")}, "blocked", "ask"},
		{"a worker waits while the program works", []any{root("state", "working"), obj("id", "w1", "state", "working"), obj("id", "w2", "state", "blocked", "kind", "question")}, "blocked", "ask"},
		{"a worker's state is not the program's", []any{root("state", "idle"), obj("id", "w1", "state", "working")}, "idle", nil},
		{"a state from a later Rex", []any{root("state", "dreaming")}, "idle", nil},
	} {
		r := newFakeRex(t)
		_, x := r.block("block:1")
		x.records = c.records
		snap, err := besideRex(t, r, herdrWith(herdrGone)).Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if p := objsIn(snap.Val("panes"))[0]; p.Val("agent_status") != c.status || p.Val("blocked_kind") != c.kind {
			t.Errorf("%s: %v %v", c.name, p.Val("agent_status"), p.Val("blocked_kind"))
		}
	}
}

// A create whose answer was lost is asked again, and makes one workspace.
func TestRexCreatesOnce(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	b.Snapshot(context.Background())
	r.mu.Lock()
	r.dropCreate = true
	r.mu.Unlock()
	ws := WorkspaceIDOf(mustCall(t, b, "workspace.create", obj("cwd", "/w", "backend", "rex")))
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) != 2 || ws != RexPrefix+r.sessions[1].id {
		t.Fatalf("%d sessions, %s", len(r.sessions), ws)
	}
}

// A chat in Rex starts on the login picked, and with the environment asked for.
func TestRexAccountAndEnv(t *testing.T) {
	home := t.TempDir()
	accounts := accountsIn(t, home)
	x, err := accounts.Add("claude", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	b.rex.accounts = accounts
	router := &CallRouter{Old: b.Call, Dirs: NewWorkspaceDirs("")}
	if _, err := router.CallDirect("agent.start", obj("pane_id", "rx:block:2", "kind", "claude", "account", x.ID, "env", obj("FOO", "a b")), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if got, want := r.writes["block:2"], "CLAUDE_CONFIG_DIR="+shellQuote(x.Dir)+" FOO='a b' HERDR_PANE_ID="+shellQuote("rx:block:2")+" claude\r"; got != want {
		t.Fatalf("%q want %q", got, want)
	}
	if _, err := b.Call("agent.start", obj("pane_id", "rx:block:2", "kind", "claude", "account", "gone"), time.Second); err == nil {
		t.Fatal("started on a login that is gone")
	}
}

// Alma lists the logins to pick from where Rex is, with no Herdr Core.
func TestRexTakesAccounts(t *testing.T) {
	b := besideRex(t, newFakeRex(t), herdrWith(herdrGone))
	rt := &Runtime{Accounts: accountsIn(t, t.TempDir()), rex: b}
	s := &Service{Runtime: rt}
	off := func() any {
		t.Helper()
		w := httptest.NewRecorder()
		if err := s.accountsList(w, httptest.NewRequest("GET", "/api/herdr/accounts", nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return jobj(t, w.Body.String()).Val("off")
	}
	if got := off(); got != nil {
		t.Fatalf("off with Rex there: %v", got)
	}
	b.presentIn = func(string) bool { return false }
	if got := off(); got != true {
		t.Fatalf("off with no Rex: %v", got)
	}
}

// What the agent told Rex it waits for stays on its row; herdr's is read
// off the transcript, as before.
func TestRexBlockedKindStaysOnTheRow(t *testing.T) {
	x := &PaneExtras{Asleep: NewHerdrSleep("", nil)}
	for _, c := range []struct{ id, told, want string }{
		{"rx:block:1", "ask", "ask"},
		{"rx:block:1", "approve", "approve"},
		{"w1:p1", "ask", "approve"},
	} {
		got := x.Extras(c.id, obj("pane_id", c.id, "agent", "claude", "agent_status", "blocked", "blocked_kind", c.told))
		if got.Val("blocked_kind") != c.want {
			t.Errorf("%s told %s: %v, want %s", c.id, c.told, got.Val("blocked_kind"), c.want)
		}
	}
}

// The snapshot says which multiplexers run where Rex is one of them, and
// is as it was without it.
func TestRexNamesWhatRuns(t *testing.T) {
	r := newFakeRex(t)
	none := herdrWith(herdrGone)
	for _, c := range []struct {
		name string
		old  Backend
		core Backend
		want string
	}{
		{"Rex alone", besideRex(t, r, none), nil, `["rex"]`},
		{"both", besideRex(t, r, herdrWith(herdrOne)), nil, `["herdr","rex"]`},
		{"Herdr Core and Rex", besideRex(t, r, none), herdrWith(herdrOne), `["herdr","rex"]`},
		{"Herdr alone", herdrWith(herdrOne), nil, `null`},
	} {
		hub := NewHerdrHub(c.old, c.core, HerdrHubOptions{Present: func(string) bool { return true }, Home: "/home/u", Clock: newFakeClock()})
		hub.Start()
		hub.Check()
		defer hub.Stop()
		snap := hub.CurrentSnapshot()
		if snap == nil {
			why, _ := hub.WhyOffline()
			t.Fatalf("%s: no snapshot: %s", c.name, why)
		}
		if got := jsonx.MarshalString(snap.Val("backends")); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// A Rex terminal takes the size of the view in Alma that shows it.
func TestRexFitsTheView(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	rt := &Runtime{rex: b}
	if rt.HoldSize("w1:p1", 100, 30) != nil {
		t.Fatal("the herdr TUI sizes its own panes")
	}
	held := rt.HoldSize("rx:block:2", 100, 30)
	held.Hold.Resize(120, 40)
	size := func() (float64, float64) {
		r.mu.Lock()
		defer r.mu.Unlock()
		_, x := r.block("block:2")
		return x.cols, x.rows
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c, w := size(); c == 120 && w == 40 {
			break
		}
		if time.Now().After(end) {
			t.Fatal(size())
		}
	}
	// The view that closed leaves it so, and the next one takes it over.
	rt.ParkHold("rx:block:2", held.Hold)
	if again := rt.HoldSize("rx:block:2", 90, 20); !again.HasBefore || again.BeforeCols != 120 || again.Hold != held.Hold {
		t.Fatal(again)
	}
}

// A tab whose shell doesn't know the agent's folder gets it (postmortem/887).
func TestRexStartsAnAgentOffThePath(t *testing.T) {
	_, program := offPathHome(t)
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	mustCall(t, b, "agent.start", obj("pane_id", "rx:block:2", "kind", "opencode"))
	pane := "HERDR_PANE_ID=" + shellQuote("rx:block:2") + " "
	if got, want := r.writes["block:2"], pane+"opencode\r"+pane+"env PATH="+shellQuote(filepath.Dir(program))+`:"$PATH" opencode`+"\r"; got != want {
		t.Fatalf("%q want %q", got, want)
	}
}

// Dim is run as dima, and a long paste to it goes in short ones (submit.go).
func TestRexDim(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	mustCall(t, b, "agent.start", obj("pane_id", "rx:block:2", "kind", "dim"))
	if got := r.writes["block:2"]; !strings.HasSuffix(got, " dima\r") {
		t.Fatalf("%q", got)
	}
	long := "one\ntwo\nthree\nfour\nfive"
	r.writes = map[string]string{}
	mustCall(t, b, "agent.prompt", obj("target", "rx:block:2", "text", long))
	if got := r.writes["block:2"]; got != DimPaste(long)+"\r" || strings.Count(got, "\x1b[200~") < 2 {
		t.Fatalf("%q", got)
	}
	r.writes = map[string]string{}
	mustCall(t, b, "pane.send_text", obj("pane_id", "rx:block:2", "text", "\x1b[200~"+long+"\x1b[201~"))
	if got := r.writes["block:2"]; got != DimPaste(long) {
		t.Fatalf("%q", got)
	}
}

func TestRexKeepsTheConversationAlmaFound(t *testing.T) {
	r := newFakeRex(t)
	b := besideRex(t, r, herdrWith(herdrGone))
	b.Snapshot(context.Background())
	mustCall(t, b, "pane.report_agent_session", obj("pane_id", "rx:block:1", "agent", "claude", "seq", 2.0, "agent_session_id", "abc"))
	session := func() any {
		snap, err := b.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return objOf(objsIn(snap.Val("panes"))[0].Val("agent_session")).Val("value")
	}
	if got := session(); got != "abc" {
		t.Fatal(got)
	}
	info := objOf(mustCall(t, b, "pane.process_info", obj("pane_id", "rx:block:1")).Val("process_info"))
	if jsonx.MarshalString(info) != `{"shell_pid":10,"foreground_process_group_id":11,"foreground_processes":[{"pid":11,"argv":["claude"],"cwd":"/w"}]}` {
		t.Fatal(info)
	}
	// Another Claude in the same terminal is another conversation.
	r.mu.Lock()
	_, x := r.block("block:1")
	x.pid = 50
	r.mu.Unlock()
	mustCall(t, b, "pane.get", obj("pane_id", "rx:block:1"))
	snap, _ := b.Snapshot(context.Background())
	if s := objsIn(snap.Val("panes"))[0].Val("agent_session"); s != nil {
		t.Fatal(s)
	}
}

func TestRexEventsKickButSpinnersDont(t *testing.T) {
	r := newFakeRex(t)
	old := herdrWith(herdrGone)
	b := besideRex(t, r, old)
	b.Snapshot(context.Background())
	got := make(chan string, 9)
	closed := make(chan error, 1)
	leave := b.Subscribe(func(e string, _ *jsonx.Object) { got <- e }, func(err error) { closed <- err })
	defer leave()
	if old.subscribes != 0 {
		t.Fatal("no herdr to subscribe to")
	}
	r.event("block:1", "title_changed", obj("title", "✶ Fix it"))
	r.mu.Lock()
	_, x := r.block("block:1")
	x.state = "blocked"
	r.mu.Unlock()
	r.event("block:1", "program_status_changed", obj())
	select {
	case e := <-got:
		if e != "rex.program_status_changed" {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	snap, _ := b.Snapshot(context.Background())
	if p := objsIn(snap.Val("panes"))[0]; p.Val("agent_status") != "blocked" || p.Val("blocked_kind") != "approve" {
		t.Fatal(p)
	}
	// Herdr starts: the hub is told to subscribe again, now to both.
	old.snap = herdrOne
	b.Snapshot(context.Background())
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("not told")
	}
}

func TestNewWorkspaceGoesToRexWhenAsked(t *testing.T) {
	var got []any
	first := false
	r := &CallRouter{
		Old: func(m string, p any, _ time.Duration) (any, error) {
			got = append(got, objOf(p).Val("backend"))
			return obj(), nil
		},
		Backends: func() (bool, bool) { return true, true },
		RexFirst: func() bool { return first },
	}
	for _, c := range []struct {
		backend any
		first   bool
		want    any
	}{{"rex", false, "rex"}, {nil, true, "rex"}, {nil, false, nil}, {"herdr", true, nil}} {
		got, first = nil, c.first
		p := obj("cwd", "/w")
		if c.backend != nil {
			p.Set("backend", c.backend)
		}
		if _, err := r.toBackend("workspace.create", p, time.Second); err != nil || len(got) != 1 || got[0] != c.want {
			t.Fatalf("%+v: %v %v", c, got, err)
		}
	}
	on, _ := jsonx.ParseString(`{"general":{"herdrNewWorkspacesOnRex":true}}`)
	if !NewWorkspacesOnRex(objOf(on)) || NewWorkspacesOnRex(nil) {
		t.Fatal("the setting")
	}
}
