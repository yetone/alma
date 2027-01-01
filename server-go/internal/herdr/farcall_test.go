package herdr

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// farCallSnapshot is a list as hc really gives it: a workspace of box has the
// id it has there (hc:sp1), one put together here has its own (hc:mine).
const farCallSnapshot = `{"workspaces":[{"workspace_id":"hc:w1"},{"workspace_id":"hc:sp1"},{"workspace_id":"hc:mine"},{"workspace_id":"hc:both"}],
	"tabs":[{"tab_id":"hc:t1","workspace_id":"hc:w1"},{"tab_id":"hc:new-box/t1","workspace_id":"hc:sp1"},{"tab_id":"hc:new-box/t9","workspace_id":"hc:sp1"}],
	"panes":[{"pane_id":"hc:t1","tab_id":"hc:t1","workspace_id":"hc:w1"},
		{"pane_id":"hc:box/t1","tab_id":"hc:new-box/t1","workspace_id":"hc:sp1"},{"pane_id":"hc:box/t9","tab_id":"hc:new-box/t9","workspace_id":"hc:sp1"},
		{"pane_id":"hc:box/t4","tab_id":"hc:new-box/t4","workspace_id":"hc:mine"},
		{"pane_id":"hc:box/t5","tab_id":"hc:new-box/t5","workspace_id":"hc:both"},{"pane_id":"hc:t6","tab_id":"hc:t6","workspace_id":"hc:both"},
		{"pane_id":"hc:nas/t7","tab_id":"hc:new-nas/t7","workspace_id":"hc:sp7"}]}`

const farCallState = `{"panes":{"hc:t1":{"tab":"hc:a","workspace":"hc:sp1"},"hc:t9":{"tab":"hc:b","workspace":"hc:sp1"},"hc:t4":{"tab":"hc:c","workspace":"hc:sp4"},"hc:t5":{"tab":"hc:d","workspace":"hc:both"}},
	"workspaces":{"hc:sp1":{},"hc:sp4":{},"hc:both":{}}}`

// farCalls is this computer, which calls its own herdr only when it has to.
type farCalls struct {
	*farDesk
	calls []string // what was done here
}

func newFarCalls(t *testing.T, state string) *farCalls {
	t.Helper()
	c := &farCalls{farDesk: newFarDeskOn(t, farCallSnapshot)}
	c.s.RPC = func(_ context.Context, method string, params any, _ bool) (*nodebridge.Answer, bool, error) {
		c.calls = append(c.calls, method+" "+jsonx.MarshalString(objOf(params)))
		return &nodebridge.Answer{Status: 200, Body: `{"result":{"type":"here"}}`}, true, nil
	}
	c.s.sleep = func(ms int) { time.Sleep(time.Duration(min(ms, 5)) * time.Millisecond) }
	c.s.Runtime.Router.Core.(*CoreSource).typing.started = map[string]string{}
	c.knows(state).by["nas"] = &farStateSeen{state: jobj(t, `{"panes":{"hc:t7":{"tab":"hc:e","workspace":"hc:sp7"}},"workspaces":{"hc:sp7":{}}}`), sum: "one", raw: map[string]farRaw{}}
	return c
}

// rpc is a client's POST /api/herdr/rpc.
func (c *farCalls) rpc(body string) (int, string) {
	c.t.Helper()
	c.calls = nil
	w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/api/herdr/rpc", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if err := c.s.rpc(w, r, []byte(body), false); err != nil {
		c.t.Fatal(err)
	}
	return w.Code, strings.TrimSpace(w.Body.String())
}

// asks is what box's Alma was asked but the steps of what it makes.
func (c *farCalls) asks() (out []string) {
	for _, a := range c.box.was() {
		if !strings.HasPrefix(a.uri, farProgressPath) {
			out = append(out, a.uri+" "+a.body)
		}
	}
	return out
}

