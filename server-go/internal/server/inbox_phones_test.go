package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mobilepush"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type phonesRig struct {
	*inboxPhones
	t     *testing.T
	sent  []string
	refs  []mobilepush.Gone
	open  bool
	desk  bool
	waits time.Duration // 0: no timer
	due   func()
	list  []inbox.Item
}

func newPhonesRig(t *testing.T) *phonesRig {
	g := &phonesRig{t: t, open: true}
	g.inboxPhones = &inboxPhones{said: -1, told: map[string]int64{}, atDesk: func() bool { return g.desk },
		send: func(_ context.Context, count int, far string, gone []mobilepush.Gone) bool {
			if !g.open {
				return false
			}
			var refs []string
			if far != "" {
				refs = append(refs, "far", far)
			}
			for _, x := range gone {
				refs = append(refs, x.Ref)
			}
			g.sent, g.refs = append(g.sent, strings.TrimSpace(fmt.Sprint(count, " ", strings.Join(refs, " ")))), gone
			return true
		},
		after: func(d time.Duration, f func()) *time.Timer {
			g.waits, g.due = d, f
			return time.NewTimer(time.Hour)
		}}
	return g
}

func (g *phonesRig) now(items ...inbox.Item) { g.see(false, items...) }

func (g *phonesRig) see(blind bool, items ...inbox.Item) {
	g.changed(g.list, items, blind, "c1")
	g.list = items
}

// says runs what is due; want is what the phones were told, "" for nothing.
func (g *phonesRig) says(want string) {
	g.t.Helper()
	g.sent = nil
	if f := g.due; f != nil {
		g.waits, g.due = 0, nil
		f()
	}
	if got := strings.Join(g.sent, " | "); got != want {
		g.t.Fatalf("got %q, want %q", got, want)
	}
}

func (g *phonesRig) push(kind, ref string) {
	o := jsonx.NewObject()
	o.Set("kind", kind)
	if pane, ok := strings.CutPrefix(ref, "herdr:"); ok {
		o.Set("paneId", pane)
	} else {
		o.Set("threadId", strings.TrimPrefix(ref, "alma:"))
	}
	p, n, f := jsonx.NewObject(), jsonx.NewObject(), jsonx.NewObject()
	p.Set("alma", o)
	n.Set("payload", p)
	f.Set("notifications", []any{n})
	g.pushed(f)
}

func asks(ref, id string, at int64) inbox.Item {
	return inbox.Item{Key: ref, Group: inbox.Decide, At: at, Asks: []inbox.Ask{{ID: id, Ref: ref, At: at}}}
}

func reads(ref string, at int64) inbox.Item { return inbox.Item{Key: ref, Group: inbox.Review, At: at} }

func TestInboxPhones(t *testing.T) {
	g := newPhonesRig(t)
	at := time.Now().UnixMilli()
	g.now()
	g.says("0")
	g.says("") // nothing new

	// One asks, the phone is told; answered on the computer, it leaves.
	g.now(asks("alma:a", "q1", at))
	g.push("question", "alma:a")
	g.says("1")
	g.now()
	g.says("0 alma:a")

	// What no phone was told of only moves the number.
	g.now(asks("alma:b", "q1", at), reads("alma:c", at))
	g.says("1 alma:a")
	g.now(asks("alma:b", "q1", at))
	g.says("")

	// Several at once are one push, and a read reply moves no number.
	g.push("question", "alma:b")
	g.push("agent", "herdr:w1:p1")
	g.now(asks("alma:b", "q1", at), reads("herdr:w1:p1", at))
	g.now(asks("alma:b", "q1", at))
	g.now()
	g.says("0 alma:a herdr:w1:p1 alma:b")

	// Put off is out of the way too.
	g.push("agent", "herdr:w1:p2")
	g.now(asks("herdr:w1:p2", "s", at))
	g.says("1 alma:a herdr:w1:p1 alma:b")
	off := asks("herdr:w1:p2", "s", at)
	off.Later = at + 1e6
	g.now(off)
	g.says("0 alma:a herdr:w1:p1 alma:b herdr:w1:p2")
}

