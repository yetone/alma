package herdr

// Rex's sessions, windows and terminal blocks as herdr's workspaces, tabs
// and panes: the snapshot, and herdr's methods on them. Rex's ids are
// carried through behind RexPrefix.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// RexPrefix begins the ids of Rex's workspaces, tabs and panes.
const RexPrefix = "rx:"

const (
	rexTerminal = "com.superlogical.terminal"
	rexShell    = rexTerminal + ".shell"
	// rexFactsFor is how long what a block said stands without an event.
	rexFactsFor = 5 * time.Second
	// rexTailMin and rexTailMax bound how much of a block's output a read
	// asks for: Rex answers all its scrollback otherwise. rexTailRow is a
	// styled row at its longest, about.
	rexTailMin, rexTailMax, rexTailRow = 64 << 10, 900 << 10, 512
	// rexWriteChunk is what one write types: a message holds 1 MiB.
	rexWriteChunk = 64 << 10
	// rexPasteMax is the longest text one paste event takes, escaped.
	rexPasteMax = 128 << 10
)

func isRexID(id string) bool     { return strings.HasPrefix(id, RexPrefix) }
func fromRexID(id string) string { return strings.TrimPrefix(id, RexPrefix) }

// rexFacts is what a block last said of itself.
type rexFacts struct {
	at         time.Time
	title, cwd string
	cols, rows float64
	child, fg  *jsonx.Object // process: pid, name, cwd, argv
	status     *jsonx.Object // program_status: state, app, kind
}

type rexSession struct {
	agent, id string
	seq, pid  float64
}

type rexSource struct {
	client *rexClient
	home   string
	sleep  func(time.Duration)
	now    func() time.Time
	// argvOf is a local process's command line in words (nil: none).
	argvOf func(pid int) []string
	// accounts is the person's further logins (nil: none).
	accounts *AgentAccounts

	mu       sync.Mutex
	facts    map[string]*rexFacts
	argvs    map[int][]string
	sessions map[string]rexSession // block: the conversation Alma found
	names    map[string]string     // agent.start's name: block
	place    map[string]string     // block or window: session
	windows  map[string][]string   // session: its windows, in order
	blocks   map[string][]string   // window: its terminals
	order    []string              // sessions, in order
}

func newRexSource(client *rexClient, home string) *rexSource {
	return &rexSource{
		client: client, home: home, sleep: time.Sleep, now: time.Now, argvOf: processArgv,
		facts: map[string]*rexFacts{}, argvs: map[int][]string{}, sessions: map[string]rexSession{}, names: map[string]string{},
		place: map[string]string{}, windows: map[string][]string{}, blocks: map[string][]string{},
	}
}

// processArgv is a process's words, as /proc or ps has them.
func processArgv(pid int) []string {
	if pid <= 0 {
		return nil
	}
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			return nil
		}
		s := strings.TrimRight(string(b), "\x00")
		if s == "" {
			return nil
		}
		return strings.Split(s, "\x00")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// noteEvent takes an event: false for one nothing shown changes by.
func (s *rexSource) noteEvent(name, block string, payload *jsonx.Object) bool {
	if block == "" {
		return strings.HasPrefix(name, "session_") || strings.HasPrefix(name, "window_") ||
			strings.HasPrefix(name, "block_") || name == "active_window_changed"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.facts[block]
	switch name {
	case "title_changed":
		// Agents turn a spinner in their titles, many times a second.
		if title, ok := strAt(payload, "title"); ok && f != nil {
			moved := Spinnerless(f.title) != Spinnerless(title)
			f.title = title
			return moved
		}
	case "program_status_changed", "program_status_removed", "process_changed", "pwd_changed", "child_exited":
	default:
		return false
	}
	if f != nil {
		f.at = time.Time{}
	}
	return true
}

// blockCall is one of a terminal's own methods.
func (s *rexSource) blockCall(block, method string, args *jsonx.Object, timeout time.Duration) (*jsonx.Object, error) {
	session, err := s.sessionOf(block, timeout)
	if err != nil {
		return nil, err
	}
	if args == nil {
		args = jsonx.NewObject()
	}
	v, err := s.client.Call(rexTerminal+"."+method, obj("session_id", session, "block_id", block, "args", args), timeout)
	return objOf(v), err
}

// sessionOf is the session a block or window is in, looked for once more
// when it isn't known (one just made).
func (s *rexSource) sessionOf(id string, timeout time.Duration) (string, error) {
	look := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.place[id]
	}
	if session := look(); session != "" {
		return session, nil
	}
	if _, err := s.views(timeout); err != nil {
		return "", err
	}
	if session := look(); session != "" {
		return session, nil
	}
	return "", &RPCError{Code: "not_found", Message: id + " is no longer open"}
}

