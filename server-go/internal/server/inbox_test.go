package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/toolapproval"
	"github.com/yetone/alma/server-go/internal/userquestion"
)

// inboxRig is a server with the inbox over a real database, and the routes it
// calls of this server's own standing in.
type inboxRig struct {
	t   *testing.T
	s   *Server
	b   *inboxHub
	db  *sql.DB
	reg *router.Registry
	old *g136Old

	mu     sync.Mutex
	screen string
	down   string // why nothing can be sent
	calls  []string
}

func newInboxRig(t *testing.T) *inboxRig {
	t.Helper()
	data := t.TempDir()
	t.Setenv("ALMA_USER_DATA_DIR", data)
	path := filepath.Join(t.TempDir(), "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	g := &inboxRig{t: t, db: db, reg: router.New("")}
	g.s = &Server{db: db, cfg: Config{DataDir: data}, Registry: g.reg}
	s := g.s
	s.Questions, s.Approvals = &userquestion.Dispatcher{}, &toolapproval.Dispatcher{Phones: func() bool { return true }}
	s.inbox = s.newInbox()
	g.b = s.inbox
	t.Cleanup(g.b.stop)
	t.Cleanup(s.Questions.Subscribe(func(ev []byte) { g.b.asked("question", ev) }))
	t.Cleanup(s.Approvals.Subscribe(func(ev []byte) { g.b.asked("approval", ev) }))
	g.b.register(g.reg)
	s.setEarlyReady()

	call := func(r *http.Request, body []byte) {
		g.mu.Lock()
		g.calls = append(g.calls, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		g.mu.Unlock()
	}
	ok := func(w http.ResponseWriter, r *http.Request, v any) error { httpx.JSON(w, r, 200, v); return nil }
	meta := func(id string, change func(m *jsonx.Object)) {
		var raw string
		if db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = ?`, id).Scan(&raw) != nil {
			return
		}
		m := leadAskObj(t, raw)
		change(m)
		mustExec(t, db, `UPDATE chat_threads SET metadata = ? WHERE id = ?`, jsonx.MarshalString(m), id)
	}
	id := func(r *http.Request) string { return strings.Split(r.URL.Path, "/")[3] }
	g.reg.Handle("POST", "/api/threads/:id/read", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		call(r, nil)
		meta(id(r), func(m *jsonx.Object) { m.Set("readAt", leadAskObj(t, string(body)).Val("at")) })
		return ok(w, r, jsonx.NewObject())
	})
	g.reg.Handle("PUT", "/api/threads/:id", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		call(r, nil)
		in, _ := jsonx.AsObject(leadAskObj(t, string(body)).Val("metadata"))
		meta(id(r), func(m *jsonx.Object) {
			for _, k := range in.Keys() {
				m.Set(k, in.Val(k))
			}
		})
		return ok(w, r, jsonx.NewObject())
	})
	g.reg.Handle("POST", "/api/threads/:id/send", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		call(r, body)
		g.mu.Lock()
		down := g.down
		g.mu.Unlock()
		if down != "" {
			httpx.JSON(w, r, 500, leadAskObj(t, `{"error":"`+down+`"}`))
			return nil
		}
		return ok(w, r, jsonx.NewObject())
	})
	g.reg.Handle("POST", "/api/herdr/rpc", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		g.mu.Lock()
		o := leadAskObj(t, `{"result":{"read":{}}}`)
		res, _ := jsonx.AsObject(o.Val("result"))
		read, _ := jsonx.AsObject(res.Val("read"))
		read.Set("text", g.screen)
		g.mu.Unlock()
		return ok(w, r, o)
	})
	g.reg.Handle("POST", "/api/herdr/answer", "", true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		call(r, body)
		return ok(w, r, jsonx.NewObject())
	})
	return g
}

func (g *inboxRig) called() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.calls, "\n")
}

func (g *inboxRig) show(screen string) {
	g.mu.Lock()
	g.screen = screen
	g.mu.Unlock()
}

func inboxTS(ago time.Duration) string {
	return time.Now().Add(-ago).UTC().Format("2006-01-02T15:04:05.000Z")
}

func (g *inboxRig) thread(id, title, meta string) {
	if meta == "" {
		meta = "{}"
	}
	mustExec(g.t, g.db, `INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, id, title, meta, crTS, crTS)
}

func (g *inboxRig) says(thread, id, role, text string, ago time.Duration) {
	ts := inboxTS(ago)
	mustExec(g.t, g.db, `INSERT INTO chat_messages (id, thread_id, message, timestamp, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, '{}', ?, ?)`,
		id, thread, `{"id":"`+id+`","role":"`+role+`","parts":[{"type":"text","text":`+jsonx.MarshalString(text)+`}]}`, ts, ts, ts)
}

// rows is the inbox in short: group key kind asks, one to a line.
func (g *inboxRig) rows() string {
	g.t.Helper()
	g.b.look(context.Background())
	return inboxRows(routetest.Obj(g.t, g.reg, "GET", "/api/inbox", "", 200))
}

func inboxRows(o *jsonx.Object) string {
	var out []string
	list, _ := o.Val("items").([]any)
	for _, v := range list {
		it, _ := jsonx.AsObject(v)
		line := fmt.Sprint(it.Val("group"), " ", it.Val("key"), " ", it.Val("kind"))
		if asks, _ := it.Val("asks").([]any); len(asks) > 0 {
			line += fmt.Sprintf(" x%d", len(asks))
		}
		if it.Val("later") != nil {
			line += " later"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func (g *inboxRig) until(what string, ok func() bool) {
	g.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	g.t.Fatalf("%s: never\n%s", what, g.rows())
}

func (g *inboxRig) want(rows string) {
	g.t.Helper()
	got := ""
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if got = g.rows(); got == rows {
			return
		}
	}
	g.t.Fatalf("got\n%s\nwant\n%s", got, rows)
}

// later is after the moment a terminal that can't be seen keeps its rows.
func (g *inboxRig) later() {
	g.b.looking.Lock()
	defer g.b.looking.Unlock()
	for id := range g.b.missed {
		g.b.missed[id] -= inboxMissing.Milliseconds()
	}
}

func (g *inboxRig) first() *jsonx.Object {
	g.t.Helper()
	list, _ := routetest.Obj(g.t, g.reg, "GET", "/api/inbox", "", 200).Val("items").([]any)
	if len(list) == 0 {
		g.t.Fatal("empty")
	}
	o, _ := jsonx.AsObject(list[0])
	return o
}

func (g *inboxRig) firstAsk() *jsonx.Object {
	g.t.Helper()
	asks, _ := g.first().Val("asks").([]any)
	if len(asks) == 0 {
		g.t.Fatal("asks nothing")
	}
	o, _ := jsonx.AsObject(asks[0])
	return o
}

func (g *inboxRig) ask(ctx context.Context, thread string) chan userquestion.Result {
	got := make(chan userquestion.Result, 1)
	in := userquestion.InputFrom(leadAskObj(g.t, `{"threadId":"`+thread+`","questions":[{"header":"DB","question":"Which database?",
		"options":[{"label":"SQLite"},{"label":"Postgres"}],"allowCustomAnswer":true}]}`))
	go func() { got <- g.s.Questions.Request(ctx, in) }()
	return got
}

func (g *inboxRig) event(frame string) { g.b.threadEvent([]byte(frame)) }

func TestInboxQuestion(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", " Trip ", "")
	got := g.ask(context.Background(), "t1")
	g.want("decide alma:t1 question x1")
	it, a := g.first(), g.firstAsk()
	if it.Val("title") != "Trip" || it.Val("preview") != "Which database?" || it.Val("source") != "alma" || a.Val("ref") != "alma:t1" {
		t.Fatal(jsonx.MarshalString(it))
	}
	// Reading it answers nothing.
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"alma:t1"}`, 200)
	g.want("decide alma:t1 question x1")

	id := a.Val("id").(string)
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+id+`","answers":[]}`, 400)
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"other","answers":[{"selected":[2]}]}`, 409)
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"nobody","ask":"`+id+`"}`, 400)
	out := routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+id+`","answers":[{"selected":[2]}]}`, 200)
	if rows := inboxRows(out); rows != "" {
		t.Fatal(rows)
	}
	if r := <-got; r.Action != "accept" || jsonx.MarshalString(r.Answers) != `[{"selected":["Postgres"]}]` {
		t.Fatal(r.Action, jsonx.MarshalString(r.Answers))
	}
	// Answered already, on the phone say.
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+id+`","answers":[{"selected":[1]}]}`, 409)

	got = g.ask(context.Background(), "t1")
	g.want("decide alma:t1 question x1")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/dismiss", `{"ref":"alma:t1","ask":"`+g.firstAsk().Val("id").(string)+`"}`, 200)
	if r := <-got; r.Action != "decline" {
		t.Fatal(r.Action)
	}
	g.want("")
}

