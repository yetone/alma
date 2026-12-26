package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/wshub"
)

type capturedReplyNotify struct {
	Op        string
	ThreadID  string
	MessageID string
	Overview  string
}

func startFakeReplyNotifyUpstream(t *testing.T) (wsURL string, frames chan capturedReplyNotify) {
	t.Helper()
	frames = make(chan capturedReplyNotify, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			v, err := jsonx.Parse(data)
			if err != nil {
				continue
			}
			o, ok := jsonx.AsObject(v)
			if !ok {
				continue
			}
			op, _ := o.Val("op").(string)
			tid, _ := o.Val("threadId").(string)
			mid, _ := o.Val("messageId").(string)
			ov, _ := o.Val("overview").(string)
			frames <- capturedReplyNotify{Op: op, ThreadID: tid, MessageID: mid, Overview: ov}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), frames
}

func cronReplyNotifyDB(t *testing.T, withPhone bool) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, is_generating, metadata, created_at, updated_at) VALUES ('main', 'Alma', 0, '{"activePath":["u1"]}', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, metadata, slot_id, created_at, updated_at) VALUES ('u1', 'main', '{"id":"u1","role":"user","parts":[{"type":"text","text":"remind me"}]}', '2026-01-01T00:00:00.000Z', '{}', 'u1', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if withPhone {
		if _, err := db.Exec(`INSERT INTO mobile_push_devices (token, platform, environment, created_at, updated_at) VALUES (?, 'ios', 'production', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`, strings.Repeat("a", 64)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// TestCronReplyNotifyColdStartWakesAndWaitsForUpstream verifies the cold-start
// main-cron path: Go is up while lazy Node is still idle and /ws/threads has no
// upstream yet. CronPost writes the chat row, releases BeginWrite before notify,
// wakes Node on demand, waits for /ws/threads upstream readiness, and forwards
// exactly one reply_notify frame.
func TestCronReplyNotifyColdStartWakesAndWaitsForUpstream(t *testing.T) {
	wsURL, frames := startFakeReplyNotifyUpstream(t)
	db := cronReplyNotifyDB(t, true)

	// readyCh releases when Demand wakes the lazy child (simulating Node booting).
	readyCh := make(chan struct{})
	var wakeOnce sync.Once
	var wakeReasons []string
	var wakeMu sync.Mutex

	child := nodechild.New(nodechild.Config{
		Lazy: true,
		OnWake: func(reason string) {
			wakeMu.Lock()
			wakeReasons = append(wakeReasons, reason)
			wakeMu.Unlock()
			wakeOnce.Do(func() {
				// Simulate Node becoming healthy shortly after wake.
				time.AfterFunc(25*time.Millisecond, func() { close(readyCh) })
			})
		},
	})
	waitNode := func(ctx context.Context) error {
		select {
		case <-readyCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	th := threads.New(func() string { return wsURL }, "secret", waitNode, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go th.Channel.RunUpstream(ctx)

	s := &Server{
		Child:   child,
		Threads: th,
		db:      db,
		// NativePower intentionally nil: cold start before desktop idle feed must
		// NOT suppress waking Node; Node's userIsAtDesk() decides idle state.
		NativePower: nil,
		notifyWake: func(reason string) func(context.Context) error {
			return func(wctx context.Context) error {
				sNeed := child.Demand
				sNeed(reason)
				return waitNode(wctx)
			}
		},
	}

	// Confirm cold-start precondition: Node is idle and upstream is down.
	if !s.nodeIdle() {
		t.Fatal("expected lazy Node to start idle")
	}
	if err := th.PushReplyNotify(ctx, "main", "probe"); !errors.Is(err, wshub.ErrUpstreamDown) {
		t.Fatalf("expected ErrUpstreamDown before wake, got %v", err)
	}

	var lockHeldDuringNotify bool
	var writeOpen atomic.Bool
	ths := &threadshttp.Service{
		DB:      s.DB,
		Busy:    func(string) bool { return false },
		Reindex: func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
		BeginWrite: func(string) (func(), bool) {
			writeOpen.Store(true)
			return func() { writeOpen.Store(false) }, true
		},
	}

	notify := func(nctx context.Context, threadID, messageID string) error {
		lockHeldDuringNotify = writeOpen.Load()
		return s.cronReplyNotify(nctx, threadID, messageID)
	}

	metaV, err := jsonx.Parse([]byte(`{"type":"routine","jobId":"j1","runId":"r1","title":"Morning check","threadId":"side-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	push := func(context.Context, string, any) error { return nil }
	pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
	defer pcancel()
	id, err := ths.CronPost(pctx, "main", "Reminder: stand up and stretch", metaV.(*jsonx.Object), nil, nil, push, notify)
	if err != nil {
		t.Fatalf("CronPost: %v", err)
	}
	rowID, _ := id.(string)
	if !strings.HasPrefix(rowID, "main--") {
		t.Fatalf("unexpected row id %v", id)
	}
	if lockHeldDuringNotify {
		t.Fatal("BeginWrite lock was still held while reply notification ran")
	}

	// Verify Node was woken on demand with the cron reason.
	wakeMu.Lock()
	gotReasons := append([]string(nil), wakeReasons...)
	wakeMu.Unlock()
	if len(gotReasons) != 1 || gotReasons[0] != "cron reply notify" {
		t.Fatalf("wake reasons = %v, want [cron reply notify]", gotReasons)
	}
	if s.nodeIdle() {
		t.Fatal("expected Node to be demanded after cold-start notification")
	}

	// Verify exactly one reply_notify frame reached upstream.
	select {
	case f := <-frames:
		if f.Op != "reply_notify" || f.ThreadID != "main" || f.MessageID != rowID {
			t.Fatalf("unexpected frame: %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reply_notify frame")
	}
	select {
	case extra := <-frames:
		t.Fatalf("unexpected duplicate frame: %+v", extra)
	case <-time.After(80 * time.Millisecond):
	}

	// Verify only 1 new assistant row was written to chat_messages.
	var totalRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE thread_id = 'main'`).Scan(&totalRows); err != nil {
		t.Fatal(err)
	}
	if totalRows != 2 { // u1 + rowID
		t.Fatalf("chat_messages count = %d, want 2", totalRows)
	}
}

// TestCronReplyNotifyAlreadyConnectedNoWake verifies that when /ws/threads
// upstream is already connected, cronReplyNotify sends immediately with zero
// wake or wait calls.
func TestCronReplyNotifyAlreadyConnectedNoWake(t *testing.T) {
	wsURL, frames := startFakeReplyNotifyUpstream(t)
	db := cronReplyNotifyDB(t, true)

	th := threads.New(func() string { return wsURL }, "secret", nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go th.Channel.RunUpstream(ctx)

	wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
	defer wcancel()
	if err := th.Channel.WaitUpstream(wctx); err != nil {
		t.Fatalf("upstream did not connect: %v", err)
	}

	var wakeCalled atomic.Int32
	child := nodechild.New(nodechild.Config{
		Lazy:   true,
		OnWake: func(string) { wakeCalled.Add(1) },
	})
	s := &Server{Child: child, Threads: th, db: db}

	if err := s.cronReplyNotify(ctx, "main", "main--connected-1"); err != nil {
		t.Fatalf("cronReplyNotify: %v", err)
	}
	if wakeCalled.Load() != 0 {
		t.Fatalf("wake called %d times on already-connected upstream, want 0", wakeCalled.Load())
	}
	select {
	case f := <-frames:
		if f.Op != "reply_notify" || f.ThreadID != "main" || f.MessageID != "main--connected-1" {
			t.Fatalf("unexpected frame: %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reply_notify frame")
	}
}

// TestPushReplyNotifyTransientPreSendRetry verifies bounded retry on pre-send
// ErrUpstreamDown transient failures, succeeding on the final allowed attempt.
func TestPushReplyNotifyTransientPreSendRetry(t *testing.T) {
	origBackoff := replyNotifyRetryBackoff
	origWait := replyNotifyUpstreamWait
	replyNotifyRetryBackoff = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	replyNotifyUpstreamWait = 100 * time.Millisecond
	t.Cleanup(func() {
		replyNotifyRetryBackoff = origBackoff
		replyNotifyUpstreamWait = origWait
	})

	var sendCalls, wakeCalls, waitCalls int
	err := pushReplyNotifyReliable(
		context.Background(),
		func(context.Context) error { wakeCalls++; return nil },
		func(context.Context) error { waitCalls++; return nil },
		func(context.Context) error {
			sendCalls++
			if sendCalls < 3 {
				return wshub.ErrUpstreamDown
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if sendCalls != 3 || wakeCalls != 2 || waitCalls != 2 {
		t.Fatalf("calls send=%d wake=%d wait=%d, want 3/2/2", sendCalls, wakeCalls, waitCalls)
	}
}

// TestPushReplyNotifyFailuresAndIndependentLog verifies:
// 1) Exhausted ErrUpstreamDown retries return an explicit error after bounded attempts.
// 2) nodechild.ErrStopped stops immediately without futile retries.
// 3) CronPost logs notification failures independently while keeping the written row.
func TestPushReplyNotifyFailuresAndIndependentLog(t *testing.T) {
	origBackoff := replyNotifyRetryBackoff
	origWait := replyNotifyUpstreamWait
	replyNotifyRetryBackoff = []time.Duration{5 * time.Millisecond}
	replyNotifyUpstreamWait = 20 * time.Millisecond
	t.Cleanup(func() {
		replyNotifyRetryBackoff = origBackoff
		replyNotifyUpstreamWait = origWait
	})

	t.Run("exhausted upstream down", func(t *testing.T) {
		var sendCalls, wakeCalls, waitCalls int
		err := pushReplyNotifyReliable(
			context.Background(),
			func(context.Context) error { wakeCalls++; return nil },
			func(context.Context) error { waitCalls++; return nil },
			func(context.Context) error { sendCalls++; return wshub.ErrUpstreamDown },
		)
		if !errors.Is(err, wshub.ErrUpstreamDown) {
			t.Fatalf("err = %v, want wrapped ErrUpstreamDown", err)
		}
		if sendCalls != replyNotifyMaxAttempts || wakeCalls != replyNotifyMaxAttempts-1 || waitCalls != replyNotifyMaxAttempts-1 {
			t.Fatalf("calls send=%d wake=%d wait=%d", sendCalls, wakeCalls, waitCalls)
		}
	})

	t.Run("wait upstream timeout bounded", func(t *testing.T) {
		var waitCalls int
		err := pushReplyNotifyReliable(
			context.Background(),
			func(context.Context) error { return nil },
			func(ctx context.Context) error {
				waitCalls++
				<-ctx.Done()
				return ctx.Err()
			},
			func(context.Context) error { return wshub.ErrUpstreamDown },
		)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		if waitCalls != replyNotifyMaxAttempts-1 {
			t.Fatalf("waitCalls = %d, want %d", waitCalls, replyNotifyMaxAttempts-1)
		}
	})

	t.Run("stopped child exits early", func(t *testing.T) {
		var wakeCalls int
		err := pushReplyNotifyReliable(
			context.Background(),
			func(context.Context) error { wakeCalls++; return nodechild.ErrStopped },
			func(context.Context) error { t.Fatal("should not wait when child stopped"); return nil },
			func(context.Context) error { return wshub.ErrUpstreamDown },
		)
		if !errors.Is(err, nodechild.ErrStopped) {
			t.Fatalf("err = %v, want ErrStopped", err)
		}
		if wakeCalls != 1 {
			t.Fatalf("wakeCalls = %d, want 1", wakeCalls)
		}
	})

	t.Run("cron post logs failure independently without rewriting row", func(t *testing.T) {
		db := cronReplyNotifyDB(t, true)
		ths := &threadshttp.Service{
			DB:         func() *sql.DB { return db },
			Busy:       func(string) bool { return false },
			Reindex:    func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
			BeginWrite: func(string) (func(), bool) { return func() {}, true },
		}
		var buf bytes.Buffer
		origOut := log.Writer()
		log.SetOutput(&buf)
		t.Cleanup(func() { log.SetOutput(origOut) })

		metaV, _ := jsonx.Parse([]byte(`{"type":"routine","jobId":"j1","runId":"r1","title":"T","threadId":"s"}`))
		id, err := ths.CronPost(context.Background(), "main", "Reminder body", metaV.(*jsonx.Object), nil, nil,
			func(context.Context, string, any) error { return nil },
			func(context.Context, string, string) error {
				return errors.New("reply notify not sent after 3 attempts: wshub: upstream is not connected")
			},
		)
		if err != nil {
			t.Fatalf("CronPost returned error: %v", err)
		}
		if id == nil {
			t.Fatal("CronPost returned nil id on notify failure")
		}
		if !strings.Contains(buf.String(), "failed (message kept)") || !strings.Contains(buf.String(), "wshub: upstream is not connected") {
			t.Fatalf("expected independent failure log, got:\n%s", buf.String())
		}
		var totalRows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE thread_id = 'main'`).Scan(&totalRows); err != nil || totalRows != 2 {
			t.Fatalf("chat_messages count = %d, err = %v", totalRows, err)
		}
	})
}

// TestCronReplyNotifyAntiDuplicate verifies:
// 1) Ambiguous write errors (non-ErrUpstreamDown) are NEVER retried.
// 2) Duplicate sequential or concurrent calls for the same messageID send at most one frame.
// 3) A failed pre-send attempt does not poison a subsequent genuine send for the same messageID.
func TestCronReplyNotifyAntiDuplicate(t *testing.T) {
	t.Run("ambiguous write error not retried on warm socket", func(t *testing.T) {
		var sendCalls, wakeCalls int
		err := pushReplyNotifyReliable(
			context.Background(),
			func(context.Context) error { wakeCalls++; return nil },
			func(context.Context) error { return nil },
			func(context.Context) error { sendCalls++; return io.ErrUnexpectedEOF },
		)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
		}
		if sendCalls != 1 || wakeCalls != 0 {
			t.Fatalf("sendCalls=%d wakeCalls=%d, want 1/0", sendCalls, wakeCalls)
		}
	})

	t.Run("ambiguous write error not retried after cold wake", func(t *testing.T) {
		var sendCalls, wakeCalls int
		err := pushReplyNotifyReliable(
			context.Background(),
			func(context.Context) error { wakeCalls++; return nil },
			func(context.Context) error { return nil },
			func(context.Context) error {
				sendCalls++
				if sendCalls == 1 {
					return wshub.ErrUpstreamDown
				}
				return io.ErrClosedPipe
			},
		)
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("err = %v, want ErrClosedPipe", err)
		}
		if sendCalls != 2 || wakeCalls != 1 {
			t.Fatalf("sendCalls=%d wakeCalls=%d, want 2/1", sendCalls, wakeCalls)
		}
	})

	t.Run("duplicate message id deduplicated across calls", func(t *testing.T) {
		wsURL, frames := startFakeReplyNotifyUpstream(t)
		db := cronReplyNotifyDB(t, true)
		th := threads.New(func() string { return wsURL }, "secret", nil, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go th.Channel.RunUpstream(ctx)
		wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
		defer wcancel()
		if err := th.Channel.WaitUpstream(wctx); err != nil {
			t.Fatalf("upstream did not connect: %v", err)
		}
		s := &Server{Threads: th, db: db}

		if err := s.cronReplyNotify(ctx, "main", "main--dup-1"); err != nil {
			t.Fatalf("first call: %v", err)
		}
		if err := s.cronReplyNotify(ctx, "main", "main--dup-1"); err != nil {
			t.Fatalf("second call: %v", err)
		}

		select {
		case f := <-frames:
			if f.MessageID != "main--dup-1" {
				t.Fatalf("unexpected frame: %+v", f)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing first frame")
		}
		select {
		case extra := <-frames:
			t.Fatalf("duplicate frame sent: %+v", extra)
		case <-time.After(80 * time.Millisecond):
		}
	})

	t.Run("concurrent duplicate calls during cold start send only one frame", func(t *testing.T) {
		wsURL, frames := startFakeReplyNotifyUpstream(t)
		db := cronReplyNotifyDB(t, true)
		readyCh := make(chan struct{})
		var wakeOnce sync.Once
		child := nodechild.New(nodechild.Config{
			Lazy: true,
			OnWake: func(string) {
				wakeOnce.Do(func() {
					time.AfterFunc(40*time.Millisecond, func() { close(readyCh) })
				})
			},
		})
		waitNode := func(ctx context.Context) error {
			select {
			case <-readyCh:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		th := threads.New(func() string { return wsURL }, "secret", waitNode, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go th.Channel.RunUpstream(ctx)

		s := &Server{
			Child:   child,
			Threads: th,
			db:      db,
			notifyWake: func(reason string) func(context.Context) error {
				return func(wctx context.Context) error {
					child.Demand(reason)
					return waitNode(wctx)
				}
			},
		}

		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- s.cronReplyNotify(ctx, "main", "main--concurrent-1")
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent cronReplyNotify: %v", err)
			}
		}
		select {
		case f := <-frames:
			if f.MessageID != "main--concurrent-1" {
				t.Fatalf("unexpected frame: %+v", f)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing frame from concurrent cold start")
		}
		select {
		case extra := <-frames:
			t.Fatalf("duplicate frame sent during concurrent cold start: %+v", extra)
		case <-time.After(80 * time.Millisecond):
		}
	})

	t.Run("failed pre-send does not poison later retry", func(t *testing.T) {
		origBackoff := replyNotifyRetryBackoff
		origWait := replyNotifyUpstreamWait
		replyNotifyRetryBackoff = []time.Duration{2 * time.Millisecond}
		replyNotifyUpstreamWait = 15 * time.Millisecond
		t.Cleanup(func() {
			replyNotifyRetryBackoff = origBackoff
			replyNotifyUpstreamWait = origWait
		})

		wsURL, frames := startFakeReplyNotifyUpstream(t)
		db := cronReplyNotifyDB(t, true)
		readyCh := make(chan struct{})
		th := threads.New(func() string { return wsURL }, "secret", func(ctx context.Context) error {
			select {
			case <-readyCh:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go th.Channel.RunUpstream(ctx)

		s := &Server{Threads: th, db: db}
		// Upstream never comes up during the first call: returns error and does not mark sent.
		if err := s.cronReplyNotify(ctx, "main", "main--retry-after-fail"); err == nil {
			t.Fatal("expected error while upstream stayed down")
		}

		// Now upstream connects: a subsequent call for the same message ID succeeds once.
		close(readyCh)
		replyNotifyUpstreamWait = 2 * time.Second
		if err := s.cronReplyNotify(ctx, "main", "main--retry-after-fail"); err != nil {
			t.Fatalf("expected success once upstream is up: %v", err)
		}
		if err := s.cronReplyNotify(ctx, "main", "main--retry-after-fail"); err != nil {
			t.Fatalf("third call should dedupe cleanly: %v", err)
		}
		select {
		case f := <-frames:
			if f.MessageID != "main--retry-after-fail" {
				t.Fatalf("unexpected frame: %+v", f)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing frame after upstream came up")
		}
		select {
		case extra := <-frames:
			t.Fatalf("unexpected duplicate frame: %+v", extra)
		case <-time.After(80 * time.Millisecond):
		}
	})
}

// TestCronReplyNotifyPreservesSilentAndNoDevicesOnColdStart verifies that on
// cold start, no paired devices or a silent "(no output)" reply do not wake
// Node unnecessarily, while normal replies with a paired device still wake Node.
func TestCronReplyNotifyPreservesSilentAndNoDevicesOnColdStart(t *testing.T) {
	t.Run("no paired devices leaves lazy Node idle", func(t *testing.T) {
		db := cronReplyNotifyDB(t, false)
		var woke atomic.Int32
		child := nodechild.New(nodechild.Config{
			Lazy:   true,
			OnWake: func(string) { woke.Add(1) },
		})
		th := threads.New(func() string { return "ws://127.0.0.1:1/ws/threads" }, "secret", nil, nil, nil)
		s := &Server{Child: child, Threads: th, db: db}

		if err := s.cronReplyNotify(context.Background(), "main", "main--no-phone"); err != nil {
			t.Fatalf("cronReplyNotify: %v", err)
		}
		if woke.Load() != 0 || !s.nodeIdle() {
			t.Fatalf("expected lazy Node to stay idle with no paired phones, woke=%d", woke.Load())
		}
	})

	t.Run("silent no-output reply leaves lazy Node idle", func(t *testing.T) {
		db := cronReplyNotifyDB(t, true)
		if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, metadata, slot_id, created_at, updated_at) VALUES ('main--silent', 'main', '{"id":"silent","role":"assistant","parts":[{"type":"text","text":"(no output)"}]}', '2026-01-01T00:00:01.000Z', '{}', 'main--silent', '2026-01-01T00:00:01.000Z', '2026-01-01T00:00:01.000Z')`); err != nil {
			t.Fatal(err)
		}
		var woke atomic.Int32
		child := nodechild.New(nodechild.Config{
			Lazy:   true,
			OnWake: func(string) { woke.Add(1) },
		})
		th := threads.New(func() string { return "ws://127.0.0.1:1/ws/threads" }, "secret", nil, nil, nil)
		s := &Server{Child: child, Threads: th, db: db}

		if err := s.cronReplyNotify(context.Background(), "main", "main--silent"); err != nil {
			t.Fatalf("cronReplyNotify: %v", err)
		}
		if woke.Load() != 0 || !s.nodeIdle() {
			t.Fatalf("expected lazy Node to stay idle for silent reply, woke=%d", woke.Load())
		}
	})
}