// views reads every session's windows and blocks, and notes where each is.
func (s *rexSource) views(timeout time.Duration) ([]*jsonx.Object, error) {
	v, err := s.client.Call("session.list", nil, timeout)
	if err != nil {
		return nil, err
	}
	var out []*jsonx.Object
	place, windows, blocks := map[string]string{}, map[string][]string{}, map[string][]string{}
	var order []string
	for _, x := range objsIn(val(objOf(v), "sessions")) {
		id := strVal(x, "session_id")
		if id == "" {
			continue
		}
		got, err := s.client.Call("session.view", obj("session_id", id), timeout)
		if e, ok := asRPCError(err); ok && (e.Code == "session_not_found" || e.Code == "not_found") {
			continue // closed since the list
		} else if err != nil {
			return nil, err
		}
		view := objOf(got)
		if inner := objOf(val(view, "view")); inner != nil {
			view = inner
		}
		if view == nil {
			continue
		}
		out = append(out, view)
		order = append(order, id)
		for _, w := range objsIn(view.Val("windows")) {
			win := strVal(w, "window_id")
			place[win] = id
			windows[id] = append(windows[id], win)
			for _, b := range rexTerminals(w) {
				place[b] = id
				blocks[win] = append(blocks[win], b)
			}
		}
	}
	s.mu.Lock()
	s.place, s.windows, s.blocks, s.order = place, windows, blocks, order
	s.mu.Unlock()
	return out, nil
}

// rexTerminals is a window's terminals, those in its layout before the
// floating ones. Other kinds of block have no screen to show.
func rexTerminals(window *jsonx.Object) []string {
	var tiled, floating []string
	for _, l := range objsIn(val(window, "layers")) {
		for _, b := range objsIn(l.Val("blocks")) {
			if strVal(b, "creator_name") != rexTerminal {
				continue
			}
			if strVal(l, "kind") == "tiled" {
				tiled = append(tiled, strVal(b, "block_id"))
			} else {
				floating = append(floating, strVal(b, "block_id"))
			}
		}
	}
	return append(tiled, floating...)
}

// factsOf is what a block says of itself: kept until an event says it
// changed, or for rexFactsFor. A question that fails leaves its field empty.
func (s *rexSource) factsOf(block string, fresh bool, timeout time.Duration) (*rexFacts, error) {
	s.mu.Lock()
	had := s.facts[block]
	s.mu.Unlock()
	if !fresh && had != nil && time.Since(had.at) < rexFactsFor {
		return had, nil
	}
	f := &rexFacts{at: time.Now()}
	var res [5]*jsonx.Object
	var errs [5]error
	var wg sync.WaitGroup
	for i, m := range []string{"process", "title", "pwd", "size", "program_status"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i], errs[i] = s.blockCall(block, m, nil, timeout)
		}()
	}
	wg.Wait()
	if errs[0] != nil {
		return nil, errs[0]
	}
	f.child, f.fg = objOf(val(res[0], "child")), objOf(val(res[0], "foreground"))
	if f.fg == nil {
		f.fg = f.child
	}
	f.title = strVal(res[1], "title")
	f.cwd = strVal(f.fg, "cwd")
	if f.cwd == "" {
		f.cwd = folderOfURL(strVal(res[2], "pwd"))
	}
	f.cols, _ = numAt(res[3], "columns")
	f.rows, _ = numAt(res[3], "rows")
	if f.fg != nil && len(strsOf(f.fg.Val("argv"))) == 0 {
		if words := s.argv(f.fg); len(words) > 0 {
			f.fg = f.fg.Clone()
			f.fg.Set("argv", strs(words))
		}
	}
	// A record a program left behind is not the shell's it was started from.
	if !bareShell(f.fg) {
		if list := objsIn(val(res[4], "records")); len(list) > 0 {
			r := shownRecord(list).Clone()
			if app := strVal(r, "effective_app"); app != "" {
				r.Set("app", app)
			}
			f.status = r
		}
	}
	s.mu.Lock()
	s.facts[block] = f
	s.mu.Unlock()
	return f, nil
}

// shownRecord is the record of a block's that stands for it: the program's
// own, which has no id (a worker's names it), unless only a worker waits on
// the person. Both are true then, and that one needs somebody.
func shownRecord(list []*jsonx.Object) *jsonx.Object {
	own := list[max(0, slices.IndexFunc(list, func(r *jsonx.Object) bool { return strVal(r, "id") == "" }))]
	if strVal(own, "state") != "blocked" {
		if i := slices.IndexFunc(list, func(r *jsonx.Object) bool { return strVal(r, "state") == "blocked" }); i >= 0 {
			return list[i]
		}
	}
	return own
}

// argv is a process's words, asked of this computer once a process: Rex
// gives the program's name alone, and Claude Code's is its version.
func (s *rexSource) argv(p *jsonx.Object) []string {
	n, _ := numAt(p, "pid")
	pid := int(n)
	if pid <= 0 || s.argvOf == nil {
		return nil
	}
	s.mu.Lock()
	words, ok := s.argvs[pid]
	s.mu.Unlock()
	if ok && !bareWords(words) {
		return words
	}
	// A shell's words are read again: the pid may be exec'd into the agent.
	words = s.argvOf(pid)
	s.mu.Lock()
	if len(s.argvs) > 500 {
		clear(s.argvs)
	}
	s.argvs[pid] = words
	s.mu.Unlock()
	return words
}

