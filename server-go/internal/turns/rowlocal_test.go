package turns

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/ptchost"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestLocalRowKillSwitch(t *testing.T) {
	if !localRowInGo() {
		t.Fatal("Go writes the first/stopped rows by default")
	}
	for _, k := range []string{"ALMA_NODE_GEN_LOCAL_ROW", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "1")
			if localRowInGo() {
				t.Fatalf("%s=1 keeps the rows in Node", k)
			}
		})
	}
}

func TestMarkPartsStopped(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"id":"m","role":"assistant","parts":[{"type":"text","text":"a","state":"streaming"},{"type":"reasoning","text":"r","state":"streaming"},` +
			`{"type":"tool-Bash","toolCallId":"c","state":"input-available","input":{}},{"type":"dynamic-tool","state":"approval-requested"},` +
			`{"type":"tool-Read","state":"output-available","output":"x"},{"type":"text","text":"b","state":"done"}],"metadata":{"k":1}}`,
			`{"id":"m","role":"assistant","parts":[{"type":"text","text":"a","state":"done"},{"type":"reasoning","text":"r","state":"done"},` +
				`{"type":"tool-Bash","toolCallId":"c","state":"output-error","input":{},"errorText":"Generation stopped"},{"type":"dynamic-tool","state":"output-error","errorText":"Generation stopped"},` +
				`{"type":"tool-Read","state":"output-available","output":"x"},{"type":"text","text":"b","state":"done"}],"metadata":{"k":1}}`},
		// Nothing to settle: the snapshot as it was.
		{`{"id":"m","parts":[{"type":"text","text":"a"}]}`, `{"id":"m","parts":[{"type":"text","text":"a"}]}`},
		{`{"id":"m","parts":[]}`, `{"id":"m","parts":[]}`},
		{`{"id":"m"}`, `{"id":"m"}`},
	}
	for _, c := range cases {
		got, ok := markPartsStopped([]byte(c.in), "Generation stopped")
		if !ok || string(got) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	if _, ok := markPartsStopped([]byte(`[1]`), "x"); ok {
		t.Error("not a message")
	}
}

func TestTotalAnnotatedReasoningSeconds(t *testing.T) {
	if s := totalAnnotatedReasoningSeconds([]byte(`{"parts":[{"type":"reasoning","reasoningDurationMs":1200},{"type":"text","reasoningDurationMs":9000},{"type":"reasoning","reasoningDurationMs":-5},{"type":"reasoning","reasoningDurationMs":300}]}`)); s == nil || *s != 1.5 {
		t.Fatalf("sum: %v", s)
	}
	if s := totalAnnotatedReasoningSeconds([]byte(`{"parts":[{"type":"reasoning","text":"r"}]}`)); s != nil {
		t.Fatalf("none: %v", *s)
	}
}

func TestAppendInsertOptions(t *testing.T) {
	if got := string(jsonx.Marshal(appendInsertOptions([]string{"a", "b"}))); got != `{"parentId":"b","slotId":null,"depth":2,"appendToActivePath":true}` {
		t.Fatal(got)
	}
	if got := string(jsonx.Marshal(appendInsertOptions(nil))); got != `{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}` {
		t.Fatal(got)
	}
	if !sameJSON([]byte(`{"a":1,"b":null}`), []byte(`{"b":null,"a":1.0}`)) || sameJSON([]byte(`{"depth":1}`), []byte(`{"depth":2}`)) {
		t.Fatal("sameJSON")
	}
}

type fakeRowStore struct{ marked []string }

func (*fakeRowStore) InsertTurnAssistant(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
	return nil, false
}
func (*fakeRowStore) StopTurnAssistant(context.Context, string, []byte) *jsonx.Object { return nil }
func (f *fakeRowStore) MarkReasoningDuration(_ context.Context, id string, s float64) bool {
	f.marked = append(f.marked, fmt.Sprintf("%s=%v", id, s))
	return true
}

func (f *fakeRowStore) MarkLoadedTools(_ context.Context, id string, tools []string) bool {
	f.marked = append(f.marked, id+"="+strings.Join(tools, ","))
	return true
}

// A reply's tools are on its row before the turn is over (GitHub #670): a
// stopped turn keeps them for the next one. Written once per row, and again
// when a ToolSearch loads more.
func TestKeepLoadedTools(t *testing.T) {
	db := routetest.DB(t, `CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT);`)
	initial := []string{"ToolSearch", "Read"}
	turnOf := func(sticky bool) (*turn, *fakeRowStore) {
		rows := &fakeRowStore{}
		r := &Runner{DB: func() *sql.DB { return db }, Threads: &fakeThreads{}, TurnRows: rows}
		p := &nodebridge.TurnPrepareResponse{TurnID: "tu", ThreadID: "th", StickyTools: sticky, InitialActiveTools: &initial,
			Tools: []nodebridge.TurnTool{{Name: "ToolSearch"}, {Name: "Read"}, {Name: "WebFetch"}}}
		return &turn{r: r, p: p, storageID: "th--a"}, rows
	}
	tr, rows := turnOf(true)
	tr.keepLoadedTools()
	if len(rows.marked) != 0 {
		t.Fatalf("written before there is a row: %v", rows.marked)
	}
	tr.rowKeepsTools.Store(true)
	tr.keepLoadedTools()
	tr.keepLoadedTools()
	tr.activated = []string{"WebFetch"}
	tr.keepLoadedTools()
	tr.keepLoadedTools()
	tr.storageID = "th--b"
	tr.keepLoadedTools()
	want := "th--a=ToolSearch,Read|th--a=ToolSearch,Read,WebFetch|th--b=ToolSearch,Read,WebFetch"
	if got := strings.Join(rows.marked, "|"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if tr, rows := turnOf(false); true {
		tr.rowKeepsTools.Store(true)
		tr.keepLoadedTools()
		if len(rows.marked) != 0 {
			t.Fatalf("without auto selection: %v", rows.marked)
		}
	}
}

// The `read` op in Go: the turn's bubble as stored, nil for none or a
// user row; Node's op without TouchPush or under the kill switch.
func TestReadRowGo(t *testing.T) {
	db := routetest.DB(t, `CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT);`)
	if _, err := db.Exec(`INSERT INTO chat_messages VALUES ('th--a', '{"id":"a","role":"assistant","parts":[{"type":"text","text":"so far"}]}'), ('th--u', '{"id":"u","role":"user","parts":[]}')`); err != nil {
		t.Fatal(err)
	}
	r := &Runner{DB: func() *sql.DB { return db }, Threads: &fakeThreads{}, TurnRows: &fakeRowStore{}}
	tr := &turn{r: r, p: &nodebridge.TurnPrepareResponse{TurnID: "tu", ThreadID: "th", TouchPush: true}, storageID: "th--a"}
	m, ok := tr.readRowGo()
	if !ok || m == nil || m.Role != "assistant" || len(m.Parts) != 1 || m.Parts[0].Text != "so far" {
		t.Fatalf("assistant row: %v %+v", ok, m)
	}
	for id, why := range map[string]string{"th--u": "a user row", "th--gone": "no row"} {
		tr.storageID = id
		if m, ok := tr.readRowGo(); !ok || m != nil {
			t.Errorf("%s: %v %+v", why, ok, m)
		}
	}
	tr.storageID = "th--a"
	tr.p.TouchPush = false
	if _, ok := tr.readRowGo(); ok {
		t.Error("without TouchPush the op's answer carries the abort: Node's")
	}
	tr.p.TouchPush = true
	t.Setenv("ALMA_NODE_GEN_LOCAL_ROW", "1")
	if _, ok := tr.readRowGo(); ok {
		t.Error("kill switch: Node's op")
	}
}

type spyRowStore struct {
	insertFn func(ctx context.Context, threadID, rowID string, stored, insertOptions []byte, reasoningSeconds *float64) (*jsonx.Object, bool)
	stopFn   func(ctx context.Context, rowID string, stored []byte) *jsonx.Object
}

func (s *spyRowStore) InsertTurnAssistant(ctx context.Context, threadID, rowID string, stored, insertOptions []byte, reasoningSeconds *float64) (*jsonx.Object, bool) {
	if s.insertFn != nil {
		return s.insertFn(ctx, threadID, rowID, stored, insertOptions, reasoningSeconds)
	}
	return nil, false
}

func (s *spyRowStore) StopTurnAssistant(ctx context.Context, rowID string, stored []byte) *jsonx.Object {
	if s.stopFn != nil {
		return s.stopFn(ctx, rowID, stored)
	}
	return nil
}

func (*spyRowStore) MarkReasoningDuration(context.Context, string, float64) bool { return true }
func (*spyRowStore) MarkLoadedTools(context.Context, string, []string) bool      { return true }

type spyBroadcaster struct {
	mu          sync.Mutex
	broadcastFn func(ctx context.Context, typ string, data any, types []string) error
	pushFrameFn func(ctx context.Context, frame []byte) error
	events      []string
}

func (s *spyBroadcaster) Broadcast(ctx context.Context, typ string, data any, types []string) error {
	s.mu.Lock()
	s.events = append(s.events, typ)
	fn := s.broadcastFn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, typ, data, types)
	}
	return nil
}

func (s *spyBroadcaster) Fence(context.Context) error { return nil }

func (s *spyBroadcaster) PushFrame(ctx context.Context, frame []byte) error {
	s.mu.Lock()
	fn := s.pushFrameFn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, frame)
	}
	return nil
}

func testBroadcastRow(t *testing.T, id, text string) *jsonx.Object {
	t.Helper()
	raw := fmt.Sprintf(`{"id":"th--%s","message":{"id":"%s","role":"assistant","parts":[{"type":"text","text":%q}]}}`, id, id, text)
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		t.Fatal("not object")
	}
	return o
}

// Part 1: row() creates its fallback ctx AFTER firstRowGo / stoppedRowGo return,
// so fallback never inherits a deadline already consumed by the local fast-path.
func TestRowFallbackFreshCtxAfterLocalSlowPath(t *testing.T) {
	db := routetest.DB(t, "")
	insertOpts := json.RawMessage(`{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}`)

	t.Run("first", func(t *testing.T) {
		var afterLocal time.Time
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				time.Sleep(60 * time.Millisecond)
				afterLocal = time.Now()
				return nil, false
			},
		}
		var fallbackDL time.Time
		b := &spyRowBridge{}
		b.turnRows = func(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == RowTouch {
				return &nodebridge.TurnRowResponse{InsertOptions: insertOpts}, nil
			}
			fallbackDL, _ = ctx.Deadline()
			return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"fallback"}]`)}, nil
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: &spyBroadcaster{}, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi"}]}`)
		if _, err := tr.row(nodebridge.RowFirst, body, false); err != nil {
			t.Fatalf("row(first): %v", err)
		}
		if fallbackDL.Before(afterLocal.Add(bridgeCallTimeout)) {
			t.Fatalf("row(first) fallback ctx inherited pre-fastpath deadline: dl-afterLocal=%v < %v", fallbackDL.Sub(afterLocal), bridgeCallTimeout)
		}
	})

	t.Run("stopped", func(t *testing.T) {
		var afterLocal time.Time
		rows := &spyRowStore{
			stopFn: func(context.Context, string, []byte) *jsonx.Object {
				time.Sleep(60 * time.Millisecond)
				afterLocal = time.Now()
				return nil
			},
		}
		var fallbackDL time.Time
		b := &spyRowBridge{}
		b.turnRows = func(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			fallbackDL, _ = ctx.Deadline()
			return &nodebridge.TurnRowResponse{}, nil
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: &spyBroadcaster{}, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi","state":"streaming"}]}`)
		if _, err := tr.row(nodebridge.RowStopped, body, false); err != nil {
			t.Fatalf("row(stopped): %v", err)
		}
		if fallbackDL.Before(afterLocal.Add(bridgeCallTimeout)) {
			t.Fatalf("row(stopped) fallback ctx inherited pre-fastpath deadline: dl-afterLocal=%v < %v", fallbackDL.Sub(afterLocal), bridgeCallTimeout)
		}
	})
}

