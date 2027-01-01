package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type proseRig struct {
	*inboxRig
	mu     sync.Mutex
	answer string
	none   bool // no tool model
	fail   error
	reads  []string
}

const proseTwo = "```json\n" + `{"waits":true,"questions":[{"question":"Where should the cache live?","options":["In SQLite","In memory"],"multi":false}]}` + "\n```"

func newProseRig(t *testing.T) *proseRig {
	g := &proseRig{inboxRig: newInboxRig(t), answer: proseTwo}
	g.b.writeProse = func(_ context.Context, prompt string) (string, bool, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.reads = append(g.reads, prompt)
		return g.answer, !g.none, g.fail
	}
	return g
}

func (g *proseRig) set(f func()) {
	g.mu.Lock()
	f()
	g.mu.Unlock()
}

func (g *proseRig) read() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.reads)
}

// ends is a chat whose reply just came: you said this, it says that.
func (g *proseRig) ends(id, you, says string) {
	g.t.Helper()
	g.thread(id, "Chat "+id, `{"activePath":["`+id+`u","`+id+`a"],"_activePathRebuilt":true}`)
	g.says(id, id+"u", "user", you, 2*time.Minute)
	g.says(id, id+"a", "assistant", says, time.Minute)
	if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "alma:" + id, State: "finished",
		At: time.Now().Add(-time.Minute).UnixMilli(), MessageID: id + "a", Preview: says}); err != nil {
		g.t.Fatal(err)
	}
}

const proseSays = "Both work.\n\nShould the cache live in SQLite or in memory? I'd take SQLite."

func TestInboxProse(t *testing.T) {
	g := newProseRig(t)
	g.ends("t1", "Add a cache", proseSays)
	g.ends("t2", "Fix the build", "The build is green again.")
	g.want("decide alma:t1 question x1\nreview alma:t2 reply")
	if g.read() != 1 || !strings.Contains(g.reads[0], "Add a cache") || !strings.Contains(g.reads[0], "I'd take SQLite.") {
		t.Fatal(g.reads)
	}
	ask := jsonx.MarshalString(g.firstAsk())
	for _, s := range []string{"Where should the cache live?", `"label":"In SQLite"`, `"label":"In memory"`, `"custom":true`} {
		if !strings.Contains(ask, s) {
			t.Fatal(ask)
		}
	}
	// It is written down: another start doesn't ask the model again.
	g.b.mu.Lock()
	g.b.prose = map[string]*inboxProse{}
	g.b.mu.Unlock()
	g.want("decide alma:t1 question x1\nreview alma:t2 reply")
	if g.read() != 1 {
		t.Fatal(g.read())
	}

	// Nor does a look that began before the answer was written down.
	known, err := g.b.store.Proses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	x := &inboxProse{at: known["alma:t1"].At}
	g.b.readReply(inboxReply{key: "alma:t1", at: x.at}, x)
	if g.read() != 1 {
		t.Fatal(g.reads)
	}

	id, _ := g.firstAsk().Val("id").(string)
	body := `{"ref":"alma:t1","ask":"` + id + `","answers":[{"selected":[1],"text":"Keep it small."}]}`
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", body, 200)
	if c := g.called(); !strings.Contains(c, `POST /api/threads/t1/send {"text":"In SQLite\n\nKeep it small."}`) || !strings.Contains(c, "POST /api/threads/t1/read") {
		t.Fatal(c)
	}
	g.want("review alma:t2 reply")
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", body, 409)
	if strings.Count(g.called(), "/send") != 1 {
		t.Fatal(g.called())
	}
}

