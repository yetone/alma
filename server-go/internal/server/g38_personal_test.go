package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func writePersonalState(t *testing.T, state string) {
	t.Helper()
	dir := userConfigDir("personal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
}

// g38Personal wires s.Personal as server.go does, Node ops counted.
func g38Personal(s *Server, calls *[]string) {
	h := &personal.NodeHost{DB: s.DB, Call: func(_ context.Context, body any, _ bool) (any, error) {
		*calls = append(*calls, body.(*jsonx.Object).Val("op").(string))
		return nil, nil
	}}
	s.Personal = &personal.Service{Node: h, Idle: s.personalIdle}
	h.Pending, h.Idle = s.Personal.Pending, s.nodeIdle
	h.LocalSync = func(string, any) {}
	h.OnPendingState = s.personalStateChanged
}

func TestG38PersonalBootNeed(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	db := routetest.DB(t, `CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, metadata TEXT);`)
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true}), db: db, Registry: router.New("")}
	var calls []string
	g38Personal(s, &calls)
	ctx := context.Background()
	old := personalGOOS
	defer func() { personalGOOS = old }()
	personalGOOS = "linux"
	need := func() string { return s.personalBootNeed(ctx, db) }

	if r := need(); r != "" {
		t.Fatalf("no state: %q", r)
	}
	for _, c := range []struct{ state, want string }{
		{`{}`, ""},                               // proactive, but no main conversation
		{`{"settings":{"threadId":"main"}}`, ""}, // the thread is gone
		{`{"settings":{"threadId":"main","proactive":false},"checkInJobId":"j1"}`, "personal check-in"},
	} {
		writePersonalState(t, c.state)
		if r := need(); r != c.want {
			t.Fatalf("%s: %q, want %q", c.state, r, c.want)
		}
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title) VALUES ('main', 'Alma')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		goos, state, want string
	}{
		// A check-in routine to add, and no scheduler Go can start.
		{"linux", `{"settings":{"threadId":"main"}}`, "personal check-in"},
		{"linux", `{"settings":{"threadId":"main","proactive":false}}`, ""},
		{"linux", `{"settings":{"threadId":"main","proactive":false,"routing":{"notifications":true}}}`, ""},
		// G38b: Go watches the notifications; ALMA_NODE_MAC_NOTIFICATIONS=1, Node.
		{"darwin", `{"settings":{"threadId":"main","proactive":false,"routing":{"notifications":true}}}`, ""},
		{"darwin node", `{"settings":{"threadId":"main","proactive":false,"routing":{"notifications":true}}}`, "personal notifications"},
		{"darwin", `{"settings":{"threadId":"main","proactive":false}}`, ""},
	} {
		personalGOOS = strings.TrimSuffix(c.goos, " node")
		t.Setenv("ALMA_NODE_MAC_NOTIFICATIONS", map[bool]string{true: "1"}[strings.HasSuffix(c.goos, " node")])
		writePersonalState(t, c.state)
		if r := need(); r != c.want {
			t.Fatalf("%s %s: %q, want %q", c.goos, c.state, r, c.want)
		}
	}
	// The kill switch, and a personal group handed to Node: as before.
	t.Setenv("ALMA_NODE_GEN_LAZY_PERSONALBOOT", "1")
	if r := need(); r != "personal agent state" {
		t.Fatalf("kill switch: %q", r)
	}
	t.Setenv("ALMA_NODE_GEN_LAZY_PERSONALBOOT", "")
	s.Registry = router.New("-" + personal.Group)
	if r := need(); r != "personal agent state" {
		t.Fatalf("group off: %q", r)
	}
	s.Registry = router.New("")

	// The attach: no Node op, the agent there for the routes and turns.
	personalGOOS = "linux"
	writePersonalState(t, `{"settings":{"threadId":"main","proactive":false}}`)
	s.personalAttachIdle(ctx)
	a := s.Personal.Current()
	if a == nil || !s.Personal.Pending() || a.MainThreadID(ctx) != "main" || a.CronAttached() {
		t.Fatal("not attached")
	}
	if !s.Personal.DirectBlocked(ctx, "main", "") {
		t.Fatal("main conversation not gated")
	}
	if !s.nodeIdle() || len(calls) != 0 {
		t.Fatalf("Node: idle %v, calls %v", s.nodeIdle(), calls)
	}

	// Notifications on: Go's watcher, Node stays down.
	personalGOOS = "darwin"
	set := func(js string) {
		v, _ := jsonx.Parse([]byte(js))
		patch, _ := jsonx.AsObject(v)
		a.UpdateSettings(patch)
	}
	set(`{"routing":{"notifications":true}}`)
	time.Sleep(200 * time.Millisecond)
	if !s.nodeIdle() {
		t.Fatalf("notifications on (Go's watcher): Node woken (%q)", s.Child.WakeReason())
	}
	// A settings write that needs Node wakes it (the watcher in Node).
	t.Setenv("ALMA_NODE_MAC_NOTIFICATIONS", "1")
	set(`{"routing":{"notifications":true,"mutedApps":["x"]}}`)
	for end := time.Now().Add(3 * time.Second); s.nodeIdle() && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if s.nodeIdle() || s.Child.WakeReason() != "personal notifications" {
		t.Fatalf("notifications on: Node not asked for (%q)", s.Child.WakeReason())
	}
}