// bareWords is whether the words start a shell with nothing to run.
func bareWords(argv []string) bool {
	if len(argv) == 0 {
		return true
	}
	if !shells[programName(argv[0])] {
		return false
	}
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") || a == "-c" {
			return false
		}
	}
	return true
}

// bareShell is whether p is a shell at its prompt, or no process at all.
func bareShell(p *jsonx.Object) bool {
	if p == nil {
		return true
	}
	if argv := strsOf(p.Val("argv")); len(argv) > 0 {
		return bareWords(argv)
	}
	return shells[programName(strVal(p, "name"))]
}

func folderOfURL(s string) string {
	if u, err := url.Parse(s); err == nil && u.Scheme == "file" {
		return u.Path
	}
	return ""
}

// terminal is a block as Herdr Core gives a terminal, for what reads one.
func (f *rexFacts) terminal() *jsonx.Object {
	t := jsonx.NewObject()
	if f.fg != nil {
		t.Set("foreground", f.fg)
	}
	if f.status != nil {
		t.Set("status", f.status)
	}
	return t
}

func (f *rexFacts) agent() string {
	if f.fg == nil {
		return ""
	}
	return CoreAgentOf(f.terminal())
}

// sessionIn is the conversation Alma found in a block while the program it
// was found for is still the one there.
func (s *rexSource) sessionIn(block string, f *rexFacts, agent string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	had, ok := s.sessions[block]
	if !ok {
		return nil
	}
	pid, _ := numAt(f.fg, "pid")
	if agent != had.agent || pid != had.pid {
		delete(s.sessions, block)
		return nil
	}
	name := had.agent
	if herdrtranscript.IsPiAgent(name) {
		name = "pi"
	}
	return agentSession(name, "id", had.id)
}

// unnamedWindow is Rex's own label for a window nobody named.
var unnamedWindow = regexp.MustCompile(`^Window [0-9a-f]{8}$`)

// Snapshot is Rex's sessions as herdr's snapshot.
func (s *rexSource) Snapshot(timeout time.Duration) (*jsonx.Object, error) {
	views, err := s.views(timeout)
	if errors.Is(err, errRexDropped) {
		views, err = s.views(timeout) // a server started again since
	}
	if err != nil {
		return nil, err
	}
	facts := s.allFacts(timeout)
	workspaces, tabs, panes, layouts := []any{}, []any{}, []any{}, []any{}
	for _, view := range views {
		session := strVal(view, "session_id")
		ws := RexPrefix + session
		var wsStatus []string
		wsPanes, wsTabs := 0, 0
		for _, w := range objsIn(view.Val("windows")) {
			tab := RexPrefix + strVal(w, "window_id")
			var statuses []string
			rects := []any{}
			focused := ""
			for _, block := range rexTerminals(w) {
				f := facts[block]
				if f == nil {
					continue // closed since the list
				}
				id := RexPrefix + block
				agent := f.agent()
				status := CoreStatusOf(f.terminal(), agent, false)
				var cwd, named any
				if f.cwd != "" {
					cwd = f.cwd
				}
				if agent != "" {
					named = agent
				}
				p := obj("pane_id", id, "terminal_id", block, "workspace_id", ws, "tab_id", tab, "focused", false,
					"cwd", cwd, "foreground_cwd", cwd, "agent", named,
					"terminal_title", f.title, "terminal_title_stripped", stripTitleMarks(f.title), "agent_status", status)
				if status == "blocked" {
					// Rex's kinds are permission, question and auth (a login or a
					// password): only the first is a yes or no.
					kind := "approve"
					if k := strVal(f.status, "kind"); k == "question" || k == "auth" {
						kind = "ask"
					}
					p.Set("blocked_kind", kind)
				}
				p.Set("agent_session", s.sessionIn(block, f, agent))
				panes = append(panes, p)
				statuses = append(statuses, status)
				if focused == "" || block == strVal(w, "focused_block_id") {
					focused = id
				}
				rects = append(rects, obj("pane_id", id, "rect", f.rect()))
			}
			if len(rects) == 0 {
				continue
			}
			for _, r := range rects {
				r := r.(*jsonx.Object)
				r.Set("focused", r.Val("pane_id") == focused)
			}
			label := strVal(w, "label")
			if unnamedWindow.MatchString(label) {
				label = ""
			}
			wsTabs++
			wsPanes += len(rects)
			wsStatus = append(wsStatus, statuses...)
			tabs = append(tabs, obj("tab_id", tab, "workspace_id", ws, "number", float64(wsTabs), "label", label,
				"focused", false, "pane_count", float64(len(rects)), "agent_status", mostUrgent(statuses)))
			layouts = append(layouts, obj("workspace_id", ws, "tab_id", tab, "zoomed", false, "focused_pane_id", focused,
				"panes", rects, "splits", []any{}))
		}
		if wsPanes == 0 {
			continue
		}
		workspaces = append(workspaces, obj("workspace_id", ws, "number", float64(len(workspaces)+1), "label", strVal(view, "label"),
			"focused", false, "pane_count", float64(wsPanes), "tab_count", float64(wsTabs), "agent_status", mostUrgent(wsStatus)))
	}
	return obj("version", "rex", "workspaces", workspaces, "tabs", tabs, "panes", panes, "layouts", layouts), nil
}

