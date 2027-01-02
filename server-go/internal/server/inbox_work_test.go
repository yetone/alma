package server

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/legion"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// workRig is the inbox with boards, operations and pull requests of the test's.
type workRig struct {
	*inboxRig
	mu     sync.Mutex
	cards  []board.Waiting
	squads []legion.Waiting
	prs    map[string]*inbox.PR
	asked  int
	down   bool // no pull request can be read
}

func newWorkRig(t *testing.T) *workRig {
	w := &workRig{inboxRig: newInboxRig(t), prs: map[string]*inbox.PR{}}
	w.b.cards = func() []board.Waiting {
		w.mu.Lock()
		defer w.mu.Unlock()
		return append([]board.Waiting(nil), w.cards...)
	}
	w.b.squads = func() []legion.Waiting {
		w.mu.Lock()
		defer w.mu.Unlock()
		return append([]legion.Waiting(nil), w.squads...)
	}
	w.b.folderPR = func(_ context.Context, _, cwd string) (*inbox.PR, bool, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.asked++
		if w.down {
			return nil, false, false
		}
		p := w.prs[cwd]
		if p == nil || p.Need == "" {
			return nil, p != nil, true
		}
		x := *p
		return &x, false, true
	}
	return w
}

func (w *workRig) set(f func()) {
	w.mu.Lock()
	f()
	w.mu.Unlock()
}

func (w *workRig) post(path, body string) *jsonx.Object {
	w.t.Helper()
	return routetest.Obj(w.t, w.reg, "POST", "/api/inbox/"+path, body, 200)
}

func (w *workRig) seen() string {
	w.t.Helper()
	o := routetest.Obj(w.t, w.reg, "GET", "/api/inbox", "", 200)
	return fmt.Sprint(w.first().Val("seen"), " ", o.Val("review"))
}

// A card whose chat is gone has a row of its own. Looked at, it stays without
// being counted; done with, it is out until an agent finishes it once more.
func TestInboxCardOfItsOwn(t *testing.T) {
	w := newWorkRig(t)
	at := time.Now().Add(-time.Hour).UnixMilli()
	w.set(func() {
		w.cards = []board.Waiting{{ID: "c1", BoardID: "b1", Board: "Alma", Title: "Dark mode", Body: "Add it", Reply: "Added.\n\nBoth themes.", Review: at}}
	})
	w.want("review card:c1 card")
	it := w.first()
	if s := jsonx.MarshalString(it.Val("card")); it.Val("title") != "Dark mode" || it.Val("project") != "Alma" || it.Val("source") != "board" || it.Val("preview") != "Added." ||
		s != `{"id":"c1","boardId":"b1","board":"Alma","title":"Dark mode"}` {
		t.Fatal(jsonx.MarshalString(it))
	}
	if s := w.seen(); s != "<nil> 1" {
		t.Fatal(s)
	}
	d := routetest.Obj(t, w.reg, "GET", "/api/inbox/item?key=card:c1", "", 200)
	if d.Val("you") != "Add it" || d.Val("says") != "Added.\n\nBoth themes." {
		t.Fatal(jsonx.MarshalString(d))
	}
	w.post("read", `{"keys":["card:c1"],"seen":true}`)
	w.want("review card:c1 card")
	if s := w.seen(); s != "true 0" {
		t.Fatal(s)
	}
	w.post("read", `{"keys":["card:c1"]}`)
	w.want("")
	w.post("read", `{"keys":["card:c1"],"unread":true}`)
	w.want("review card:c1 card")
	if s := w.seen(); s != "<nil> 1" {
		t.Fatal(s)
	}
	w.post("read", `{"keys":["card:c1"]}`)
	w.want("")
	w.set(func() { w.cards[0].Review = at + 60_000 })
	w.want("review card:c1 card")

	until := time.Now().Add(time.Hour).UnixMilli()
	w.post("later", fmt.Sprintf(`{"keys":["card:c1"],"until":%d}`, until))
	w.want("review card:c1 card later")
	w.set(func() { w.cards[0].Review = time.Now().Add(time.Second).UnixMilli() })
	w.want("review card:c1 card")
	w.set(func() { w.cards = nil })
	w.want("")
	routetest.Want(t, w.reg, "GET", "/api/inbox/item?key=card:c1", "", 404)
	routetest.Want(t, w.reg, "POST", "/api/inbox/card", `{"id":"c1","do":"done"}`, 400)
}

