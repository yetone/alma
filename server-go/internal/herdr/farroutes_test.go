package herdr

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/smartclassify"
	"github.com/yetone/alma/server-go/internal/toolgroupsummary"
)

// farDesk is this computer, whose list has the chats of box in it.
type farDesk struct {
	t   *testing.T
	box *farAlmaBox
	s   *Service
	reg *router.Registry
	// here is what this computer's own handlers were given.
	here []string
}

const farDeskSnapshot = `{"workspaces":[{"workspace_id":"hc:w1","label":"app","folder":"/here/app"},
		{"workspace_id":"hc:box/w1","label":"app","folder":"/there/app","machine":"box"},
		{"workspace_id":"hc:box/w2","label":"notes","folder":"/there/notes","machine":"box"}],
	"tabs":[{"tab_id":"hc:t1","workspace_id":"hc:w1"},{"tab_id":"hc:new-box/t1","workspace_id":"hc:box/w1"},{"tab_id":"hc:new-box/t9","workspace_id":"hc:box/w1"}],
	"panes":[{"pane_id":"hc:t1","tab_id":"hc:t1","workspace_id":"hc:w1","agent":"claude"},
		{"pane_id":"hc:box/t1","tab_id":"hc:new-box/t1","workspace_id":"hc:box/w1","agent":"claude","account":{"id":"acc-old"}},
		{"pane_id":"hc:box/t9","tab_id":"hc:new-box/t9","workspace_id":"hc:box/w1","agent":"codex"}]}`

func newFarDesk(t *testing.T) *farDesk {
	t.Helper()
	return newFarDeskOn(t, farDeskSnapshot)
}

func newFarDeskOn(t *testing.T, snapshot string) *farDesk {
	t.Helper()
	d := &farDesk{t: t, box: newFarAlmaBox(t)}
	rig := newHubRig(t, snapsClient(jobj(t, snapshot)), nil)
	rig.hub.Start()
	t.Cleanup(rig.hub.Stop)
	rig.clock.Advance(0)
	if rig.hub.CurrentSnapshot() == nil {
		t.Fatal("no snapshot")
	}
	rt := &Runtime{Hub: rig.hub, Router: &CallRouter{Core: &CoreSource{}, Snapshot: rig.hub.CurrentSnapshot}}
	rt.farAlmaOnce.Do(func() { rt.farAlma = d.box.far })
	rt.farMergeOnce.Do(func() {
		rt.farMerge = &farMerges{ask: d.box.far.Ask, names: func() ([]string, bool) { return []string{"box"}, true }, now: d.box.now, kept: map[string]*farKept{}}
	})
	d.s = &Service{DataDir: t.TempDir(), Runtime: rt}
	d.reg = router.New("")
	d.reg.Around(Group, d.s.farAround)
	for route := range farRules {
		method, path, _ := strings.Cut(route, " ")
		d.reg.Handle(method, path, Group, method != http.MethodGet, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
			d.here = append(d.here, r.Method+" "+r.URL.RequestURI()+" "+string(body))
			_, _ = io.WriteString(w, `{"here":true}`)
			return nil
		})
	}
	return d
}

// knows has this computer know how box's Alma lists its chats.
func (d *farDesk) knows(state string) *farStates {
	d.t.Helper()
	seen := &farStateSeen{state: jobj(d.t, state), sum: "one", raw: map[string]farRaw{}}
	f := &farStates{now: time.Now, changed: func() {}, later: func(time.Duration, func()) {}, by: map[string]*farStateSeen{"box": seen}}
	d.s.Runtime.farStateOnce.Do(func() { d.s.Runtime.farStateKept = f })
	return f
}

// do is a client's request, body "" for none.
func (d *farDesk) do(method, uri, body string, head ...string) *httptest.ResponseRecorder {
	d.t.Helper()
	r := httptest.NewRequest(method, uri, strings.NewReader(body))
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	rt := d.reg.Lookup(r)
	if rt == nil {
		d.t.Fatal("no route", method, uri)
	}
	w := httptest.NewRecorder()
	if err := rt.Handler(w, r, []byte(body), false); err != nil {
		d.t.Fatal(method, uri, err)
	}
	return w
}

func (d *farDesk) wasHere() []string {
	was := d.here
	d.here = nil
	return was
}