func TestInboxProseLeaves(t *testing.T) {
	g := newProseRig(t)
	g.ends("t1", "Add a cache", proseSays)
	g.want("decide alma:t1 question x1")
	id, _ := g.firstAsk().Val("id").(string)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/dismiss", `{"ref":"alma:t1","ask":"`+id+`"}`, 200)
	g.want("")
	if strings.Contains(g.called(), "/send") {
		t.Fatal(g.called())
	}

	// Read in the chat itself.
	g.ends("t2", "Add a cache", proseSays)
	g.want("decide alma:t2 question x1")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"alma:t2"}`, 200)
	g.want("")

	// The chat went on: the next reply asks nothing, and the old question
	// can't be answered any more.
	g.ends("t3", "Add a cache", proseSays)
	g.want("decide alma:t3 question x1")
	id, _ = g.firstAsk().Val("id").(string)
	if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "alma:t3", State: "working", At: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	g.want("")
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t3","ask":"`+id+`","answers":[{"selected":[1]}]}`, 409)
	g.says("t3", "t3b", "assistant", "Done, it lives in SQLite.", 0)
	mustExec(t, g.db, `UPDATE chat_threads SET metadata = '{"activePath":["t3u","t3a","t3b"],"_activePathRebuilt":true}' WHERE id = 't3'`)
	if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "alma:t3", State: "finished", At: time.Now().UnixMilli(), MessageID: "t3b", Preview: "Done"}); err != nil {
		t.Fatal(err)
	}
	g.want("review alma:t3 reply")
}

// A reply that can't be read for its question is still something to read.
func TestInboxProseStaysAReply(t *testing.T) {
	g := newProseRig(t)
	calls := func(n int) {
		t.Helper()
		g.until("the model", func() bool { return g.read() == n })
		g.until("the answer", func() bool {
			g.b.mu.Lock()
			defer g.b.mu.Unlock()
			for _, x := range g.b.prose {
				if x.busy {
					return false
				}
			}
			return true
		})
		g.want("review alma:t1 reply")
		if g.read() != n {
			t.Fatal(g.read(), n)
		}
	}
	due := func() {
		g.b.mu.Lock()
		for _, x := range g.b.prose {
			x.next = 0
		}
		g.b.mu.Unlock()
	}
	g.none = true
	g.ends("t1", "Add a cache", proseSays)
	g.want("review alma:t1 reply")
	calls(1)
	g.set(func() { g.none, g.fail = false, errors.New("down") })
	calls(1)
	for i := range len(proseWaits) + 1 {
		due()
		g.want("review alma:t1 reply")
		calls(2 + i)
	}
	// It gave up on this one.
	due()
	g.set(func() { g.fail = nil })
	calls(2 + len(proseWaits))

	// An answer that asks nothing is final.
	g.set(func() { g.answer = `{"waits": false}` })
	g.b.mu.Lock()
	g.b.prose = map[string]*inboxProse{}
	g.b.mu.Unlock()
	g.want("review alma:t1 reply")
	calls(3 + len(proseWaits))
	g.b.mu.Lock()
	g.b.prose = map[string]*inboxProse{}
	g.b.mu.Unlock()
	calls(3 + len(proseWaits))
}

func TestInboxProseOff(t *testing.T) {
	g := newProseRig(t)
	g.b.proseOn = func() bool { return false }
	g.ends("t1", "Add a cache", proseSays)
	g.want("review alma:t1 reply")
	if g.read() != 0 {
		t.Fatal(g.read())
	}
}

func TestInboxProseSendFails(t *testing.T) {
	g := newProseRig(t)
	g.ends("t1", "Add a cache", proseSays)
	g.want("decide alma:t1 question x1")
	id, _ := g.firstAsk().Val("id").(string)
	broken := func(why string) {
		g.inboxRig.mu.Lock()
		g.down = why
		g.inboxRig.mu.Unlock()
	}
	broken("No model is set.")
	body := `{"ref":"alma:t1","ask":"` + id + `","answers":[{"selected":[2]}]}`
	if got := jsonx.MarshalString(routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", body, 502)); !strings.Contains(got, "No model is set.") {
		t.Fatal(got)
	}
	g.want("decide alma:t1 question x1")
	broken("")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", body, 200)
	g.want("")
}

