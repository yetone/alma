package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// past is what can be read again: key and kind, "+" when it can be put back.
func (g *inboxRig) past() string {
	g.t.Helper()
	var out []string
	list, _ := routetest.Obj(g.t, g.reg, "GET", "/api/inbox", "", 200).Val("read").([]any)
	for _, v := range list {
		it, _ := jsonx.AsObject(v)
		line := fmt.Sprint(it.Val("key"), " ", it.Val("kind"))
		if it.Val("group") != "read" || it.Val("readAt") == nil || it.Val("title") == "" {
			line += " " + jsonx.MarshalString(it)
		}
		if it.Val("back") == true {
			line += " +"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func (g *inboxRig) wantPast(rows string) {
	g.t.Helper()
	got := ""
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		g.b.look(context.Background())
		if got = g.past(); got == rows {
			return
		}
	}
	g.t.Fatalf("read\n%s\nwant\n%s", got, rows)
}

// A reply that was read is there to be read again, wherever it was read, and
// goes back into the list when the user wants it there.
func TestInboxPast(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	g.want("")
	g.wantPast("")
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "done"))
	g.want("review herdr:p1 reply\nreview herdr:p2 reply")
	g.wantPast("")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:p1"}`, 200)
	g.want("review herdr:p2 reply")
	g.wantPast("herdr:p1 reply +")
	time.Sleep(5 * time.Millisecond)
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "idle")) // in its terminal
	g.want("")
	g.wantPast("herdr:p2 reply +\nherdr:p1 reply +")
	// It is not counted, nor told as something that waits.
	if o := routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200); o.Val("review") != 0.0 || o.Val("decide") != 0.0 {
		t.Fatal(jsonx.MarshalString(o))
	}

	for _, k := range []string{"p1", "p2"} {
		routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:`+k+`","unread":true}`, 200)
	}
	g.want("review herdr:p1 reply\nreview herdr:p2 reply")
	g.wantPast("")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"keys":["herdr:p1","herdr:p2"]}`, 200)
	g.want("")
	g.wantPast("herdr:p1 reply +\nherdr:p2 reply +")

	// One whose agent went on can be put back too, as long as its words are
	// known. One that is closed has nothing left to show.
	g.now(inboxPane("p1", "working") + "," + inboxPane("p2", "idle"))
	g.wantPast("herdr:p1 reply +\nherdr:p2 reply +")
	g.now(inboxPane("p1", "working"))
	g.later()
	g.wantPast("herdr:p1 reply +")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:p1","unread":true}`, 200)
	g.want("review herdr:p1 reply")
}

// Its agent is at work again and its words are not held: nothing to put back.
func TestInboxPastGoneOn(t *testing.T) {
	g := newInboxRig(t)
	g.herdr(inboxPane("p1", "working"))
	g.want("")
	g.now(inboxPane("p1", "done"))
	g.want("review herdr:p1 reply")
	g.now(inboxPane("p1", "idle"))
	g.want("")
	g.wantPast("herdr:p1 reply +")
	g.now(inboxPane("p1", "working"))
	g.wantPast("herdr:p1 reply")
	g.now(inboxPane("p1", "done")) // news: it waits again
	g.want("review herdr:p1 reply")
	g.wantPast("")
}

// What was answered is there too, and a chat that is deleted is not.
func TestInboxPastAnswered(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.want("")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	got := g.ask(ctx, "t1")
	g.want("decide alma:t1 question x1")
	id := g.firstAsk().Val("id").(string)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+id+`","answers":[{"selected":[1]}]}`, 200)
	<-got
	g.want("")
	g.wantPast("alma:t1 question +")
	mustExec(t, g.db, `DELETE FROM chat_threads WHERE id = 't1'`)
	g.event(`{"type":"thread_deleted","data":{"id":"t1"}}`)
	g.wantPast("")
}

// The first look of an inbox that kept none yet has what was read lately.
func TestInboxPastBegins(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.thread("t2", "Old", "")
	g.thread("t3", "Hot", "")
	ctx, now := context.Background(), time.Now()
	for _, e := range []inbox.Event{
		{Key: "alma:t1", State: "finished", At: now.Add(-3 * time.Hour).UnixMilli(), Preview: "Booked."},
		{Key: "alma:t2", State: "finished", At: now.Add(-9 * 24 * time.Hour).UnixMilli(), Preview: "Long ago."},
		{Key: "alma:t3", State: "finished", At: now.Add(-time.Hour).UnixMilli(), Preview: "New."},
	} {
		if err := g.b.store.SetEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"alma:t1", "alma:t2"} {
		_ = g.b.store.SetMark(ctx, k, func(m *inbox.Mark) {
			m.Read = now.Add(-2 * time.Hour).UnixMilli()
			if k == "alma:t2" {
				m.Read = now.Add(-8 * 24 * time.Hour).UnixMilli()
			}
		})
	}
	_ = g.b.store.SetMeta(ctx, inboxPastBegan, "")
	g.want("review alma:t3 reply")
	g.wantPast("alma:t1 reply +")
	// They go after a week.
	if err := g.b.store.SetPast(ctx, inbox.Past{Key: "alma:t1", Kind: "reply", At: 1, Left: now.Add(-inboxGone - time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	g.wantPast("")
	if p, _ := g.b.store.Pasts(ctx); len(p) != 0 {
		t.Fatal(p)
	}
}

// A card that was accepted can still be read; one whose agent took it up again
// was not dealt with.
func TestInboxPastCard(t *testing.T) {
	w := newWorkRig(t)
	card := board.Waiting{ID: "c1", BoardID: "b1", Board: "Alma", Title: "Dark mode", Body: "Add it", Reply: "Added.", Review: time.Now().Add(-time.Hour).UnixMilli()}
	w.b.pastCard = func(id string) *board.Waiting {
		if id != "c1" {
			return nil
		}
		return &card
	}
	w.set(func() { w.cards = []board.Waiting{card} })
	w.want("review card:c1 card")
	w.post("read", `{"key":"card:c1"}`)
	w.want("")
	w.wantPast("card:c1 card +")
	w.set(func() { w.cards = nil }) // accepted
	w.wantPast("card:c1 card")
	if o := routetest.Obj(t, w.reg, "GET", "/api/inbox/item?key=card:c1", "", 200); o.Val("says") != "Added." {
		t.Fatal(jsonx.MarshalString(o))
	}
}