// Part 2a: firstRowGo and stoppedRowGo give Threads.Broadcast a fresh
// broadcastTimeout context instead of reusing the DB/touch ctx.
func TestLocalRowFreshBroadcastCtx(t *testing.T) {
	db := routetest.DB(t, "")
	insertOpts := json.RawMessage(`{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}`)

	t.Run("firstRowGo", func(t *testing.T) {
		var insertDL, broadcastDL time.Time
		var hasBDL bool
		rows := &spyRowStore{
			insertFn: func(ctx context.Context, _, _ string, _, _ []byte, _ *float64) (*jsonx.Object, bool) {
				insertDL, _ = ctx.Deadline()
				return testBroadcastRow(t, "a", "hello"), true
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(ctx context.Context, typ string, _ any, _ []string) error {
				if typ == "message_added" {
					broadcastDL, hasBDL = ctx.Deadline()
				}
				return nil
			},
		}
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == RowTouch {
				return &nodebridge.TurnRowResponse{InsertOptions: insertOpts}, nil
			}
			t.Fatalf("unexpected TurnRow op %s", req.Op)
			return nil, nil
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: th, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hello"}]}`)
		before := time.Now()
		resp, ok := tr.firstRowGo(body, false)
		if !ok || resp == nil {
			t.Fatalf("firstRowGo = (%v, %v), want ok", resp, ok)
		}
		if !hasBDL || broadcastDL.Equal(insertDL) || broadcastDL.After(before.Add(broadcastTimeout+time.Second)) {
			t.Fatalf("firstRowGo Broadcast reused DB ctx: insertDL-before=%v broadcastDL-before=%v (want <= %v)",
				insertDL.Sub(before), broadcastDL.Sub(before), broadcastTimeout)
		}
	})

	t.Run("stoppedRowGo", func(t *testing.T) {
		var stopDL, broadcastDL time.Time
		var hasBDL bool
		rows := &spyRowStore{
			stopFn: func(ctx context.Context, _ string, _ []byte) *jsonx.Object {
				stopDL, _ = ctx.Deadline()
				return testBroadcastRow(t, "a", "stopped")
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(ctx context.Context, typ string, _ any, _ []string) error {
				if typ == "message_updated" {
					broadcastDL, hasBDL = ctx.Deadline()
				}
				return nil
			},
		}
		r := &Runner{Bridge: &spyRowBridge{}, DB: func() *sql.DB { return db }, Threads: th, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi","state":"streaming"}]}`)
		before := time.Now()
		if !tr.stoppedRowGo(body) {
			t.Fatal("stoppedRowGo returned false, want true")
		}
		if !hasBDL || broadcastDL.Equal(stopDL) || broadcastDL.After(before.Add(broadcastTimeout+time.Second)) {
			t.Fatalf("stoppedRowGo Broadcast reused DB ctx: stopDL-before=%v broadcastDL-before=%v (want <= %v)",
				stopDL.Sub(before), broadcastDL.Sub(before), broadcastTimeout)
		}
	})

	t.Run("slow_db_insert_exceeding_initial_timeout_still_broadcasts_and_succeeds", func(t *testing.T) {
		oldBridge, oldBroadcast := bridgeCallTimeout, broadcastTimeout
		bridgeCallTimeout = 40 * time.Millisecond
		broadcastTimeout = 500 * time.Millisecond
		defer func() {
			bridgeCallTimeout = oldBridge
			broadcastTimeout = oldBroadcast
		}()

		var insertCtxErr, broadcastCtxErr error
		rows := &spyRowStore{
			insertFn: func(ctx context.Context, _, _ string, _, _ []byte, _ *float64) (*jsonx.Object, bool) {
				<-ctx.Done()
				insertCtxErr = ctx.Err()
				return testBroadcastRow(t, "a", "slow-insert"), true
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(ctx context.Context, typ string, _ any, _ []string) error {
				if typ == "message_added" {
					broadcastCtxErr = ctx.Err()
					return ctx.Err()
				}
				return nil
			},
		}
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == RowTouch {
				return &nodebridge.TurnRowResponse{InsertOptions: insertOpts}, nil
			}
			t.Fatalf("unexpected fallback TurnRow op %s when Broadcast should succeed in Go", req.Op)
			return nil, nil
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: th, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"slow-insert"}]}`)
		resp, ok := tr.firstRowGo(body, false)
		if !errors.Is(insertCtxErr, context.DeadlineExceeded) {
			t.Fatalf("expected insert ctx to expire, got %v", insertCtxErr)
		}
		if broadcastCtxErr != nil {
			t.Fatalf("Broadcast received expired ctx: %v", broadcastCtxErr)
		}
		if !ok || resp == nil || string(resp.Parts) != `[{"type":"text","text":"slow-insert"}]` {
			t.Fatalf("firstRowGo = (%v, %v), want ok with slow-insert parts", resp, ok)
		}
	})

	t.Run("row_fallback_after_local_fastpath_exceeds_bridge_timeout_gets_live_ctx", func(t *testing.T) {
		oldBridge := bridgeCallTimeout
		bridgeCallTimeout = 40 * time.Millisecond
		defer func() { bridgeCallTimeout = oldBridge }()

		rows := &spyRowStore{
			insertFn: func(ctx context.Context, _, _ string, _, _ []byte, _ *float64) (*jsonx.Object, bool) {
				<-ctx.Done()
				return nil, false
			},
		}
		var fallbackErr error
		b := &spyRowBridge{}
		b.turnRows = func(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == RowTouch {
				return &nodebridge.TurnRowResponse{InsertOptions: insertOpts}, nil
			}
			fallbackErr = ctx.Err()
			return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"fallback-live"}]`)}, ctx.Err()
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: &spyBroadcaster{}, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"},
			storageID: "th--a",
		}
		body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi"}]}`)
		resp, err := tr.row(nodebridge.RowFirst, body, false)
		if err != nil || fallbackErr != nil {
			t.Fatalf("row(first) fallback got err=%v fallbackCtxErr=%v", err, fallbackErr)
		}
		if string(resp.Parts) != `[{"type":"text","text":"fallback-live"}]` {
			t.Fatalf("parts = %s, want fallback-live", resp.Parts)
		}
	})
}