func TestInboxProseHerdr(t *testing.T) {
	g := newProseRig(t)
	g.b.said = func(_ context.Context, pane string) (string, string, error) {
		return "Add a cache", proseSays, nil
	}
	g.reg.Handle("POST", "/api/herdr/task", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		g.inboxRig.mu.Lock()
		g.calls = append(g.calls, "task "+string(body))
		n := len(g.calls)
		g.inboxRig.mu.Unlock()
		if n == 1 {
			httpx.JSON(w, r, 200, leadAskObj(t, `{"error":{"code":"busy","message":"p1 is working"}}`))
			return nil
		}
		httpx.JSON(w, r, 200, leadAskObj(t, `{"result":{"pane":"hc:mini/t1"}}`))
		return nil
	})
	const pane = "hc:mini/t1"
	g.herdr(inboxPane(pane, "working"))
	g.want("")
	g.now(inboxPane(pane, "done"))
	g.want("decide herdr:" + pane + " question x1")
	id, _ := g.firstAsk().Val("id").(string)
	body := `{"ref":"herdr:` + pane + `","ask":"` + id + `","answers":[{"text":"On disk"}]}`
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", body, 409)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", body, 200)
	if c := g.called(); !strings.Contains(c, `task {"text":"On disk","pane":"`+pane+`"}`) {
		t.Fatal(c)
	}
	g.want("")
}

// The phone was told of the reply; that it asks something is no news.
func TestInboxPhonesProse(t *testing.T) {
	g := newPhonesRig(t)
	at := time.Now().UnixMilli()
	g.now()
	g.says("0")
	g.push("reply", "alma:a")
	g.now(reads("alma:a", at))
	g.says("")
	g.now(asks("alma:a", proseAskID("alma:a", at), at))
	g.says("1")
	g.now()
	g.says("0 alma:a")
}

func TestMayAsk(t *testing.T) {
	for _, s := range []string{
		"Should I push it?", "要不要一起提交？", "两种都行，你来定。", "Let me know which one you prefer.", "どちらにしますか。",
		"어느 쪽으로 할까요", "Which one? I'd take **A**.", "请确认后我再部署。", "Ready to merge — your call.", "Which file? (a or b)",
	} {
		if !mayAsk(s) {
			t.Errorf("not seen: %s", s)
		}
	}
	for _, s := range []string{
		"", "The build is green.", "改好了，测试全过。", "```\nwhat?\n```\nDone.", "> why?\n\nFixed: the cache was stale.",
		"See https://a.b/c?d=e for more.", "Is it slow? It was." + strings.Repeat(" The numbers follow.", 60), "修正しました。",
	} {
		if mayAsk(s) {
			t.Errorf("seen: %s", s)
		}
	}
}

func TestParseProse(t *testing.T) {
	long := strings.Repeat("x", 300)
	for raw, want := range map[string]string{
		`{"waits":false}`:  `true `,
		`no`:               `false `,
		`{"waits":true}`:   `false `,
		`{"questions":[]}`: `false `,
		`Sure: {"waits":true,"questions":[{"question":"**Push** it?","options":["Yes, push it.","yes, push it.","","` + long + `","No"]}]}`: `true [{"question":"Push it?","options":["Yes, push it","No"],"multi":false}]`,
		`{"waits":true,"questions":[{"question":"Name?","options":["Any"],"multi":true},{"question":""},7]}`:                                `true [{"question":"Name?","options":[],"multi":false}]`,
	} {
		got, ok := parseProse(raw)
		s := "false "
		if ok {
			s = "true "
		}
		if s += got; s != want {
			t.Errorf("%s\ngot  %s\nwant %s", raw, s, want)
		}
	}
}

func TestProseReply(t *testing.T) {
	r := inboxReply{"herdr:hc:a@b/t1", 123}
	if got, ok := proseReply(proseAskID(r.key, r.at)); !ok || got != r {
		t.Fatal(got, ok)
	}
	for _, s := range []string{"q1", "prose:", "prose:alma:t1", "prose:alma:t1@x"} {
		if _, ok := proseReply(s); ok {
			t.Error(s)
		}
	}
}
