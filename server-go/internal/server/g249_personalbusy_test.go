package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mockllm"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

func TestPersonalQuickReplyModel(t *testing.T) {
	llm := mockllm.New()
	t.Cleanup(llm.Close)
	db := routetest.DB(t, `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, type TEXT, api_key TEXT, base_url TEXT, custom_headers TEXT,
 available_models TEXT, use_max_completion_tokens INTEGER, enabled INTEGER);`)
	mustExec(t, db, `INSERT INTO providers (id,name,type,api_key,base_url,available_models,enabled) VALUES ('p','P','openai','k',?, '[]',1)`, llm.URL+"/v1")
	dbf := func() *sql.DB { return db }
	gen := &toolgen.Service{DB: dbf, Net: &providers.Streamer{DB: dbf}}
	check := func(opts personal.SmallTextOptions, model, effort string) {
		t.Helper()
		llm.Reset()
		llm.SetDefault(mockllm.Reply{Text: "CHAT hello"})
		text, ok, inGo := personalSmallText(t.Context(), gen, dbf, "s", "p", opts)
		req := llm.RequestsOf(mockllm.KindResponses)
		if !ok || !inGo || text != "CHAT hello" || len(req) != 1 {
			t.Fatalf("text=%q ok=%v inGo=%v calls=%d", text, ok, inGo, len(req))
		}
		reasoning, _ := req[0].JSON["reasoning"].(map[string]any)
		got, _ := reasoning["effort"].(string)
		if req[0].Model != model || got != effort {
			t.Fatalf("got %s/%s, want %s/%s", req[0].Model, got, model, effort)
		}
	}
	quick := personal.SmallTextOptions{QuickReply: true}
	set := func(extra string) {
		mustExec(t, db, `INSERT OR REPLACE INTO app_settings VALUES ('default', ?)`, `{"toolModel":{"model":"p:gpt-5-mini","thinking":"medium"}`+extra+`}`)
	}
	set("")
	check(quick, "gpt-5-mini", "medium")
	set(`,"quickReplyModel":{"model":"p:gpt-5-nano","thinking":"high"}`)
	check(quick, "gpt-5-nano", "high")
	check(personal.SmallTextOptions{}, "gpt-5-mini", "")
	check(personal.SmallTextOptions{Model: "p:gpt-5"}, "gpt-5", "")
	set(`,"quickReplyModel":{"model":"p:gpt-5-mini","thinking":"model"}`)
	check(quick, "gpt-5-mini", "")
	set(`,"quickReplyModel":{"model":"p:gpt-5-mini"}`)
	check(quick, "gpt-5-mini", "low")
	set(`,"quickReplyModel":{"model":"","thinking":"high"}`)
	check(quick, "gpt-5-mini", "medium")
}

// g249Agent is a fake personal agent: canned side replies and runs, no
// model behind it.
type g249Agent struct {
	side      personal.SideReply
	sideOK    bool
	run       *jsonx.Object
	words     string
	asked     []string // text | context
	dispatch  []string // text | context file exists
	wordsSide []string
}

func (a *g249Agent) SideReplyFor(_ context.Context, id, text, context_ string) (personal.SideReply, bool) {
	a.asked = append(a.asked, id+" | "+text+" | "+context_)
	return a.side, a.sideOK
}

func (a *g249Agent) DispatchWhileBusy(_ context.Context, threadID, text, contextFile, id string) *jsonx.Object {
	_, err := os.Stat(contextFile)
	a.dispatch = append(a.dispatch, threadID+" | "+text+" | "+id+" | "+map[bool]string{true: "file", false: "no file"}[err == nil])
	return a.run
}

func (a *g249Agent) BusyDispatchWords(_ context.Context, id, text, sideReply string) (string, bool) {
	a.wordsSide = append(a.wordsSide, sideReply)
	if sideReply != "" {
		return sideReply, true
	}
	return a.words, a.words != ""
}

func (a *g249Agent) ReplyTarget(_ context.Context, threadID string, opts *jsonx.Object) any {
	o := jsonx.NewObject()
	o.Set("messageId", opts.Val("to"))
	o.Set("threadId", threadID)
	o.Set("role", "user")
	o.Set("excerpt", "q")
	return o
}

