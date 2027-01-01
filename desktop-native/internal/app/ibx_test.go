package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// ibxRig is the whole window over a server that keeps an inbox.
type ibxRig struct {
	t    *testing.T
	a    *App
	tt   *ui.Tester
	post chan func()

	mu     sync.Mutex
	rev    float64
	items  []api.InboxItem
	all    []api.InboxItem // as they came, for an undo
	past   []api.InboxItem // what was read
	says   map[string]api.InboxDetail
	calls  []string // "answer herdr:w1:p2 [{[2] }]"
	refuse int      // the status the next write fails with
	none   bool     // a server from before the inbox
	core   string   // its herdr's name for the computer
}

func ibxAgo(d time.Duration) float64 { return float64(time.Now().Add(-d).UnixMilli()) }

func ibxAskOf(id, ref string, ask *api.LeadAsk, from ...string) api.InboxAsk {
	if ask != nil {
		ask.ID = id
	}
	return api.InboxAsk{ID: id, Ref: ref, From: from, Ask: ask}
}

func ibxQuestionAsk(q string, opts ...string) *api.LeadAsk {
	one := api.LeadAskQuestion{Question: q, Custom: true}
	for _, o := range opts {
		label, about, _ := strings.Cut(o, "|")
		one.Options = append(one.Options, api.LeadAskOption{Label: label, Description: about})
	}
	return &api.LeadAsk{Source: "question", Questions: []api.LeadAskQuestion{one}}
}

func ibxFixture() ([]api.InboxItem, map[string]api.InboxDetail) {
	items := []api.InboxItem{
		{Key: "alma:lead", Group: "decide", Source: "alma", Kind: "approval", Title: "Ship 1.2", Project: "alma", Lead: true, At: ibxAgo(26 * time.Minute),
			Preview: "Run git push origin main",
			Asks: []api.InboxAsk{ibxAskOf("a1", "alma:kid", &api.LeadAsk{Source: "approval", Title: "Run a command", Detail: "Push the release commit.",
				Code: "git push origin main", Questions: []api.LeadAskQuestion{{Options: []api.LeadAskOption{
					{Label: "Allow once", Kind: "allow_once"}, {Label: "Allow in this chat", Kind: "allow_always"}, {Label: "Deny", Kind: "deny"}}}}},
				"Ship 1.2", "Release notes")},
			Open: api.InboxOpen{ThreadID: "lead"}},
		{Key: "herdr:w1:p2", Group: "decide", Source: "herdr", Kind: "screen", Title: "Move the settings store", Project: "alma", Agent: "claude", At: ibxAgo(9 * time.Minute),
			Preview: "Which store should the settings live in?",
			Asks: []api.InboxAsk{ibxAskOf("a2", "herdr:w1:p2", ibxQuestionAsk("Which store should the settings live in?",
				"SQLite|One more table, moves with the backup", "A JSON file|Easy to read and edit by hand", "Both|JSON for the user, SQLite for the app"))},
			Open: api.InboxOpen{Pane: "w1:p2", Tab: "w1:t2", Workspace: "w1"}},
		{Key: "alma:old", Group: "decide", Source: "alma", Kind: "expired", Title: "Plan the trip to Kyoto", At: ibxAgo(time.Minute),
			Preview: "Which days work for you?",
			Asks: []api.InboxAsk{func() api.InboxAsk {
				k := ibxAskOf("a3", "alma:old", ibxQuestionAsk("Which days work for you?", "April 3–7", "April 10–14"))
				k.Expired = true
				return k
			}()},
			Open: api.InboxOpen{ThreadID: "old"}},
		{Key: "alma:t1", Group: "review", Source: "alma", Kind: "reply", Title: "Hello", At: ibxAgo(3 * time.Minute), Preview: "The suite is green, 412 tests.", Open: api.InboxOpen{ThreadID: "t1"}},
		{Key: "herdr:w1:p3", Group: "review", Source: "herdr", Kind: "reply", Title: "Fix the flaky login test", Project: "alma", Agent: "codex", At: ibxAgo(40 * time.Minute),
			Preview: "Fixed: the test waited for a toast that had moved.", Open: api.InboxOpen{Pane: "w1:p3", Tab: "w1:t3", Workspace: "w1"}},
		{Key: "alma:fail", Group: "review", Source: "alma", Kind: "failed", Title: "Weekly digest", At: ibxAgo(5 * time.Hour), Open: api.InboxOpen{ThreadID: "fail"}},
		{Key: "alma:ages", Group: "review", Source: "alma", Kind: "reply", Title: "Compare the three hosts", At: ibxAgo(9 * 24 * time.Hour), Preview: "The second one is the cheapest.", Open: api.InboxOpen{ThreadID: "ages"}},
		{Key: "alma:later", Group: "review", Source: "alma", Kind: "reply", Title: "Read the survey", At: ibxAgo(6 * time.Hour), Later: float64(time.Now().Add(20 * time.Hour).UnixMilli()), Preview: "Here is the summary.", Open: api.InboxOpen{ThreadID: "later"}},
	}
	says := map[string]api.InboxDetail{}
	for _, it := range items {
		says[ibxDetKey(it.Key, "")] = api.InboxDetail{Key: it.Key, You: "Asked in " + it.Title, Says: "Said in " + it.Title}
	}
	says["alma:lead|alma:kid"] = api.InboxDetail{Key: "alma:lead", Ref: "alma:kid", You: "Write the notes for 1.2 and push them.",
		Says: "The notes are written and committed. Pushing needs your permission."}
	says["herdr:w1:p2|"] = api.InboxDetail{Key: "herdr:w1:p2", You: "The settings are read from three places. Pick one and move them.",
		Says: "I read the three places the settings come from:\n\n- `prefs.json` holds the window and the theme\n- the `settings` table holds the providers\n- the keychain holds the tokens\n\nThe tokens stay in the keychain. The rest can move to **one** store, and that choice is yours: it decides what a backup holds."}
	says["herdr:w1:p3|"] = api.InboxDetail{Key: "herdr:w1:p3", You: "The login test fails one run in ten. Find out why.",
		Says: "The test waited for a toast that had moved to the top of the window. It now waits for the signed-in name.\n\n40 runs, no failure.",
		PR:   &api.LeadPR{Number: 214, Title: "Wait for the signed-in name in the login test", State: "OPEN", Checks: "success", URL: "https://example.com/pull/214"}}
	return items, says
}