// One that has lain on its board for weeks is there, and no news.
func TestInboxOldCard(t *testing.T) {
	w := newWorkRig(t)
	w.set(func() {
		w.cards = []board.Waiting{{ID: "c1", BoardID: "b1", Title: "Old", Review: time.Now().Add(-20 * 24 * time.Hour).UnixMilli()}}
	})
	w.want("review card:c1 card")
	if s := w.seen(); s != "true 0" {
		t.Fatal(s)
	}
}

// A card is part of its chat's row, and outlives the reply that came with it.
func TestInboxCardOfAChat(t *testing.T) {
	w := newWorkRig(t)
	now := time.Now().UnixMilli()
	w.set(func() {
		w.cards = []board.Waiting{
			{ID: "c1", BoardID: "b1", Board: "Alma", Title: "Dark mode", Pane: "p1", Review: now},
			{ID: "c2", BoardID: "b1", Board: "Alma", Title: "Before it", Pane: "p1", Review: now - 60_000},
		}
	})
	w.herdr(inboxPane("p1", "working"))
	w.want("")
	w.now(inboxPane("p1", "done"))
	// It worked on two: a row is for one.
	w.until("both cards", func() bool {
		rows := w.rows()
		return strings.Contains(rows, "review herdr:p1 reply") && strings.Contains(rows, "review card:c2 card")
	})
	w.set(func() { w.cards = w.cards[:1] })
	w.want("review herdr:p1 reply")
	if w.first().Val("card") == nil {
		t.Fatal(jsonx.MarshalString(w.first()))
	}
	w.post("read", `{"keys":["herdr:p1"],"seen":true}`)
	w.want("review herdr:p1 card")
	if s := w.seen(); s != "true 0" {
		t.Fatal(s)
	}
	// Its terminal closed: the card keeps what was said of it.
	w.now("")
	w.want("review herdr:p1 card")
	w.later()
	w.b.look(context.Background())
	w.want("review card:c1 card")
	if s := w.seen(); s != "true 0" {
		t.Fatal(s)
	}
	w.post("read", `{"keys":["card:c1"]}`)
	w.want("")
	w.now(inboxPane("p1", "idle"))
	w.want("")
	// Undone, its last words are back with it.
	w.post("read", `{"keys":["herdr:p1"],"unread":true}`)
	w.want("review herdr:p1 reply")
	if s := w.seen(); s != "<nil> 1" || w.first().Val("card") == nil {
		t.Fatal(s)
	}
}

// A run that stopped for the user is answered, or left alone, once.
func TestInboxRun(t *testing.T) {
	w := newWorkRig(t)
	at := time.Now().UnixMilli()
	w.set(func() {
		w.cards = []board.Waiting{{ID: "c1", BoardID: "b1", Board: "Alma", Title: "Dark mode", Run: "The checks failed 3 times.", RunAt: at}}
	})
	w.want("decide card:c1 run x1")
	a := w.firstAsk()
	if s := jsonx.MarshalString(a); !strings.Contains(s, "The checks failed 3 times.") || !strings.Contains(s, `"kind":"resume"`) || strings.Contains(s, `"custom":true`) {
		t.Fatal(s)
	}
	if s := jsonx.MarshalString(w.first().Val("open")); s != `{"boardId":"b1","cardId":"c1"}` {
		t.Fatal(s)
	}
	id := a.Val("id").(string)
	routetest.Want(t, w.reg, "POST", "/api/inbox/answer", `{"ref":"card:c1","ask":"run:c1@5","answers":[{"selected":[1]}]}`, 409)
	w.post("dismiss", `{"ref":"card:c1","ask":"`+id+`"}`)
	w.want("")
	w.set(func() { w.cards[0].RunAt = at + 5 })
	w.want("decide card:c1 run x1")
}