// farRequest is a request of a route about a chat, or an archived one.
func farRequest(route string, rule farRule, id string) (method, uri, body string) {
	method, uri, _ = strings.Cut(route, " ")
	key := "pane"
	if rule.archived {
		key = "id"
	}
	if rule.space {
		key = "workspace"
	}
	switch {
	case strings.Contains(uri, ":id"):
		uri = strings.Replace(uri, ":id", url.PathEscape(id), 1)
	case method == http.MethodGet || method == http.MethodDelete:
		uri += "?" + key + "=" + id + "&x=1"
	default:
		body = `{"` + key + `":"` + id + `","text":"hc:box/t1"}`
	}
	return method, uri, body
}

// Every route that is the owner's is asked of the chat's computer with the
// chat named as it is there, and a chat of this computer's never is.
func TestFarOwnersAreAsked(t *testing.T) {
	for route, rule := range farRules {
		if rule.who != farOwner {
			if rule.why == "" {
				t.Error(route, "is answered here with no reason why")
			}
			continue
		}
		t.Run(route, func(t *testing.T) {
			d := newFarDesk(t)
			d.knows(farBoxState)
			d.s.RPC = func(context.Context, string, any, bool) (*nodebridge.Answer, bool, error) { return nil, false, nil }
			d.box.says(200, `{"there":true}`)
			id, own := "hc:box/t1", "hc:t1"
			if rule.space {
				id, own = "hc:box/w1", "hc:w1"
			}
			if rule.archived {
				id, own = "hc:box/past:claude:s-1", "past:claude:s-1"
			}
			method, uri, body := farRequest(route, rule, id)
			w := d.do(method, uri, body)
			asked := d.box.was()
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"there":true`) || len(asked) != 1 {
				t.Fatal(w.Code, w.Body, asked)
			}
			_, wantURI, wantBody := farRequest(route, rule, own)
			got := httptest.NewRequest(asked[0].method, asked[0].uri, nil).URL
			want := httptest.NewRequest(method, wantURI, nil).URL
			if asked[0].method != method || got.Path != want.Path || got.Query().Encode() != want.Query().Encode() || asked[0].body != wantBody {
				t.Fatalf("asked %+v, want %s %s", asked[0], wantURI, wantBody)
			}
			// This computer's own.
			method, uri, body = farRequest(route, rule, own)
			d.do(method, uri, body)
			if here := d.wasHere(); len(d.box.was()) != 0 || len(here) != 1 || here[0] != method+" "+uri+" "+body {
				t.Fatal("this computer's chat:", here)
			}
		})
	}
}

// What this computer answers is never asked there by the rules.
func TestFarHereStaysHere(t *testing.T) {
	d := newFarDesk(t)
	for route, rule := range farRules {
		if rule.who == farHere {
			d.do(farRequest(route, rule, "hc:box/t1"))
			if len(d.wasHere()) != 1 || len(d.box.was()) != 0 {
				t.Error(route, "was asked there")
			}
		}
	}
}

// With no answer from there, a read this computer has an answer to of its
// own is answered here, and what changes something is done here only when it
// surely wasn't there. A rule that leaves it to this computer (alone) does so
// only when there is no Alma there.
func TestFarFallsBack(t *testing.T) {
	away := func(b *farAlmaBox) { b.down = true }
	lost := func(b *farAlmaBox) { b.lose = true }
	noAlma := func(b *farAlmaBox) { b.env = []string{"ALMA_PORT=1"} }
	for route, rule := range farRules {
		if rule.who != farOwner {
			continue
		}
		t.Run(route, func(t *testing.T) {
			d := newFarDesk(t)
			d.knows(farBoxState)
			id := "hc:box/t1"
			if rule.space {
				id = "hc:box/w1"
			}
			if rule.archived {
				id = "hc:box/1-a"
			}
			method, uri, body := farRequest(route, rule, id)
			for name, c := range map[string]struct {
				set     func(*farAlmaBox)
				unasked bool
			}{"away": {away, false}, "lost": {lost, false}, "no Alma": {noAlma, true}} {
				env := d.box.env
				d.box.set(func() { d.box.down, d.box.lose = false, false; d.box.at = d.box.at.Add(farAlmaRetryMost); c.set(d.box) })
				w := d.do(method, uri, body)
				d.box.set(func() { d.box.env = env })
				here := d.wasHere()
				if want := c.unasked && rule.alone || !rule.need && (c.unasked || method == http.MethodGet); want {
					// This computer's handler sees the request as it came.
					if len(here) != 1 || here[0] != method+" "+uri+" "+body {
						t.Fatal(name, here, w.Body)
					}
				} else if len(here) != 0 || w.Code < 500 || !strings.Contains(w.Body.String(), `"message":"`) {
					t.Fatal(name, here, w.Code, w.Body)
				}
			}
		})
	}
}