// Answered in the chat itself, it leaves the inbox.
func TestInboxAnsweredElsewhere(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.ask(context.Background(), "t1")
	g.want("decide alma:t1 question x1")
	g.s.Questions.Respond(g.firstAsk().Val("id").(string), leadAskObj(t, `{"action":"accept","answers":[{"selected":["SQLite"]}]}`))
	g.want("")
	g.until("forgotten", func() bool {
		list, err := g.b.store.Asked(context.Background())
		return err == nil && len(list) == 0
	})
}

// A question whose turn is gone can be answered still, as a message.
func TestInboxLateAnswer(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.thread("t2", "Secret", "")
	ctx := context.Background()
	keep := func(id, tid, req string) {
		if err := g.b.store.AddAsked(ctx, inbox.Asked{ID: id, Kind: "question", ThreadID: tid, Request: req, At: 5}); err != nil {
			t.Fatal(err)
		}
		if err := g.b.store.ExpireAsked(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	keep("q1", "t1", `{"requestId":"q1","questions":[{"question":"Which one?\nReally.","options":[{"label":"A"},{"label":"B"}],"allowCustomAnswer":true}]}`)
	keep("q2", "t2", `{"requestId":"q2","questions":[{"question":"Password?","isSecret":true,"allowCustomAnswer":true}]}`)
	g.want("decide alma:t1 expired x1\ndecide alma:t2 expired x1")
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t2","ask":"q2","answers":[{"text":"hunter2"}]}`, 409)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"q1","answers":[{"selected":[2]}]}`, 200)
	if c := g.called(); c != `POST /api/threads/t1/send {"text":"> Which one?\n> Really.\n\nB"}` {
		t.Fatal(c)
	}
	routetest.Obj(t, g.reg, "POST", "/api/inbox/dismiss", `{"ref":"alma:t2","ask":"q2"}`, 200)
	g.want("")
}

func TestInboxApproval(t *testing.T) {
	t.Setenv("ALMA_TOOL_APPROVAL", "ask")
	g := newInboxRig(t)
	g.thread("t1", "Deploy", "")
	got := make(chan toolapproval.Decision, 1)
	run := func(ctx context.Context) {
		in := toolapproval.InputFrom(leadAskObj(t, `{"source":"bash","title":"Run a command","message":"git push","threadId":"t1","metadata":{"command":"git push"}}`))
		go func() { got <- g.s.Approvals.Request(ctx, in) }()
	}
	run(context.Background())
	g.want("decide alma:t1 approval x1")
	if p := g.first().Val("preview"); p != "git push" {
		t.Fatal(p)
	}
	id := g.firstAsk().Val("id").(string)
	routetest.Want(t, g.reg, "POST", "/api/inbox/dismiss", `{"ref":"alma:t1","ask":"`+id+`"}`, 400)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"`+id+`","answers":[{"selected":[3]}]}`, 200)
	if d := <-got; d.Approved {
		t.Fatalf("%+v", d)
	}
	g.want("")

	// One that ran out is there to be seen, once.
	if err := g.b.store.AddAsked(context.Background(), inbox.Asked{ID: "a9", Kind: "approval", ThreadID: "t1", At: time.Now().UnixMilli(),
		Request: `{"requestId":"a9","source":"bash","message":"rm -rf build"}`}); err != nil {
		t.Fatal(err)
	}
	_ = g.b.store.ExpireAsked(context.Background(), "a9")
	g.want("review alma:t1 expired x1")
	if g.firstAsk().Val("readOnly") != true {
		t.Fatal(jsonx.MarshalString(g.first()))
	}
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:t1","ask":"a9","answers":[{"selected":[1]}]}`, 409)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"alma:t1"}`, 200)
	g.want("")
}

func TestInboxReplies(t *testing.T) {
	g := newInboxRig(t)
	for _, id := range []string{"t1", "t2", "gone", "chan", "arch"} {
		g.thread(id, id, "")
	}
	mustExec(t, g.db, `UPDATE chat_threads SET metadata = '{"gtdStatus":"archived"}' WHERE id = 'arch'`)
	mustExec(t, g.db, `INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, created_at, updated_at) VALUES ('c1', 'telegram', '5', '6', 'chan', ?, ?)`, crTS, crTS)
	for _, id := range []string{"t1", "chan", "arch"} {
		g.says(id, id+"-a", "assistant", "Booked.\n\nThe 9:00 one.", 0)
	}
	done := func(id string) {
		g.event(`{"type":"generation_completed","data":{"threadId":"` + id + `","assistantMessageId":"` + id + `-a"}}`)
	}
	done("chan") // answered in Telegram
	done("arch")
	done("t1")
	g.event(`{"type":"generation_error","data":{"threadId":"t2","error":{"message":"No credit left"}}}`)
	g.until("t1 and t2", func() bool { return strings.Count(g.rows(), "\n") == 1 })
	rows := g.rows()
	if !strings.Contains(rows, "review alma:t1 reply") || !strings.Contains(rows, "review alma:t2 failed") {
		t.Fatal(rows)
	}

	// Read in the inbox is read in the chats' own list, and the other way.
	out := routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"keys":["alma:t1"]}`, 200)
	if rows := inboxRows(out); rows != "review alma:t2 failed" {
		t.Fatal(rows)
	}
	if !strings.Contains(g.called(), "POST /api/threads/t1/read") {
		t.Fatal(g.called())
	}
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"keys":["alma:t1"],"unread":true}`, 200)
	g.until("unread again", func() bool { return strings.Contains(g.rows(), "alma:t1 reply") })
	mustExec(t, g.db, `UPDATE chat_threads SET metadata = ? WHERE id = 't2'`, fmt.Sprintf(`{"readAt":%d}`, time.Now().Add(time.Second).UnixMilli()))
	g.want("review alma:t1 reply")

	// A routine's message and a lead's are nobody reading; the user's is.
	for _, m := range []string{
		`"metadata":{"source":"cron"},"message":{"role":"user"}`,
		`"metadata":{},"message":{"role":"user","metadata":{"automated":true}}`,
		`"metadata":{},"message":{"role":"user","parts":[{"type":"text","text":"[System Event - CronJob \"x\"] go"}]}`,
		`"metadata":{},"message":{"role":"assistant","parts":[{"type":"text","text":"hi"}]}`,
	} {
		g.event(`{"type":"message_added","data":{"threadId":"t1",` + m + `}}`)
	}
	time.Sleep(50 * time.Millisecond)
	g.want("review alma:t1 reply")
	time.Sleep(5 * time.Millisecond)
	g.event(`{"type":"message_added","data":{"threadId":"t1","metadata":{"source":"app"},"message":{"role":"user","parts":[{"type":"text","text":"thanks"}]}}}`)
	g.want("")
}

// A routine that runs for a chat is one row, the chat's: its answer is posted
// there, and the hidden chat it ran in says the same. One with no chat of its
// own, and one that failed, have nowhere else to be read.
func TestInboxRoutineOnce(t *testing.T) {
	g := newInboxRig(t)
	g.thread("chat", "Daily digest", "")
	g.thread("run", "⏰ Cron: Daily digest", `{"isCron":true,"cronFor":"chat"}`)
	g.thread("alone", "⏰ Cron: Backup", `{"isCron":true}`)
	g.thread("broke", "⏰ Cron: Prices", `{"isCron":true,"cronFor":"chat"}`)
	for _, id := range []string{"run", "chat", "alone"} {
		g.says(id, id+"-a", "assistant", "26 versions today.", 0)
		g.event(`{"type":"generation_completed","data":{"threadId":"` + id + `","assistantMessageId":"` + id + `-a"}}`)
	}
	g.event(`{"type":"generation_error","data":{"threadId":"broke","error":{"message":"No credit left"}}}`)
	g.until("three rows", func() bool { return strings.Count(g.rows(), "\n") == 2 })
	rows := g.rows()
	for _, want := range []string{"alma:chat reply", "alma:alone reply", "alma:broke failed"} {
		if !strings.Contains(rows, want) {
			t.Fatalf("no %q in\n%s", want, rows)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if rows := g.rows(); strings.Contains(rows, "alma:run ") {
		t.Fatalf("the run has a row of its own:\n%s", rows)
	}
}

// Later is the chat's own; news since brings it back.
func TestInboxLater(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "")
	g.says("t1", "m1", "assistant", "Done.", 0)
	ctx := context.Background()
	if err := g.b.replied(ctx, g.db, "t1", "m1", "", time.Now().UnixMilli()-5); err != nil {
		t.Fatal(err)
	}
	g.want("review alma:t1 reply")
	until := time.Now().Add(time.Hour).UnixMilli()
	out := routetest.Obj(t, g.reg, "POST", "/api/inbox/later", fmt.Sprintf(`{"keys":["alma:t1"],"until":%d}`, until), 200)
	if rows := inboxRows(out); rows != "review alma:t1 reply later" || out.Val("later") != 1.0 || out.Val("review") != 0.0 {
		t.Fatal(jsonx.MarshalString(out))
	}
	routetest.Obj(t, g.reg, "POST", "/api/inbox/later", `{"key":"alma:t1","until":null}`, 200)
	g.want("review alma:t1 reply")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/later", fmt.Sprintf(`{"key":"alma:t1","until":%d}`, until), 200)
	time.Sleep(5 * time.Millisecond)
	g.ask(ctx, "t1")
	g.want("decide alma:t1 question x1")

	// Put off for a moment, it is back by itself.
	g.thread("t3", "Soon", "")
	g.says("t3", "m3", "assistant", "Done.", 0)
	_ = g.b.replied(ctx, g.db, "t3", "m3", "", time.Now().UnixMilli()-5)
	g.until("t3", func() bool { return strings.Contains(g.rows(), "t3 reply") })
	routetest.Obj(t, g.reg, "POST", "/api/inbox/later", fmt.Sprintf(`{"key":"alma:t3","until":%d}`, time.Now().Add(1500*time.Millisecond).UnixMilli()), 200)
	rev := routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200).Val("rev")
	g.until("back on its own", func() bool {
		o := routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200) // no look of its own
		return o.Val("rev") != rev && o.Val("later") == 0.0
	})
}

func TestInboxAdopt(t *testing.T) {
	g := newInboxRig(t)
	g.thread("new", "new", "")
	g.thread("old", "old", "")
	g.says("new", "n1", "assistant", "Fresh.", time.Hour)
	g.says("old", "o1", "assistant", "Stale.", 5*24*time.Hour)
	if routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200).Val("adopt") != true {
		t.Fatal("does not ask for the list")
	}
	out := routetest.Obj(t, g.reg, "POST", "/api/inbox/adopt", `{"keys":["alma:new","alma:old","alma:none","junk"]}`, 200)
	if rows := inboxRows(out); rows != "review alma:new reply" || out.Val("adopt") != nil {
		t.Fatal(jsonx.MarshalString(out))
	}
	// Once: a second client's older list says nothing.
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"alma:new"}`, 200)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/adopt", `{"keys":["alma:new"]}`, 200)
	g.want("")
}

