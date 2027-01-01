package herdr

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// farRows is this computer's list with the chats of box in it, and what
// box's own Alma says of them.
type farRows struct {
	t   *testing.T
	rt  *Runtime
	f   *farStates
	mu  sync.Mutex
	now time.Time
	// next is what the machine answers next; it is held while there is none.
	next chan farRowsSaid
	// asked are the questions, later what is to be done after a while.
	asked chan FarRequest
	later []func()
	lists int // how often the list was to be made anew
	on    bool
}

type farRowsSaid struct {
	status int
	body   string
	err    *FarError
}

const farBoxState = `{"panes":{
	"hc:t1":{"terminal_title_stripped":"Port the store","turn_title":"Port the store","agent_session":{"kind":"id","value":"s-1"},"last_active":60000,
		"permission_mode":"bypass","account":{"id":"acc-box"},"scheduled_send":{"at":9},"agent_status":"working","raw":"idle","tab":"hc:tab1","tab_label":"The port","workspace":"hc:w1"},
	"hc:t9":{"agent_status":"blocked","blocked_kind":"question","raw":"idle","tab":"hc:tab9","workspace":"hc:w1"}},
	"workspaces":{"hc:w1":{"label":"Store","folder":"/there/app","git_repo":true,"extra_dirs":["/there/lib"]}},"sum":"one"}`

func newFarRows(t *testing.T) *farRows {
	t.Helper()
	return newFarRowsOn(t, newFarDesk(t).s.Runtime)
}

func newFarRowsOn(t *testing.T, rt *Runtime) *farRows {
	t.Helper()
	r := &farRows{t: t, rt: rt, now: time.Unix(1000, 0), next: make(chan farRowsSaid), asked: make(chan FarRequest, 64), on: true}
	quit := make(chan struct{})
	t.Cleanup(func() { r.set(func() { r.on = false }); close(quit) })
	r.f = &farStates{
		ask: func(_ context.Context, machine string, q FarRequest) (*FarAnswer, *FarError) {
			if machine != "box" {
				t.Errorf("%q was asked", machine)
			}
			r.asked <- q
			select {
			case s := <-r.next:
				if s.err != nil {
					return nil, s.err
				}
				return &FarAnswer{Status: s.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(s.body))}, nil
			case <-quit:
				return nil, &FarError{Status: 502, Code: "unavailable", Message: "over"}
			}
		},
		now:     func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now },
		listed:  func(string) bool { r.mu.Lock(); defer r.mu.Unlock(); return r.on },
		rest:    func(time.Duration) {},
		changed: func() { r.set(func() { r.lists++ }) },
		later:   func(_ time.Duration, fn func()) { r.set(func() { r.later = append(r.later, fn) }) },
		by:      map[string]*farStateSeen{},
	}
	r.rt.farStateOnce.Do(func() { r.rt.farStateKept = r.f })
	return r
}

func (r *farRows) set(fn func()) { r.mu.Lock(); fn(); r.mu.Unlock() }

// says lets the machine answer, and waits until it was taken in: the next
// question is there.
func (r *farRows) says(s farRowsSaid) FarRequest {
	r.t.Helper()
	r.f.row("hc:box/t1", jsonx.NewObject()) // the list was read
	q := r.question()
	select {
	case r.next <- s:
	case <-time.After(5 * time.Second):
		r.t.Fatal("nobody waits for its answer")
	}
	select {
	case n := <-r.asked:
		r.asked <- n
	case <-time.After(5 * time.Second):
		r.t.Fatal("it isn't asked again")
	}
	return q
}

func (r *farRows) question() FarRequest {
	r.t.Helper()
	select {
	case q := <-r.asked:
		return q
	case <-time.After(5 * time.Second):
		r.t.Fatal("it wasn't asked")
		return FarRequest{}
	}
}

func (r *farRows) extras(id, raw, own string) *jsonx.Object {
	r.t.Helper()
	var o *jsonx.Object
	if own != "" {
		o = jobj(r.t, own)
	}
	return r.rt.farExtras(id, jobj(r.t, raw), o)
}

func farWants(t *testing.T, got *jsonx.Object, want string) {
	t.Helper()
	if s := jsonx.MarshalString(got); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}