// TestG249PersonalBusyFork: the busy main conversation's fork in Go — the
// user's row marked personalBusy, then a side reply, a background run or
// the turn in progress, as answerBusyMainTurn; sends it does not take and
// sends Node must fork write nothing.
func TestG249PersonalBusyFork(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	const at = "2026-03-01T10:00:00.000Z"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO chat_threads (id, title, model, metadata, created_at, updated_at) VALUES ('main', 'Me', 'p:m', '{"activePath":["main--u0","main--a0"],"_activePathRebuilt":true,"chronology":{"firstUserMessageAt":"2026-03-01T10:00:00.000Z","lastUserMessageAt":"2026-03-01T10:00:00.000Z","coverage":"active-path"}}', ?, ?)`, at, at)
	exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, metadata, depth, slot_id, created_at, updated_at) VALUES ('main--u0', 'main', '{"id":"u0","role":"user","parts":[{"type":"text","text":"fix   the\nbuild"}]}', ?, '{}', 0, 'main--u0', ?, ?)`, at, at, at)
	exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, metadata, parent_id, depth, slot_id, created_at, updated_at) VALUES ('main--a0', 'main', '{"id":"a0","role":"assistant","parts":[{"type":"text","text":"on it"}]}', ?, '{}', 'main--u0', 1, 'main--a0', ?, ?)`, at, at, at)

	var mu sync.Mutex
	var events []string
	push := func(_ context.Context, typ string, _ any) error {
		mu.Lock()
		events = append(events, typ)
		mu.Unlock()
		return nil
	}
	ths := &threadshttp.Service{
		DB:            func() *sql.DB { return db },
		ThreadSync:    push,
		PersistImages: func(b []byte) ([]byte, bool) { return b, true },
		Reindex:       func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
	}
	s := &Server{db: db, cfg: Config{DataDir: t.TempDir()}}
	agent := &g249Agent{}
	var noAgent bool
	fork := s.personalBusyFork(ths, func() busyAgent {
		if noAgent {
			return nil
		}
		return agent
	})
	defer func(prev func(func())) { busyAnswerGo = prev }(busyAnswerGo)
	busyAnswerGo = func(f func()) { f() }
	var requeued []string
	requeue := func(rowID string, msg *jsonx.Object) {
		requeued = append(requeued, rowID+" "+jsonx.MarshalString(msg.Val("parts")))
	}
	ctx := context.Background()
	send := func(um, meta string) (bool, string) {
		// The row id is user-steer-<Date.now()>: one send a millisecond.
		time.Sleep(2 * time.Millisecond)
		events = nil
		var m json.RawMessage
		if meta != "" {
			m = json.RawMessage(meta)
		}
		return fork(ctx, "main", json.RawMessage(um), m, push, func(string, string, string) {}, requeue)
	}
	text := func(s string) string {
		return `{"role":"user","parts":[{"type":"text","text":` + jsonx.MarshalString(s) + `}]}`
	}
	count := func() (n int) {
		db.QueryRow(`SELECT COUNT(*) FROM chat_messages`).Scan(&n)
		return
	}
	row := func(id string) (msg, meta string) {
		t.Helper()
		if err := db.QueryRow(`SELECT message, metadata FROM chat_messages WHERE id = ?`, id).Scan(&msg, &meta); err != nil {
			t.Fatalf("row %s: %v", id, err)
		}
		return
	}
	lastRows := func(n int) []string {
		var tmeta string
		db.QueryRow(`SELECT metadata FROM chat_threads WHERE id = 'main'`).Scan(&tmeta)
		v, _ := jsonx.Parse([]byte(tmeta))
		o, _ := jsonx.AsObject(v)
		p, _ := o.Val("activePath").([]any)
		var out []string
		for _, x := range p[len(p)-n:] {
			out = append(out, x.(string))
		}
		return out
	}

	// A chat answer: said on the side, nothing dispatched.
	agent.side, agent.sideOK = personal.SideReply{Reply: "去睡会儿吧"}, true
	if forked, why := send(text("  我好困 "), `{"sentAtTimeZone":"UTC"}`); !forked || why != "" {
		t.Fatalf("chat: %v %q", forked, why)
	}
	ids := lastRows(2)
	userID, sayID := ids[0], ids[1]
	if !strings.HasPrefix(userID, "main--user-steer-") {
		t.Fatalf("user row %s", userID)
	}
	if _, meta := row(userID); meta != `{"sentAtTimeZone":"UTC","source":"app","steering":true,"steeringState":"queued","personalBusy":true}` {
		t.Errorf("user meta %s", meta)
	}
	if want := userID + " | 我好困 | user: fix the build\nassistant: on it"; len(agent.asked) != 1 || agent.asked[0] != want {
		t.Errorf("asked %q", agent.asked)
	}
	msg, meta := row(sayID)
	if !strings.Contains(msg, `"role":"assistant","parts":[{"type":"text","text":"去睡会儿吧"}]`) ||
		meta != `{"personal":{"type":"message"},"replyTo":{"messageId":"`+userID+`","threadId":"main","role":"user","excerpt":"q"}}` {
		t.Errorf("say row %s %s", msg, meta)
	}
	var parent string
	var depth int
	db.QueryRow(`SELECT parent_id, depth FROM chat_messages WHERE id = ?`, sayID).Scan(&parent, &depth)
	if parent != userID || depth != 3 {
		t.Errorf("say row parent %s depth %d", parent, depth)
	}
	if len(agent.dispatch) != 0 || len(requeued) != 0 || strings.Join(events, ",") != "message_added,message_added" {
		t.Errorf("chat: dispatch %q requeued %q events %q", agent.dispatch, requeued, events)
	}

	// Work: an ack, then the turn in progress takes it, as the same request
	// does; no run of its own beside this conversation (Discord: fan).
	agent.asked = nil
	agent.side = personal.SideReply{Reply: "我看下", Work: true}
	agent.run = jsonx.NewObject()
	agent.run.Set("id", "r1")
	agent.run.Set("threadId", "t-run")
	agent.words = "这条我另开了一个后台任务在弄，弄完把结果发你。"
	before := count()
	if forked, _ := send(text("查下天气"), `{"replyTo":{"messageId":"main--a0","threadId":"main","role":"assistant","excerpt":"on it"}}`); !forked {
		t.Fatal("work not forked")
	}
	ids = lastRows(2)
	userID, sayID = ids[0], ids[1]
	if _, meta := row(userID); !strings.Contains(meta, `"personalBusy":false`) || strings.Contains(meta, "personalDispatch") {
		t.Errorf("work user meta %s", meta)
	}
	if count() != before+2 || len(agent.dispatch) != 0 {
		t.Errorf("work: rows %d dispatch %q", count()-before, agent.dispatch)
	}
	if msg, meta := row(sayID); !strings.Contains(msg, `"text":"我看下"`) || !strings.HasPrefix(meta, `{"personal":{"type":"message"},`) {
		t.Errorf("work say %s %s", msg, meta)
	}
	if len(requeued) != 1 || requeued[0] != userID+` [{"type":"text","text":"查下天气"}]` {
		t.Errorf("work requeued %q", requeued)
	}

	// The same request as the turn in progress: said, then the turn takes it.
	requeued = nil
	agent.side = personal.SideReply{Reply: "好的，这就提", Same: true}
	before = count()
	if forked, _ := send(text("提个 issue。"), ""); !forked {
		t.Fatal("same not forked")
	}
	if count() != before+2 || len(agent.dispatch) != 0 {
		t.Errorf("same: rows %d dispatch %q", count()-before, agent.dispatch)
	}
	ids = lastRows(2)
	if _, meta := row(ids[0]); !strings.Contains(meta, `"personalBusy":false`) {
		t.Errorf("same user meta %s", meta)
	}
	if len(requeued) != 1 || requeued[0] != ids[0]+` [{"type":"text","text":"提个 issue。"}]` {
		t.Errorf("requeued %q", requeued)
	}

	// No side reply and no run: back to the main conversation, nothing said.
	requeued = nil
	agent.sideOK, agent.run, agent.words = false, nil, ""
	before = count()
	if forked, _ := send(text("x"), ""); !forked || count() != before+1 || len(requeued) != 1 {
		t.Errorf("no run: rows %d requeued %q", count()-before, requeued)
	}

	// Not the fork's, or Node's: nothing written.
	before = count()
	for name, c := range map[string]struct{ um, meta, why string }{
		"file":       {`{"role":"user","parts":[{"type":"text","text":"a"},{"type":"file","url":"x"}]}`, "", ""},
		"empty":      {text("  \n "), "", ""},
		"no parts":   {`{"role":"user","parts":[]}`, "", ""},
		"assistant":  {`{"role":"assistant","parts":[{"type":"text","text":"a"}]}`, "", ""},
		"number":     {`{"role":"user","parts":[{"type":"text","text":3}]}`, "", "text"},
		"voice":      {text("a"), `{"voice":{"durationMs":1}}`, "voice note"},
		"bad quote":  {text("a"), `{"replyTo":{"messageId":"m","excerpt":"a\ufffd"}}`, "replyTo excerpt"},
		"bad meta":   {text("a"), `[1]`, "metadata"},
		"wrong role": {`{"role":"user","parts":"x"}`, "", ""},
	} {
		if forked, why := send(c.um, c.meta); forked || why != c.why {
			t.Errorf("%s: forked %v why %q", name, forked, why)
		}
	}
	// What is being said right now is in memory only: the side reply reads it
	// (Discord: fan, "she forgets what she just said").
	ths.OverlayLive = func(threadID string, thread *jsonx.Object) bool {
		msgs, _ := thread.Val("messages").([]any)
		for _, m := range msgs {
			row, _ := jsonx.AsObject(m)
			if row == nil || row.Val("id") != "main--a0" {
				continue
			}
			msg, _ := jsonx.AsObject(row.Val("message"))
			part := jsonx.NewObject()
			part.Set("type", "text")
			part.Set("text", "两个办法，你要哪个？")
			msg.Set("parts", []any{part})
			return true
		}
		return false
	}
	agent.asked, agent.side, agent.sideOK = nil, personal.SideReply{Reply: "好，用第二个"}, true
	if forked, why := send(text("第二个"), ""); !forked || why != "" {
		t.Fatalf("live: %v %q", forked, why)
	}
	if len(agent.asked) != 1 || !strings.Contains(agent.asked[0], "assistant: 两个办法，你要哪个？") {
		t.Errorf("the reply in progress is missing: %q", agent.asked)
	}

	noAgent = true
	if forked, why := send(text("a"), ""); forked || why != "personal agent" {
		t.Errorf("no agent: %v %q", forked, why)
	}
	if count() != before+2 { // the live case's message and its answer
		t.Errorf("declined sends wrote %d rows", count()-before)
	}
}
