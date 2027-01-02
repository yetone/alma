package personal

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

// g38Rec records what a NodeHost wired as the server wires it for a
// Go-attached agent (g38Setup) did: Node ops (calls), LocalSync types (syncs).
type g38Rec struct {
	mu     sync.Mutex
	calls  []string
	syncs  []string
	states int
}

func (r *g38Rec) add(to *[]string, s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*to = append(*to, s)
}

func (r *g38Rec) get(from *[]string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), *from...)
}

func g38Setup(t *testing.T, state string) (*Service, *NodeHost, *g38Rec, string, *bool) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE chat_threads (id TEXT PRIMARY KEY, title TEXT, metadata TEXT);
		INSERT INTO chat_threads (id, title, metadata) VALUES ('main', 'Alma', NULL), ('bg', 'Run', '{"personalRun":{"id":"r3"}}')`); err != nil {
		t.Fatal(err)
	}
	rec := &g38Rec{}
	idle := true
	h := &NodeHost{
		DB: func() *sql.DB { return db },
		Call: func(_ context.Context, body any, _ bool) (any, error) {
			rec.add(&rec.calls, body.(*jsonx.Object).Val("op").(string))
			return nil, nil
		},
		Idle:           func() bool { return idle },
		Busy:           func(id string) bool { return id == "busy" },
		LocalSync:      func(typ string, _ any) { rec.add(&rec.syncs, typ) },
		OnPendingState: func(*jsonx.Object) { rec.mu.Lock(); rec.states++; rec.mu.Unlock() },
		IdleHerdrChats: func(context.Context) ([]any, bool) { return []any{}, true },
	}
	svc := &Service{Node: h}
	h.Pending = svc.Pending
	return svc, h, rec, dir, &idle
}

func g38Wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The clients are told which conversation is the main one now, so a phone on
// another goes along (GitHub: alma-releases#1160).
func TestStateChangedNamesTheMainConversation(t *testing.T) {
	for snapshot, want := range map[*jsonx.Object]string{
		obj("settings", obj("threadId", "new")): `{"mainThreadId":"new"}`,
		obj("settings", obj()):                  `{}`,
		obj():                                   `{}`,
	} {
		if got := jsonx.MarshalString(stateChangedData(snapshot)); got != want {
			t.Errorf("told %s, want %s", got, want)
		}
	}
}

func TestG38AttachIdle(t *testing.T) {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	svc, h, rec, dir, _ := g38Setup(t, `{"settings":{"threadId":"main"},"runs":[
		{"id":"r1","status":"running","threadId":"busy","startedAt":"`+now+`"},
		{"id":"r2","status":"running","threadId":"gone","startedAt":"`+now+`"}]}`)
	ctx := context.Background()
	if svc.Started() || svc.Pending() {
		t.Fatal("started before attach")
	}
	a := svc.AttachIdle(ctx, dir)
	if a == nil || svc.Current() != a || !svc.Started() || !svc.Pending() || svc.NodeStarted() {
		t.Fatal("not attached")
	}
	if svc.AttachIdle(ctx, dir) != nil {
		t.Fatal("attached twice")
	}
	// The run a Go turn still carries runs on; the other one ended with the app.
	if a.GetRun("r1").Val("status") != "running" || a.GetRun("r2").Val("status") != "failed" {
		t.Fatalf("runs %v %v", a.GetRun("r1").Val("status"), a.GetRun("r2").Val("status"))
	}
	g38Wait(t, "personal_state_changed in Go's hub", func() bool {
		for _, s := range rec.get(&rec.syncs) {
			if s == "personal_state_changed" {
				return true
			}
		}
		return false
	})
	// The main conversation is gated and told its role without Node.
	if !svc.DirectBlocked(ctx, "main", "") || svc.DirectBlocked(ctx, "other", "") {
		t.Fatal("DirectBlocked")
	}
	if c, ok := a.ContextFor(ctx, "main", ""); !ok || c != MainThreadContextText(nil, false) {
		t.Fatalf("context %q", c)
	}
	if !a.OwnsNotification(ctx, "bg") || a.OwnsNotification(ctx, "main") || a.OwnsNotification(ctx, "other") {
		t.Fatal("OwnsNotification")
	}
	if got := rec.get(&rec.calls); len(got) != 0 {
		t.Fatalf("Node asked for %v", got)
	}

	// Node's start finds the agent Go attached.
	v, err := svc.Op(ctx, obj("op", "start", "dir", dir))
	snap, _ := jsonx.AsObject(v)
	if err != nil || snap == nil || snap.Val("seq") == nil || svc.Current() != a || svc.Pending() || !svc.NodeStarted() {
		t.Fatalf("start: %v %v", v, err)
	}
	// From here Node hears the agent's changes.
	h.StateChanged(a.Snapshot())
	g38Wait(t, "stateChanged to Node", func() bool {
		for _, c := range rec.get(&rec.calls) {
			if c == "stateChanged" {
				return true
			}
		}
		return false
	})
	if a.GetRun("r1").Val("status") != "running" {
		t.Fatal("start swept the runs again")
	}
}

func TestG38HostWhileWaking(t *testing.T) {
	svc, h, rec, dir, idle := g38Setup(t, `{}`)
	ctx := context.Background()
	a := svc.AttachIdle(ctx, dir)
	if h.IsGenerating(ctx, "busy") != true || h.IsGenerating(ctx, "x") || h.HerdrAvailable(ctx) {
		t.Fatal("idle answers")
	}
	if len(rec.get(&rec.calls)) != 0 {
		t.Fatal("asked Node while idle")
	}
	// Node asked for: its answers, but IsGenerating stays Go's registry's
	// (G255) unless the kill switch asks Node.
	*idle = false
	if h.IsGenerating(ctx, "busy") != true || h.IsGenerating(ctx, "x") {
		t.Fatal("awake: registry answers")
	}
	h.HerdrAvailable(ctx)
	t.Setenv("ALMA_NODE_PERSONAL_GENERATING", "1")
	h.IsGenerating(ctx, "x")
	if got := rec.get(&rec.calls); len(got) != 2 || got[0] != "herdrAvailable" || got[1] != "isGenerating" {
		t.Fatalf("calls %v", got)
	}

	// Node's start while an op holds the agent: the last snapshot answers.
	old := bootSnapshotWait
	bootSnapshotWait = 50 * time.Millisecond
	defer func() { bootSnapshotWait = old }()
	last := a.Snapshot()
	h.last.Store(last)
	a.mu.Lock()
	v, err := svc.Op(ctx, obj("op", "start", "dir", dir))
	a.mu.Unlock()
	if err != nil || v != last {
		t.Fatalf("start under the lock: %v %v", v, err)
	}
}

func TestG38WaitNode(t *testing.T) {
	svc, _, _, dir, _ := g38Setup(t, `{}`)
	svc.AttachIdle(context.Background(), dir)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if svc.WaitNode(ctx) {
		t.Fatal("WaitNode without a start")
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		_, _ = svc.Op(context.Background(), obj("op", "start", "dir", dir))
	}()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	if !svc.WaitNode(ctx2) || svc.Pending() {
		t.Fatal("start not seen")
	}
	// GiveUp ends the wait of an agent whose start never comes.
	svc2, _, _, dir2, _ := g38Setup(t, `{}`)
	svc2.AttachIdle(context.Background(), dir2)
	svc2.GiveUp()
	if svc2.Pending() || !svc2.WaitNode(context.Background()) {
		t.Fatal("GiveUp")
	}
}
