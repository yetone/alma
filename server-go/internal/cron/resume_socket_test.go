package cron

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Under lazy boot (SelfStart), adopting an interrupted run from runs.json must
// release the held /ws/threads socket so the recovery turn's completion event
// is observed instead of leaving the run stuck until the orphan watchdog.
func TestSelfStartWithAdoptedRunConnectsWSAndReceivesRecoveryCompletion(t *testing.T) {
	db := threadsDB(t)
	if _, err := db.Exec(`INSERT INTO chat_threads VALUES ('cron-side-1', 1, '{"isCron":true,"cronFor":"current-thread"}')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jobsJSON := `[{"id":"j1","name":"recover","scheduleType":"every","schedule":"1m","executionMode":"main","payload":{"threadId":"current-thread","systemEvent":"Check"},"enabled":true,"createdAt":"2026-09-12T16:00:00.000Z","updatedAt":"2026-09-12T16:00:00.000Z","lastRunAt":null,"lastRunResult":null,"runCount":0}]`
	runsJSON := `[{"id":"r1","jobId":"j1","startedAt":"2026-09-12T16:04:00.000Z","completedAt":null,"result":null,"error":null,"threadId":"cron-side-1"}]`
	if err := os.WriteFile(filepath.Join(dir, "jobs.json"), []byte(jobsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runs.json"), []byte(runsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	var dials atomic.Int32
	connected := make(chan struct{}, 1)
	adopted := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dials.Add(1)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		select {
		case connected <- struct{}{}:
		default:
		}
		select {
		case <-adopted:
		case <-r.Context().Done():
			return
		}
		// Simulate Go's startup recovery completing the resumed turn.
		frame := `{"type":"generation_completed","data":{"threadId":"cron-side-1","source":"recovery","assistantMessageId":"reply:cron-side-1"}}`
		_ = c.Write(r.Context(), websocket.MessageText, []byte(frame))
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	var posted atomic.Int32
	s := &Service{
		DB:  func() *sql.DB { return db },
		Now: time.Now,
		Node: func(_ context.Context, body any, _ bool) (any, error) {
			b := body.(*jsonx.Object)
			switch b.Val("op") {
			case "response":
				return mkObj("found", true, "threadId", "cron-side-1", "role", "assistant",
					"responseText", "Recovered answer", "finalText", "Recovered answer", "partCount", 1.0,
					"quiet", false, "quietFinal", false), nil
			case "post":
				posted.Add(1)
				return mkObj("id", "posted-1"), nil
			}
			return jsonx.NewObject(), nil
		},
		WSURL: func() string { return "ws" + strings.TrimPrefix(srv.URL, "http") },
	}
	defer func() {
		s.Stop()
		s.Drain(5 * time.Second)
	}()

	s.SelfStart(dir, "UTC")
	select {
	case <-connected:
		var before *wsClient
		s.run(func(*task) { before = s.ws })
		s.nodeStart(dir, "UTC")
		close(adopted)
		if s.ws != before {
			t.Fatal("Node reset the scheduler instead of adopting it")
		}
	case <-time.After(5 * time.Second):
		close(adopted)
		t.Fatalf("SelfStart with adopted restarted run never connected /ws/threads (dials=%d)", dials.Load())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var done bool
		s.run(func(*task) {
			done = s.active[mapKey("j1")] == nil && posted.Load() == 1
		})
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var stillActive bool
	var runs []any
	s.run(func(*task) {
		stillActive = s.active[mapKey("j1")] != nil
		runs = s.getJobRuns("j1", 10)
	})
	if stillActive || posted.Load() != 1 || len(runs) != 1 || get(runs[0], "completedAt") == nil || get(runs[0], "error") != "[Delivery Success]" {
		t.Fatalf("recovered run did not settle: active=%v posted=%d runs=%s", stillActive, posted.Load(), jsonx.MarshalString(runs))
	}
}