// What is made or closed in a workspace of box is asked of box's Alma, as it
// has things, and its answer comes with this computer's ids.
func TestFarCallsAreMadeThere(t *testing.T) {
	const made = `"root_pane":{"pane_id":"hc:t9"}}}`
	for _, tc := range []struct{ name, call, says, asked, answer, here string }{
		{"a tab in a worktree of its settings", `{"method":"tab.create","params":{"workspace_id":"hc:sp1","focus":true,"cwd":"/there/app","worktree":{"progress":"p1"}}}`,
			`{"result":{"tab":{"workspace_id":"hc:sp1"},` + made,
			`{"method":"tab.create","params":{"workspace_id":"hc:sp1","focus":false,"cwd":"/there/app","worktree":{"progress":"p1"}}}`,
			`{"result":{"tab":{"workspace_id":"hc:sp1","tab_id":"hc:new-box/t9"},"root_pane":{"pane_id":"hc:box/t9"}}}`, ""},
		{"one this list hasn't got yet", `{"method":"tab.create","params":{"workspace_id":"hc:sp1"}}`,
			`{"result":{"tab":{"tab_id":"hc:z","workspace_id":"hc:sp1"},"root_pane":{"pane_id":"hc:t77"}}}`,
			`{"method":"tab.create","params":{"workspace_id":"hc:sp1","focus":false}}`,
			`{"result":{"tab":{"workspace_id":"hc:sp1"},"root_pane":{"pane_id":"hc:box/t77"}}}`, ""},
		{"a workspace with more folders", `{"method":"workspace.create","params":{"machine":"box","cwd":"/there/new","label":"New","extra_dirs":["/there/lib"]}}`,
			`{"result":{"workspace":{"workspace_id":"hc:sp1"},` + made,
			`{"method":"workspace.create","params":{"cwd":"/there/new","label":"New","extra_dirs":["/there/lib"],"backend":"hc","focus":false}}`,
			`{"result":{"workspace":{"workspace_id":"hc:sp1"},"root_pane":{"pane_id":"hc:box/t9"}}}`, ""},
		{"an agent with a sign-in it has", `{"method":"agent.start","params":{"name":"claude-1","kind":"claude","pane_id":"hc:box/t9","account":"acc-box"}}`,
			`{"result":{"agent":{"name":"claude-1","pane_id":"hc:t9"}}}`,
			`{"method":"agent.start","params":{"name":"claude-1","kind":"claude","pane_id":"hc:t9","account":"acc-box"}}`,
			`{"result":{"agent":{"name":"claude-1","pane_id":"hc:box/t9"}}}`, ""},
		{"a workspace closed", `{"method":"workspace.close","params":{"workspace_id":"hc:sp1"}}`,
			`{"result":{"type":"ok"}}`, `{"method":"workspace.close","params":{"workspace_id":"hc:sp1"}}`, `{"result":{"type":"ok"}}`,
			`workspace.close {"workspace_id":"hc:sp1"}`}, // what is left of it in this window
		{"what it refuses", `{"method":"tab.create","params":{"workspace_id":"hc:sp1","worktree":true}}`,
			`{"error":{"code":"git_failed","message":"no such branch"}}`, `{"method":"tab.create","params":{"workspace_id":"hc:sp1","worktree":true,"focus":false}}`,
			`{"error":{"code":"git_failed","message":"no such branch"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFarCalls(t, farCallState)
			c.box.says(200, tc.says)
			code, answer := c.rpc(tc.call)
			if asked := c.asks(); len(asked) != 1 || asked[0] != "/api/herdr/rpc "+tc.asked {
				t.Errorf("asked %q\nwant  %s", asked, tc.asked)
			}
			if code != 200 || answer != tc.answer {
				t.Errorf("%d %s\nwant %s", code, answer, tc.answer)
			}
			if got := strings.Join(c.calls, "\n"); got != tc.here {
				t.Errorf("done here: %q, want %q", got, tc.here)
			}
			if strings.HasPrefix(tc.name, "an agent") {
				// agent.prompt is asked for it by its name, here.
				if at := c.s.Runtime.Router.Core.(*CoreSource).typing.started["claude-1"]; at != "box/t9" {
					t.Errorf("the name is of %q", at)
				}
			}
		})
	}
}

// What isn't in a workspace box has as it is here is this computer's to do.
func TestFarCallsMadeHere(t *testing.T) {
	for name, call := range map[string]string{
		"a tab of this computer":            `{"method":"tab.create","params":{"workspace_id":"hc:w1"}}`,
		"in a workspace put together here":  `{"method":"tab.create","params":{"workspace_id":"hc:mine"}}`,
		"in one with chats of both":         `{"method":"tab.create","params":{"workspace_id":"hc:both"}}`,
		"in none it says":                   `{"method":"tab.create","params":{"cwd":"/x"}}`,
		"in one nobody has":                 `{"method":"tab.create","params":{"workspace_id":"hc:gone"}}`,
		"for a chat of this computer":       `{"method":"tab.create","params":{"workspace_id":"hc:sp1","parent_pane":"hc:t1"}}`,
		"for a lead":                        `{"method":"tab.create","params":{"workspace_id":"hc:sp1","lead_pane":"hc:t1"}}`,
		"a workspace of this computer":      `{"method":"workspace.create","params":{"cwd":"/x"}}`,
		"an agent here":                     `{"method":"agent.start","params":{"name":"a","kind":"claude","pane_id":"hc:t1"}}`,
		"a workspace here closed":           `{"method":"workspace.close","params":{"workspace_id":"hc:w1"}}`,
		"a workspace of both closed":        `{"method":"workspace.close","params":{"workspace_id":"hc:both"}}`,
		"what hc does over there by itself": `{"method":"tab.close","params":{"tab_id":"hc:new-box/t1"}}`,
	} {
		c := newFarCalls(t, farCallState)
		if _, answer := c.rpc(call); answer != `{"result":{"type":"here"}}` || len(c.calls) != 1 || len(c.asks()) != 0 {
			t.Errorf("%s: %s, here %q", name, answer, c.calls)
		}
	}
	// box has one more chat in the workspace, which is somewhere else here:
	// closing this one there would close that too.
	c := newFarCalls(t, strings.Replace(farCallState, `"workspace":"hc:sp4"`, `"workspace":"hc:sp1"`, 1))
	if c.rpc(`{"method":"workspace.close","params":{"workspace_id":"hc:sp1"}}`); len(c.calls) != 1 || len(c.asks()) != 0 {
		t.Errorf("a chat that is elsewhere here would be closed; here %q", c.calls)
	}
}

// A call box's Alma surely didn't get is made here, as it was before; one it
// may have made isn't made twice.
func TestFarCallsUnanswered(t *testing.T) {
	const call = `{"method":"tab.create","params":{"workspace_id":"hc:sp1"}}`
	for name, tc := range map[string]struct {
		set  func(*farAlmaBox)
		here bool
	}{
		"no Alma":            {func(b *farAlmaBox) { b.env = []string{"ALMA_PORT=1"} }, true},
		"the answer is lost": {func(b *farAlmaBox) { b.lose = true }, false},
		"box is away":        {func(b *farAlmaBox) { b.down = true }, false},
		"not an answer": {func(b *farAlmaBox) {
			b.answer = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<p>") }
		}, false},
		"an old one": {func(b *farAlmaBox) {
			b.answer = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(404)
				_, _ = io.WriteString(w, `{"error":"Route not found"}`)
			}
		}, true},
	} {
		c := newFarCalls(t, farCallState)
		c.box.set(func() { tc.set(c.box) })
		code, answer := c.rpc(call)
		if tc.here {
			if len(c.calls) != 1 || c.calls[0] != `tab.create {"workspace_id":"hc:sp1"}` || answer != `{"result":{"type":"here"}}` {
				t.Errorf("%s: not as it was asked here: %q %s", name, c.calls, answer)
			}
		} else if len(c.calls) != 0 || code < 500 || !strings.Contains(answer, `"message":"`) {
			t.Errorf("%s: %d %s, here %q", name, code, answer, c.calls)
		}
	}
}

