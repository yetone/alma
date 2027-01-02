package herdr

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// An agent that is slow to come up (postmortem/883): on a loaded computer
// `claude`, a shell script of the person's own that ran the real one later,
// was called "didn't start (timeout)" and its tab closed while it started.

const (
	slowShell   = "500\t1\t999999900000\t-zsh\n"
	slowWrapper = slowShell + "600\t500\t999999950000\tsh /Users/me/bin/claude\n"
	slowClaude  = slowWrapper + "601\t600\t999999960000\t/Users/me/.local/share/claude/versions/2.1.312\n"
)

func slowFront(pid float64, argv ...any) *jsonx.Object {
	return obj("pid", pid, "name", argv[0], "argv", argv, "cwd", "/work")
}

// slowSource is a source whose process list is what list says at each time.
func slowSource(t *testing.T, hc *ccall2HC, list func(ms float64) string) (*CoreSource, func() float64) {
	t.Helper()
	const begin = 1_000_000_000_000.0
	clock := begin
	took := func() float64 { return clock - begin }
	return NewCoreSource(hc, CoreSourceOptions{
		Home:             t.TempDir(),
		ClaudeConfigDirs: func() []string { return nil },
		Processes:        func() (*Processes, error) { return ParseWindowsProcesses(list(took())), nil },
		Go:               func(func()) {},
		Now:              func() float64 { return clock },
		Sleep:            func(ms int) { clock += float64(ms) },
	}), took
}

func TestSlowStartIsWaitedFor(t *testing.T) {
	for _, c := range []struct {
		name string
		// front is what hc has in front of the shell soon after the typing;
		// nil leaves the shell there.
		front *jsonx.Object
		// upAt is when the process list first has Claude Code.
		upAt    float64
		timeout float64
		code    string
		min     float64
		max     float64
	}{
		{name: "behind a wrapper", front: slowFront(600, "sh", "/Users/me/bin/claude"), upAt: 20_000, min: 20_000, max: 26_000},
		{name: "past the wait, still starting", front: slowFront(600, "sh", "/Users/me/bin/claude"), upAt: 60_000, min: 60_000, max: 66_000},
		{name: "a launcher of another name", front: slowFront(600, "starter", "--go"), upAt: 60_000, min: 60_000, max: 66_000},
		{name: "never", front: slowFront(600, "sh", "/Users/me/bin/claude"), upAt: 1e12, code: "timeout", min: 75_000, max: 80_000},
		{name: "never, and nothing runs", upAt: 1e12, code: "timeout", min: 45_000, max: 50_000},
		{name: "a wait of the caller's own", front: slowFront(600, "sh", "/Users/me/bin/claude"), upAt: 20_000, timeout: 1000, code: "timeout", min: 1000, max: 6000},
	} {
		t.Run(c.name, func(t *testing.T) {
			hc := &ccall2HC{terminals: []any{leftTerm(t, "", "zsh")}, screens: obj("t1", []any{"~ % "}), gets: map[string]int{}}
			if c.front != nil {
				hc.step = obj("after", obj("t1", obj("gets", 3.0, "set", obj("foreground", c.front))))
			}
			src, took := slowSource(t, hc, func(ms float64) string {
				if ms < c.upAt {
					return slowWrapper
				}
				return slowClaude
			})
			p := obj("pane_id", "hc:t1", "kind", "claude")
			if c.timeout != 0 {
				p.Set("timeout_ms", c.timeout)
			}
			_, err := src.Call("agent.start", p, time.Second)
			code := ""
			if e := (*RPCError)(nil); errors.As(err, &e) {
				code = e.Code
			} else if err != nil {
				t.Fatal(err)
			}
			if code != c.code {
				t.Errorf("code %q (%v), want %q", code, err, c.code)
			}
			if ms := took(); ms < c.min || ms > c.max {
				t.Errorf("took %v ms, want %v to %v", ms, c.min, c.max)
			}
		})
	}
}

// The whole call has to fit in what its callers wait.
func TestStartCallOutlastsTheStart(t *testing.T) {
	if inner := 2_000 + 12_000 + 8_000 + agentStartWaitMS + agentStartGraceMS; agentStartCallMS < inner+10_000 {
		t.Errorf("agent.start may take %d ms, and is waited for %d", inner, agentStartCallMS)
	}
}