// A lead's threads ask in the lead's row, each by name.
func TestInboxLead(t *testing.T) {
	g := newInboxRig(t)
	for _, id := range []string{"top", "mid", "kid"} {
		g.thread(id, "T "+id, "")
	}
	file := filepath.Join(t.TempDir(), "leads.json")
	kid := func(ref string) string {
		return `{"ref":"` + ref + `","title":"","brief":"b","status":"working","createdAt":1,"updatedAt":1}`
	}
	if err := os.WriteFile(file, []byte(`{"version":2,"leads":{"alma:top":{"ref":"alma:top","active":true,"children":[`+kid("alma:mid")+`]},
		"alma:mid":{"ref":"alma:mid","active":true,"children":[`+kid("alma:kid")+`]}},"handoffs":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	g.s.leads = lead.New(lead.Options{File: file})
	got := g.ask(context.Background(), "kid")
	g.want("decide alma:top question x1")
	a := g.firstAsk()
	if jsonx.MarshalString(a.Val("from")) != `["T mid","T kid"]` || a.Val("ref") != "alma:kid" || g.first().Val("lead") != true {
		t.Fatal(jsonx.MarshalString(g.first()))
	}
	// What a lead's thread is done with is the lead's to read.
	g.says("kid", "k1", "assistant", "Done.", 0)
	_ = g.b.happened(context.Background(), inbox.Event{Key: "alma:kid", State: "finished", At: time.Now().UnixMilli(), Preview: "Done."})
	g.want("decide alma:top question x1")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"alma:kid","ask":"`+a.Val("id").(string)+`","answers":[{"text":"DuckDB"}]}`, 200)
	if r := <-got; jsonx.MarshalString(r.Answers) != `[{"selected":[],"custom":"DuckDB"}]` {
		t.Fatal(jsonx.MarshalString(r.Answers))
	}
	g.want("")
}

func (g *inboxRig) herdr(panes string) {
	g.t.Helper()
	data := filepath.Join(g.s.cfg.DataDir, "herdr")
	g.old = &g136Old{snap: leadAskObj(g.t, inboxSnap(panes))}
	rt := herdr.NewRuntime(herdr.RuntimeOptions{
		DataDir: data, Old: g.old, NoCore: true,
		Hub:             herdr.HerdrHubOptions{Present: func(p string) bool { return p == "/x/herdr.sock" }},
		Getenv:          func(string) string { return "" },
		Home:            g.t.TempDir(),
		Lsof:            func(...string) string { return "" },
		ClaudeProcesses: func(context.Context) []string { return nil },
		ClaudeDirs:      func() []string { return nil },
		CodexHomes:      func() []string { return nil },
		Finders:         func(o herdr.SessionNamersOptions) herdr.SessionNamersOptions { return o },
	})
	g.s.herdrRT = rt
	g.s.herdrSvc = &herdr.Service{DataDir: g.s.cfg.DataDir, Runtime: rt}
	rt.Start()
	g.t.Cleanup(rt.Stop)
	g.until("herdr", func() bool { return rt.Hub.CurrentSnapshot() != nil })
}

func inboxSnap(panes string) string {
	return `{"workspaces":[{"workspace_id":"w1","label":"alma"}],"panes":[` + panes + `]}`
}

func inboxPane(id, status string) string {
	return `{"pane_id":"` + id + `","tab_id":"t-` + id + `","workspace_id":"w1","agent":"claude","agent_status":"` + status + `","terminal_title":"Fix ` + id + `","cwd":"/w1"}`
}

func (g *inboxRig) now(panes string) {
	g.t.Helper()
	next := leadAskObj(g.t, inboxSnap(panes))
	g.old.mu.Lock()
	*g.old.snap = *next
	g.old.mu.Unlock()
	mark := g.s.herdrSvc.InboxMark()
	g.s.herdrRT.Hub.Kick()
	g.until("the terminals", func() bool { return g.s.herdrSvc.InboxMark() != mark })
}

func TestInboxHerdrRounds(t *testing.T) {
	g := newInboxRig(t)
	g.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "idle"))
	g.want("")
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "idle"))
	g.want("review herdr:p1 reply")
	if it := g.first(); it.Val("project") != "alma" || it.Val("agent") != "claude" || !strings.Contains(jsonx.MarshalString(it.Val("open")), `"tab":"t-p1"`) {
		t.Fatal(jsonx.MarshalString(it))
	}
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:p1"}`, 200)
	g.want("")
	// Its next round is news again.
	g.now(inboxPane("p1", "working") + "," + inboxPane("p2", "idle"))
	g.want("")
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "idle"))
	g.want("review herdr:p1 reply")
	// Looked at in its terminal.
	g.now(inboxPane("p1", "idle") + "," + inboxPane("p2", "idle"))
	g.want("")
}