// Part 2b + Part 3: Broadcast lock timeout after SQLite commit in firstRowGo.
func TestFirstRowGoBroadcastLockTimeoutPostCommit(t *testing.T) {
	db := routetest.DB(t, "")
	insertOpts := json.RawMessage(`{"parentId":null,"slotId":null,"depth":0,"appendToActivePath":true}`)
	lockErr := errors.New("failed to write msg: failed to acquire lock: context deadline exceeded")
	body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hello"}]}`)

	t.Run("ws_err_not_pushed_falls_back_to_http_and_succeeds", func(t *testing.T) {
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				return testBroadcastRow(t, "a", "hello"), true
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(context.Context, string, any, []string) error { return lockErr },
		}
		var httpFirstCalls int
		b := &spyRowBridge{}
		b.turnRows = func(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if ctx.Err() != nil {
				t.Errorf("HTTP fallback got dead ctx: %v", ctx.Err())
			}
			if req.Op == nodebridge.RowFirst {
				httpFirstCalls++
				return &nodebridge.TurnRowResponse{
					Parts:         json.RawMessage(`[{"type":"text","text":"from-http"}]`),
					InjectedParts: json.RawMessage(`[{"type":"text","text":"inj"}]`),
				}, nil
			}
			return &nodebridge.TurnRowResponse{}, nil
		}
		r := &Runner{
			Bridge:   b,
			DB:       func() *sql.DB { return db },
			Threads:  th,
			TurnRows: rows,
			PushCall: func(_ context.Context, _ string, reqBody, out any) error {
				rr := reqBody.(nodebridge.TurnRowRequest)
				if rr.Op == RowTouch {
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{InsertOptions: insertOpts})
					return json.Unmarshal(raw, out)
				}
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, context.DeadlineExceeded)
			},
		}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", RowPush: true},
			storageID: "th--a",
		}
		resp, err := tr.row(nodebridge.RowFirst, body, false)
		if err != nil {
			t.Fatalf("row(first) after broadcast lock timeout failed: %v", err)
		}
		if httpFirstCalls != 1 {
			t.Fatalf("httpFirstCalls = %d, want 1", httpFirstCalls)
		}
		if string(resp.Parts) != `[{"type":"text","text":"from-http"}]` {
			t.Fatalf("parts = %s, want from-http", resp.Parts)
		}
	})

	t.Run("ws_and_http_both_fail_after_commit_survives_with_committed_parts", func(t *testing.T) {
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				return testBroadcastRow(t, "a", "hello"), true
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(context.Context, string, any, []string) error { return lockErr },
		}
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, _ nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			return nil, errors.New("http bridge unavailable")
		}
		r := &Runner{
			Bridge:   b,
			DB:       func() *sql.DB { return db },
			Threads:  th,
			TurnRows: rows,
			PushCall: func(_ context.Context, _ string, reqBody, out any) error {
				rr := reqBody.(nodebridge.TurnRowRequest)
				if rr.Op == RowTouch {
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{InsertOptions: insertOpts})
					return json.Unmarshal(raw, out)
				}
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, context.DeadlineExceeded)
			},
		}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", RowPush: true},
			storageID: "th--a",
		}
		resp, err := tr.row(nodebridge.RowFirst, body, false)
		if err != nil {
			t.Fatalf("committed row must survive fallback failure, got err: %v", err)
		}
		if string(resp.Parts) != `[{"type":"text","text":"hello"}]` {
			t.Fatalf("parts = %s, want committed parts", resp.Parts)
		}
	})

	t.Run("insert_nil_row_written_true_fallback_fails_survives_with_committed_parts", func(t *testing.T) {
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				return nil, true
			},
		}
		var httpFirstCalls int
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == nodebridge.RowFirst {
				httpFirstCalls++
			}
			return nil, errors.New("http bridge unavailable")
		}
		r := &Runner{
			Bridge:   b,
			DB:       func() *sql.DB { return db },
			Threads:  &spyBroadcaster{},
			TurnRows: rows,
			PushCall: func(_ context.Context, _ string, reqBody, out any) error {
				rr := reqBody.(nodebridge.TurnRowRequest)
				if rr.Op == RowTouch {
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{InsertOptions: insertOpts})
					return json.Unmarshal(raw, out)
				}
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, context.DeadlineExceeded)
			},
		}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", RowPush: true},
			storageID: "th--a",
		}
		resp, err := tr.row(nodebridge.RowFirst, body, false)
		if err != nil {
			t.Fatalf("committed row with nil BroadcastRow must survive fallback failure, got err: %v", err)
		}
		if httpFirstCalls != 1 {
			t.Fatalf("httpFirstCalls = %d, want 1", httpFirstCalls)
		}
		if string(resp.Parts) != `[{"type":"text","text":"hello"}]` {
			t.Fatalf("parts = %s, want committed parts", resp.Parts)
		}
	})

	t.Run("insert_nil_row_written_true_fallback_succeeds", func(t *testing.T) {
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				return nil, true
			},
		}
		var httpFirstCalls int
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == nodebridge.RowFirst {
				httpFirstCalls++
				return &nodebridge.TurnRowResponse{
					Parts:         json.RawMessage(`[{"type":"text","text":"node-finished"}]`),
					InjectedParts: json.RawMessage(`[{"type":"text","text":"inj"}]`),
				}, nil
			}
			return &nodebridge.TurnRowResponse{}, nil
		}
		r := &Runner{
			Bridge:   b,
			DB:       func() *sql.DB { return db },
			Threads:  &spyBroadcaster{},
			TurnRows: rows,
			PushCall: func(_ context.Context, _ string, reqBody, out any) error {
				rr := reqBody.(nodebridge.TurnRowRequest)
				if rr.Op == RowTouch {
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{InsertOptions: insertOpts})
					return json.Unmarshal(raw, out)
				}
				return nodebridge.ErrNotPushed
			},
		}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", RowPush: true},
			storageID: "th--a",
		}
		resp, err := tr.row(nodebridge.RowFirst, body, false)
		if err != nil {
			t.Fatalf("row(first) after (nil, true) fallback failed: %v", err)
		}
		if httpFirstCalls != 1 || string(resp.Parts) != `[{"type":"text","text":"node-finished"}]` {
			t.Fatalf("httpFirstCalls=%d parts=%s", httpFirstCalls, resp.Parts)
		}
	})

	t.Run("written_false_and_fallback_fails_still_returns_error", func(t *testing.T) {
		rows := &spyRowStore{
			insertFn: func(context.Context, string, string, []byte, []byte, *float64) (*jsonx.Object, bool) {
				return nil, false
			},
		}
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, _ nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			return nil, errors.New("node insert failed")
		}
		r := &Runner{
			Bridge:   b,
			DB:       func() *sql.DB { return db },
			Threads:  &spyBroadcaster{},
			TurnRows: rows,
			PushCall: func(_ context.Context, _ string, reqBody, out any) error {
				rr := reqBody.(nodebridge.TurnRowRequest)
				if rr.Op == RowTouch {
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{InsertOptions: insertOpts})
					return json.Unmarshal(raw, out)
				}
				return nodebridge.ErrNotPushed
			},
		}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", RowPush: true},
			storageID: "th--a",
		}
		if _, err := tr.row(nodebridge.RowFirst, body, false); err == nil {
			t.Fatal("expected error when written == false and fallback fails")
		}
	})
}