// The settings and the worktrees of a workspace of box are the ones it has
// there, on every screen.
func TestFarSpaceRoutes(t *testing.T) {
	for _, tc := range []struct{ method, uri, body, says, asked, answer, here string }{
		{"PUT", "/api/herdr/workspace-dirs", `{"workspace":"hc:mine","dirs":["/there/lib"]}`, `{"workspace":"hc:sp4","dirs":["/there/lib"]}`,
			`/api/herdr/workspace-dirs {"workspace":"hc:sp4","dirs":["/there/lib"]}`, `{"workspace":"hc:mine","dirs":["/there/lib"]}`, ""},
		{"GET", "/api/herdr/worktree-settings?workspace=hc:mine", "", `{"workspace":"hc:sp4","on":true}`,
			`/api/herdr/worktree-settings?workspace=hc%3Asp4 `, `{"workspace":"hc:mine","on":true}`, ""},
		{"GET", "/api/herdr/worktrees?workspace=hc:sp1", "",
			`{"worktrees":[{"path":"/a","workspace":"hc:sp1"},{"path":"/b","workspace":"hc:sp4"},{"path":"/c","workspace":"hc:gone"},{"path":"/d"}]}`,
			`/api/herdr/worktrees?workspace=hc%3Asp1 `, `{"worktrees":[{"path":"/a","workspace":"hc:sp1"},{"path":"/b","workspace":"hc:mine"},{"path":"/c"},{"path":"/d"}]}`, ""},
		{"POST", "/api/herdr/worktrees/remove", `{"workspace":"hc:sp1","also":["hc:mine","hc:w1","hc:gone","hc:sp7"]}`, `{"ok":true,"path":"/a","branch":"x"}`,
			`/api/herdr/worktrees/remove {"workspace":"hc:sp1","also":["hc:sp4"]}`, `{"ok":true,"path":"/a","branch":"x"}`, `workspace.close {"workspace_id":"hc:sp1"}`},
		{"POST", "/api/herdr/worktrees/remove", `{"workspace":"hc:sp1"}`, `{"error":{"code":"dirty","message":"changes"}}`,
			`/api/herdr/worktrees/remove {"workspace":"hc:sp1"}`, `{"error":{"code":"dirty","message":"changes"}}`, ""},
	} {
		c := newFarCalls(t, farCallState)
		c.box.says(200, tc.says)
		w := c.do(tc.method, tc.uri, tc.body)
		if got := strings.TrimSpace(w.Body.String()); got != tc.answer {
			t.Errorf("%s %s\ngot  %s\nwant %s", tc.method, tc.uri, got, tc.answer)
		}
		if asked := c.asks(); len(asked) != 1 || asked[0] != tc.asked {
			t.Errorf("%s %s\nasked %q\nwant  %s", tc.method, tc.uri, asked, tc.asked)
		}
		if got := strings.Join(c.calls, "\n"); got != tc.here {
			t.Errorf("%s %s: done here %q, want %q", tc.method, tc.uri, got, tc.here)
		}
	}
	c := newFarCalls(t, farCallState)
	if c.do("GET", "/api/herdr/worktree-settings?workspace=hc:w1", ""); len(c.wasHere()) != 1 || len(c.asks()) != 0 {
		t.Error("a workspace of this computer was asked about there")
	}
}

