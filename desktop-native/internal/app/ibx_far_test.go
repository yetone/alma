package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func ibxRowOf(key, group, mesh string, ago time.Duration) api.InboxItem {
	it := api.InboxItem{Key: key, Group: group, Source: "herdr", Kind: "reply", Title: key, At: ibxAgo(ago), Open: api.InboxOpen{Pane: key, Mesh: mesh}}
	if group == ibxPast {
		it.ReadAt = it.At
	}
	return it
}

// A chat is listed once: from the computer it runs on while that one
// answers, else from one that shows it too.
func TestIbxMergeListsAChatOnce(t *testing.T) {
	const min = time.Minute
	list := func(core string, items ...api.InboxItem) *api.Inbox {
		v := &api.Inbox{Core: core}
		for _, it := range items {
			if it.Group == ibxPast {
				v.Read = append(v.Read, it)
			} else {
				v.Items = append(v.Items, it)
			}
		}
		return v
	}
	own, copyOf := ibxRowOf("own", "review", "B|t1", 5*min), ibxRowOf("copy", "review", "B|t1", 4*min)
	for _, c := range []struct {
		name       string
		src        []ibxSrc
		rows, read string
	}{
		{"the owner answers", []ibxSrc{{"", list("A", copyOf), false}, {"b", list("B", own), false}}, "own", ""},
		{"the owner answers and has nothing to say", []ibxSrc{{"", list("A", copyOf), false}, {"b", list("B"), false}}, "", ""},
		{"the owner is away", []ibxSrc{{"", list("A", copyOf), false}, {"b", list("B", own), true}}, "copy", ""},
		{"the owner is not connected", []ibxSrc{{"", list("A", copyOf), false}}, "copy", ""},
		{"only the owner, away", []ibxSrc{{"", list("A"), false}, {"b", list("B", own), true}}, "own", ""},
		{"two that show it", []ibxSrc{{"", list("A"), false}, {"c", list("C", copyOf), false}, {"d", list("D", ibxRowOf("copy2", "review", "B|t1", min)), false}}, "copy", ""},
		{"all away: the owner's", []ibxSrc{{"c", list("C", copyOf), true}, {"b", list("B", own), true}}, "own", ""},
		{"servers from before", []ibxSrc{{"", list("", ibxRowOf("x", "review", "", 2*min)), false}, {"b", list("", ibxRowOf("y", "review", "", min)), false}}, "y x", ""},
		{"read there, still new here", []ibxSrc{{"", list("A", copyOf), false}, {"b", list("B", ibxRowOf("was", ibxPast, "B|t1", min)), false}}, "", "was"},
		{"in the order each has", []ibxSrc{
			{"", list("A", ibxRowOf("d2", "decide", "", 2*min), ibxRowOf("r3", "review", "", 3*min), ibxRowOf("p4", ibxPast, "", 4*min)), false},
			{"b", list("B", ibxRowOf("d9", "decide", "", 9*min), ibxRowOf("r1", "review", "", min), ibxRowOf("p2", ibxPast, "", 2*min)), false},
		}, "d9 d2 r1 r3", "p2 p4"},
	} {
		all, _ := ibxMerge(c.src)
		keys := func(items []api.InboxItem) string {
			var out []string
			for _, it := range items {
				out = append(out, it.Key)
			}
			return strings.Join(out, " ")
		}
		if got := keys(all.Items); got != c.rows {
			t.Errorf("%s: rows %q, want %q", c.name, got, c.rows)
		}
		if got := keys(all.Read); got != c.read {
			t.Errorf("%s: read %q, want %q", c.name, got, c.read)
		}
	}
}

// ibxPair is this computer's window and one more computer, Studio.
type ibxPair struct {
	*ibxRig
	far  *ibxRig
	cut  atomic.Bool // Studio doesn't answer
	gets atomic.Int32
	push chan struct{} // its list changed
}

// ibxStudio remembers one computer, connected.
type ibxStudio struct{}

func (ibxStudio) Info() (string, bool, []herdr.RemoteHost, error) {
	return "tok", true, []herdr.RemoteHost{{ID: "studio", Label: "Studio"}}, nil
}
func (ibxStudio) Status(string) (herdr.TunnelStatus, error) {
	return herdr.TunnelStatus{State: herdr.TunnelReady}, nil
}
func (ibxStudio) Connect(string) error   { return nil }
func (ibxStudio) Reconnect(string) error { return nil }