func TestWrapperOf(t *testing.T) {
	for _, c := range []struct {
		argv []any
		want string
	}{
		{[]any{"sh", "/Users/me/bin/claude"}, "claude"},
		{[]any{"/bin/bash", "/Users/me/bin/claude", "--resume", "x"}, "claude"},
		{[]any{"bash", "-e", "/Users/me/bin/codex"}, "codex"},
		{[]any{"zsh", "-c", "claude"}, ""},
		{[]any{"bash", "deploy.sh", "claude"}, ""},
		{[]any{"-zsh"}, ""},
		{[]any{"zsh", "-l"}, ""},
		{[]any{"node", "/x/claude"}, ""},
	} {
		term := leftTerm(t, "", "zsh")
		term.Set("foreground", slowFront(600, c.argv...))
		if got := wrapperOf(term); got != c.want {
			t.Errorf("wrapperOf(%v) = %q, want %q", c.argv, got, c.want)
		}
	}
}

// A script that only happens to run an agent is not one, and a wrapper is
// one only once the process list has the agent.
func TestOnlyAWrapperIsLookedUnder(t *testing.T) {
	for _, c := range []struct {
		name  string
		front *jsonx.Object
		list  string
		want  string
	}{
		{"wrapper, agent below it", slowFront(600, "sh", "/Users/me/bin/claude"), slowClaude, "claude"},
		{"wrapper alone", slowFront(600, "sh", "/Users/me/bin/claude"), slowWrapper, ""},
		{"wrapper that became the agent", slowFront(600, "sh", "/Users/me/bin/claude"),
			slowShell + "600\t500\t999999950000\t/Users/me/.local/share/claude/versions/2.1.312\n", "claude"},
		{"another script", slowFront(600, "bash", "deploy.sh"), strings.ReplaceAll(slowClaude, "/Users/me/bin/claude", "deploy.sh"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			term := leftTerm(t, "", "zsh")
			term.Set("foreground", c.front)
			hc := &ccall2HC{terminals: []any{term}, screens: obj("t1", []any{""}), gets: map[string]int{}}
			src, _ := slowSource(t, hc, func(float64) string { return c.list })
			now, err := src.shellNow("t1", true)
			if err != nil {
				t.Fatal(err)
			}
			if got := src.Claude.AgentOf(now); got != c.want {
				t.Errorf("AgentOf = %q, want %q", got, c.want)
			}
		})
	}
}

