package server

import (
	"context"
	"errors"
	"github.com/yetone/alma/server-go/internal/turns"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threads"
)

// TestRunStatusIdle (G7d): run-status's pieces while Node is idle, on
// threadFanout.test.ts's cases: the reply on the active path, the state
// from the logged ending or the stored reply, the busy reasons, and the
// thread row and tasks.json reads.
func TestRunStatusIdle(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, metadata TEXT)`,
		`CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT NOT NULL, metadata TEXT, parent_tool_call_id TEXT, created_at TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	msg := func(id, message, meta, parent, created string) {
		var m, p any
		if meta != "" {
			m = meta
		}
		if parent != "" {
			p = parent
		}
		if _, err := db.Exec(`INSERT INTO chat_messages VALUES (?, ?, ?, ?, ?)`, id, message, m, p, created); err != nil {
			t.Fatal(err)
		}
	}
	msg("u1", `{"role":"user","parts":[{"type":"text","text":"do it"}]}`, "", "", "2026-11-23T00:00:00Z")
	msg("a1", `{"role":"assistant","parts":[{"type":"text","text":"looking"},{"type":"tool-Bash","toolCallId":"x","state":"output-available"},{"type":"text","text":"Done: 3 files changed."}]}`, `{"turnEndReason":"stop"}`, "", "2026-11-23T00:00:00Z")
	msg("sub", `{"role":"assistant","parts":[{"type":"text","text":"subagent"}]}`, "", "x", "2026-11-23T00:00:01Z")
	msg("n1", `{"role":"assistant","parts":[{"type":"text","text":"notice"}],"metadata":{"threadNotice":true}}`, "", "", "2026-11-23T00:00:02Z")
	msg("p1", `{"role":"assistant","parts":[{"type":"text","text":"personal"}]}`, `{"personal":{"x":1}}`, "", "2026-11-23T00:00:03Z")
	msg("u2", `{"role":"user","parts":[{"type":"text","text":"next"}]}`, "", "", "2026-11-23T00:00:04Z")
	msg("c1", `{"role":"assistant","parts":[{"type":"text","text":"Context Compacted"}]}`, `{"isCompactionIndicator":true}`, "", "2026-11-23T00:00:04Z")
	msg("bad", `{`, "", "", "2026-11-23T00:00:05Z")

	reply := func(path ...string) string {
		t.Helper()
		r, un, ok := lastReplyOnPath(ctx, db, path)
		if !ok {
			return "defer"
		}
		if r == nil {
			return "null " + jsonx.MarshalString(un)
		}
		return jsonx.MarshalString(r) + " " + jsonx.MarshalString(un)
	}
	for _, c := range []struct {
		path []string
		want string
	}{
		{[]string{"u1", "a1", "sub", "n1", "p1", "gone"}, `{"messageId":"a1","text":"Done: 3 files changed.","createdAt":"2026-11-23T00:00:00Z","turnEndReason":"stop"} false`},
		{[]string{"u1", "a1", "c1"}, `{"messageId":"a1","text":"Done: 3 files changed.","createdAt":"2026-11-23T00:00:00Z","turnEndReason":"stop"} false`},
		{[]string{"u1", "a1", "u2"}, `null true`},
		{nil, `null false`},
		{[]string{"a1", "bad"}, `defer`},
	} {
		if got := reply(c.path...); got != c.want {
			t.Fatalf("%v: %s, want %s", c.path, got, c.want)
		}
	}

	r := func(js string) *jsonx.Object {
		v, _ := jsonx.Parse([]byte(js))
		o, _ := jsonx.AsObject(v)
		return o
	}
	quiet := runActivity{}
	status := func(a runActivity, o *threads.TurnOutcome, rep *jsonx.Object, unanswered, includeReply, ignoreShells bool) string {
		return jsonx.MarshalString(threadRunStatus("t", "T", a, o, rep, unanswered, includeReply, ignoreShells))
	}
	okReply := r(`{"messageId":"a1","text":"ok"}`)
	for i, c := range []struct{ got, want string }{
		{status(runActivity{queuedSteers: 1}, &threads.TurnOutcome{Status: "done", At: 1}, okReply, false, true, false),
			`{"id":"t","title":"T","busy":true,"reasons":["queued"],"activity":{"generating":false,"sending":0,"queuedSteers":1,"pendingResumes":0,"backgroundShells":0,"backgroundTasks":0,"goalRunning":false},"state":"running","endedAt":"1970-01-01T00:00:00.001Z","reply":{"messageId":"a1","text":"ok"}}`},
		{status(runActivity{generating: true, sending: 1}, nil, nil, false, false, false),
			`{"id":"t","title":"T","busy":true,"reasons":["generating","sending"],"activity":{"generating":true,"sending":1,"queuedSteers":0,"pendingResumes":0,"backgroundShells":0,"backgroundTasks":0,"goalRunning":false},"state":"running"}`},
		{status(runActivity{generating: true, backgroundShells: 2, backgroundTasks: 1, goalRunning: true}, nil, nil, false, false, false),
			`{"id":"t","title":"T","busy":true,"reasons":["generating","background-shell","background-task","goal"],"activity":{"generating":true,"sending":0,"queuedSteers":0,"pendingResumes":0,"backgroundShells":2,"backgroundTasks":1,"goalRunning":true},"state":"running"}`},
		{status(runActivity{pendingResumes: 1, backgroundShells: 1}, nil, nil, false, false, false),
			`{"id":"t","title":"T","busy":true,"reasons":["resume-pending","background-shell"],"activity":{"generating":false,"sending":0,"queuedSteers":0,"pendingResumes":1,"backgroundShells":1,"backgroundTasks":0,"goalRunning":false},"state":"running"}`},
		{status(runActivity{backgroundShells: 2}, nil, nil, false, false, true),
			`{"id":"t","title":"T","busy":false,"reasons":[],"activity":{"generating":false,"sending":0,"queuedSteers":0,"pendingResumes":0,"backgroundShells":2,"backgroundTasks":0,"goalRunning":false},"state":"idle"}`},
		{status(quiet, &threads.TurnOutcome{Status: "error", At: 1, Error: "boom"}, okReply, false, false, false),
			`{"id":"t","title":"T","busy":false,"reasons":[],"activity":{"generating":false,"sending":0,"queuedSteers":0,"pendingResumes":0,"backgroundShells":0,"backgroundTasks":0,"goalRunning":false},"state":"error","error":"boom","endedAt":"1970-01-01T00:00:00.001Z"}`},
		{status(quiet, nil, r(`{"messageId":"a1","text":"ok","turnEndReason":"Abort"}`), false, false, false), `"state":"stopped"`},
		{status(quiet, nil, okReply, false, true, false), `"state":"done","reply":{"messageId":"a1","text":"ok"}`},
		{status(quiet, nil, nil, false, true, false), `"state":"idle","reply":null`},
		{status(quiet, nil, nil, true, false, false), `"state":"error","error":"the last message got no reply"`},
		{status(quiet, &threads.TurnOutcome{Status: "stopped", At: 1}, nil, true, false, false), `"state":"stopped","endedAt"`},
		{status(quiet, &threads.TurnOutcome{Status: "done", At: 1}, nil, true, false, false), `"state":"error","error":"the last message got no reply","endedAt"`},
	} {
		if c.got != c.want && !contains(c.got, c.want) {
			t.Fatalf("case %d: %s\nwant %s", i, c.got, c.want)
		}
	}

	// The thread row: title, activePath, the goal (getGoal + isGoalRunning).
	th := func(id, title, meta string) {
		var m any
		if meta != "" {
			m = meta
		}
		if _, err := db.Exec(`INSERT INTO chat_threads VALUES (?, ?, ?)`, id, title, m); err != nil {
			t.Fatal(err)
		}
	}
	th("t1", "One", `{"activePath":["u1","a1"],"goal":{"condition":"tests pass"}}`)
	th("t2", "", `{"goal":{"condition":"x","pausedAt":1}}`)
	th("t3", "", `{"goal":{"condition":1}}`)
	th("t4", "", ``)
	th("t5", "", `[1]`)
	th("t6", "", `{"activePath":["a",2]}`)
	th("t7", "", `{`)
	th("t8", "", `"str"`)
	for _, c := range []struct {
		id   string
		want string
	}{
		{"t1", `One [u1 a1] true`}, {"t2", ` [] false`}, {"t3", ` [] false`}, {"t4", ` [] false`},
		{"t5", `defer`}, {"t6", `defer`}, {"t7", `defer`}, {"t8", ` [] false`}, {"none", `nil`},
	} {
		got := "defer"
		if tr, ok := readRunStatusThread(ctx, db, c.id); ok {
			if tr == nil {
				got = "nil"
			} else {
				got = tr.title + " " + fmtPath(tr.activePath) + " " + jsonx.MarshalString(tr.goalRunning)
			}
		}
		if got != c.want {
			t.Fatalf("%s: %q, want %q", c.id, got, c.want)
		}
	}

	// tasks.json: a settled background subagent does not count; an active
	// one (running, created, resumed) is left to Node's startup cleanup.
	p := filepath.Join(t.TempDir(), "tasks.json")
	old := idleTaskFile
	idleTaskFile = func() (string, error) { return p, nil }
	defer func() { idleTaskFile = old }()
	if n, ok := idleBackgroundTasks("t1"); !ok || n != 0 {
		t.Fatalf("no file: %d %v", n, ok)
	}
	os.WriteFile(p, []byte(`[{"id":"c","parentThreadId":"t1","runInBackground":true,"status":"completed"},{"id":"d","parentThreadId":"t2","runInBackground":true,"status":"failed"}]`), 0o644)
	if n, ok := idleBackgroundTasks("t1"); !ok || n != 0 {
		t.Fatalf("settled: %d %v", n, ok)
	}
	for _, st := range []string{"running", "created", "resumed"} {
		os.WriteFile(p, []byte(`[{"id":"a","parentThreadId":"t1","runInBackground":true,"status":"`+st+`"}]`), 0o644)
		if _, ok := idleBackgroundTasks("t1"); ok {
			t.Fatalf("a %s task (Node's startup cleanup) answered in Go", st)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func fmtPath(p []string) string {
	out := "["
	for i, s := range p {
		if i > 0 {
			out += " "
		}
		out += s
	}
	return out + "]"
}

// TestSubagentsLiveIdle: [] while Node is idle and Go's registry holds no
// turn of the thread; a held thread, a woken Node or the kill switch
// defer.
func TestSubagentsLiveIdle(t *testing.T) {
	s, _ := watchServer(t, t.TempDir())
	svc := threads.New(func() string { return "" }, "", nil, nil, nil)
	gen := &genreg.Registry{}
	svc.EnableControls(&threads.Controls{Gen: gen})
	s.Threads = svc
	r := router.New("")
	r.Handle(http.MethodGet, "/api/threads/:threadId/subagents/live", "", false, s.subagentsLiveIdle)
	get := func(id string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/threads/"+id+"/subagents/live", nil)
		rt := r.Lookup(req)
		if rt == nil {
			t.Fatal("no route")
		}
		w := httptest.NewRecorder()
		if err := rt.Handler(w, req, nil, false); errors.Is(err, httpx.ErrDefer) {
			return 0, "defer"
		} else if err != nil {
			t.Fatal(err)
		}
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if c, b := get("t1"); c != 200 || b != "[]" {
		t.Fatalf("idle: %d %s", c, b)
	}
	gen.Claim("t1", "c1", "turn")
	if _, b := get("t1"); b != "defer" {
		t.Fatalf("claimed thread: %s", b)
	}
	if c, b := get("t2"); c != 200 || b != "[]" {
		t.Fatalf("other thread: %d %s", c, b)
	}
	// With Go's turn runner, a held thread lists Go's own subagent streams.
	svc.Turns = &turns.Runner{}
	if c, b := get("t1"); c != 200 || b != "[]" {
		t.Fatalf("Go runner, claimed thread: %d %s", c, b)
	}
	svc.Turns = nil
	t.Setenv("ALMA_NODE_GEN_LAZY_SUBAGENTS", "1")
	if _, b := get("t2"); b != "defer" {
		t.Fatalf("kill switch: %s", b)
	}
	t.Setenv("ALMA_NODE_GEN_LAZY_SUBAGENTS", "")
	s.Child.Demand("test")
	if _, b := get("t2"); b != "defer" {
		t.Fatalf("woken: %s", b)
	}
}
