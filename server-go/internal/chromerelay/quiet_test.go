package chromerelay

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const aChrome = "Mozilla/5.0 (Macintosh) Chrome/148.0.0.0 Safari/537.36"

func all(x *toolExt) []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.reqs...)
}

// An agent's turn that ends lets its tabs go: the extension hears of it
// once, and only for an agent that worked in the browser.
func TestDoneTellsTheExtensionOnce(t *testing.T) {
	f := newFixture(t, Config{})
	e := connected(t, f)
	e.hello("2.1.2", aChrome)
	waitFor(t, "the version", func() bool { return strings.Contains(f.about(), "2.1.2") })
	x := &toolExt{}
	go x.serve(e, func(string, *jsonx.Object) string { return "{}" })

	f.hub.Done("chat-1") // used no browser
	if _, err := f.hub.For("chat-1").Request("agent.call", jsonx.NewObject()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.hub.Request("tabs.list", jsonx.NewObject()); err != nil { // a person's: no session
		t.Fatal(err)
	}
	f.hub.Done("chat-2")
	f.hub.Done("chat-1")
	f.hub.Done("chat-1")
	waitFor(t, "session.done", func() bool { return strings.Contains(strings.Join(all(x), "\n"), "session.done") })
	time.Sleep(50 * time.Millisecond)
	if got := strings.Join(all(x), "\n"); strings.Count(got, "session.done") != 1 || !strings.Contains(got, `session.done {"session":"chat-1"}`) {
		t.Fatalf("calls:\n%s", got)
	}
}

// One from before 2.1.2 knows no session.done.
func TestDoneIsNotForAnOlderExtension(t *testing.T) {
	f := newFixture(t, Config{})
	e := connected(t, f)
	e.hello("2.1.1", aChrome)
	waitFor(t, "the version", func() bool { return strings.Contains(f.about(), "2.1.1") })
	x := &toolExt{}
	go x.serve(e, func(string, *jsonx.Object) string { return "{}" })
	if _, err := f.hub.For("chat-1").Request("agent.call", jsonx.NewObject()); err != nil {
		t.Fatal(err)
	}
	f.hub.Done("chat-1")
	time.Sleep(50 * time.Millisecond)
	if got := strings.Join(all(x), "\n"); strings.Contains(got, "session.done") {
		t.Fatalf("calls:\n%s", got)
	}
}

// A page's window over the app the user is in: that app comes back, once for
// windows that open together.
func TestFrontIsGivenBack(t *testing.T) {
	var times atomic.Int32
	let := make(chan struct{})
	f := newFixture(t, Config{GiveBackFront: func() error { times.Add(1); <-let; return nil }})
	e := connected(t, f)
	e.hello("2.1.2", aChrome)
	e.send(`{"type":"front"}`)
	e.send(`{"type":"front"}`)
	waitFor(t, "the front", func() bool { return times.Load() == 1 })
	time.Sleep(30 * time.Millisecond)
	if n := times.Load(); n != 1 {
		t.Fatalf("given back %d times at once", n)
	}
	close(let)
	waitFor(t, "the first to end", func() bool { f.hub.mu.Lock(); defer f.hub.mu.Unlock(); return !f.hub.givingBack })
	e.send(`{"type":"front"}`)
	waitFor(t, "the front again", func() bool { return times.Load() == 2 })
}