// A terminal two computers list has one name in the inbox of both.
func TestInboxHerdrMesh(t *testing.T) {
	g := newInboxRig(t)
	on := func(id, core, status string) string {
		return strings.Replace(inboxPane(id, status), `{`, `{"machine_id":"`+core+`",`, 1)
	}
	g.herdr(on("hc:t7", "c1", "working") + "," + on("hc:box/t9", "c2", "working") + "," + on("p1", "", "working"))
	g.want("")
	g.now(on("hc:t7", "", "done") + "," + on("hc:box/t9", "c2", "done") + "," + on("p1", "", "done"))
	mesh := func() string {
		g.b.look(context.Background())
		var out []string
		list, _ := routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200).Val("items").([]any)
		for _, v := range list {
			it := v.(*jsonx.Object)
			m, _ := it.Val("open").(*jsonx.Object).Val("mesh").(string)
			out = append(out, it.Val("key").(string)+"="+m)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	want := func(rows string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if got = mesh(); got == rows {
				return
			}
		}
		t.Fatalf("got\n%s\nwant\n%s", got, rows)
	}
	// One is of a computer that isn't known yet.
	want("herdr:hc:box/t9=c2|t9 herdr:hc:t7= herdr:p1=")
	// Its computer is told: the clients hear of it.
	g.now(on("hc:t7", "c1", "done") + "," + on("hc:box/t9", "c2", "done") + "," + on("p1", "", "done"))
	want("herdr:hc:box/t9=c2|t9 herdr:hc:t7=c1|t7 herdr:p1=")
}

