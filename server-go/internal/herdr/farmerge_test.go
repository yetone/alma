package herdr

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (d *farDesk) request(uri string, head ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, uri, nil)
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	return r
}

// settled waits for what is being read.
func (m *farMerges) settled(t *testing.T) {
	t.Helper()
	for range 500 {
		m.mu.Lock()
		busy := false
		for _, k := range m.kept {
			busy = busy || k.done != nil
		}
		m.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still reading")
}

// The others' chats are in a list by chat with this computer's own, a third
// computer's left to it, and another Alma is told of this one's alone.
func TestFarAddsOthers(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	d.box.says(200, `{"prs":{"hc:t1":{"number":7},"hc:den/t3":{"number":8},"w1:p1":{"number":9}}}`)
	out := jobj(t, `{"hc:t1":{"number":1}}`)
	rt.farAddKeyed(d.request("/api/herdr/prs"), out, "/api/herdr/prs", "prs", farPRsGood)
	if js(out) != `{"hc:t1":{"number":1},"hc:box/t1":{"number":7}}` {
		t.Fatal(js(out))
	}
	if asked := d.box.was(); len(asked) != 1 || asked[0].uri != "/api/herdr/prs" || asked[0].header.Get(farAsker) != "1" {
		t.Fatalf("%+v", asked)
	}
	out = jobj(t, `{}`)
	if rt.farAddKeyed(d.request("/api/herdr/prs", farAsker, "1"), out, "/api/herdr/prs", "prs", farPRsGood); js(out) != `{}` || len(d.box.was()) != 0 {
		t.Fatal("told another Alma of the others:", js(out))
	}
	// An answer without the list, or one that is no list, adds nothing.
	for _, says := range []string{`{}`, `{"landed":null}`, `{"landed":[1]}`, `<html>`} {
		d.box.says(200, says)
		d.box.set(func() { d.box.at = d.box.at.Add(farLandedGood) })
		out = jobj(t, `{"hc:t1":1}`)
		rt.farAddKeyed(d.request("/api/herdr/landed"), out, "/api/herdr/landed", "landed", farLandedGood)
		rt.farMerges().settled(t)
		rt.farAddKeyed(d.request("/api/herdr/landed"), out, "/api/herdr/landed", "landed", farLandedGood)
		if js(out) != `{"hc:t1":1}` {
			t.Fatal(says, js(out))
		}
	}
}

// What a computer said is given again at once while it is good, and after,
// while it is asked anew: a slow one or one that is gone holds nobody up and
// its chats keep what was known of them.
func TestFarPartsKept(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	d.box.says(200, `{"ongoing":{"hc:t1":{"goal":1}}}`)
	read := func() string {
		out := jsonx.NewObject()
		rt.farAddKeyed(d.request("/api/herdr/ongoing"), out, "/api/herdr/ongoing", "ongoing", farOngoingGood)
		return js(out)
	}
	if first := read(); first != `{"hc:box/t1":{"goal":1}}` {
		t.Fatal(first)
	}
	read()
	if n := len(d.box.was()); n != 1 {
		t.Fatal("asked", n, "times")
	}
	hold := make(chan struct{})
	d.box.set(func() {
		d.box.at = d.box.at.Add(farOngoingGood)
		d.box.answer = func(w http.ResponseWriter, _ *http.Request) {
			<-hold
			_, _ = io.WriteString(w, `{"ongoing":{}}`)
		}
	})
	if kept := read(); kept != `{"hc:box/t1":{"goal":1}}` {
		t.Fatal("held up, or forgot:", kept)
	}
	close(hold)
	rt.farMerges().settled(t)
	if now := read(); now != `{}` {
		t.Fatal(now)
	}
	d.box.says(200, `{"ongoing":{"hc:t1":{"goal":2}}}`)
	d.box.set(func() { d.box.at = d.box.at.Add(farOngoingGood) })
	read()
	rt.farMerges().settled(t)
	d.box.set(func() { d.box.at = d.box.at.Add(farOngoingGood); d.box.down = true })
	read()
	rt.farMerges().settled(t)
	if kept := read(); kept != `{"hc:box/t1":{"goal":2}}` {
		t.Fatal("one failed read forgot them:", kept)
	}
}

// The archive lists the others' chats under this computer's workspace of the
// same folder there, and counts them when the list isn't open.
func TestFarArchives(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	m := rt.farMerges()
	var counted atomic.Int32
	m.counted = func() { counted.Add(1) }
	d.box.says(200, `{"chats":[
		{"id":"1-a","title":"A","folder":"/there/app","workspace":"x","workspace_id":"hc:sp1"},
		{"id":"past:claude:s-1","title":"B","folder":"/gone","workspace":"notes"},
		{"id":"2-c","title":"C","folder":"/here/app","workspace":"none"},
		{"id":"hc:den/3-d","title":"D","machine":"den"}]}`)
	got := js(rt.farArchives(d.request("/api/herdr/archive")))
	want := `[{"id":"hc:box/1-a","title":"A","folder":"/there/app","workspace":"x","workspace_id":"hc:box/w1","machine":"box"},` +
		`{"id":"hc:box/past:claude:s-1","title":"B","folder":"/gone","workspace":"notes","workspace_id":"hc:box/w2","machine":"box"},` +
		`{"id":"hc:box/2-c","title":"C","folder":"/here/app","workspace":"none","workspace_id":null,"machine":"box"}]`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if again := js(rt.farArchives(d.request("/api/herdr/archive"))); again != want {
		t.Fatal("the kept answer was written to:", again)
	}
	if m.archived() != 3 || counted.Load() != 1 {
		t.Fatal(m.archived(), counted.Load())
	}
	// Nobody has it open for an hour: they are still there to be counted.
	d.box.set(func() { d.box.at = d.box.at.Add(time.Hour) })
	m.parts(t.Context(), "/api/herdr/prs", farPRsGood, farPartFirst, true)
	if m.archived() != 3 {
		t.Fatal("not counted after a while:", m.archived())
	}
	// One went back to work: the list is read anew at once.
	d.box.says(200, `{"chats":[{"id":"1-a"}]}`)
	m.again()
	m.settled(t)
	if m.archived() != 1 || counted.Load() != 2 {
		t.Fatal(m.archived(), counted.Load())
	}
}

// What is in the others' archives is counted with the list never opened: the
// row that opens it is there only when there is something in it.
func TestFarArchiveCounted(t *testing.T) {
	d := newFarDesk(t)
	m := d.s.Runtime.farMerges()
	var told []int
	var mu sync.Mutex
	m.counted = func() { mu.Lock(); told = append(told, m.archived()); mu.Unlock() }
	names := []string{"box"}
	m.names = func() ([]string, bool) { mu.Lock(); defer mu.Unlock(); return names, true }
	step := func(why string, after time.Duration, asked, count int, heard ...int) {
		t.Helper()
		d.box.set(func() { d.box.at = d.box.at.Add(after) })
		m.see()
		m.settled(t)
		mu.Lock()
		defer mu.Unlock()
		if was := d.box.was(); len(was) != asked || m.archived() != count || !slices.Equal(told, heard) {
			t.Errorf("%s: asked %+v, %d counted, told %v", why, was, m.archived(), told)
		}
		told = nil
	}
	d.box.says(500, `{"error":"starting"}`)
	step("it can't say yet", 0, 1, 0)
	step("a moment later", farNamesGood, 0, 0)
	d.box.says(200, `{"chats":[{"id":"1-a"},{"id":"2-b"},{"id":"hc:den/3","machine":"den"}]}`)
	step("a minute later", farCountAgain, 1, 2, 2)
	step("it is known", farCountAgain, 0, 2)
	d.box.says(200, `{"chats":[{"id":"1-a"}]}`)
	step("after a good while", farCountGood, 1, 1, 1)
	d.box.says(200, `{"chats":[]}`)
	m.again("den")
	step("another one's changed", 0, 0, 1)
	m.again("box")
	step("its own changed", 0, 1, 0, 0)
	d.box.says(200, `{"chats":[{"id":"1-a"}]}`)
	m.again("box")
	step("and again", 0, 1, 1, 1)
	// The list has those of the computers that are connected.
	mu.Lock()
	names = nil
	mu.Unlock()
	step("gone", farNamesGood, 0, 0, 0)
	mu.Lock()
	names = []string{"box"}
	mu.Unlock()
	step("back", farNamesGood, 0, 1, 1)
	// It is how the rows of a computer are followed that says so (farstate.go).
	d.box.says(200, `{"chats":[]}`)
	d.s.Runtime.farStates().archived("box")
	step("its rows said so", 0, 1, 0, 0)
}

// A client that joins hears of them.
func TestFarArchiveCountedOnJoin(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	m := rt.farMerges()
	heard := make(chan int, 9)
	m.counted = func() { heard <- m.archived() }
	d.box.says(200, `{"chats":[{"id":"1-a"}]}`)
	rt.Migration = NewMigration(MigrationOptions{})
	rt.o.Getenv = func(string) string { return "" }
	leave := rt.JoinEvents(EventsOptions{Archived: func() int { return 0 }, Send: func([]byte) bool { return true }})
	defer leave()
	select {
	case n := <-heard:
		if n != 1 {
			t.Error(n)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody looked")
	}
}

// A chat deleted or reopened over there from here is off this list at once:
// what is asked for next is read after it, also when a read was under way.
func TestFarArchiveTakenOut(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	var mu sync.Mutex
	there := []string{"1-a", "2-b", "3-c", "4-d"}
	var reading, hold chan struct{} // of one slow read
	d.box.set(func() {
		d.box.answer = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			mu.Lock()
			if r.Method != http.MethodGet {
				there = there[1:]
				mu.Unlock()
				_, _ = io.WriteString(w, `{"ok":true}`)
				return
			}
			said, wait := `{"chats":[{"id":"`+strings.Join(there, `"},{"id":"`)+`"}]}`, hold
			if wait != nil {
				close(reading)
				hold = nil
			}
			mu.Unlock()
			if wait != nil {
				<-wait
			}
			_, _ = io.WriteString(w, said)
		}
	})
	list := func() string {
		var ids []string
		for _, c := range objsIn(rt.farArchives(d.request("/api/herdr/archive"))) {
			ids = append(ids, strings.TrimPrefix(strOf(c.Val("id")), "hc:box/"))
		}
		return strings.Join(ids, " ")
	}
	if all := list(); all != "1-a 2-b 3-c 4-d" {
		t.Fatal(all)
	}
	if w := d.do(http.MethodDelete, "/api/herdr/archive/hc:box%2F1-a", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if left := list(); left != "2-b 3-c 4-d" {
		t.Fatal("deleted, and still listed:", left)
	}
	if w := d.do(http.MethodPost, "/api/herdr/archive/reopen", `{"id":"hc:box/2-b"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if left := list(); left != "3-c 4-d" {
		t.Fatal("reopened, and still listed:", left)
	}

	mu.Lock()
	reading, hold = make(chan struct{}), make(chan struct{})
	slow := hold
	mu.Unlock()
	d.box.set(func() { d.box.at = d.box.at.Add(farArchiveGood) })
	first, next := make(chan string, 1), make(chan string, 1)
	go func() { first <- list() }()
	<-reading
	if w := d.do(http.MethodDelete, "/api/herdr/archive/hc:box%2F3-c", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	go func() { next <- list() }()
	time.Sleep(50 * time.Millisecond)
	close(slow)
	if left := <-next; left != "4-d" {
		t.Fatal("given the list from before:", left)
	}
	<-first
}

// A search goes to each computer that has some of the chats asked about, and
// says it isn't whole when one of them didn't answer.
func TestFarArchiveSearch(t *testing.T) {
	d := newFarDesk(t)
	rt := d.s.Runtime
	d.box.says(200, `{"hits":[{"id":"1-a","snippet":"hc:t1 x","apart":true},{"snippet":"no id"}],"cut":false}`)
	hits, cut := rt.farArchiveSearch(t.Context(), "x", []any{"9-z", "hc:box/1-a", "hc:box/past:claude:s-1", 7.0}, true)
	if js(hits) != `[{"id":"hc:box/1-a","snippet":"hc:t1 x","apart":true}]` || cut {
		t.Fatal(js(hits), cut)
	}
	if asked := d.box.was(); len(asked) != 1 || asked[0].method != http.MethodPost || asked[0].body != `{"q":"x","ids":["1-a","past:claude:s-1"]}` {
		t.Fatalf("%+v", asked)
	}
	if hits, cut = rt.farArchiveSearch(t.Context(), "x", []any{"9-z"}, true); len(hits) != 0 || cut || len(d.box.was()) != 0 {
		t.Fatal("asked about none of its own", js(hits), cut)
	}
	if _, _ = rt.farArchiveSearch(t.Context(), "x", nil, false); d.box.was()[0].body != `{"q":"x"}` {
		t.Fatal("all of them weren't asked for")
	}
	d.box.set(func() { d.box.down = true })
	if hits, cut = rt.farArchiveSearch(t.Context(), "x", nil, false); len(hits) != 0 || !cut {
		t.Fatal(js(hits), cut)
	}
}

func TestFarHits(t *testing.T) {
	d := newFarDesk(t)
	d.box.says(200, `{"hits":[{"pane":"hc:t1","snippet":"s","secret":1},{"pane":"hc:t2","snippet":"s … t","apart":true},{"pane":"hc:den/t1","snippet":"n"},{"snippet":"none"}]}`)
	if got := js(d.s.Runtime.farHits(d.request("/api/herdr/search?q=a+b"), "a b&c")); got != `[{"pane":"hc:box/t1","snippet":"s"},{"pane":"hc:box/t2","snippet":"s … t","apart":true}]` {
		t.Fatal(got)
	}
	if asked := d.box.was(); len(asked) != 1 || !strings.HasSuffix(asked[0].uri, "?q=a+b%26c") {
		t.Fatalf("%+v", asked)
	}
}