func newIbxPair(t *testing.T, fix func(g *ibxPair)) *ibxPair {
	t.Helper()
	g := &ibxPair{ibxRig: newIbxRig(t), push: make(chan struct{}, 8)}
	g.core = "HERE"
	g.far = &ibxRig{t: t, rev: 1, core: "THERE", says: map[string]api.InboxDetail{}}
	g.far.items = []api.InboxItem{
		{Key: "alma:name", Group: "decide", Source: "alma", Kind: "question", Title: "Name the release", Project: "site", At: ibxAgo(70 * time.Minute), Preview: "Which name should it have?",
			Asks: []api.InboxAsk{ibxAskOf("f1", "alma:name", ibxQuestionAsk("Which name should it have?", "Maple", "Juniper"))}, Open: api.InboxOpen{ThreadID: "name"}},
		{Key: "herdr:w2:p1", Group: "review", Source: "herdr", Kind: "reply", Title: "Tidy the build scripts", Project: "infra", Agent: "claude", At: ibxAgo(2 * time.Minute),
			Preview: "Three scripts are one now.", Open: api.InboxOpen{Pane: "w2:p1", Tab: "w2:t1", Workspace: "w2", Mesh: "THERE|t7"}},
	}
	g.far.says["alma:name|"] = api.InboxDetail{Key: "alma:name", You: "Get the release ready.", Says: "Everything is in place but the name."}
	g.far.says["herdr:w2:p1|"] = api.InboxDetail{Key: "herdr:w2:p1", You: "Tidy the build scripts.", Says: "Three scripts are one now. Try it at http://localhost:8788/."}
	if fix != nil {
		fix(g)
	}
	g.far.all = g.far.items
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.cut.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/ws/inbox":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			ctx := c.CloseRead(r.Context())
			for !g.cut.Load() {
				select {
				case <-ctx.Done():
					return
				case <-g.push:
					_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"inbox_changed","data":{"rev":1000}}`))
				case <-time.After(5 * time.Millisecond):
				}
			}
			return
		case "/api/inbox":
			g.gets.Add(1)
		}
		g.far.serve(w, r)
	}))
	t.Cleanup(srv.Close)
	old := bdRemoteBase
	bdRemoteBase = func(string) string { return srv.URL }
	t.Cleanup(func() { bdRemoteBase = old })

	reg := herdr.NewRegistry("http://127.0.0.1:1", ibxStudio{}, hdsPrefs{})
	reg.Refresh()
	g.a.hds.reg, g.a.hds.watched = reg, map[string]bool{}
	g.tunnel(herdr.TunnelReady)
	g.until("Studio's inbox", func() bool { f := g.a.ibx.far["studio"]; return f != nil && (f.data != nil || g.far.none) })
	return g
}

func (g *ibxPair) tunnel(state string) {
	g.a.hds.reg.TakeStatus("studio", herdr.TunnelStatus{State: state})
	g.a.ibxFarSync()
}

// here puts Studio's agent chat in this computer's inbox too, as a pane of
// another computer is.
func (g *ibxPair) here() {
	g.mu.Lock()
	it := g.far.items[1]
	it.Key, it.Open.Pane, it.Open.Tab, it.Open.Workspace = "herdr:w1:p7", "w1:p7", "w1:t7", "w1"
	g.items = append(slices.Clone(g.items), it)
	g.all = g.items
	g.says["herdr:w1:p7|"] = api.InboxDetail{Key: "herdr:w1:p7", You: "Tidy the build scripts.", Says: "Three scripts are one now, seen from here."}
	g.rev++
	rev := g.rev
	g.mu.Unlock()
	g.a.handleEvent(ev("inbox_changed", map[string]any{"rev": rev}))
	g.until("the copy here", func() bool {
		return slices.ContainsFunc(g.a.ibx.data.Items, func(it api.InboxItem) bool { return it.Key == "herdr:w1:p7" })
	})
}

func (g *ibxPair) titled(title string) (n int) {
	for _, it := range g.a.ibxAll().Items {
		if it.Title == title {
			n++
		}
	}
	return n
}

func TestInboxOfTwoComputers(t *testing.T) {
	g := newIbxPair(t, nil)
	g.here()
	g.open()
	if n := g.titled("Tidy the build scripts"); n != 1 {
		t.Fatalf("the chat both computers have is listed %d times", n)
	}
	if n := g.a.ibxBadge(); n != 4 {
		t.Fatalf("%d wait for the user, want 4", n)
	}
	g.sel("studio|alma:name") // it waits the longest
	if !g.tt.HasText("Everything is in place but the name.") {
		t.Fatalf("Studio's words are not on show: %q", g.tt.Texts())
	}
	if !slices.ContainsFunc(g.tt.Texts(), func(s string) bool { return strings.Contains(s, "Studio") }) {
		t.Fatalf("nothing says where it runs: %q", g.tt.Texts())
	}
	botIMShot(t, g.tt, "inbox-two-computers.png")

	// The answer goes to Studio, by the row's name there.
	g.key(ui.Key2)
	g.key(ui.KeyEnter)
	g.until("the answer at Studio", func() bool { return len(g.far.sent()) > 0 })
	if got := g.far.sent(); len(got) != 1 || !strings.HasPrefix(got[0], "answer alma:name") {
		t.Fatalf("Studio was sent %q", got)
	}
	g.until("the row to go", func() bool { return g.a.ibxItem("studio|alma:name") == nil })
	g.said()

	// What is done with is done with on both.
	g.a.ibxPick("studio|herdr:w2:p1")
	g.settle()
	g.read()
	botIMShot(t, g.tt, "inbox-two-computers-reply.png")
	g.key(ui.KeyE)
	g.until("both to know", func() bool { return len(g.far.sent()) > 1 && len(g.sent()) > 0 })
	if got := g.far.sent()[1]; !strings.HasPrefix(got, "read herdr:w2:p1") {
		t.Fatalf("Studio was sent %q", got)
	}
	if got := g.sent()[0]; !strings.HasPrefix(got, "read herdr:w1:p7") {
		t.Fatalf("this computer was sent %q", got)
	}
}

// What changes on the other computer shows without being asked for.
func TestInboxFollowsAnotherComputer(t *testing.T) {
	g := newIbxPair(t, nil)
	g.open()
	g.far.mu.Lock()
	g.far.rev = 1000
	g.far.items = append(slices.Clone(g.far.items), ibxRowOf("herdr:w2:p5", "review", "", time.Second))
	g.far.mu.Unlock()
	g.push <- struct{}{}
	g.until("the new row", func() bool { return g.a.ibxItem("studio|herdr:w2:p5") != nil })
}

// A link that is redialled changes nothing in the list; a computer that
// stays away can only be looked at, and its chat is shown from here when
// this computer has it too.
func TestInboxComputerGoesAway(t *testing.T) {
	g := newIbxPair(t, nil)
	g.here()
	g.open()
	g.a.ibxPick("studio|herdr:w2:p1")
	g.settle()
	g.read()

	g.cut.Store(true)
	g.tunnel(herdr.TunnelIdle)
	g.settle()
	g.sel("studio|herdr:w2:p1")
	if g.a.ibxAway("studio") || g.a.ibxItem("studio|alma:name") == nil {
		t.Fatal("a short break took Studio's rows")
	}
	g.cut.Store(false)
	g.tunnel(herdr.TunnelReady)
	g.until("Studio again", func() bool { return g.a.ibx.far["studio"].down.IsZero() })

	old := ibxAwayFor
	ibxAwayFor = 20 * time.Millisecond
	t.Cleanup(func() { ibxAwayFor = old })
	g.cut.Store(true)
	g.tunnel(herdr.TunnelIdle)
	g.until("Studio to be away", func() bool { return g.a.ibxAway("studio") })
	g.settle()
	g.read()
	g.sel("herdr:w1:p7") // the same chat, from here
	if n := g.titled("Tidy the build scripts"); n != 1 {
		t.Fatalf("listed %d times", n)
	}
	if !g.tt.HasText("Three scripts are one now, seen from here.") {
		t.Fatalf("on show: %q", g.tt.Texts())
	}

	g.a.ibxPick("studio|alma:name")
	g.settle()
	botIMShot(t, g.tt, "inbox-computer-away.png")
	if !g.tt.HasText("Studio can't be reached. You can answer once it's back.") {
		t.Fatalf("nothing says why it can't be answered: %q", g.tt.Texts())
	}
	n := len(g.far.sent())
	g.key(ui.Key1)
	g.key(ui.KeyEnter)
	g.key(ui.KeyE)
	g.key(ui.KeyH)
	g.sel("studio|alma:name")
	if got := g.far.sent(); len(got) != n {
		t.Fatalf("sent %q to a computer that is away", got[n:])
	}

	g.cut.Store(false)
	g.tunnel(herdr.TunnelReady)
	g.until("Studio again", func() bool { return !g.a.ibxAway("studio") })
	g.settle()
	g.key(ui.Key1)
	g.key(ui.KeyEnter)
	g.until("the answer", func() bool { return len(g.far.sent()) > n })
}

// A chat opens on the computer it is on, out of the inbox.
func TestInboxOpensAChatOnAnotherComputer(t *testing.T) {
	g := newIbxPair(t, nil)
	k := g.a.rcMake("studio")
	t.Cleanup(k.Close)
	k.connected, k.threadsReady = true, true
	k.client = g.a.ibx.far["studio"].client
	k.threads = []api.Thread{{ID: "name", Title: "Name the release"}}
	g.a.rc.kids = map[string]*App{"studio": k}
	g.open()
	g.sel("studio|alma:name")
	g.a.ibxOpen(*g.a.ibxItem("studio|alma:name")) // looked at before Studio says it has no such chat
	if g.a.ibxShown() || g.a.rcFront() != k || k.current != "name" {
		t.Fatalf("inbox %v, Studio in front %v, its chat %q", g.a.ibxShown(), g.a.rcFront() == k, k.current)
	}
}

// A computer whose Alma is from before the inbox is asked once.
func TestInboxLeavesAnOldComputerAlone(t *testing.T) {
	g := newIbxPair(t, func(g *ibxPair) { g.far.none = true })
	g.until("the question", func() bool { return g.gets.Load() > 0 })
	g.settle()
	time.Sleep(1200 * time.Millisecond)
	g.settle()
	if n := g.gets.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	if got := len(g.a.ibxAll().Items); got != len(g.items) {
		t.Fatalf("%d rows, want this computer's %d", got, len(g.items))
	}
}