// Muting stops the notifications of a chat. What it finished and what it asks
// are in the inbox like any other's.
func TestInboxHerdrMuted(t *testing.T) {
	g := newInboxRig(t)
	dir := filepath.Join(g.s.cfg.DataDir, "herdr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "muted-workspaces.json"), []byte(`{"workspaces":["w1"],"tabs":["t-p2"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	g.show("Bash command\n\n  rm -rf build\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No, and tell Claude what to do differently (esc)")
	g.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	if !g.s.herdrSvc.Muted("w1", "t-p1") || !g.s.herdrSvc.Muted("", "t-p2") {
		t.Fatal("not muted")
	}
	g.want("")
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "working"))
	g.want("review herdr:p1 reply")
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:p1"}`, 200)
	g.want("")
	g.now(inboxPane("p1", "done") + "," + inboxPane("p2", "blocked"))
	if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "herdr:p2", State: "blocked", At: time.Now().Add(-inboxSettle).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	g.want("decide herdr:p2 screen x1")
}

// Marked Done while it was asking: the question is done with too (GitHub
// #1230).
func TestInboxHerdrDoneWithItsQuestion(t *testing.T) {
	g := newInboxRig(t)
	dir := filepath.Join(g.s.cfg.DataDir, "herdr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"done-tabs.json":  `{"t-p1":1800000000000,"t-p2":1800000000000}`,
		"done-asked.json": `{"t-p1":["p1"]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g.show("Bash command\n\n  rm -rf build\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No, and tell Claude what to do differently (esc)")
	g.herdr(inboxPane("p1", "working") + "," + inboxPane("p2", "working"))
	g.want("")
	g.now(inboxPane("p1", "blocked") + "," + inboxPane("p2", "blocked"))
	for _, p := range []string{"p1", "p2"} {
		if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "herdr:" + p, State: "blocked", At: time.Now().Add(-inboxSettle).UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	g.want("decide herdr:p2 screen x1")
}

// An agent is woken by what it left running many times an hour: what it said
// before stays to be read, and its next words take that place.
func TestInboxHerdrWokenKeepsItsReply(t *testing.T) {
	g := newInboxRig(t)
	g.herdr(inboxPane("p1", "working"))
	g.want("")
	g.now(inboxPane("p1", "done"))
	g.want("review herdr:p1 reply")
	at := g.first().Val("at")
	g.now(inboxPane("p1", "working"))
	g.want("review herdr:p1 reply")
	if g.first().Val("at") != at {
		t.Fatal(jsonx.MarshalString(g.first()))
	}
	// Read while it works, it is done with.
	routetest.Obj(t, g.reg, "POST", "/api/inbox/read", `{"key":"herdr:p1"}`, 200)
	g.want("")
	g.now(inboxPane("p1", "done"))
	g.want("review herdr:p1 reply")
	g.now(inboxPane("p1", "working"))
	g.want("review herdr:p1 reply")
	// Looked at in its terminal.
	g.now(inboxPane("p1", "idle"))
	g.want("")
}

// A computer that comes and goes must not empty the list and fill it again.
func TestInboxHerdrAway(t *testing.T) {
	g := newInboxRig(t)
	up, known := true, true
	g.b.computers = func() ([]herdr.Computer, bool) {
		if !known {
			return nil, false
		}
		return []herdr.Computer{{Name: "hq", Up: up}}, true
	}
	far, near := "hc:hq/t1", "p1"
	g.herdr(inboxPane(near, "working") + "," + inboxPane(far, "working"))
	g.want("")
	g.now(inboxPane(near, "done") + "," + inboxPane(far, "done"))
	g.until("both", func() bool { return strings.Count(g.rows(), "review") == 2 })
	both := g.rows()
	for _, down := range []func(){func() { up = false }, func() { known = false }} {
		down()
		g.now(inboxPane(near, "done"))
		g.want(both)
		g.later()
		g.later()
		g.want(both)
		up, known = true, true
		g.now(inboxPane(near, "done") + "," + inboxPane(far, "done"))
		g.want(both)
	}
	// Connected, with nothing of it listed: for a moment it may only be late.
	g.now(inboxPane(near, "done"))
	g.want(both)
	g.later()
	g.want("review herdr:p1 reply")
	// An agent that isn't recognised for a moment.
	g.now(strings.Replace(inboxPane(near, "idle"), `"agent":"claude",`, "", 1) + "," + inboxPane("p2", "idle"))
	g.want("review herdr:p1 reply")
	g.now(inboxPane(near, "done") + "," + inboxPane("p2", "idle"))
	g.want("review herdr:p1 reply")
	// Closed.
	g.now(inboxPane("p2", "idle"))
	g.want("")
}

// What was unread before a restart is so after it: every chat is idle then,
// though nobody looked. One connecting again has begun nothing.
func TestInboxHerdrNotLookedAt(t *testing.T) {
	g := newInboxRig(t)
	g.herdr(inboxPane("p1", "working"))
	g.want("")
	g.now(inboxPane("p1", "done"))
	g.want("review herdr:p1 reply")
	at := g.first().Val("at")
	cut := strings.Replace(inboxPane("p1", "blocked"), `"agent":"claude",`, `"agent":"claude","blocked_kind":"disconnected","disconnected":{"text":"x"},`, 1)
	g.now(cut)
	g.want("review herdr:p1 reply")
	g.now(inboxPane("p1", "done"))
	g.want("review herdr:p1 reply")
	if g.first().Val("at") != at {
		t.Fatal(jsonx.MarshalString(g.first()))
	}

	// The next start.
	seen := false
	g.b.stop()
	g.b = g.s.newInbox()
	t.Cleanup(g.b.stop)
	g.reg = router.New("")
	g.b.register(g.reg)
	g.b.lookedAt = func(string, int64) bool { return seen }
	*g.old.snap = *leadAskObj(t, inboxSnap(inboxPane("p1", "idle")))
	mark := g.s.herdrSvc.InboxMark()
	g.s.herdrRT.Hub.Kick()
	g.until("idle", func() bool { return g.s.herdrSvc.InboxMark() != mark })
	g.want("review herdr:p1 reply")
	g.want("review herdr:p1 reply")
	seen = true
	g.want("")
}

func TestInboxHerdrScreen(t *testing.T) {
	g := newInboxRig(t)
	screen := func(cmd string) string {
		return "Bash command\n\n  " + cmd + "\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No, and tell Claude what to do differently (esc)"
	}
	g.show(screen("rm -rf build"))
	g.herdr(inboxPane("p1", "working"))
	g.want("")
	g.now(inboxPane("p1", "blocked"))
	// A terminal redrawn reads as blocked for a moment.
	if r := g.rows(); r != "" {
		t.Fatal(r)
	}
	if err := g.b.store.SetEvent(context.Background(), inbox.Event{Key: "herdr:p1", State: "blocked", At: time.Now().Add(-inboxSettle).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	g.want("decide herdr:p1 screen x1")
	a := g.firstAsk()
	id := a.Val("id").(string)
	if a.Val("ask") == nil || a.Val("ref") != "herdr:p1" {
		t.Fatal(jsonx.MarshalString(a))
	}
	// It moved on since it was drawn: nothing is sent to the new question.
	g.show(screen("git push --force"))
	routetest.Want(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"herdr:p1","ask":"`+id+`","answers":[{"selected":[1]}]}`, 409)
	if c := g.called(); c != "" {
		t.Fatal(c)
	}
	g.until("the new question", func() bool {
		return g.rows() == "decide herdr:p1 screen x1" && g.firstAsk().Val("id") != id
	})
	id = g.firstAsk().Val("id").(string)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/dismiss", `{"ref":"herdr:p1","ask":"`+id+`"}`, 200)
	g.want("")
	g.show(screen("rm -rf dist"))
	g.b.readAgain("p1", 0)
	g.want("decide herdr:p1 screen x1")
	id = g.firstAsk().Val("id").(string)
	routetest.Obj(t, g.reg, "POST", "/api/inbox/answer", `{"ref":"herdr:p1","ask":"`+id+`","answers":[{"selected":[1]}]}`, 200)
	if c := g.called(); c != `POST /api/herdr/answer {"option":1,"pane":"p1"}` {
		t.Fatal(c)
	}
	g.want("")
}