// The owner's row is laid over this computer's own reading of the terminal.
func TestFarStateRow(t *testing.T) {
	r := newFarRows(t)
	const raw = `{"pane_id":"hc:box/t1","agent":"claude","agent_status":"idle"}`
	const own = `{"terminal_title_stripped":"claude","turn_title":"old","usage_limit":{"kind":"5h"},"account":{"id":"acc-here"},"sessions":1}`
	farWants(t, r.extras("hc:box/t1", raw, own), jsonx.MarshalString(jobj(t, own))) // nothing said yet

	if q := r.says(farRowsSaid{status: 200, body: farBoxState}); q.Path != "/api/herdr/far-state?have=&wait=20" || !q.Polled || q.Method != http.MethodGet {
		t.Errorf("asked %+v", q)
	}
	if r.lists != 1 {
		t.Errorf("the list was made anew %d times", r.lists)
	}
	got := r.extras("hc:box/t1", raw, own)
	farWants(t, got, `{"terminal_title_stripped":"Port the store","turn_title":"Port the store","account":{"id":"acc-box"},"sessions":1,`+
		`"agent_session":{"kind":"id","value":"s-1"},"last_active":60000,"permission_mode":"bypass","scheduled_send":{"at":9},"agent_status":"working"}`)

	// What it doesn't say of a chat is this computer's to say, but not of what
	// the chat is doing.
	farWants(t, r.extras("hc:box/t9", `{"pane_id":"hc:box/t9","agent_status":"idle","disconnected":{"x":1}}`, `{"turn_title":"mine","account_error":{"x":1}}`),
		`{"turn_title":"mine","agent_status":"blocked","blocked_kind":"question","disconnected":null}`)
	// This computer's own chats, and one it doesn't list, are as they were.
	farWants(t, r.extras("hc:t1", raw, `{"turn_title":"mine"}`), `{"turn_title":"mine"}`)
	farWants(t, r.extras("hc:box/t77", raw, `{"turn_title":"mine"}`), `{"turn_title":"mine"}`)
	// Asleep here is this computer's own word (farsleep.go).
	if s := r.extras("hc:box/t1", raw, `{"sleeping":true}`); s.Val("agent_status") != nil {
		t.Errorf("asleep and %v", s.Val("agent_status"))
	}
}

// Whether a chat that is through was looked at is each computer's own.
func TestFarStateSeenIsOnesOwn(t *testing.T) {
	r := newFarRows(t)
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"idle","raw":"idle"}},"workspaces":{},"sum":"a"}`})
	if s := r.extras("hc:box/t1", `{"agent_status":"done"}`, ""); s.Has("agent_status") {
		t.Errorf("done here, idle there: %v", s.Val("agent_status"))
	}
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"done","raw":"done"}},"workspaces":{},"sum":"b"}`})
	if s := r.extras("hc:box/t1", `{"agent_status":"done"}`, ""); s.Has("agent_status") {
		t.Errorf("done on both: %v", s.Val("agent_status"))
	}
	// One hc has no status for is idle here, and through all the same.
	for _, own := range []string{"", `{"agent_status":"blocked"}`} {
		if s := r.extras("hc:box/t1", `{"agent_status":"idle"}`, own); s.Val("agent_status") != "done" {
			t.Errorf("done there, %q here: %v", own, s.Val("agent_status"))
		}
	}
}