// A chat a phone starts in a workspace of box is started by its Alma, whose
// run is asked about until it is over.
func TestFarLaunch(t *testing.T) {
	const body = `{"id":"r1","workspace_id":"hc:sp1","worktree":true,"agent":"claude","account":"acc-box","prompt":"go","group":{"id":"g"}}`
	b, _ := jsonx.Parse([]byte(body))
	req := launchReq{id: "r1", workspace: "hc:sp1", agent: "claude", prompt: "go", worktree: true, group: &ThreadGroup{}, body: objOf(b)}
	// launch has box's Alma say each of says in turn; "" loses the answer.
	launch := func(t *testing.T, req launchReq, says ...string) (*farCalls, string) {
		c := newFarCalls(t, farCallState)
		c.s.sleep = nil
		n := 0
		c.box.answer = func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, farProgressPath) {
				w.WriteHeader(404)
				return
			}
			c.box.mu.Lock()
			said := says[min(n, len(says)-1)]
			n++
			c.box.mu.Unlock()
			if said == "" {
				panic(http.ErrAbortHandler)
			}
			if strings.HasPrefix(said, `{"error":"Route`) {
				w.WriteHeader(404)
			}
			_, _ = io.WriteString(w, said)
		}
		pane, promptError, typed, failure, done := c.s.farLaunch(req)
		return c, fmt.Sprint(pane, "|", promptError, "|", typed, "|", jsonx.MarshalString(failure), "|", done)
	}
	const first = `/api/herdr/launch {"id":"r1","workspace_id":"hc:sp1","worktree":true,"agent":"claude","account":"acc-box","prompt":"go"}`
	const again = `/api/herdr/launch {"id":"r1","workspace_id":"hc:sp1","worktree":true,"agent":"claude","account":"acc-box","prompt":"go","again":true}`
	for _, tc := range []struct {
		name  string
		says  []string
		want  string
		asked []string
	}{
		{"it is done", []string{`{"state":"done","pane_id":"hc:t9"}`}, `hc:box/t9||false|null|true`, []string{first}},
		{"it takes a while", []string{`{"state":"running"}`, `{"state":"running"}`, `{"state":"done","pane_id":"hc:t9","prompt_error":"asks first","typed":true}`}, `hc:box/t9|asks first|true|null|true`, []string{first, again, again}},
		{"it fails", []string{`{"state":"failed","error":{"code":"git_failed","message":"no"}}`}, `||false|{"code":"git_failed","message":"no"}|true`, []string{first}},
		{"an answer is lost", []string{"", `{"state":"done","pane_id":"hc:t9"}`}, `hc:box/t9||false|null|true`, []string{first, again}},
		{"an old Alma", []string{`{"error":"Route not found"}`}, `||false|null|false`, []string{first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, got := launch(t, req, tc.says...)
			if got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			if asked := c.asks(); !slices.Equal(asked, tc.asked) {
				t.Errorf("asked %q\nwant  %q", asked, tc.asked)
			}
		})
	}
	for _, space := range []string{"hc:w1", "hc:mine", ""} {
		here := req
		here.workspace = space
		if c, got := launch(t, here, `{}`); got != `||false|null|false` || len(c.asks()) != 0 {
			t.Errorf("one in %q was asked for there: %s", space, got)
		}
	}
}