// ibxPlain are rows as a day of agents leaves them: long names, a turn that
// ended without a word, a scheduled task's chat.
func ibxPlain() ([]api.InboxItem, map[string]api.InboxDetail) {
	items := []api.InboxItem{
		{Key: "herdr:w1:p9", Group: "review", Source: "herdr", Kind: "reply", Title: "Implement cross-platform ichor UI framework", Project: "ichor", Agent: "agy", At: ibxAgo(time.Minute),
			Open: api.InboxOpen{Pane: "w1:p9", Tab: "w1:t9", Workspace: "w1"}},
		{Key: "alma:cron", Group: "review", Source: "alma", Kind: "reply", Title: "⏰ Cron: 每日总结", At: ibxAgo(50 * time.Hour), Preview: "今天的打工日记居然是空白的！", Open: api.InboxOpen{ThreadID: "cron"}},
	}
	return items, map[string]api.InboxDetail{
		"herdr:w1:p9|": {Key: "herdr:w1:p9"},
		"alma:cron|":   {Key: "alma:cron", You: "Sum the day up.", Says: "今天的打工日记居然是空白的！"},
	}
}

func newIbxRig(t *testing.T) *ibxRig { return newIbxRigOf(t, nil) }

func newIbxRigOf(t *testing.T, fix func() ([]api.InboxItem, map[string]api.InboxDetail)) *ibxRig {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	g := &ibxRig{t: t, post: make(chan func(), 1024), rev: 1}
	g.items, g.says = ibxFixture()
	if fix != nil {
		g.items, g.says = fix()
	}
	g.all = g.items
	srv := httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(srv.Close)
	a, _ := liveApp()
	t.Cleanup(a.Close)
	a.post = func(fn func()) { g.post <- fn }
	a.client, a.connected = api.NewClient(srv.URL), true
	a.settingsTree = map[string]any{}
	now := time.Now().UTC()
	for i, title := range []string{"Weekly digest", "Compare the three hosts", "Read the survey"} {
		a.threads = append(a.threads, api.Thread{ID: []string{"fail", "ages", "later"}[i], Title: title, UpdatedAt: now.Add(-time.Duration(i+1) * time.Hour).Format(time.RFC3339)})
	}
	// The window starts on a chat that is not in the inbox: one that is and is
	// on show is read at once (TestInboxReadsTheChatOnShow).
	a.threads = append(a.threads, api.Thread{ID: "here", Title: "Something else", UpdatedAt: now.Format(time.RFC3339)})
	a.state("here").data = &api.ThreadWithMessages{Thread: a.threads[len(a.threads)-1]}
	a.current = "here"
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	g.a = a
	g.tt = ui.NewTester(a.View, 1200, 800)
	a.ibxConnected()
	g.until("the inbox", func() bool { return a.ibx.data != nil || a.ibx.off != nil })
	return g
}