func TestG38ReplyNotify(t *testing.T) {
	s, db, sent := pushServerWith(t, `
CREATE TABLE mobile_push_devices (token TEXT PRIMARY KEY, platform TEXT NOT NULL DEFAULT 'ios', environment TEXT NOT NULL DEFAULT 'production',
    device_name TEXT, app_version TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, device_id TEXT, notify_prefs TEXT);
CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT NOT NULL, metadata TEXT);
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT, metadata TEXT);
CREATE TABLE channel_mappings (id TEXT PRIMARY KEY, thread_id TEXT, is_active INTEGER, attached INTEGER NOT NULL DEFAULT 0);
INSERT INTO chat_threads (id, title, metadata) VALUES ('main', 'Alma', NULL), ('bg', 'Run', '{"personalRun":{"id":"r"}}'), ('t', 'Trip', NULL);
INSERT INTO chat_messages (id, message) VALUES ('m', '{"parts":[{"type":"text","text":"Done."}]}');
`)
	t.Setenv("ALMA_MOBILE_PUSH_IGNORE_IDLE", "1")
	s.Registry = router.New("")
	var calls []string
	g38Personal(s, &calls)
	ctx := context.Background()
	run := func(thread string) error { return s.replyNotifyGo(ctx, db, thread, "m", "") }

	writePersonalState(t, `{"settings":{"threadId":"main"}}`)
	// A state Node holds (no agent in Go): Node's.
	if err := run("t"); !errors.Is(err, errReplyNotifyNode) {
		t.Fatalf("no agent: %v", err)
	}
	s.personalAttachIdle(ctx)
	if s.Personal.Current() == nil {
		t.Fatal("not attached")
	}
	// The main conversation, its active path not read as Node reads it
	// (G218: TestG218PersonalMainReplyNotify): Node's.
	if err := run("main"); !errors.Is(err, errReplyNotifyNode) {
		t.Fatalf("main: %v", err)
	}
	// A background run: its report owns the push. Another thread: Go's.
	for _, th := range []string{"bg", "t"} {
		if err := run(th); err != nil {
			t.Fatalf("%s: %v", th, err)
		}
	}
	if len(*sent) != 1 || (*sent)[0] != "reply|Trip|Done." {
		t.Fatalf("sent %v", *sent)
	}
	if len(calls) != 0 {
		t.Fatalf("Node asked for %v", calls)
	}
	// The desktop hears of the same from the completion event.
	for _, c := range []struct {
		thread string
		source any
		want   bool
	}{
		{"bg", "dispatch", true}, {"bg", "cron", true},
		{"bg", nil, false},                 // the user's own message in the run's thread
		{"bg", "background-resume", false}, // no run is open there
		{"main", "dispatch", false}, {"t", "dispatch", false}, {"t", nil, false},
	} {
		p := &nodebridge.TurnPrepareResponse{ThreadID: c.thread, GoEntered: &nodebridge.TurnEnteredFacts{Source: c.source, HasSource: c.source != nil}}
		if got := s.finishFacts(ctx, p).ReportedInMain; got != c.want {
			t.Errorf("%s from %v: reportedInMain %v, want %v", c.thread, c.source, got, c.want)
		}
	}
}

func TestG38LocalEvent(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	db := routetest.DB(t, `CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, metadata TEXT);`)
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true}), db: db, Registry: router.New("")}
	var calls []string
	g38Personal(s, &calls)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	writePersonalState(t, `{"runs":[{"id":"r1","kind":"task","status":"running","threadId":"bg","startedAt":"`+now+`"}]}`)
	s.Personal.Node.Busy = func(id string) bool { return id == "bg" }
	s.personalAttachIdle(context.Background())
	a := s.Personal.Current()
	if a.GetRun("r1").Val("status") != "running" {
		t.Fatal("a running run was swept")
	}
	s.personalLocalEvent([]byte(`{"type":"message_added","data":{"threadId":"bg"}}`))
	s.personalLocalEvent([]byte(`{"type":"generation_stopped","data":{"threadId":"bg"}}`))
	for end := time.Now().Add(3 * time.Second); a.GetRun("r1").Val("status") == "running" && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if st := a.GetRun("r1").Val("status"); st != "failed" {
		t.Fatalf("status %v", st)
	}
}

func TestG38LocalEventThreadDeleted(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	db := routetest.DB(t, `CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, metadata TEXT);`)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title) VALUES ('main', 'Alma')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true}), db: db, Registry: router.New("")}
	var calls []string
	g38Personal(s, &calls)
	writePersonalState(t, `{"settings":{"threadId":"main","proactive":false}}`)
	s.personalAttachIdle(context.Background())
	a := s.Personal.Current()
	if a.Settings().ThreadID != "main" {
		t.Fatalf("initial threadId = %q", a.Settings().ThreadID)
	}
	s.personalLocalEvent([]byte(`{"type":"thread_deleted","data":{"id":"main"}}`))
	for end := time.Now().Add(3 * time.Second); a.Settings().ThreadID != "" && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if a.Settings().ThreadID != "" {
		t.Fatalf("threadId was not cleared on thread_deleted: %q", a.Settings().ThreadID)
	}
}