func TestInboxDetail(t *testing.T) {
	g := newInboxRig(t)
	crThread(t, g.db, "t1", false, user("Book it"), `{"role":"assistant","parts":[{"type":"text","text":"Booked."}]}`)
	o := routetest.Obj(t, g.reg, "GET", "/api/inbox/item?key=alma:t1", "", 200)
	if o.Val("you") != "Book it" || o.Val("says") != "Booked." {
		t.Fatal(jsonx.MarshalString(o))
	}
	// What it said before its tools and after them are paragraphs, as far
	// apart as the reply's own; an empty text in between adds nothing.
	crThread(t, g.db, "t2", false, user("Sum up the day"), `{"role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"Let me look."},{"type":"tool-Bash","state":"output-available"},{"type":"text","text":"\n"},{"type":"tool-Bash","state":"output-available"},{"type":"text","text":"Happy new year!\n\nNothing is open."}]}`)
	if o := routetest.Obj(t, g.reg, "GET", "/api/inbox/item?key=alma:t2", "", 200); o.Val("says") != "Let me look.\n\nHappy new year!\n\nNothing is open." {
		t.Fatal(jsonx.MarshalString(o))
	}
	routetest.Want(t, g.reg, "GET", "/api/inbox/item?key=", "", 400)
	if you, says := lastExchange([]lead.Message{{Role: "user", Text: "a"}, {Role: "assistant", Text: "b"}, {Role: "user", Text: "c"}}); you != "c" || says != "" {
		t.Fatal(you, says)
	}
}