func TestInboxLegion(t *testing.T) {
	w := newWorkRig(t)
	w.thread("t1", "Ship the store", "")
	at := time.Now().UnixMilli()
	w.set(func() {
		w.squads = []legion.Waiting{
			{Op: "op1", Lead: "alma:t1", From: "Bravo", Ask: legion.Ask{ID: "a1", Text: "Which token?", Options: []string{"Bearer", "Cookie"}, At: at}, Words: true},
			{Op: "op1", Lead: "alma:t1", Ask: legion.Ask{ID: "a2", Text: "The budget is used up.", Options: []string{"raise", "end"}, At: at + 1, Kind: "budget"}},
		}
	})
	w.want("decide alma:t1 legion x2")
	asks, _ := w.first().Val("asks").([]any)
	one, two := jsonx.MarshalString(asks[0]), jsonx.MarshalString(asks[1])
	if !strings.Contains(one, `"from":["Bravo"]`) || !strings.Contains(one, `"label":"Bearer"`) || strings.Contains(one, `"kind":"Bearer"`) || !strings.Contains(one, `"custom":true`) {
		t.Fatal(one)
	}
	if !strings.Contains(two, `"from":[]`) || !strings.Contains(two, `"label":"Raise the budget"`) || !strings.Contains(two, `"kind":"raise"`) || strings.Contains(two, `"custom":true`) {
		t.Fatal(two)
	}
	w.post("dismiss", `{"ref":"alma:t1","ask":"legion:op1:a2"}`)
	w.want("decide alma:t1 legion x1")
	routetest.Want(t, w.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"legion:op1:gone","answers":[{"text":"x"}]}`, 409)
}

func waitsPR(n float64, need, head string) *inbox.PR {
	return &inbox.PR{Number: n, URL: fmt.Sprint("https://github.com/a/b/pull/", n), Title: "Add dark mode", Need: need, Head: head}
}

// The pull request of a chat stays when its reply was read, until it is merged
// or the user is done with it; another commit is news.
func TestInboxPR(t *testing.T) {
	w := newWorkRig(t)
	w.set(func() { w.prs["/w1"] = waitsPR(12, "review", "aaa") })
	w.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "idle"))
	w.want("")
	if w.asked != 0 {
		t.Fatal("asked while it works")
	}
	w.now(inboxPane("p1", "done") + "," + inboxPane("p2", "idle"))
	w.want("review herdr:p1 reply")
	w.until("its pull request", func() bool { w.rows(); return w.first().Val("pr") != nil })
	if s := jsonx.MarshalString(w.first().Val("pr")); s != `{"number":12,"url":"https://github.com/a/b/pull/12","title":"Add dark mode","need":"review"}` {
		t.Fatal(s)
	}
	w.post("read", `{"keys":["herdr:p1"],"seen":true}`)
	w.want("review herdr:p1 pr")
	if s := w.seen(); s != "true 0" || w.first().Val("preview") != "#12 Add dark mode" {
		t.Fatal(s, jsonx.MarshalString(w.first()))
	}
	// Seen in its terminal: the round is over, the pull request is not.
	w.now(inboxPane("p1", "idle") + "," + inboxPane("p2", "idle"))
	w.want("review herdr:p1 pr")

	again := func(p *inbox.PR) {
		w.set(func() { w.prs["/w1"] = p })
		w.b.mu.Lock()
		w.b.prs["herdr:p1"].read = 0
		w.b.mu.Unlock()
		w.b.prAgain("herdr:p1")
	}
	again(waitsPR(12, "merge", "aaa"))
	w.until("approved is news", func() bool { w.rows(); return w.seen() == "<nil> 1" })
	w.post("read", `{"keys":["herdr:p1"]}`)
	w.want("")
	again(waitsPR(12, "fail", "bbb"))
	w.want("review herdr:p1 pr")
	again(nil)
	w.want("")
}

// An agent woken for a moment, checks that run once more and a folder that
// can't be read don't take a row out of the list.
func TestInboxWorkStays(t *testing.T) {
	w := newWorkRig(t)
	w.set(func() {
		w.prs["/w1"] = waitsPR(12, "fail", "aaa")
		w.cards = []board.Waiting{{ID: "c1", BoardID: "b1", Board: "Release", Title: "Dark mode", Pane: "p2", Review: time.Now().UnixMilli(), Reply: "Done."}}
	})
	idle := inboxPane("p1", "idle") + "," + inboxPane("p2", "idle")
	w.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	w.want("")
	w.now(idle)
	w.until("both wait", func() bool { return len(strings.Fields(w.rows())) == 6 })
	all := w.rows()
	at := w.first().Val("at")
	again := func(why string) {
		t.Helper()
		w.set(func() { w.asked = 0 })
		w.b.mu.Lock()
		w.b.prs["herdr:p1"].read = 0
		w.b.mu.Unlock()
		w.b.prAgain("herdr:p1")
		w.until(why, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.asked > 0 })
		time.Sleep(20 * time.Millisecond)
		w.want(all)
	}
	w.set(func() { w.prs["/w1"] = &inbox.PR{} })
	again("its checks run again")
	w.set(func() { w.down = true })
	again("it can't be read")
	status := func(panes string) {
		t.Helper()
		w.now(panes)
		w.b.look(context.Background())
	}
	w.set(func() { w.down, w.prs["/w1"] = false, waitsPR(12, "fail", "aaa") })
	status(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	w.want(all)
	if w.first().Val("at") != at {
		t.Fatal("moved in the list")
	}
	status(idle)
	w.want(all)

	// At work for longer, it has something else to say when it is through.
	status(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	if _, err := w.s.DB().Exec(`UPDATE attention_events SET at=at-?`, inboxShort.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	w.b.look(context.Background())
	w.want("")
}

// Two chats on one branch: the pull request is the last one's. One that waits
// for its checks is asked for again.
func TestInboxPRs(t *testing.T) {
	w := newWorkRig(t)
	w.set(func() { w.prs["/w1"] = &inbox.PR{} })
	w.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	w.want("")
	w.now(inboxPane("p1", "done") + "," + inboxPane("p2", "working"))
	w.want("review herdr:p1 reply")
	w.until("asked", func() bool {
		w.rows()
		w.b.mu.Lock()
		defer w.b.mu.Unlock()
		p := w.b.prs["herdr:p1"]
		return p != nil && p.tries == 1 && p.next > 0
	})
	if w.first().Val("pr") != nil {
		t.Fatal("its checks still run")
	}
	time.Sleep(5 * time.Millisecond)
	w.set(func() { w.prs["/w1"] = waitsPR(12, "review", "aaa") })
	w.now(inboxPane("p1", "done") + "," + inboxPane("p2", "done"))
	w.b.mu.Lock()
	w.b.prs["herdr:p1"].next = 1
	w.b.mu.Unlock()
	w.until("one of them has it", func() bool {
		return strings.Count(w.rows(), "reply") == 2 && strings.Count(jsonx.MarshalString(routetest.Obj(t, w.reg, "GET", "/api/inbox", "", 200)), `"pr":`) == 1
	})
	if it := w.first(); it.Val("key") != "herdr:p2" || it.Val("pr") == nil {
		t.Fatal(jsonx.MarshalString(it))
	}
}

// Kept unread, a round outlives a look at its terminal.
func TestInboxHerdrKept(t *testing.T) {
	w := newWorkRig(t)
	w.herdr(inboxPane("p1", "working"))
	w.now(inboxPane("p1", "done"))
	w.want("review herdr:p1 reply")
	w.post("read", `{"keys":["herdr:p1"]}`)
	w.now(inboxPane("p1", "idle"))
	w.want("")
	w.post("read", `{"keys":["herdr:p1"],"unread":true}`)
	w.want("review herdr:p1 reply")
	w.post("read", `{"keys":["herdr:p1"]}`)
	w.want("")
}