// Asked again about a run it doesn't know, an Alma says so and starts none.
func TestLaunchAgainUnknown(t *testing.T) {
	f := &launchFake{}
	reg, _ := launchSetup(t, f)
	r := httptest.NewRequest("POST", "/api/herdr/launch", nil)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	body := `{"id":"r1","workspace_id":"w1","agent":"claude","prompt":"go","again":true}`
	if err := reg.Lookup(r).Handler(w, r, []byte(body), false); err != nil || !strings.HasPrefix(w.Body.String(), `{"state":"failed","error":{"code":"lost",`) || f.log() != "" {
		t.Fatal(err, w.Body, f.log())
	}
}

// The steps of what box makes for a client of this computer reach it, in
// order and each once.
func TestFarProgress(t *testing.T) {
	there := newFarCalls(t, farCallState) // box's own Alma
	c := newFarCalls(t, farCallState)
	c.box.set(func() {
		c.box.answer = func(w http.ResponseWriter, r *http.Request) { _ = there.s.farProgressRoute(w, r, nil, false) }
	})
	step := func(id, step string) {
		there.s.Runtime.notify(obj("type", "worktree_progress", "id", id, "step", step, "detail", "d"))
	}
	got := make(chan string, 16)
	c.s.launches.launchNote = func(m *jsonx.Object) { got <- jsonx.MarshalString(m) }
	step("p1", "fetch") // before anybody asked
	step("other", "fetch")
	stop := c.s.farProgress(context.Background(), "box", "p1")
	defer stop()
	want := func(step string) {
		t.Helper()
		select {
		case m := <-got:
			if m != `{"type":"worktree_progress","id":"p1","step":"`+step+`","detail":"d"}` {
				t.Fatalf("got %s, want %s", m, step)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("not told of", step)
		}
	}
	want("fetch")
	step("p1", "setup")
	want("setup")
	step("p1", "open")
	step("p1", "agent")
	want("open")
	want("agent")
	if len(got) != 0 {
		t.Error("told of one twice:", <-got)
	}

	// An older Alma can't say, and isn't asked again and again.
	old := newFarCalls(t, farCallState)
	old.box.set(func() { old.box.health = farOldHealth })
	stopOld := old.s.farProgress(context.Background(), "box", "p1")
	asked := func() (n int) { old.box.set(func() { n = old.box.execs }); return n }
	farUntil(t, "not asked", func() bool { return asked() > 0 })
	time.Sleep(200 * time.Millisecond) // the pause between two questions is 5 ms here
	stopOld()
	if n := asked(); n != 1 {
		t.Error("an older Alma was asked", n, "times")
	}

	// Who waits for the next one is told of it.
	n := &there.s.Runtime.farNotes
	_, news := n.after("p2", 0)
	step("p2", "fetch")
	select {
	case <-news:
	default:
		t.Error("the next one is only seen when the question is over")
	}

	// No more of it than a client would read, and long after nothing.
	for range 2 * farNotesMost {
		step("many", "x")
	}
	if list, _ := n.after("many", 0); len(list) != farNotesMost {
		t.Error("kept", len(list))
	}
	n.note(obj("type", "worktree_progress", "id", "new", "step", "x"), time.Now().Add(2*farNotesKept))
	if list, _ := n.after("p1", 0); len(list) != 0 {
		t.Error("still kept:", list)
	}
}