// The rows a chat hides or draws as a notice are nobody's words (PM-842): a
// compaction's stood in for the reply, which was only in AttemptCompletion.
func TestInboxDetailHiddenRows(t *testing.T) {
	const (
		done    = `{"role":"assistant","parts":[{"type":"step-start"},{"type":"tool-Bash","state":"output-available"},{"type":"tool-AttemptCompletion","state":"output-available","input":{"result":"Draft"},"output":{"result":"Both are under way."}}]}`
		compact = `{"role":"assistant","parts":[{"type":"text","text":"---\n\n🗜️ **Context Compacted**\n\n12 earlier messages were summarized"}]}`
		summary = `{"role":"user","parts":[{"type":"text","text":"<context_summary>What was said</context_summary>"}]}`
		silent  = `{"role":"assistant","parts":[{"type":"text","text":"(no output)"}]}`
		again   = `{"role":"assistant","parts":[{"type":"text","text":"Both are under way, as I said."}]}`
	)
	row := func(message, meta string) [2]string { return [2]string{message, meta} }
	ask, reply := row(user("Ship it"), `{}`), row(done, `{"isCompacted":true}`)
	mark := row(compact, `{"isCompactionIndicator":true,"compactedMessageCount":12}`)
	for name, rows := range map[string][][2]string{
		"after the reply":  {ask, reply, mark},
		"before the reply": {ask, mark, reply},
		"a summary":        {ask, reply, row(summary, `{"isCompactionSummary":true}`), row(compact, `{"isCompactionSummary":true}`)},
		"a silent reply":   {ask, reply, row(silent, `{}`)},
		"a silent finish":  {ask, reply, row(strings.ReplaceAll(done, "Both are under way.", "(no output)"), `{}`)},
		"a silent notice":  {ask, reply, row(silent, `{"personal":{"kind":"routine"}}`)},
		"a marked repeat":  {ask, reply, row(again, `{"personalDuplicateOf":"t1-1"}`)},
		"Alma's own words": {ask, reply, row(user("[System: Your last message promised more]"), `{"personalNudge":true}`), row(user("[System: The app was restarted mid-task]"), `{}`)},
	} {
		t.Run(name, func(t *testing.T) {
			g := newInboxRig(t)
			var msgs []string
			for _, r := range rows {
				msgs = append(msgs, r[0])
			}
			crThread(t, g.db, "t1", false, msgs...)
			for i, r := range rows {
				mustExec(t, g.db, `UPDATE chat_messages SET metadata = ? WHERE id = ?`, r[1], fmt.Sprint("t1-", i))
			}
			o := routetest.Obj(t, g.reg, "GET", "/api/inbox/item?key=alma:t1", "", 200)
			if o.Val("you") != "Ship it" || o.Val("says") != "Both are under way." {
				t.Fatal(jsonx.MarshalString(o))
			}
		})
	}
	// Nothing was said yet: no notice in its place.
	g := newInboxRig(t)
	crThread(t, g.db, "t1", false, user("Ship it"), compact)
	mustExec(t, g.db, `UPDATE chat_messages SET metadata = '{"isCompactionIndicator":true}' WHERE id = 't1-1'`)
	if o := routetest.Obj(t, g.reg, "GET", "/api/inbox/item?key=alma:t1", "", 200); o.Val("you") != "Ship it" || o.Val("says") != "" {
		t.Fatal(jsonx.MarshalString(o))
	}
}