// The agent's own record of a chat is on the chat's computer: without its
// Alma the chat isn't closed here with the record left there.
func TestFarDeleteWithItsRecord(t *testing.T) {
	d := newFarDesk(t)
	d.box.set(func() { d.box.env = []string{"ALMA_PORT=1"} })
	w := d.do(http.MethodPost, "/api/herdr/delete", `{"pane":"hc:box/t1","session_record":true}`)
	if here := d.wasHere(); len(here) != 0 || w.Code < 500 || !strings.Contains(w.Body.String(), `"code":"no_alma"`) {
		t.Fatal(here, w.Code, w.Body)
	}
	for _, body := range []string{`{"pane":"hc:box/t1"}`, `{"pane":"hc:box/t1","session_record":false}`} {
		if d.do(http.MethodPost, "/api/herdr/delete", body); len(d.wasHere()) != 1 {
			t.Fatal("not closed from here:", body)
		}
	}
}

// An Alma there from before a route did nothing: the same as none.
func TestFarOlderAlma(t *testing.T) {
	d := newFarDesk(t)
	d.box.says(404, `{"error":"Route not found","path":"/api/herdr/recap"}`)
	d.do(http.MethodPost, "/api/herdr/recap", `{"pane":"hc:box/t1"}`)
	if len(d.wasHere()) != 1 {
		t.Fatal("not done here")
	}
	w := d.do(http.MethodPost, "/api/herdr/rewind", `{"pane":"hc:box/t1"}`)
	if len(d.wasHere()) != 0 || w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "Alma on box is too old for this") {
		t.Fatal(w.Code, w.Body)
	}
	// Its own "no such chat" is its answer.
	d.box.says(404, `{"error":{"code":"not_found","message":"no pane"}}`)
	if w = d.do(http.MethodPost, "/api/herdr/recap", `{"pane":"hc:box/t1"}`); w.Code != 404 || len(d.wasHere()) != 0 || !strings.Contains(w.Body.String(), "no pane") {
		t.Fatal(w.Code, w.Body)
	}
	// So is a file's, which is given on as it is otherwise.
	if w = d.do(http.MethodGet, "/api/herdr/files/binary?pane=hc:box/t1&path=x", ""); w.Code != 404 || !strings.Contains(w.Body.String(), "no pane") {
		t.Fatal(w.Code, w.Body)
	}
}

// The ids of an answer are this computer's again; what a chat says isn't
// read for them.
func TestFarAnswerIDs(t *testing.T) {
	d := newFarDesk(t)
	for _, c := range []struct{ method, uri, body, says, want string }{
		{"POST", "/api/herdr/branch", `{"pane":"hc:box/t1"}`,
			`{"pane_id":"hc:t9","tab_id":"hc:t9","workspace_id":"hc:sp1","prompt":"hc:t9"}`,
			`{"pane_id":"hc:box/t9","tab_id":"hc:new-box/t9","workspace_id":"hc:box/w1","prompt":"hc:t9"}`},
		{"POST", "/api/herdr/restart-agent", `{"pane_id":"hc:box/t1"}`,
			`{"ok":true,"result":{"pane_id":"hc:t1","tab_id":"hc:t1"}}`,
			`{"ok":true,"result":{"pane_id":"hc:box/t1","tab_id":"hc:new-box/t1"}}`},
		{"GET", "/api/herdr/ongoing?pane=hc:box/t1", "",
			`{"ongoing":{"hc:t1":{"goal":{"text":"hc:t1"}},"hc:den/t4":{"goal":{}}}}`,
			`{"ongoing":{"hc:box/t1":{"goal":{"text":"hc:t1"}}}}`},
		{"POST", "/api/herdr/archive", `{"pane":"hc:box/t1"}`,
			`{"ok":true,"chat":{"id":"5-ab","title":"T","workspace_id":"hc:sp1"}}`,
			`{"ok":true,"chat":{"id":"hc:box/5-ab","title":"T","workspace_id":null,"machine":"box"}}`},
		{"GET", "/api/herdr/recap?pane=hc:box/t1", "", `{"recap":null}`, `{"recap":null}`},
		// A pane its owner has from a third computer isn't one here.
		{"POST", "/api/herdr/recap", `{"pane":"hc:box/t1"}`, `{"pane":"hc:den/t2"}`, `{"pane":"hc:den/t2"}`},
	} {
		d.box.says(200, c.says)
		if got := strings.TrimSpace(d.do(c.method, c.uri, c.body).Body.String()); got != c.want {
			t.Errorf("%s %s\ngot  %s\nwant %s", c.method, c.uri, got, c.want)
		}
	}
}