// What Herdr.app has shown here since it was through is read.
func TestFarStateDoneIsLookedAtHere(t *testing.T) {
	r := newFarRows(t)
	dir := t.TempDir()
	r.rt.CoreSource = &CoreSource{appSock: filepath.Join(dir, "herdr-app.sock")}
	// Each look at a time of its own: the file is read again when that changed.
	looked := func(at time.Time, address string) {
		t.Helper()
		file := filepath.Join(dir, "view.json")
		if err := os.WriteFile(file, []byte(`{"attention":{"`+address+`":{"seen":true}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
	}
	is := func(id, want, why string) {
		t.Helper()
		if s := r.extras(id, `{"agent_status":"idle"}`, ""); orEmpty(s.Val("agent_status")) != want {
			t.Errorf("%s: %v", why, s.Val("agent_status"))
		}
	}
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	// Through before this computer first heard: since it was last at work.
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"done","raw":"idle","last_active":600000},"hc:t2":{"agent_status":"working","raw":"idle"}},"workspaces":{},"sum":"a"}`})
	is("hc:box/t1", "done", "nobody looked")
	looked(at(599), "box/t1")
	is("hc:box/t1", "done", "looked at before it was through")
	looked(at(601), "box/t2")
	is("hc:box/t1", "done", "another one was looked at")
	looked(at(602), "box/t1")
	is("hc:box/t1", "", "looked at")
	// Then since it was said: last_active is of the minute.
	looked(at(1001), "box/t2")
	is("hc:box/t2", "working", "at work")
	r.set(func() { r.now = at(1002) })
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"working","raw":"idle"},"hc:t2":{"agent_status":"done","raw":"idle","last_active":960000}},"workspaces":{},"sum":"b"}`})
	is("hc:box/t2", "done", "looked at while it was at work")
	r.set(func() { r.now = at(1010) })
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"done","raw":"idle","last_active":960000},"hc:t2":{"agent_status":"done","raw":"idle","last_active":960000}},"workspaces":{},"sum":"c"}`})
	looked(at(1005), "box/t2")
	is("hc:box/t2", "", "looked at, and other news since")
	looked(at(1006), "box/t1")
	is("hc:box/t1", "done", "through once more")
}

// A chat whose agent quit is one as long as its computer says so: it is on its
// way to sleep, and no terminal for a moment.
func TestFarStateAgentQuits(t *testing.T) {
	r := newFarRows(t)
	slept := make(chan string, 9)
	r.f.slept = func(machine string) { slept <- machine }
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent":"claude","agent_status":"idle","raw":"idle"}},"workspaces":{},"sum":"a"}`})
	const shell = `{"agent":null,"agent_status":"unknown"}`
	farWants(t, r.extras("hc:box/t1", `{"agent":"claude","agent_status":"idle"}`, ""), `{}`)
	farWants(t, r.extras("hc:box/t1", shell, ""), `{"agent":"claude","agent_status":"idle"}`)
	if len(slept) != 0 {
		t.Error("nobody sleeps")
	}
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent":"claude","agent_status":"idle","raw":"unknown","sleeping":true}},"workspaces":{},"sum":"b"}`})
	select {
	case machine := <-slept:
		if machine != "box" {
			t.Error(machine)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("its list isn't read")
	}
	// The list has it (farsleep.go): that says more.
	farWants(t, r.extras("hc:box/t1", shell, `{"agent":"claude","sleeping":true,"agent_status":"idle"}`), `{"agent":"claude","sleeping":true,"agent_status":"idle"}`)
	// Still asleep, it isn't read again.
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent":"claude","agent_status":"idle","raw":"unknown","sleeping":true,"turn_title":"x"}},"workspaces":{},"sum":"c"}`})
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"unknown","raw":"unknown"}},"workspaces":{},"sum":"d"}`})
	select {
	case <-slept:
	case <-time.After(5 * time.Second):
		t.Fatal("awake, its list isn't read")
	}
	if len(slept) != 0 {
		t.Error("read though nothing changed")
	}
	// Quit there too: a terminal.
	farWants(t, r.extras("hc:box/t1", shell, ""), `{}`)
}

// Its archive is read anew when it says that it changed, and when it is heard
// of again after it was gone.
func TestFarStateArchiveChanged(t *testing.T) {
	r := newFarRows(t)
	changed := make(chan string, 9)
	r.f.archived = func(machine string) { changed <- machine }
	says := func(archive, sum string, read bool) {
		t.Helper()
		if sum == "" {
			r.says(farRowsSaid{err: &FarError{Status: 502, Code: "unavailable"}})
		} else {
			r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{}},"workspaces":{},"archive":"` + archive + `","sum":"` + sum + `"}`})
		}
		if !read {
			time.Sleep(20 * time.Millisecond)
			if len(changed) != 0 {
				t.Errorf("read at %q: %s", sum, <-changed)
			}
			return
		}
		select {
		case machine := <-changed:
			if machine != "box" {
				t.Error(machine)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("not read at %q", sum)
		}
	}
	says("7", "a", true)
	says("7", "b", false)
	says("8", "c", true)
	says("", "", false)
	says("8", "d", true)
}