func (g *ibxRig) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	what, ok := strings.CutPrefix(r.URL.Path, "/api/inbox")
	if !ok || g.none {
		http.Error(w, `{"error":"no such route"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if what == "/item" {
		d, ok := g.says[ibxDetKey(r.URL.Query().Get("key"), r.URL.Query().Get("ref"))]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "gone"})
			return
		}
		_ = json.NewEncoder(w).Encode(d)
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Ref, Ask string
			Answers  []api.LeadAnswer
			Keys     []string
			Until    float64
			Unread   bool
			Seen     bool
			ID, Do   string
			Text     string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		call := strings.TrimPrefix(what, "/") + " " + in.Ref + strings.Join(in.Keys, ",")
		if in.Answers != nil {
			call += " " + fmt.Sprint(in.Answers)
		}
		if in.Unread {
			call += " unread"
		}
		if in.Seen {
			call += " seen"
		}
		if what == "/card" {
			call = strings.TrimSpace("card " + in.ID + " " + in.Do + " " + in.Text)
		}
		g.calls = append(g.calls, call)
		if g.refuse != 0 {
			w.WriteHeader(g.refuse)
			g.refuse = 0
			g.write(w, "changed")
			return
		}
		g.rev++
		items := slices.Clone(g.items)
		switch what {
		case "/answer", "/dismiss":
			for i := range items {
				items[i].Asks = slices.DeleteFunc(slices.Clone(items[i].Asks), func(k api.InboxAsk) bool { return k.Ref == in.Ref && k.ID == in.Ask })
			}
			items = slices.DeleteFunc(items, func(it api.InboxItem) bool { return it.Group == "decide" && len(it.Asks) == 0 })
		case "/later":
			for i := range items {
				if slices.Contains(in.Keys, items[i].Key) {
					items[i].Later = in.Until
				}
			}
		case "/read":
			if in.Unread {
				g.past = slices.DeleteFunc(slices.Clone(g.past), func(it api.InboxItem) bool { return slices.Contains(in.Keys, it.Key) })
				items = slices.DeleteFunc(items, func(it api.InboxItem) bool { return slices.Contains(in.Keys, it.Key) })
				for _, it := range g.all {
					if slices.Contains(in.Keys, it.Key) {
						items = append(items, it)
					}
				}
			} else if in.Seen {
				for i := range items {
					if slices.Contains(in.Keys, items[i].Key) {
						items[i].Seen = true
					}
				}
			} else {
				for _, it := range items {
					if slices.Contains(in.Keys, it.Key) {
						g.past = append([]api.InboxItem{ibxWasRead(it, 0)}, g.past...)
					}
				}
				items = slices.DeleteFunc(items, func(it api.InboxItem) bool { return slices.Contains(in.Keys, it.Key) })
			}
		case "/card":
			items = slices.DeleteFunc(items, func(it api.InboxItem) bool { return it.Card != nil && it.Card.ID == in.ID })
		}
		g.items = items
	}
	g.write(w, "")
}

func (g *ibxRig) write(w http.ResponseWriter, err string) {
	_ = json.NewEncoder(w).Encode(api.Inbox{Rev: g.rev, Items: g.items, Read: g.past, Core: g.core, Error: err})
}

// drop takes a row out as another device would.
func (g *ibxRig) drop(key string) {
	g.mu.Lock()
	g.rev++
	for _, it := range g.items {
		if it.Key == key {
			g.past = append([]api.InboxItem{ibxWasRead(it, 0)}, g.past...)
		}
	}
	g.items = slices.DeleteFunc(slices.Clone(g.items), func(it api.InboxItem) bool { return it.Key == key })
	rev := g.rev
	g.mu.Unlock()
	g.a.handleEvent(ev("inbox_changed", map[string]any{"rev": rev}))
	g.until(key+" to go", func() bool { return g.a.ibxItem(key) == nil })
}

func (g *ibxRig) sent() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.calls)
}

// until runs what the app posts until ok.
func (g *ibxRig) until(what string, ok func() bool) {
	g.t.Helper()
	end := time.After(5 * time.Second)
	for !ok() {
		select {
		case fn := <-g.post:
			fn()
		case <-time.After(5 * time.Millisecond):
		case <-end:
			g.t.Fatalf("waited for %s; open %q, calls %v, on show %v", what, g.a.ibx.sel, g.sent(), g.tt.Texts())
		}
	}
}

func (g *ibxRig) settle() {
	g.t.Helper()
	for range 4 {
		for {
			select {
			case fn := <-g.post:
				fn()
				continue
			default:
			}
			break
		}
		g.tt.Advance(200 * time.Millisecond)
		g.tt.Frame()
	}
}

// open shows the inbox, with the open row's words there.
func (g *ibxRig) open() {
	g.t.Helper()
	g.a.navigate(ibxRoute)
	g.settle()
	g.read()
}

func (g *ibxRig) read() {
	g.t.Helper()
	g.tt.Frame()
	g.until("the open row's words", func() bool {
		k, ref := g.a.ibxAsk(), ""
		if it := g.a.ibxItem(g.a.ibx.sel); k != nil && it != nil && k.Ref != it.Raw() {
			ref = k.Ref
		}
		d := g.a.ibx.det[ibxDetKey(g.a.ibx.sel, ref)]
		return d != nil && !d.busy
	})
	g.settle()
}

func (g *ibxRig) key(k ui.Key) { g.t.Helper(); g.tt.Key(0, k); g.settle() }

func (g *ibxRig) sel(want string) {
	g.t.Helper()
	if g.a.ibx.sel != want {
		g.t.Fatalf("open row %q, want %q; calls %v", g.a.ibx.sel, want, g.sent())
	}
}

func (g *ibxRig) said(want ...string) {
	g.t.Helper()
	if got := g.sent(); !reflect.DeepEqual(got, want) && len(got)+len(want) > 0 {
		g.t.Fatalf("sent %q, want %q", got, want)
	}
}

// The tab counts what waits for a decision; what is only there to read is a
// dot, and what was put off or is old is neither.
func TestInboxBadge(t *testing.T) {
	g := newIbxRig(t)
	if n := g.a.ibxBadge(); n != 3 {
		t.Fatalf("badge %d, want the 3 that wait", n)
	}
	for _, k := range []string{"alma:lead", "herdr:w1:p2", "alma:old"} {
		g.drop(k)
	}
	if n := g.a.ibxBadge(); n != hdsBadgeDot {
		t.Fatalf("badge %d with only replies, want the dot", n)
	}
	for _, k := range []string{"alma:t1", "herdr:w1:p3", "alma:fail"} {
		g.drop(k)
	}
	if n := g.a.ibxBadge(); n != 0 {
		t.Fatalf("badge %d with an old reply and one put off, want none", n)
	}
}

// A digit picks and nothing goes; ↩ sends it, and the next row takes the
// place of the one answered.
func TestInboxAnswerByKeys(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.sel("alma:lead")
	g.key(ui.KeyDown)
	g.sel("herdr:w1:p2")
	g.read()
	if !g.tt.HasText("Which store should the settings live in?") || !g.tt.HasText("A JSON file") {
		t.Fatalf("the ask is not on show: %v", g.tt.Texts())
	}
	g.key(ui.KeyEnter)
	g.said() // nothing picked
	g.key(ui.Key2)
	g.said()
	g.key(ui.KeyEnter)
	g.until("the answer", func() bool { return g.a.ibx.sel == "alma:old" })
	g.said("answer herdr:w1:p2 [{[2] }]")
	g.settle()
	if !g.tt.HasText("Which days work for you?") {
		t.Fatalf("the next ask is not on show: %v", g.tt.Texts())
	}
	if !g.tt.HasText("That turn is over. Your answer goes out as a new message.") {
		t.Fatal("an answer to a turn that is over goes out with no word about it")
	}
}

// An approval runs nothing by itself either: 1 picks Allow once, ↩ sends.
func TestInboxApproval(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	if g.tt.HasText("Don't answer") {
		t.Fatal("an approval has Deny; Don't answer leaves the turn hanging")
	}
	for _, w := range []string{"git push origin main", "Ship 1.2 › Release notes", "Allow once"} {
		if !g.tt.HasText(w) {
			t.Fatalf("%q is not on show: %v", w, g.tt.Texts())
		}
	}
	g.key(ui.Key3)
	g.key(ui.KeyEnter)
	g.until("the answer", func() bool { return g.a.ibx.sel == "herdr:w1:p2" })
	g.said("answer alma:kid [{[3] }]")
}

// A question that changed meanwhile is not answered: the row stays, and the
// answer picked with it.
func TestInboxAnswerRefused(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.Key1)
	g.mu.Lock()
	g.refuse = http.StatusConflict
	g.mu.Unlock()
	g.key(ui.KeyEnter)
	g.until("the refusal", func() bool { return len(g.sent()) == 1 && g.a.ibxDraft(g.a.ibxAsk()).busy == 0 })
	g.settle()
	g.sel("alma:lead")
	if !g.tt.HasText(i18n.T("lead.askChanged", "The question has changed. Nothing was sent.")) {
		t.Fatalf("no word about it: %v", g.tt.Texts())
	}
}

// Don't answer takes the question out without one.
func TestInboxDismiss(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.KeyDown)
	g.read()
	if err := g.tt.Click("Don't answer"); err != nil {
		t.Fatal(err)
	}
	g.until("the row to go", func() bool { return g.a.ibx.sel == "alma:old" })
	g.said("dismiss herdr:w1:p2")
}

// E is done with a reply, ⌘Z brings it back where it was. What waits for an
// answer is not done by looking at it.
func TestInboxDoneAndUndo(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.KeyE)
	g.said()
	g.sel("alma:lead")
	g.a.ibxPick("alma:t1")
	g.read()
	g.key(ui.KeyE)
	g.sel("herdr:w1:p3")
	g.until("the read", func() bool { return len(g.sent()) == 1 })
	g.said("read alma:t1")
	g.settle()
	if !g.tt.HasText("“Hello” read") {
		t.Fatalf("no way back on show: %v", g.tt.Texts())
	}
	g.tt.Key(ui.Cmd, ui.KeyZ)
	g.until("the undo", func() bool { return g.a.ibxItem("alma:t1") != nil && g.a.ibx.want == "alma:t1" })
	g.settle()
	g.sel("alma:t1")
	g.said("read alma:t1", "read alma:t1 unread")
}

// Going on from a reply that was looked at reads it; a glance does not, nor
// one kept unread.
func TestInboxReadsWhatWasSeen(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.a.ibxPick("alma:t1")
	g.read()
	g.a.ibx.shownAt = time.Now()
	g.key(ui.KeyDown)
	g.sel("herdr:w1:p3")
	g.said()
	g.read()
	g.a.ibx.shownAt = time.Now().Add(-2 * time.Second)
	g.key(ui.KeyU) // stays unread, and the next one opens
	g.sel("alma:fail")
	g.said()
	g.key(ui.KeyUp)
	g.sel("herdr:w1:p3")
	g.a.ibx.shownAt = time.Now().Add(-2 * time.Second)
	g.key(ui.KeyUp)
	g.said()
	g.sel("alma:t1")
	g.a.ibx.shownAt = time.Now().Add(-2 * time.Second)
	g.a.navigate("here") // off the page counts too
	g.until("the read", func() bool { return len(g.sent()) == 1 })
	g.said("read alma:t1")
}

// The first row opens by itself as the page comes up: leaving the page again
// is not having read it.
func TestInboxPassingThroughReadsNothing(t *testing.T) {
	g := newIbxRig(t)
	for _, k := range []string{"alma:lead", "herdr:w1:p2", "alma:old"} {
		g.drop(k)
	}
	g.open()
	g.sel("alma:t1")
	g.a.ibx.shownAt = time.Now().Add(-time.Minute)
	g.a.navigate("here")
	g.settle()
	g.said()
}

// H and a digit put a row off; it waits under Later.
func TestInboxLater(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.KeyH)
	if !g.a.ibx.later {
		t.Fatal("H opens no times")
	}
	g.key(ui.Key1)
	g.until("Later", func() bool { return len(g.sent()) == 1 && len(g.a.ibx.gone) == 0 })
	g.said("later alma:lead")
	g.sel("herdr:w1:p2")
	if n := g.a.ibxBadge(); n != 2 {
		t.Fatalf("badge %d, want 2 without the one put off", n)
	}
}

// A row answered somewhere else stays open and says so; ↩ goes on.
func TestInboxGoneElsewhere(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.Key1)
	g.drop("alma:lead")
	g.settle()
	g.sel("alma:lead")
	if !g.tt.HasText("No longer in the inbox") || g.tt.HasText("Allow once") {
		t.Fatalf("the ask can still be answered: %v", g.tt.Texts())
	}
	g.key(ui.KeyEnter)
	g.said()
	g.sel("herdr:w1:p2")
}

// Digits typed into the box for the user's own words are words.
func TestInboxOwnWords(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.key(ui.KeyDown)
	g.read()
	g.key(ui.Key4) // the box after the three options
	if !g.a.ibx.typing {
		t.Fatal("4 does not go to the box")
	}
	g.tt.Type("2 stores")
	g.settle()
	g.sel("herdr:w1:p2")
	st := g.a.ibxDraft(g.a.ibxAsk())
	if st.texts[0] != "2 stores" || st.picks[0][2] {
		t.Fatalf("typed %q, picked %v", st.texts[0], st.picks[0])
	}
	g.key(ui.KeyEscape)
	if g.a.ibx.typing || g.a.cvRoute() != ibxRoute {
		t.Fatal("Esc leaves the box, not the page")
	}
	g.key(ui.KeyEnter)
	g.until("the answer", func() bool { return len(g.sent()) == 1 })
	g.said("answer herdr:w1:p2 [{[] 2 stores}]")
}

// The list's parts fold as the sidebar's groups do (sidebar_fold.go), and an
// opened row in a shut one is in sight at once.
func TestInboxPartsFold(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	f := foldFrames{t, g.tt}
	click := func(name string) {
		t.Helper()
		r, ok := g.tt.Find(name)
		if !ok {
			t.Fatalf("no %q: %v", name, g.tt.Texts())
		}
		g.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	}
	name := func(sec int) string { return ibxSecName(sec) }
	const rows = 3*(ibxRowH+ibxRowGap) + ibxSecGap
	click(name(ibxSecReview))
	ys := f.watch(name(ibxSecOlder), time.Second)
	f.smooth("shut", ys, -rows)
	f.alike("shut", ys, false)
	if g.tt.HasText("Weekly digest") || g.a.ibx.folds.moving() {
		t.Errorf("the part is not shut: %v", g.tt.Texts())
	}
	click(name(ibxSecReview))
	ys = f.watch(name(ibxSecOlder), time.Second)
	f.smooth("open", ys, rows)
	f.alike("open", ys, true)

	click(name(ibxSecReview))
	g.tt.Advance(50 * time.Millisecond)
	g.a.ibxReveal("alma:fail")
	g.tt.Advance(20 * time.Millisecond)
	if r, ok := g.tt.Find("Weekly digest"); !ok || r.H < 10 || g.a.ibx.folds.moving() {
		t.Errorf("the row looked for is at %v, %v", r, ok)
	}
}

// Mark all read takes the part it is on, and one undo brings it all back.
func TestInboxReadAll(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.a.ibxReadAll(ibxSecReview)
	g.until("the read", func() bool { return len(g.sent()) == 1 && len(g.a.ibx.gone) == 0 })
	g.settle()
	g.said("read alma:t1,herdr:w1:p3,alma:fail")
	if !g.tt.HasText("3 read") {
		t.Fatalf("no way back on show: %v", g.tt.Texts())
	}
	if g.a.ibxItem("alma:ages") == nil {
		t.Fatal("the old ones, out of sight, were read too")
	}
	g.sel("alma:lead")
}

// Clicking an unread message opens its chat, or the inbox when that is set:
// the row, in whichever part it is. What is not in the inbox opens itself.
func TestInboxOpensUnread(t *testing.T) {
	g := newIbxRig(t)
	if g.a.ibxOpenUnread("", "alma:ages") {
		t.Fatal("opens the inbox without being set to")
	}
	g.a.settingsTree = map[string]any{"general": map[string]any{"unreadOpens": "inbox"}}
	if g.a.ibxOpenUnread("", "alma:nowhere") || g.a.cvRoute() == ibxRoute {
		t.Fatal("opens the inbox for a chat that is not in it")
	}
	if !g.a.ibxOpenUnread("", "alma:ages") {
		t.Fatal("does not open the inbox")
	}
	g.settle()
	g.sel("alma:ages")
	if !g.tt.HasText("Compare the three hosts") {
		t.Fatalf("the row is out of sight: %v", g.tt.Texts())
	}
	if !g.a.ibxOpenUnread("", "alma:kid") { // a thread of the lead's
		t.Fatal("does not find an ask of a lead's thread")
	}
	g.sel("alma:lead")
}

// Hidden in Features to show, or on a server without an inbox, there is no
// tab and no page.
func TestInboxOff(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	if !g.tt.HasText("Inbox") {
		t.Fatalf("no tab: %v", g.tt.Texts())
	}
	g.a.settingsTree = map[string]any{"general": map[string]any{"hiddenFeatures": []any{"inbox"}}}
	g.settle()
	if g.a.cvRoute() == ibxRoute || g.tt.HasText("Inbox") {
		t.Fatalf("still there: %q %v", g.a.cvRoute(), g.tt.Texts())
	}
	g.a.settingsTree = map[string]any{}
	g.mu.Lock()
	g.none = true
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("the 404", func() bool { return g.a.ibx.off != nil })
	if g.a.ibxOn() {
		t.Fatal("a server without an inbox shows one")
	}
}

// All computers' rows are out of sight in the inbox: ⌘1–9 opens none of them.
func TestInboxOverAllComputers(t *testing.T) {
	r, _, tt, frames := rcAllWindow(t, 280)
	r.rcSetAll(true)
	frames(40)
	if !tt.HasText("Notes on the garden") {
		t.Fatalf("no list of every computer: %q", tt.Texts())
	}
	r.navigate(ibxRoute)
	frames(40)
	if tt.HasText("Notes on the garden") {
		t.Fatalf("the chats show in the inbox: %q", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.Key3)
	frames(20)
	if r.cvRoute() != ibxRoute || r.rcFront() != r {
		t.Fatalf("⌘3 left the inbox for %q", r.cvRoute())
	}
	r.navigate("t2")
	frames(40)
	if !tt.HasText("Notes on the garden") || r.current != "t2" {
		t.Fatalf("after the inbox: %q, %q", r.current, tt.Texts())
	}
}

// A reply that ends in the chat on show never becomes a row to read.
func TestInboxReadsTheChatOnShow(t *testing.T) {
	g := newIbxRig(t)
	g.a.w8().focused, g.a.current = true, "t1"
	g.a.ibxTake(g.a.client, &api.Inbox{Rev: 9, Items: g.a.ibx.data.Items})
	g.until("the read", func() bool { return len(g.sent()) == 1 })
	g.said("read alma:t1")
}

// The chat on show marked unread by hand stays in the inbox, whatever the
// server says next, until the user opens a chat again.
func TestInboxKeepsTheChatMarkedUnread(t *testing.T) {
	g := newIbxRig(t)
	held := ux36Held
	t.Cleanup(func() { ux36Held = held })
	g.a.w8().focused, g.a.current, ux36Held = true, "t1", "t1"
	g.a.ibxTake(g.a.client, &api.Inbox{Rev: 9, Items: g.a.ibx.data.Items})
	g.settle()
	if got := g.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
}

// ALMA_E2E_SHOTS keeps the whole window: the list with an ask, a reply, the
// narrow window, and the empty page.
// A turn that ended without a word opened to an empty page (the user: 「这个
// 还是白屏，为啥？」): it says so, and one still being read shows it is.
func TestInboxPageIsNeverBlank(t *testing.T) {
	g := newIbxRig(t)
	g.mu.Lock()
	g.items, g.says = ibxPlain()
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("the plain rows", func() bool { return len(g.a.ibx.data.Items) == 2 })
	g.open()
	g.read()
	if g.a.ibx.sel != "herdr:w1:p9" {
		t.Fatalf("%q is open", g.a.ibx.sel)
	}
	if !g.tt.HasText("It finished without saying anything.") {
		t.Errorf("nothing on the page of a turn without words; texts %q", g.tt.Texts())
	}
	if !g.tt.HasText("Herdr · Antigravity · ichor · 1m") || g.tt.HasText("Replied") {
		t.Errorf("the row does not say where it is from; texts %q", g.tt.Texts())
	}
	d := g.a.ibx.det["herdr:w1:p9|"]
	d.d.You = "Go on."
	g.settle()
	if !g.tt.HasText("Go on.") || !g.tt.HasText("It finished without saying anything.") {
		t.Errorf("an ask with no answer: texts %q", g.tt.Texts())
	}
	d.d, d.busy = nil, true // still being read
	before := g.tt.Image()
	for range 40 {
		g.tt.Advance(16e6)
		g.tt.Frame()
	}
	if after := g.tt.Image(); bytes.Equal(before.Pix, after.Pix) {
		t.Error("nothing turns while the chat is read")
	}
	d.busy = false
	// The clock is a scheduled task's mark; its name stands alone.
	if !g.tt.HasText("每日总结") || g.tt.HasText("⏰ Cron: 每日总结") {
		t.Errorf("a scheduled task's title: texts %q", g.tt.Texts())
	}
}

func TestInboxListIsNeverBlank(t *testing.T) {
	g := newIbxRig(t)
	g.mu.Lock()
	g.items = []api.InboxItem{}
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("no rows", func() bool { return len(g.a.ibx.data.Items) == 0 })
	g.a.navigate(ibxRoute)
	g.settle()
	for _, says := range []string{"Congrats, you're all done", "Time for a cup of tea"} {
		if side := g.tt.FindAll(says); len(side) != 1 || side[0].X+side[0].W > g.a.sb.width {
			t.Errorf("the sidebar does not say %q; texts %q", says, g.tt.Texts())
		}
	}
	if page := g.tt.FindAll("Nothing waits for you"); len(page) == 0 || page[0].X < g.a.sb.width {
		t.Errorf("the page does not say that nothing waits; texts %q", g.tt.Texts())
	}

	g.a.ibx.data, g.a.ibx.err, g.a.ibx.getting = nil, "The server did not answer.", false
	g.a.redrawAll()
	g.settle()
	if !g.tt.HasText("Couldn't load") || g.tt.HasText("Congrats, you're all done") {
		t.Errorf("the sidebar is blank when the inbox can't be read; texts %q", g.tt.Texts())
	}

	g.mu.Lock()
	g.items, g.says = ibxPlain()
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("the plain rows", func() bool { return g.a.ibx.data != nil && len(g.a.ibx.data.Items) == 2 })
	g.settle()
	if g.tt.HasText("Congrats, you're all done") || !g.tt.HasText("每日总结") {
		t.Errorf("rows came and the list still says it is empty; texts %q", g.tt.Texts())
	}
}

// An empty inbox is good news in every language, whole in the narrowest
// sidebar. ALMA_E2E_SHOTS keeps the window, light and dark.
func TestInboxEmptyCongratulates(t *testing.T) {
	g := newIbxRig(t)
	t.Cleanup(func() { i18n.SetLanguage("en") })
	g.mu.Lock()
	g.items = []api.InboxItem{}
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("no rows", func() bool { return len(g.a.ibx.data.Items) == 0 })
	g.a.navigate(ibxRoute)
	g.tt.SetScale(2)
	wide := g.a.sb.width
	for _, lang := range []string{"en", "zh", "zh-TW", "ja", "ko", "ru", "tr", "vi"} {
		i18n.SetLanguage(lang)
		none, tea := i18n.T("inbox.none", ""), i18n.T("inbox.tea", "")
		for _, w := range []float32{sbMinW(), wide} {
			g.a.sb.width = w
			g.a.redrawAll()
			g.settle()
			for _, says := range []string{none, tea} {
				at := g.tt.FindAll(says)
				if says == "" || len(at) != 1 || at[0].X < sidebarMargin || at[0].X+at[0].W > sidebarMargin+w {
					t.Errorf("%s at %.0f: %q is at %v", lang, w, says, at)
				}
			}
		}
		for _, dark := range []bool{false, true} {
			g.tt.SetDark(dark)
			g.settle()
			botIMShot(t, g.tt, fmt.Sprintf("inbox-empty-%s-dark=%v.png", lang, dark))
		}
	}
}

// A long list looked at near its end, that is short the next moment, is drawn
// from its first row: a place past the end draws nothing.
func TestInboxListThatGetsShort(t *testing.T) {
	g := newIbxRig(t)
	plain, says := ibxPlain()
	many := slices.Clone(plain)
	for i := range 120 {
		it := plain[0]
		it.Key, it.Title = fmt.Sprintf("herdr:w2:p%d", i), fmt.Sprintf("Number %d", i)
		it.At = ibxAgo(time.Hour)
		many = append(many, it)
	}
	put := func(items []api.InboxItem) {
		g.mu.Lock()
		g.items, g.says = items, says
		g.rev++
		g.mu.Unlock()
		g.a.ibxFetch()
		g.until("the rows", func() bool { return g.a.ibx.data != nil && len(g.a.ibx.data.Items) == len(items) })
		g.settle()
	}
	put(many)
	g.a.navigate(ibxRoute)
	g.settle()
	for range 40 {
		g.tt.Wheel(g.a.sb.width/2, 400, 0, 400)
		g.tt.Frame()
	}
	g.settle()
	if !g.tt.HasText("Number 119") {
		t.Fatalf("not at the end: %q", g.tt.Texts())
	}
	put(plain)
	if !g.tt.HasText("每日总结") {
		t.Errorf("the list is blank: %q", g.tt.Texts())
	}
}

func TestInboxShots(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		for _, dark := range []bool{false, true} {
			i18n.SetLanguage(lang)
			t.Cleanup(func() { i18n.SetLanguage("en") })
			g := newIbxRig(t)
			g.says["alma:old|"] = api.InboxDetail{Key: "alma:old", You: "Plan four days in Kyoto in April. Trains from Tokyo, one day in Nara, nothing that needs a car.",
				Says: strings.Repeat("Two weeks fit your calendar. The first has the late cherry trees and full trains; the second is quieter and a fifth cheaper.\n\n- the ryokan has a room in both\n- Nara is a day trip in either\n\n", 5)}
			g.tt.SetScale(2)
			g.tt.SetDark(dark)
			name := func(s string) string {
				mode := "light"
				if dark {
					mode = "dark"
				}
				return "inbox-" + s + "-" + lang + "-" + mode + ".png"
			}
			g.settle()
			botIMShot(t, g.tt, name("tab"))
			g.open()
			botIMShot(t, g.tt, name("approval"))
			g.key(ui.KeyDown)
			g.read()
			g.key(ui.Key1)
			botIMShot(t, g.tt, name("question"))
			g.key(ui.Key4)
			g.tt.Type("SQLite, and leave the JSON file for a year")
			g.settle()
			botIMShot(t, g.tt, name("own"))
			g.a.ibxPick("alma:old")
			g.read()
			botIMShot(t, g.tt, name("long"))
			g.tt.Wheel(700, 300, 0, 160)
			g.settle()
			botIMShot(t, g.tt, name("scrolled"))
			g.a.ibx.open[ibxSecLater], g.a.ibx.open[ibxSecOlder] = 1, 1
			g.a.ibxPick("herdr:w1:p3")
			g.read()
			g.key(ui.KeyH)
			botIMShot(t, g.tt, name("reply"))
			g.key(ui.KeyH)
			g.tt.SetSize(620, 700)
			g.settle()
			botIMShot(t, g.tt, name("narrow"))
			g.tt.SetSize(900, 700)
			g.settle()
			botIMShot(t, g.tt, name("middle"))
			g.tt.SetSize(1200, 800)
			g.settle()
			for _, el := range g.tt.FindAll(i18n.T("inbox.review", "To read")) {
				g.tt.Move(el.X+4, el.Y+4)
			}
			g.settle()
			botIMShot(t, g.tt, name("hover"))
			g.mu.Lock()
			g.items = []api.InboxItem{}
			g.rev++
			g.mu.Unlock()
			g.a.ibxFetch()
			g.until("no rows", func() bool { return len(g.a.ibx.data.Items) == 0 })
			g.a.ibxAdvance()
			g.settle()
			botIMShot(t, g.tt, name("empty"))
			g.mu.Lock()
			g.items, g.says = ibxPlain()
			g.rev++
			g.mu.Unlock()
			g.a.ibxFetch()
			g.until("the plain rows", func() bool { return len(g.a.ibx.data.Items) == 2 })
			g.a.sb.width = 244 // the user's own
			g.a.ibxPick("herdr:w1:p9")
			g.read()
			botIMShot(t, g.tt, name("plain"))
		}
	}
}

// ibxLongAsk is an open row whose ask says n lines of what it is about, over
// opts.
func ibxLongAsk(n int, opts ...string) func() ([]api.InboxItem, map[string]api.InboxDetail) {
	return func() ([]api.InboxItem, map[string]api.InboxDetail) {
		ask := ibxQuestionAsk("What do you want to do?", opts...)
		ask.Source = "screen"
		ask.Questions[0].Custom = false
		for i := range n {
			ask.Detail += fmt.Sprintf("Line %d of what is above the question on the screen.\n", i+1)
		}
		if n > 0 {
			ask.Code = strings.Repeat("make build\n", n)
		}
		items := []api.InboxItem{{Key: "herdr:w1:p2", Group: "decide", Source: "herdr", Kind: "screen", Title: "Move the settings store", Agent: "claude", At: ibxAgo(6 * time.Hour),
			Asks: []api.InboxAsk{ibxAskOf("a1", "herdr:w1:p2", ask)}, Open: api.InboxOpen{Pane: "w1:p2", Tab: "w1:t2", Workspace: "w1"}}}
		return items, map[string]api.InboxDetail{"herdr:w1:p2|": {Key: "herdr:w1:p2", You: "Continue", Says: "You've hit your weekly limit."}}
	}
}

// The user, 2027-01-01: 「我管它到最下面才能看到这个选择框，它应该固定到下面。」
// A screen's worth of words over the question had pushed it, its answers and
// Send out of the card, and the card stood in the middle of the page.
func TestInboxAnswersStandAtTheFoot(t *testing.T) {
	opts := []string{"Stop and wait for limit to reset", "Wait here, then continue automatically", "Switch to usage credits"}
	for _, n := range []int{0, 1, 120} {
		for _, h := range []int{480, 800, 1300} {
			t.Run(fmt.Sprintf("%d lines in %d", n, h), func(t *testing.T) {
				g := newIbxRigOf(t, ibxLongAsk(n, opts...))
				g.tt.SetSize(1200, h)
				g.open()
				botIMShot(t, g.tt, fmt.Sprintf("inbox-foot-%d-%d.png", n, h))
				at := float32(0)
				for _, s := range append([]string{"What do you want to do?"}, append(slices.Clone(opts), "Don't answer")...) {
					r, ok := g.tt.Find(s)
					if !ok || r.Y < at || r.Y+r.H > float32(h) {
						t.Fatalf("%q is at %+v (%v), under %v, in a window %d tall", s, r, ok, at, h)
					}
					at = r.Y + r.H
				}
				if last, _ := g.tt.Find(opts[2]); at-last.Y-last.H < 20 {
					t.Fatalf("the last answer, at %+v, is under the foot", last)
				}
				if send, _ := g.tt.Find("Send"); send.Y+send.H > float32(h) || float32(h)-send.Y-send.H > 50 {
					t.Fatalf("Send is at %+v, not at the foot of a window %d tall", send, h)
				}
				// What was said is there too.
				if r, ok := g.tt.Find("You've hit your weekly limit."); !ok || r.Y > float32(h)/2 {
					t.Fatalf("the words are at %+v (%v)", r, ok)
				}
			})
		}
	}
}

// More answers than the card has room for: they scroll, and Send stays. One
// picked with its digit comes into sight.
func TestInboxManyAnswersLeaveSendInSight(t *testing.T) {
	var opts []string
	for i := range 9 {
		opts = append(opts, fmt.Sprintf("Answer number %d|%s", i+1, strings.Repeat("What it means, at some length. ", 8)))
	}
	g := newIbxRigOf(t, ibxLongAsk(120, opts...))
	g.tt.SetSize(1000, 620)
	g.open()
	foot, ok := g.tt.Find("Don't answer")
	if !ok || foot.Y+foot.H > 620 || foot.Y < 540 {
		t.Fatalf("the foot is at %+v (%v)", foot, ok)
	}
	why, _ := g.tt.Find("Line 1 of what is above")
	q, _ := g.tt.Find("What do you want to do?")
	if q.Y-why.Y < 40 || q.Y+q.H > foot.Y {
		t.Fatalf("what it is about is at %+v, the question at %+v, the foot at %+v", why, q, foot)
	}
	g.key(ui.Key9)
	botIMShot(t, g.tt, "inbox-foot-many.png")
	last, ok := g.tt.Find("Answer number 9")
	if !ok || last.Y < q.Y || last.Y+last.H > foot.Y {
		t.Fatalf("the answer picked is at %+v (%v), the foot at %+v", last, ok, foot)
	}
}