// A client's cached answer is of the ids it was given, so it isn't what the
// other Alma compares; a file's is.
func TestFarCachedAnswers(t *testing.T) {
	d := newFarDesk(t)
	d.box.says(200, `{"recap":"x"}`)
	first := d.do(http.MethodGet, "/api/herdr/recap?pane=hc:box/t1", "")
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal(first.Header())
	}
	if w := d.do(http.MethodGet, "/api/herdr/recap?pane=hc:box/t1", "", "If-None-Match", tag); w.Code != http.StatusNotModified {
		t.Fatal(w.Code, w.Body)
	}
	d.box.set(func() {
		d.box.answer = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("ETag", `"f1"`)
			if r.Header.Get("If-None-Match") == `"f1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0, 1})
		}
	})
	d.box.was()
	w := d.do(http.MethodGet, "/api/herdr/files/binary?pane=hc:box/t1&path=a.png", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("ETag") != `"f1"` || w.Body.String() != "\x89PNG\x00\x01" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	if w = d.do(http.MethodGet, "/api/herdr/files/binary?pane=hc:box/t1&path=a.png", "", "If-None-Match", `"f1"`); w.Code != http.StatusNotModified {
		t.Fatal(w.Code)
	}
	if asked := d.box.was(); asked[0].header.Get("If-None-Match") != "" || asked[1].header.Get("If-None-Match") != `"f1"` {
		t.Fatalf("%+v", asked)
	}
}

// Archived or deleted there, it is no chat of this computer's lists any
// more, and nothing here changes when that failed.
func TestFarPutAway(t *testing.T) {
	d := newFarDesk(t)
	d.s.PinsChanged = func(context.Context, []string, []string) error { return nil }
	d.s.pins.mu.Lock()
	d.s.savePins([]string{"hc:t1", "hc:new-box/t1"}, nil, true, false)
	d.s.pins.loaded = true
	d.s.pins.mu.Unlock()
	pinned := func() []string {
		d.s.pins.mu.Lock()
		defer d.s.pins.mu.Unlock()
		return slices.Clone(d.s.pins.tabs)
	}
	d.box.says(409, `{"error":{"code":"busy","message":"it works"}}`)
	if w := d.do(http.MethodPost, "/api/herdr/archive", `{"pane":"hc:box/t1"}`); w.Code != 409 || len(pinned()) != 2 {
		t.Fatal(w.Code, w.Body, pinned())
	}
	d.box.says(200, `{"ok":true}`)
	if d.do(http.MethodPost, "/api/herdr/archive", `{"pane":"hc:box/t1"}`); !slices.Equal(pinned(), []string{"hc:t1"}) {
		t.Fatal(pinned())
	}
}

// fillFuncs gives every function of s one that isn't called, as a server
// that answers everything itself has them.
func fillFuncs(s *Service) {
	v := reflect.ValueOf(s).Elem()
	for i := range v.NumField() {
		if f := v.Field(i); f.Kind() == reflect.Func && f.CanSet() && f.IsNil() {
			f.Set(reflect.MakeFunc(f.Type(), func([]reflect.Value) []reflect.Value { panic("called") }))
		}
	}
}

// Every /api/herdr route has somebody who decided who answers it for a chat
// on another computer: a new one fails here until farRules has it.
func TestFarRulesCoverEveryRoute(t *testing.T) {
	d := newFarDesk(t)
	s := d.s
	fillFuncs(s)
	s.StepSummaries, s.SmartCategories = &toolgroupsummary.Service{}, &smartclassify.Service{}
	reg := router.New("")
	s.Register(reg)
	routes, _ := reg.Routes()
	seen := map[string]bool{}
	for _, r := range routes {
		route := r.Method + " " + r.Path
		seen[route] = true
		if _, ok := farRules[route]; !ok && r.Group == Group {
			t.Errorf("%s: who answers it for a chat on another computer? Say so in farRules (farroutes.go)", route)
		}
	}
	if len(routes) < 100 {
		t.Fatal("only", len(routes), "routes")
	}
	for route := range farRules {
		// The swarms' are internal/swarm's, the computers' iabhost's.
		if !seen[route] && !strings.Contains(route, "/swarm") && route != "GET /api/herdr/computers" && route != "GET /api/herdr/screen-file" {
			t.Errorf("%s is in farRules and is no route", route)
		}
	}
}