func (f *rexFacts) rect() *jsonx.Object {
	w, h := f.cols, f.rows
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return obj("x", 0.0, "y", 0.0, "width", w, "height", h)
}

// allFacts is factsOf every block there is, and forgets the ones closed.
func (s *rexSource) allFacts(timeout time.Duration) map[string]*rexFacts {
	s.mu.Lock()
	open := map[string]bool{}
	for _, list := range s.blocks {
		for _, b := range list {
			open[b] = true
		}
	}
	for b := range s.facts {
		if !open[b] {
			delete(s.facts, b)
		}
	}
	for b := range s.sessions {
		if !open[b] {
			delete(s.sessions, b)
		}
	}
	s.mu.Unlock()
	out := map[string]*rexFacts{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	room := make(chan struct{}, 8)
	for b := range open {
		wg.Add(1)
		go func() {
			defer wg.Done()
			room <- struct{}{}
			defer func() { <-room }()
			if f, err := s.factsOf(b, false, timeout); err == nil {
				mu.Lock()
				out[b] = f
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

// blockOf is the block a pane id or an agent's name stands for.
func (s *rexSource) blockOf(target string) (string, bool) {
	if isRexID(target) {
		return fromRexID(target), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.names[target]
	return b, ok
}

// Call is one of herdr's methods on Rex.
func (s *rexSource) Call(method string, p *jsonx.Object, timeout time.Duration) (any, error) {
	if p == nil {
		p = jsonx.NewObject()
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	out, err := s.call(method, p, timeout)
	if e, ok := asRPCError(err); ok && (e.Code == "not_found" || e.Code == "session_not_found") && (paneMethod.MatchString(method) || strings.HasPrefix(method, "agent.")) {
		return nil, &RPCError{Code: "pane_not_found", Message: "pane " + firstOf(paramStr(p, "pane_id"), paramStr(p, "target")) + " is no longer open"}
	}
	return out, err
}

func (s *rexSource) call(method string, p *jsonx.Object, timeout time.Duration) (any, error) {
	block := fromRexID(paramStr(p, "pane_id"))
	if t := paramStr(p, "target"); t != "" {
		block, _ = s.blockOf(t)
	}
	window, session := fromRexID(paramStr(p, "tab_id")), fromRexID(paramStr(p, "workspace_id"))
	ok := func(_ any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return okResult(), nil
	}
	inWindow := func(method string, kv ...any) (any, error) {
		in, err := s.sessionOf(window, timeout)
		if err != nil {
			return nil, err
		}
		return ok(s.client.Call(method, obj(append([]any{"session_id", in, "window_id", window}, kv...)...), timeout))
	}
	switch method {
	case "ping":
		return s.client.Call("server.status", nil, timeout)

	case "pane.read", "agent.read":
		return s.read(p, block, timeout)

	case "pane.layout":
		f, err := s.factsOf(block, false, timeout)
		if err != nil {
			return nil, err
		}
		return obj("layout", obj("panes", []any{obj("pane_id", RexPrefix+block, "rect", f.rect())})), nil

	case "pane.get":
		f, err := s.factsOf(block, true, timeout)
		if err != nil {
			return nil, err
		}
		var cwd, agent any
		if f.cwd != "" {
			cwd = f.cwd
		}
		if a := f.agent(); a != "" {
			agent = a
		}
		return obj("pane", obj("pane_id", RexPrefix+block, "cwd", cwd, "foreground_cwd", cwd, "agent", agent,
			"agent_session", s.sessionIn(block, f, f.agent()))), nil

	case "pane.process_info":
		f, err := s.factsOf(block, true, timeout)
		if err != nil {
			return nil, err
		}
		return obj("process_info", f.processInfo()), nil

	case "pane.send_text":
		text := paramStr(p, "text")
		// A long paste would reach Dim's model as a file's name (submit.go).
		if strings.Contains(text, "\x1b[200~") {
			if f, err := s.factsOf(block, true, timeout); err == nil && f.agent() == "dim" {
				text = DimPastes(text)
			}
		}
		return ok(nil, s.write(block, text, timeout))

	case "pane.send_keys", "agent.send_keys":
		return ok(nil, s.sendKeys(block, val(p, "keys"), timeout))

	case "pane.close":
		in, err := s.sessionOf(block, timeout)
		if err != nil {
			return nil, err
		}
		return ok(s.client.Call("block.close", obj("session_id", in, "block_id", block), timeout))

	case "pane.report_agent_session":
		return s.reportSession(block, p, timeout)

	case "agent.start":
		return s.startAgent(block, p, timeout)

	case "agent.prompt":
		return s.prompt(block, p, timeout)

	case "tab.create":
		made := obj("session_id", session, "layout", s.shellLayout(s.newCwd(p, session)), "focus", false, "idempotency_key", rexKey())
		if label := paramStr(p, "label"); label != "" {
			made.Set("window_label", label)
		}
		v, err := s.create("session.new_window", made, timeout)
		if err != nil {
			return nil, err
		}
		return s.created(session, objOf(v), "tab", "tab_id")

	case "tab.rename":
		return inWindow("session.set_window_label", "label", paramStr(p, "label"))

	case "tab.move":
		in, err := s.sessionOf(window, timeout)
		if err != nil {
			return nil, err
		}
		// Its place is among the windows there are now.
		if _, err := s.views(timeout); err != nil {
			return nil, err
		}
		s.mu.Lock()
		list := slices.Clone(s.windows[in])
		s.mu.Unlock()
		move := obj("session_id", in, "window_id", window)
		if next := nextAfterMove(list, window, orNumber(val(p, "insert_index"))); next != "" {
			move.Set("before_window_id", next)
		}
		return ok(s.client.Call("session.move_window", move, timeout))

	case "tab.close":
		return inWindow("session.close_window")

	case "workspace.create":
		cwd := s.newCwd(p, "")
		label := paramStr(p, "label")
		if label == "" {
			// Rex would make up two words.
			label = filepath.Base(cwd)
		}
		v, err := s.create("session.create", obj("label", label, "initial_windows", []any{obj("layout", s.shellLayout(cwd))}, "idempotency_key", rexKey()), timeout)
		if err != nil {
			return nil, err
		}
		made := objOf(v)
		first := objsIn(val(made, "initial_windows"))
		if len(first) == 0 {
			return nil, &RPCError{Code: "error", Message: "Rex opened no window"}
		}
		return s.created(strVal(made, "session_id"), first[0], "workspace", "")

	case "workspace.rename":
		return ok(s.client.Call("session.set_label", obj("session_id", session, "label", paramStr(p, "label")), timeout))

	case "workspace.move":
		if _, err := s.views(timeout); err != nil {
			return nil, err
		}
		s.mu.Lock()
		list := slices.Clone(s.order)
		s.mu.Unlock()
		move := obj("session_id", session)
		if next := nextAfterMove(list, session, orNumber(val(p, "insert_index"))); next != "" {
			move.Set("before_session_id", next)
		}
		return ok(s.client.Call("session.move", move, timeout))

	case "workspace.close":
		return ok(s.client.Call("session.destroy", obj("session_id", session), timeout))
	}
	return nil, &RPCError{Code: "method_not_found", Message: method + " is not available for Rex"}
}

// nextAfterMove is what id comes before once moved to index at, "" for last.
func nextAfterMove(list []string, id string, at float64) string {
	from := slices.Index(list, id)
	if from < 0 {
		return ""
	}
	moved := moveTo(strs(list), from, at)
	for i, x := range moved {
		if x == any(id) && i+1 < len(moved) {
			return moved[i+1].(string)
		}
	}
	return ""
}

// newCwd is the folder a new shell opens in: the one asked for, else its
// session's first terminal's, else home.
func (s *rexSource) newCwd(p *jsonx.Object, session string) string {
	cwd := paramStr(p, "cwd")
	if cwd == "~" || strings.HasPrefix(cwd, "~/") {
		cwd = s.home + cwd[1:]
	}
	if cwd != "" {
		return cwd
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.windows[session] {
		for _, b := range s.blocks[w] {
			if f := s.facts[b]; f != nil && f.cwd != "" {
				return f.cwd
			}
		}
	}
	return s.home
}

func (s *rexSource) shellLayout(cwd string) *jsonx.Object {
	return obj("block", obj("flavor", rexShell, "options", obj("cwd", cwd)))
}

// rexKey names one create, so that Rex makes one however often it is asked.
func rexKey() string { return "alma-" + rand.Text() }

// create is a create, asked again where the connection ended before the
// answer: with its key it gives back what the first one made.
func (s *rexSource) create(method string, made *jsonx.Object, timeout time.Duration) (any, error) {
	v, err := s.client.Call(method, made, timeout)
	if errors.Is(err, errRexDropped) {
		v, err = s.client.Call(method, made, timeout)
	}
	return v, err
}

// created is a create's answer in herdr's shape, the new block known.
func (s *rexSource) created(session string, window *jsonx.Object, what, tabKey string) (any, error) {
	ids := strsOf(val(window, "block_ids"))
	if session == "" || len(ids) == 0 {
		return nil, &RPCError{Code: "error", Message: "Rex opened no terminal"}
	}
	win := strVal(window, "window_id")
	s.mu.Lock()
	s.place[win], s.place[ids[0]] = session, session
	s.mu.Unlock()
	made := obj("workspace_id", RexPrefix+session)
	if tabKey != "" {
		made.Set(tabKey, RexPrefix+win)
	}
	return obj(what, made, "root_pane", obj("pane_id", RexPrefix+ids[0])), nil
}

func (f *rexFacts) processInfo() *jsonx.Object {
	info := jsonx.NewObject()
	child := f.child
	if name := strVal(child, "name"); child != nil && (shells[programName(name)] || shells[programName(strVal(child, "argv0"))]) {
		copyKey(info, "shell_pid", child, "pid")
	}
	copyKey(info, "foreground_process_group_id", f.fg, "pid")
	procs := []any{}
	if f.fg != nil {
		proc := jsonx.NewObject()
		copyKey(proc, "pid", f.fg, "pid")
		argv := strsOf(f.fg.Val("argv"))
		if len(argv) == 0 {
			if name := strVal(f.fg, "name"); name != "" {
				argv = []string{name}
			}
		}
		proc.Set("argv", strs(argv))
		if f.cwd != "" {
			proc.Set("cwd", f.cwd)
		}
		procs = append(procs, proc)
	}
	info.Set("foreground_processes", procs)
	return info
}

// reportSession keeps the conversation Alma found in a block (herdr keeps
// it itself; Rex has nowhere for it).
func (s *rexSource) reportSession(block string, p *jsonx.Object, timeout time.Duration) (any, error) {
	f, err := s.factsOf(block, false, timeout)
	if err != nil {
		return nil, err
	}
	id := paramStr(p, "agent_session_id")
	if id == "" {
		return okResult(), nil
	}
	pid, _ := numAt(f.fg, "pid")
	seq := orNumber(val(p, "seq"))
	s.mu.Lock()
	defer s.mu.Unlock()
	if had, ok := s.sessions[block]; ok && had.pid == pid && had.seq > seq {
		return okResult(), nil
	}
	s.sessions[block] = rexSession{agent: paramStr(p, "agent"), id: id, seq: seq, pid: pid}
	return okResult(), nil
}

// write types text into a block, in Rex's order.
func (s *rexSource) write(block, text string, timeout time.Duration) error {
	for text != "" {
		n := min(len(text), rexWriteChunk)
		for n < len(text) && n > 0 && text[n]&0xc0 == 0x80 {
			n-- // not inside a character
		}
		if _, err := s.blockCall(block, "write", obj("data", text[:n]), timeout); err != nil {
			return err
		}
		text = text[n:]
	}
	return nil
}

// paste pastes text into a block. Rex brackets it where the program asked
// for that, and takes out what would end the paste early.
func (s *rexSource) paste(block, text string, timeout time.Duration) error {
	return s.event(block, "paste", obj("text", text), timeout)
}

// event is one of a person's inputs, for Rex to put in the bytes the
// program in the block asked for.
func (s *rexSource) event(block, kind string, payload *jsonx.Object, timeout time.Duration) error {
	in, err := s.sessionOf(block, timeout)
	if err != nil {
		return err
	}
	_, err = s.client.Call("block.event", obj("session_id", in, "block_id", block, "event", obj("type", kind, "payload", payload)), timeout)
	return err
}

// rexArrows are Rex's names of the keys whose bytes depend on what the
// program in the block asked for.
var rexArrows = map[string]string{"up": "arrow_up", "down": "arrow_down", "left": "arrow_left", "right": "arrow_right"}

func (s *rexSource) sendKeys(block string, keys any, timeout time.Duration) error {
	if raw, ok := RawKeys(keys, nil); ok {
		return s.write(block, raw, timeout)
	}
	app := false
	if _, ok := RawKeys(keys, &app); !ok {
		return &RPCError{Code: "invalid_params", Message: "Rex can't be sent these keys"}
	}
	for _, k := range asAnyList(keys) {
		if raw, ok := RawKeys([]any{k}, nil); ok {
			if err := s.write(block, raw, timeout); err != nil {
				return err
			}
			continue
		}
		key := obj("key", rexArrows[strings.ToLower(jsonx.ToString(k))], "mods", "", "consumed_mods", "", "text", "",
			"unshifted_codepoint", 0.0, "composing", false, "action", "press")
		if err := s.event(block, "key", key, timeout); err != nil {
			return err
		}
	}
	return nil
}

var (
	rexForward = regexp.MustCompile(`\x1b\[(\d*)C`)
	rexColor   = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	// rexOther is every escape but a color: links, and cursor moves.
	rexOther = regexp.MustCompile("\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b\\[[0-9;:?]*[ -/]*[@-ln-~]")
)

// rexRows is Rex's vt text as herdr's rows: blank cells it skips over
// written as spaces, and colors the only escapes left.
func rexRows(vt string) []string {
	vt = rexForward.ReplaceAllStringFunc(vt, func(m string) string {
		n, _ := strconv.Atoi(m[2 : len(m)-1])
		return strings.Repeat(" ", min(max(n, 1), 1000))
	})
	return strings.Split(strings.ReplaceAll(rexOther.ReplaceAllString(vt, ""), "\r\n", "\n"), "\n")
}

// read is pane.read: the screen, or the last `lines` lines.
func (s *rexSource) read(p *jsonx.Object, block string, timeout time.Duration) (any, error) {
	want := int(min(orNumber(val(p, "lines")), 20_000))
	if want <= 0 {
		size, err := s.blockCall(block, "size", nil, timeout)
		if err != nil {
			return nil, err
		}
		rows, _ := numAt(size, "rows")
		if want = int(rows); want <= 0 {
			want = 24
		}
	}
	// Always vt: Rex's plain text leaves out the blank rows below, and the
	// screen's last rows would be taken from the scrollback above it.
	content, err := s.tail(block, want, timeout)
	if err != nil {
		return nil, err
	}
	rows := rexRows(content)
	if len(rows) > want {
		rows = rows[len(rows)-want:]
	}
	if val(p, "format") != "ansi" {
		for i, r := range rows {
			rows[i] = strings.TrimRight(rexColor.ReplaceAllString(r, ""), " ")
		}
	}
	text := strings.TrimRight(strings.Join(rows, "\n"), "\n")
	return obj("read", obj("pane_id", RexPrefix+block, "text", text)), nil
}

// tail is the end of a block's output, want rows of it: `format` gives all
// the scrollback, or its start and where the rest is kept.
func (s *rexSource) tail(block string, want int, timeout time.Duration) (string, error) {
	budget := min(rexTailMax, max(rexTailMin, want*rexTailRow))
	head, err := s.blockCall(block, "format", obj("format", "vt", "max_bytes", float64(budget)), timeout)
	if err != nil {
		return "", err
	}
	content := strVal(head, "content")
	total, _ := numAt(head, "total")
	id := val(head, "id")
	if id == nil || int(total) <= len(content) {
		return content, nil
	}
	offset := max(0, int(total)-budget)
	// An offset inside a character is refused by some servers: a few more.
	for try := range 4 {
		var part *jsonx.Object
		part, err = s.blockCall(block, "blob_read", obj("id", id, "offset", float64(max(0, offset-try)), "max_bytes", float64(rexTailMax)), timeout)
		if err == nil {
			data := strVal(part, "data")
			if offset > 0 {
				// It begins inside a row.
				if i := strings.IndexByte(data, '\n'); i >= 0 {
					data = data[i+1:]
				}
			}
			return data, nil
		}
		if e, ok := asRPCError(err); !ok || e.Code != "bad_request" {
			break
		}
	}
	return "", err
}

func (s *rexSource) screen(block string, timeout time.Duration) (string, bool) {
	r, err := s.read(jsonx.NewObject(), block, timeout)
	if err != nil {
		return "", false
	}
	text, _ := strAt(objOf(objOf(r).Val("read")), "text")
	return text, true
}

// posixShells take `NAME=value command`.
var posixShells = map[string]bool{"zsh": true, "bash": true, "fish": true, "sh": true, "dash": true, "ksh": true}

// startAgent is agent.start: the agent's command typed at the block's
// shell, and the wait until it is up.
func (s *rexSource) startAgent(block string, p *jsonx.Object, timeout time.Duration) (any, error) {
	kind := paramStr(p, "kind")
	if !agentKind.MatchString(kind) {
		return nil, &RPCError{Code: "invalid_params", Message: "kind is required"}
	}
	const each = 5 * time.Second
	f, err := s.factsOf(block, true, each)
	if err != nil {
		return nil, err
	}
	if f.fg == nil || !bareShell(f.fg) {
		return nil, &RPCError{Code: "invalid_state", Message: "pane " + RexPrefix + block + " is not an available shell"}
	}
	args := strsOf(p.Val("args"))
	account, onOne := AgentAccount{}, false
	if s.accounts != nil {
		if account, onOne, err = s.accounts.For(kind, args, paramStr(p, "account")); err != nil {
			return nil, err
		}
	}
	// A shell just opened has its files to read yet.
	before := ""
	for range 20 {
		if before, _ = s.screen(block, each); LooksLikeShellPrompt(before) {
			break
		}
		s.sleep(150 * time.Millisecond)
	}
	program := AgentProgram(kind)
	missing, conflicts := len(CommandNotFound(before, program)), len(ArgConflict(before))
	words := []string{shellQuote(program)}
	for _, a := range args {
		words = append(words, shellQuote(a))
	}
	// Alma's skills and hooks go by the pane's id in the environment.
	shell := strings.TrimPrefix(programName(firstOf(append(strsOf(f.fg.Val("argv")), strVal(f.fg, "name"))...)), "-")
	bare := strings.Join(words, " ")
	typed := func(line string) string {
		if posixShells[shell] {
			line = "HERDR_PANE_ID=" + shellQuote(RexPrefix+block) + " " + line
		}
		if env := sanitizeAgentEnv(p.Val("env")); len(env) > 0 {
			line = withEnvVars(shell, line, env)
		}
		if onOne {
			line = onAccount(shell, line, account)
		}
		return line
	}
	if err := s.write(block, typed(bare)+"\r", each); err != nil {
		return nil, err
	}
	name := paramStr(p, "name")
	if name != "" {
		s.mu.Lock()
		s.names[name] = block
		s.mu.Unlock()
	}
	wait, grace := time.Duration(orNumber(val(p, "timeout_ms")))*time.Millisecond, time.Duration(0)
	if wait <= 0 {
		// As long as Herdr Core gives one (postmortem/883).
		wait, grace = agentStartWaitMS*time.Millisecond, agentStartGraceMS*time.Millisecond
	}
	if timeout > time.Second {
		most := timeout - time.Second/2
		wait = min(wait, most)
		grace = min(grace, most-wait)
	}
	seen := 0
	// What was typed still runs: no bare shell is in front.
	running, again := false, true
	end := s.now().Add(wait)
	for round := 1; s.now().Before(end) || running && s.now().Before(end.Add(grace)); round++ {
		s.sleep(250 * time.Millisecond)
		now, err := s.factsOf(block, true, each)
		if err != nil {
			return nil, err
		}
		running = !bareShell(now.fg)
		if now.agent() == "" {
			if round%4 == 0 {
				screen, _ := s.screen(block, each)
				if m := CommandNotFound(screen, program); len(m) > missing {
					// Once more with the folder this computer has it in, as
					// Herdr Core does (postmortem/887).
					if line := offPathLine(shell, program, bare); again && line != "" {
						again, missing, end = false, len(m), s.now().Add(wait)
						if err := s.write(block, typed(line)+"\r", each); err != nil {
							return nil, err
						}
						continue
					}
					return nil, &RPCError{Code: "agent_not_found", Message: kind + " isn't installed there: " + m[len(m)-1]}
				}
				if c := ArgConflict(screen); len(c) > conflicts {
					return nil, &RPCError{Code: "invalid_args", Message: kind + " rejected launch arguments (check your shell alias or wrapper): " + c[len(c)-1]}
				}
			}
			continue
		}
		// Up once it reports a status, or after a moment if it never does.
		if seen++; now.status != nil || seen > 8 {
			return obj("agent", obj("name", p.Val("name"), "pane_id", RexPrefix+block, "agent", now.agent())), nil
		}
	}
	return nil, &RPCError{Code: "timeout", Message: kind + " didn't start in time"}
}

// prompt is agent.prompt: the message pasted into the agent's box, and
// Enter. That it went is checked by the caller (CallRouter.promptWent).
func (s *rexSource) prompt(block string, p *jsonx.Object, timeout time.Duration) (any, error) {
	if block == "" {
		return nil, &RPCError{Code: "not_found", Message: "no such agent"}
	}
	f, err := s.factsOf(block, true, timeout)
	if err != nil {
		return nil, err
	}
	agent := f.agent()
	if agent == "" {
		// Into a shell, the message would run as a command.
		return nil, &RPCError{Code: "agent_not_found", Message: "no agent is running in pane " + RexPrefix + block}
	}
	text := paramStr(p, "text")
	if screen, ok := s.screen(block, timeout); ok {
		if WaitsOnPerson(screen) && !PickerOpen(screen) && !GoalPromptOpen(screen) ||
			agent == "dim" && dimPrompt(crlf.Split(screen, -1)) != nil {
			return nil, &RPCError{Code: "agent_blocked", Message: "The agent is waiting on a choice: answer the question on screen first."}
		}
		if draft := ComposerDraft(agent, screen); draft != "" && jsonx.TrimJS(text) != "" && !ComposerHolds(screen, text) {
			if err := s.write(block, ClearDraftBytes(draft, herdrtranscript.IsPiAgent(agent) && strings.HasPrefix(draft, "/")), timeout); err != nil {
				return nil, err
			}
			s.sleep(80 * time.Millisecond)
		}
	}
	// A slash command is typed: Claude Code takes a pasted one as text
	// (submit.go TypedSlashCommand). pi's completion takes a typed one's Enter.
	switch {
	case agent == "dim" && !dimKeepsPaste(text):
		// Dim makes a file of a long paste (submit.go DimPaste): several short ones.
		err = s.write(block, DimPaste(text), timeout)
	case TypedSlashCommand(text) && !herdrtranscript.IsPiAgent(agent), len(text) > rexPasteMax:
		// (A frame holds 1 MiB: a longer paste goes in writes.)
		typed := text
		if len(text) > rexPasteMax {
			typed = "\x1b[200~" + strings.ReplaceAll(text, "\x1b", "") + "\x1b[201~"
		}
		err = s.write(block, typed, timeout)
	default:
		err = s.paste(block, text, timeout)
	}
	if err != nil {
		return nil, err
	}
	s.sleep(TypedSlashGapMS * time.Millisecond)
	if err := s.write(block, "\r", timeout); err != nil {
		return nil, err
	}
	return obj("agent", obj("pane_id", RexPrefix+block, "agent", agent), "typed", true), nil
}