// Which of them live on another computer goes along: that one tells of them
// too, and a phone paired with both has them once.
func TestInboxPhonesFar(t *testing.T) {
	g := newPhonesRig(t)
	at := time.Now().UnixMilli()
	on := func(ref, mesh string) inbox.Item {
		it := asks(ref, "q1", at)
		it.Mesh = mesh
		return it
	}
	g.now()
	g.says("0")
	g.now(asks("alma:a", "q1", at), on("herdr:w1:p1", "c1|t1"), on("herdr:hc:x/t2", "c2|t2"), on("herdr:hc:x/t3", "c2|t3"))
	g.says("4 far c2:2")

	// As many as before, and one of them on another computer now.
	g.now(asks("alma:a", "q1", at), on("herdr:w1:p1", "c1|t1"), on("herdr:hc:x/t2", "c2|t2"), on("herdr:hc:y/t3", "c3|t3"))
	g.says("4 far c2:1 c3:1")

	// One read, one put off: neither waits.
	off, read := on("herdr:hc:x/t2", "c2|t2"), reads("herdr:hc:y/t3", at)
	off.Later, read.Mesh = at+1e6, "c3|t3"
	g.now(asks("alma:a", "q1", at), off, read)
	g.says("1")
}

// A new ask in the same chat: what was said of the old one goes, what is said
// of the new one stays.
func TestInboxPhonesAsksAgain(t *testing.T) {
	g := newPhonesRig(t)
	at := time.Now().UnixMilli()
	g.push("question", "alma:a")
	g.now(asks("alma:a", "q1", at-60_000))
	g.says("1")
	g.now(asks("alma:a", "q2", at))
	g.says("1 alma:a")
	if got := g.refs[0].At; got != at-inboxSkew.Milliseconds() {
		t.Fatalf("until %d, want %d", got-at, -inboxSkew.Milliseconds())
	}
	// One of two answered: the other still waits under the same notification.
	two := asks("alma:a", "q2", at)
	two.Asks = append(two.Asks, inbox.Ask{ID: "q3", Ref: "alma:a", At: at})
	g.now(two)
	g.now(asks("alma:a", "q3", at))
	g.says("")
	// Its thread's ask is in the lead's row, and has its own notification.
	g.push("question", "alma:kid")
	lead := asks("alma:a", "q3", at)
	lead.Asks = append(lead.Asks, inbox.Ask{ID: "k", Ref: "alma:kid", At: at})
	g.now(lead)
	g.now(asks("alma:a", "q3", at))
	g.says("1 alma:a alma:kid")
}

func TestInboxPhonesHolds(t *testing.T) {
	g := newPhonesRig(t)
	at := time.Now().UnixMilli()
	// No phone, no relay: it is said with the next change.
	g.open = false
	g.now(asks("alma:a", "q", at))
	g.says("")
	g.open = true
	g.now(asks("alma:a", "q", at), reads("alma:b", at))
	g.says("1")

	// At the computer a number that grows can wait; one that shrinks can't.
	g.desk = true
	g.now(asks("alma:a", "q", at), asks("alma:b", "q", at))
	g.says("")
	if g.waits != inboxPhonesDesk {
		t.Fatalf("waits %v", g.waits)
	}
	g.desk = false
	g.says("2")
	g.desk = true
	g.now(asks("alma:b", "q", at))
	g.says("1 alma:a") // asked before this start: the phone may have been told

	// herdr out of sight: its rows are not answered.
	g.push("agent", "herdr:w1:p1")
	g.now(asks("alma:b", "q", at), reads("herdr:w1:p1", at))
	g.see(true, asks("alma:b", "q", at))
	g.says("")

	// Said a day ago is not repeated.
	g.gone[0].At -= inboxPhonesKeep.Milliseconds() + 1
	g.push("question", "alma:b")
	g.now()
	g.says("0 alma:b")
}

// Through the inbox itself: a question that a phone was told of is answered.
func TestInboxPhonesOfTheInbox(t *testing.T) {
	g := newInboxRig(t)
	p := newPhonesRig(t)
	p.inboxPhones.after = func(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) }
	g.b.phones = p.inboxPhones
	g.thread("t1", "Plan the store", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.ask(ctx, "t1")
	g.want("decide alma:t1 question x1")
	p.push("question", "alma:t1")
	p.say()
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+g.firstAsk().Val("id").(string)+`","answers":[{"selected":[2]}]}`, 200)
	g.until("answered", func() bool { return g.rows() == "" })
	p.say()
	if got := strings.Join(p.sent, " | "); got != "1 | 0 alma:t1" {
		t.Fatalf("got %q", got)
	}
}