// A compaction after the reply is not what a client's old list was unread for,
// and never makes a row of its own.
func TestInboxCompactionIsNoReply(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "t1", "")
	g.says("t1", "a", "assistant", "All set.", time.Hour)
	mustExec(t, g.db, `UPDATE chat_messages SET metadata = NULL WHERE id = 'a'`)
	g.says("t1", "b", "assistant", "Context Compacted", time.Minute)
	mustExec(t, g.db, `UPDATE chat_messages SET metadata = '{"isCompactionIndicator":true}' WHERE id = 'b'`)
	if err := g.b.replied(context.Background(), g.db, "t1", "b", "", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	g.want("")
	out := routetest.Obj(t, g.reg, "POST", "/api/inbox/adopt", `{"keys":["alma:t1"]}`, 200)
	list, _ := out.Val("items").([]any)
	if len(list) != 1 {
		t.Fatal(jsonx.MarshalString(out))
	}
	if it, _ := jsonx.AsObject(list[0]); it.Val("preview") != "All set." {
		t.Fatal(jsonx.MarshalString(out))
	}
}

// A phone that shows several computers' inboxes hears each on /ws/inbox: how
// it stands when it connects, and every change.
func TestInboxSocket(t *testing.T) {
	g := newInboxRig(t)
	g.rows()
	srv := httptest.NewServer(g.b.ws)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+inboxWSPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	next := func() *jsonx.Object {
		_, m, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		f := leadAskObj(t, string(m))
		if f.Val("type") != "inbox_changed" {
			t.Fatal(string(m))
		}
		d, _ := jsonx.AsObject(f.Val("data"))
		return d
	}
	if d := next(); d.Val("decide") != 0.0 {
		t.Fatal(jsonx.MarshalString(d))
	}
	crThread(t, g.db, "t1", false, user("Pick one"))
	asking, stop := context.WithCancel(ctx)
	defer stop()
	g.ask(asking, "t1")
	if d := next(); d.Val("decide") != 1.0 {
		t.Fatal(jsonx.MarshalString(d))
	}
}

// A row has room for a line and draws no Markdown: a reply is told in plain
// words.
func TestInboxReplyInPlainWords(t *testing.T) {
	g := newInboxRig(t)
	g.thread("t1", "Trip", "{}")
	g.says("t1", "m1", "assistant", "**In short**:\n- **Booked** the `a_b` train\n- see [the plan](file:///x)\n\nMore.", 0)
	if err := g.b.replied(context.Background(), g.db, "t1", "m1", "", time.Now().UnixMilli()-5); err != nil {
		t.Fatal(err)
	}
	g.want("review alma:t1 reply")
	if got := g.first().Val("preview"); got != "In short: Booked the a_b train · see the plan" {
		t.Fatalf("%q", got)
	}
}