// What hc told this computer a moment ago the other one may not have heard:
// its word is taken once both had the time to.
func TestFarStateSettles(t *testing.T) {
	r := newFarRows(t)
	r.says(farRowsSaid{status: 200, body: farBoxState}) // it had "idle" for it
	const raw = `{"agent_status":"working"}`
	for range 2 {
		if s := r.extras("hc:box/t1", raw, `{"agent_status":"blocked"}`); s.Val("agent_status") != "blocked" || s.Val("turn_title") != "Port the store" {
			t.Fatalf("too early: %s", jsonx.MarshalString(s))
		}
	}
	if len(r.later) != 1 {
		t.Fatalf("the list is made anew %d times", len(r.later))
	}
	r.set(func() { r.now = r.now.Add(farStateSettle) })
	if s := r.extras("hc:box/t1", raw, `{"agent_status":"blocked"}`); s.Val("agent_status") != "working" {
		t.Errorf("after a while: %s", jsonx.MarshalString(s))
	}
}

// One that stops goes from working to done, as on its own computer, with
// nothing in between: a notification is about that step.
func TestFarStateStops(t *testing.T) {
	r := newFarRows(t)
	is := func(raw, own, want, why string) {
		t.Helper()
		if s := r.extras("hc:box/t1", raw, own); orEmpty(s.Val("agent_status")) != want {
			t.Errorf("%s: %v", why, s.Val("agent_status"))
		}
	}
	const idle = `{"agent_status":"idle"}`
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"working","raw":"working"}},"workspaces":{},"sum":"a"}`})
	is(`{"agent_status":"working"}`, "", "", "at work on both")
	is(idle, "", "working", "it stopped here")
	is(idle, `{"agent_status":"blocked"}`, "blocked", "it asks here")
	is(`{"agent_status":"done"}`, "", "", "hc says that it is through")
	r.says(farRowsSaid{status: 200, body: `{"panes":{"hc:t1":{"agent_status":"done","raw":"idle"}},"workspaces":{},"sum":"b"}`})
	is(idle, "", "done", "through")
	// Sent a message: at work here first.
	is(`{"agent_status":"working"}`, "", "", "at work here, not yet there")
}

// An Alma that can't be asked leaves this computer's own reading, and one
// from before the route isn't asked again and again.
func TestFarStateGone(t *testing.T) {
	r := newFarRows(t)
	var rests []time.Duration
	r.f.rest = func(d time.Duration) { r.set(func() { rests = append(rests, d) }) }
	r.says(farRowsSaid{status: 200, body: farBoxState})
	if !r.rt.farKnown("hc:box/t1") || r.rt.farKnown("hc:t1") || r.rt.farKnown("hc:box/t77") {
		t.Fatal("which are known")
	}
	if q := r.says(farRowsSaid{status: 200, body: `{"sum":"one"}`}); !strings.Contains(q.Path, "have=one") || !r.rt.farKnown("hc:box/t1") || r.lists != 1 {
		t.Fatalf("nothing new: %q, %d", q.Path, r.lists)
	}
	r.says(farRowsSaid{err: &FarError{Status: 502, Code: "unavailable"}})
	if r.rt.farKnown("hc:box/t1") || r.lists != 2 {
		t.Errorf("its rows are still up; %d", r.lists)
	}
	if q := r.says(farRowsSaid{err: &FarError{Status: 502, Code: "too_old", Unasked: true}}); !strings.Contains(q.Path, "have=&") {
		t.Errorf("asked %q", q.Path)
	}
	want := []time.Duration{farStateBusy, farStateBusy, farAlmaRetry, farStateOld}
	if len(rests) != len(want) {
		t.Fatalf("rests %v", rests)
	}
	for i, d := range want {
		if rests[i] != d {
			t.Errorf("rests %v, want %v", rests, want)
		}
	}
}

// Its chats gone from the list, the computer isn't asked any more; and it is
// again when they are back.
func TestFarStateUnlisted(t *testing.T) {
	r := newFarRows(t)
	r.says(farRowsSaid{status: 200, body: farBoxState})
	r.set(func() { r.on = false })
	r.question()
	r.next <- farRowsSaid{status: 200, body: `{"sum":"one"}`}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		r.f.mu.Lock()
		n := len(r.f.by)
		r.f.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("still asked")
		}
	}
	if r.rt.farKnown("hc:box/t1") {
		t.Error("still known")
	}
	r.set(func() { r.on = true })
	r.says(farRowsSaid{status: 200, body: farBoxState})
	if !r.rt.farKnown("hc:box/t1") {
		t.Error("not known again")
	}
}

// A tab and a workspace have the names they have on their own computer.
func TestFarStateNames(t *testing.T) {
	r := newFarRows(t)
	snap := jobj(t, farDeskSnapshot)
	tabs, panes := snap.Val("tabs").([]any), snap.Val("panes").([]any)
	if got := r.rt.farLabelTabs(tabs, panes); &got[0] != &tabs[0] {
		t.Error("nothing is known, and the tabs were copied")
	}
	r.says(farRowsSaid{status: 200, body: farBoxState})
	got := r.rt.farLabelTabs(tabs, panes)
	for i, want := range []any{nil, "The port", nil} {
		if l := objOf(got[i]).Val("label"); l != want {
			t.Errorf("tab %d is %v, not %v", i, l, want)
		}
	}
	if objOf(tabs[1]).Has("label") {
		t.Error("the raw tab was written to")
	}
	named := []any{jobj(t, `{"tab_id":"hc:new-box/t1","label":"mine"}`)}
	if l := objOf(r.rt.farLabelTabs(named, panes)[0]).Val("label"); l != "mine" {
		t.Errorf("a name given here became %v", l)
	}

	farWants(t, r.rt.farSpaceExtras("hc:box/w1", panes, jobj(t, `{"git_repo":false,"worktree_of":"x"}`)), `{"git_repo":true,"extra_dirs":["/there/lib"],"label":"Store"}`)
	farWants(t, r.rt.farSpaceExtras("hc:w1", panes, jobj(t, `{"git_repo":true}`)), `{"git_repo":true}`)
}

// A tab with a chat of two computers, or with one of a computer and one whose
// computer isn't known, has no computer to take its name from.
func TestFarStateNamesOfAMixedTab(t *testing.T) {
	r := newFarRows(t)
	r.says(farRowsSaid{status: 200, body: farBoxState})
	tab := []any{jobj(t, `{"tab_id":"hc:mix","workspace_id":"hc:w1"}`)}
	row := func(id string) any { return jobj(t, `{"pane_id":"`+id+`","tab_id":"hc:mix","workspace_id":"hc:w1"}`) }
	for _, c := range []struct {
		panes []string
		want  any
	}{
		{[]string{"hc:box/t1"}, "The port"},
		{[]string{"hc:box/t1", "hc:box/t77"}, "The port"}, // just opened: not listed there yet
		{[]string{"hc:box/t1", "hc:t1"}, nil},
		{[]string{"hc:t1", "hc:box/t1"}, nil},
		{[]string{"hc:box/t1", "hc:cloud/t1"}, nil},
		{[]string{"hc:box/t1", "hc:box/t9"}, nil}, // two tabs there
	} {
		var panes []any
		for _, id := range c.panes {
			panes = append(panes, row(id))
		}
		if l := objOf(r.rt.farLabelTabs(tab, panes)[0]).Val("label"); l != c.want {
			t.Errorf("%v: the tab is %v, not %v", c.panes, l, c.want)
		}
	}
}

// After a usage limit the owner's Alma goes on with a chat. Two of them would
// each type their word into it.
func TestFarStateUsageLimit(t *testing.T) {
	r := newFarRowsOn(t, NewRuntime(RuntimeOptions{
		DataDir: t.TempDir(), Home: t.TempDir(), NoCore: true, Old: snapsClient(jobj(t, `{"panes":[]}`)),
		Hub: HerdrHubOptions{Present: func(s string) bool { return s == hereSock }, Clock: newFakeClock()},
	}))
	r.rt.Router.Core = &CoreSource{} // box is a computer
	const screen = "■ You've hit your usage limit. Upgrade to Pro, visit https://chatgpt.com/codex/settings/usage to purchase more credits or try again at 3:06 PM.\n› "
	limit := func() *UsageLimitInfo {
		return &UsageLimitInfo{Message: "limit", ResetAt: int64(r.rt.o.Now()) + 3_600_000}
	}
	seen, read := r.rt.Sources.o.ObserveUsageLimit, r.rt.Status.o.ObserveUsageLimitScreen
	defer r.rt.Resume.StopAll()

	// Not known yet to be looked after there: this computer does it.
	if seen("hc:box/t1", limit()) == nil || r.rt.Resume.Get("hc:box/t1") == nil {
		t.Fatal("nobody goes on with it")
	}
	if !read("hc:box/t9", screen) || r.rt.Resume.Get("hc:box/t9") == nil {
		t.Fatal("nobody goes on with the one whose screen says so")
	}
	r.rt.Resume.Cancel("hc:box/t9")
	r.rt.Resume.Schedule("hc:box/t9", int64(r.rt.o.Now())+60_000, "Go on")

	r.says(farRowsSaid{status: 200, body: farBoxState})
	r.extras("hc:box/t1", `{}`, "")
	r.extras("hc:box/t9", `{}`, "")
	if r.rt.Resume.Get("hc:box/t1") != nil {
		t.Error("both computers go on with it")
	}
	if got := r.rt.Resume.Get("hc:box/t9"); got == nil || got.Text != "Go on" {
		t.Errorf("what somebody planned here became %+v", got)
	}
	if seen("hc:box/t1", limit()) != nil || read("hc:box/t1", screen) || r.rt.Resume.Get("hc:box/t1") != nil {
		t.Error("it is planned here again")
	}
	if seen("hc:t1", limit()) == nil {
		t.Error("a chat of this computer isn't gone on with")
	}
}

// Named from here, a tab has the name on its own computer, and here at once.
func TestFarRename(t *testing.T) {
	d := newFarDesk(t)
	var calls []string
	d.s.RPC = func(_ context.Context, method string, params any, _ bool) (*nodebridge.Answer, bool, error) {
		calls = append(calls, method+" "+jsonx.MarshalString(objOf(params)))
		return &nodebridge.Answer{Status: 200, Body: `{"result":{"type":"here"}}`}, true, nil
	}
	f := d.knows(farBoxState)
	d.s.Runtime.o.Home = "/home/u"
	rename := func(body string) string {
		t.Helper()
		w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/api/herdr/rpc", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if err := d.s.rpc(w, r, []byte(body), false); err != nil || w.Code != 200 {
			t.Fatal(err, w.Code, w.Body)
		}
		return strings.TrimSpace(w.Body.String())
	}
	d.box.says(200, `{"result":{"type":"there"}}`)
	if got := rename(`{"method":"tab.rename","params":{"tab_id":"hc:new-box/t1","label":"New name"}}`); got != `{"result":{"type":"there"}}` {
		t.Errorf("answered %s", got)
	}
	was := fmt.Sprint(d.box.was())
	if !strings.Contains(was, `/api/herdr/rpc`) || !strings.Contains(was, `{"tab_id":"hc:tab1","label":"New name"}`) || len(calls) != 0 {
		t.Errorf("asked there: %s; here: %q", was, calls)
	}
	if row, _, _ := f.kept("hc:box/t1"); row.Val("tab_label") != "New name" {
		t.Errorf("until it says so: %v", row.Val("tab_label"))
	}

	rename(`{"method":"workspace.rename","params":{"workspace_id":"hc:box/w1","label":"Shop"}}`)
	if was := fmt.Sprint(d.box.was()); !strings.Contains(was, `{"workspace_id":"hc:w1","label":"Shop"}`) || len(calls) != 0 {
		t.Errorf("asked there: %s; here: %q", was, calls)
	}
	if _, _, space := f.kept("hc:box/t1"); space.Val("label") != "Shop" {
		t.Errorf("the workspace is %v", space.Val("label"))
	}

	// Not taken there, it is this computer's own name for it.
	d.box.says(500, `{"error":"no"}`)
	if got := rename(`{"method":"tab.rename","params":{"tab_id":"hc:new-box/t1","label":"Mine"}}`); got != `{"result":{"type":"here"}}` || len(calls) != 1 {
		t.Errorf("answered %s; here: %q", got, calls)
	}
	// And this computer's tabs are its own.
	d.box.was()
	rename(`{"method":"tab.rename","params":{"tab_id":"hc:t1","label":"Mine"}}`)
	if len(d.box.was()) != 0 || len(calls) != 2 {
		t.Error("a tab of this computer was named there")
	}
}

// What an Alma says of its own chats, and that it holds the question until
// that changes.
func TestFarStateAnswer(t *testing.T) {
	snap := jobj(t, `{"workspaces":[{"workspace_id":"hc:w1","label":"Store","folder":"/app","focused":true},{"workspace_id":"hc:w2","label":"empty"}],
		"tabs":[{"tab_id":"hc:a","label":"The port"},{"tab_id":"hc:b","label":""}],
		"panes":[{"pane_id":"hc:t1","tab_id":"hc:a","workspace_id":"hc:w1","agent":"claude","agent_status":"done","turn_title":"Port","focused":true},
			{"pane_id":"hc:t2","tab_id":"hc:b","workspace_id":"hc:w1","agent":"codex","agent_status":"idle","sleeping":true,"disconnected":{"session_id":"s"}},
			{"pane_id":"hc:else/t3","tab_id":"hc:c","workspace_id":"hc:w3","agent_status":"idle"},
			{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1"}]}`)
	raw := jobj(t, `{"panes":[{"pane_id":"hc:t1","agent_status":"idle"}]}`)
	farWants(t, farStateOf(snap, raw), `{"panes":{"hc:t1":{"turn_title":"Port","agent_status":"done","agent":"claude","raw":"idle","tab":"hc:a","tab_label":"The port","workspace":"hc:w1"},`+
		`"hc:t2":{"agent_status":"idle","disconnected":{"session_id":"s"},"agent":"codex","sleeping":true,"tab":"hc:b","workspace":"hc:w1"}},"workspaces":{"hc:w1":{"label":"Store","folder":"/app"}}}`)

	d := newFarDesk(t)
	ask := func(q string) *jsonx.Object {
		t.Helper()
		w := httptest.NewRecorder()
		if err := d.s.farState(w, httptest.NewRequest("GET", farStatePath+q, nil), nil, false); err != nil || w.Code != 200 {
			t.Fatal(err, w.Code)
		}
		return jobj(t, w.Body.String())
	}
	first := ask("?have=&wait=20")
	sum, _ := first.Val("sum").(string)
	if sum == "" || objOf(first.Val("panes")).Len() != 1 {
		t.Fatalf("first %s", jsonx.MarshalString(first))
	}
	began := time.Now()
	if same := ask("?have=" + sum + "&wait=0.3"); same.Has("panes") || same.Val("sum") != sum || time.Since(began) < 300*time.Millisecond {
		t.Errorf("nothing new: %s after %v", jsonx.MarshalString(same), time.Since(began))
	}
	time.AfterFunc(100*time.Millisecond, func() {
		d.s.Runtime.Hub.SetPaneExtras(func(string, *jsonx.Object) *jsonx.Object { return obj("turn_title", "New") })
		d.s.Runtime.Hub.Redecorate()
	})
	if next := ask("?have=" + sum + "&wait=20"); !next.Has("panes") || next.Val("sum") == sum {
		t.Errorf("a change: %s", jsonx.MarshalString(next))
	}
	now := ask("?have=&wait=20")
	sum = strOf(now.Val("sum"))
	time.AfterFunc(100*time.Millisecond, func() { d.s.Runtime.archiveTurn(1) })
	if next := ask("?have=" + sum + "&wait=20"); !next.Has("panes") || next.Val("archive") == now.Val("archive") || next.Val("sum") == sum {
		t.Errorf("its archive changed: %s", jsonx.MarshalString(next))
	}
}