// TestTaskTriesASlowStartOnce: a new chat whose agent was only not seen in
// time gets one more try in a fresh tab, and no try leaves its tab behind.
func TestTaskTriesASlowStartOnce(t *testing.T) {
	const ok = ""
	for _, c := range []struct {
		name   string
		starts []string // each agent.start's error code
		up     bool     // the agent is on the pane when its start gives up
		create int      // the tab.create that fails, 0 for none
		body   string

		code   string
		tried  int
		closed []string
		pane   string
	}{
		{name: "comes up the second time", starts: []string{"timeout", ok}, tried: 2, closed: []string{"hc:tb1"}, pane: "hc:t2"},
		{name: "twice too slow", starts: []string{"timeout", "timeout", ok}, code: "timeout", tried: 2, closed: []string{"hc:tb1", "hc:tb2"}},
		{name: "then not installed", starts: []string{"timeout", "agent_not_found"}, code: "agent_not_found", tried: 2, closed: []string{"hc:tb1", "hc:tb2"}},
		{name: "up right after", starts: []string{"timeout"}, up: true, tried: 1, pane: "hc:t1"},
		{name: "no second tab", starts: []string{"timeout"}, create: 2, code: "timeout", tried: 1, closed: []string{"hc:tb1"}},
		{name: "not installed", starts: []string{"agent_not_found"}, code: "agent_not_found", tried: 1, closed: []string{"hc:tb1"}},
		{name: "bad arguments", starts: []string{"invalid_args"}, code: "invalid_args", tried: 1, closed: []string{"hc:tb1"}},
		{name: "quit with an error", starts: []string{"agent_quit"}, code: "agent_quit", tried: 1, closed: []string{"hc:tb1"}},
		{name: "waits on the person", starts: []string{"agent_blocked"}, code: "agent_blocked", tried: 1},
		{name: "in its own worktree", starts: []string{"timeout", ok}, body: `,"worktree":true`, tried: 2, closed: []string{"hc:tb1"}, pane: "hc:t2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newHub()
			space := map[string]any{"workspace_id": "hc:sp1", "label": "proj", "folder": "/work/proj"}
			tabs, panes := []any{}, []any{}
			show := func() {
				f.snap = map[string]any{"workspaces": []any{space}, "tabs": slices.Clone(tabs), "panes": slices.Clone(panes)}
			}
			show()
			var created []*jsonx.Object
			var closed, prompted []string
			tried := 0
			f.calls["tab.create"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				created = append(created, p)
				if len(created) == c.create {
					return nil, rpcE("internal", "no more tabs")
				}
				n := string(rune('0' + len(created)))
				tabs = append(tabs, map[string]any{"tab_id": "hc:tb" + n, "workspace_id": "hc:sp1"})
				panes = append(panes, map[string]any{"pane_id": "hc:t" + n, "tab_id": "hc:tb" + n, "workspace_id": "hc:sp1", "cwd": "/work/proj"})
				show()
				made := map[string]any{"tab": map[string]any{"tab_id": "hc:tb" + n}, "root_pane": map[string]any{"pane_id": "hc:t" + n}}
				if p.Val("worktree") != nil {
					made["worktree"] = map[string]any{"path": "/work/wt/one", "branch": "one"}
				}
				return made, nil
			}
			f.calls["agent.start"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				code := c.starts[min(tried, len(c.starts)-1)]
				tried++
				if c.up {
					panes[0].(map[string]any)["agent"] = "claude"
					show()
				}
				if code != "" {
					return nil, rpcE(code, "claude didn't start")
				}
				return map[string]any{"agent": map[string]any{"name": p.Val("name"), "pane_id": p.Val("pane_id")}}, nil
			}
			f.calls["agent.prompt"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				prompted = append(prompted, p.Val("text").(string))
				return map[string]any{"started": true}, nil
			}
			f.calls["pane.read"] = func(*jsonx.Object) (any, *jsonx.Object) {
				return map[string]any{"read": map[string]any{"text": ""}}, nil
			}
			f.calls["tab.close"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				id := p.Val("tab_id").(string)
				if len(tabs) == 1 && c.code == "" {
					t.Errorf("%s closed while it was the workspace's only tab", id)
				}
				closed = append(closed, id)
				tabs = slices.DeleteFunc(tabs, func(v any) bool { return v.(map[string]any)["tab_id"] == id })
				panes = slices.DeleteFunc(panes, func(v any) bool { return v.(map[string]any)["tab_id"] == id })
				show()
				return map[string]any{"ok": true}, nil
			}
			reg, _ := hubReg(f)
			got := routetest.Obj(t, reg, "POST", "/api/herdr/task", `{"workspace":"proj","agent":"claude","text":"run the tests"`+c.body+`}`, 200)
			code := ""
			if e, ok := jsonx.AsObject(got.Val("error")); ok {
				code, _ = e.Val("code").(string)
			}
			if code != c.code || tried != c.tried || !slices.Equal(closed, c.closed) {
				t.Fatalf("code %q after %d tries, closed %q; want %q, %d, %q: %s", code, tried, closed, c.code, c.tried, c.closed, js(got))
			}
			if c.pane == "" {
				if len(prompted) != 0 {
					t.Errorf("the task was sent anyway: %q", prompted)
				}
				return
			}
			if !strings.Contains(js(got), `"`+c.pane+`"`) || len(prompted) != 1 {
				t.Errorf("want the task once in %s: %s, sent %q", c.pane, js(got), prompted)
			}
			if c.tried < 2 {
				return
			}
			again, _ := json.Marshal(json.RawMessage(js(created[1])))
			if created[1].Val("worktree") != nil {
				t.Errorf("the second try made another worktree: %s", again)
			}
			if want := map[bool]any{true: "/work/wt/one", false: "/work/proj"}[c.body != ""]; created[1].Val("cwd") != want {
				t.Errorf("the second try opened in %v, want %v", created[1].Val("cwd"), want)
			}
		})
	}
}