// Part 4: ptc_inner_call Broadcast and overhead_remembered PushFrame carry bounded timeouts.
func TestSendUpstreamCallersHaveBoundedTimeout(t *testing.T) {
	t.Run("ptc_inner_call", func(t *testing.T) {
		var deadlines []time.Duration
		th := &spyBroadcaster{
			broadcastFn: func(ctx context.Context, typ string, _ any, _ []string) error {
				if typ != "ptc_inner_call" {
					return nil
				}
				dl, ok := ctx.Deadline()
				if !ok {
					t.Errorf("ptc_inner_call Broadcast called without deadline")
					return nil
				}
				deadlines = append(deadlines, time.Until(dl))
				return nil
			},
		}
		tr := &turn{r: &Runner{Threads: th}, p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"}}
		tr.ptcAnswer(context.Background(), ptchost.Context{ThreadID: "th", ParentToolCallID: "tc1"},
			ptcCall{name: "Read"}, time.Now(), ptcOutcome{result: "ok"})
		if len(deadlines) != 2 {
			t.Fatalf("got %d bounded ptc_inner_call broadcasts, want 2", len(deadlines))
		}
		for i, rem := range deadlines {
			if rem <= 0 || rem > broadcastTimeout+time.Second {
				t.Errorf("broadcast %d deadline rem=%v, want within broadcastTimeout (%v)", i, rem, broadcastTimeout)
			}
		}
	})

	t.Run("overhead_remembered", func(t *testing.T) {
		var gotDL time.Duration
		var hasDL bool
		th := &spyBroadcaster{
			pushFrameFn: func(ctx context.Context, _ []byte) error {
				dl, ok := ctx.Deadline()
				hasDL = ok
				if ok {
					gotDL = time.Until(dl)
				}
				return nil
			},
		}
		r := &Runner{
			Threads:          th,
			RememberOverhead: func(context.Context, string, float64) error { return nil },
		}
		tr := &turn{r: r, p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th"}}
		rem := tr.overheadRememberer()
		if rem == nil {
			t.Fatal("overheadRememberer = nil")
		}
		if !rem(context.Background(), 4096) {
			t.Fatal("overheadRememberer returned false")
		}
		if !hasDL || gotDL <= 0 || gotDL > bridgeCallTimeout+time.Second {
			t.Fatalf("overhead_remembered PushFrame deadline hasDL=%v rem=%v, want within bridgeCallTimeout (%v)", hasDL, gotDL, bridgeCallTimeout)
		}
	})
}

func TestStoppedRowGoNodeLessBroadcastFailure(t *testing.T) {
	db := routetest.DB(t, "")
	lockErr := errors.New("failed to write msg: failed to acquire lock: context deadline exceeded")
	body := json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi","state":"streaming"}]}`)

	t.Run("nodeless_returns_true_without_falling_through_to_localBridge", func(t *testing.T) {
		rows := &spyRowStore{
			stopFn: func(context.Context, string, []byte) *jsonx.Object {
				return testBroadcastRow(t, "a", "hi")
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(context.Context, string, any, []string) error { return lockErr },
		}
		r := &Runner{DB: func() *sql.DB { return db }, Threads: th, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", NodeLess: true},
			storageID: "th--a",
		}
		if !tr.stoppedRowGo(body) {
			t.Fatal("stoppedRowGo returned false on NodeLess after StopTurnAssistant committed; want true")
		}
		if _, err := tr.row(nodebridge.RowStopped, body, false); err != nil {
			t.Fatalf("row(stopped) on NodeLess returned err=%v (must not fall through to ErrNodeLess)", err)
		}
	})

	t.Run("with_node_falls_back_to_node_on_broadcast_error", func(t *testing.T) {
		rows := &spyRowStore{
			stopFn: func(context.Context, string, []byte) *jsonx.Object {
				return testBroadcastRow(t, "a", "hi")
			},
		}
		th := &spyBroadcaster{
			broadcastFn: func(context.Context, string, any, []string) error { return lockErr },
		}
		var stoppedFallbackCalls int
		b := &spyRowBridge{}
		b.turnRows = func(_ context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if req.Op == nodebridge.RowStopped {
				stoppedFallbackCalls++
			}
			return &nodebridge.TurnRowResponse{}, nil
		}
		r := &Runner{Bridge: b, DB: func() *sql.DB { return db }, Threads: th, TurnRows: rows}
		tr := &turn{
			r:         r,
			p:         &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th", NodeLess: false},
			storageID: "th--a",
		}
		if _, err := tr.row(nodebridge.RowStopped, body, false); err != nil {
			t.Fatalf("row(stopped) with Node fallback failed: %v", err)
		}
		if stoppedFallbackCalls != 1 {
			t.Fatalf("stoppedFallbackCalls = %d, want 1", stoppedFallbackCalls)
		}
	})
}
