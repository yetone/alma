package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// Verifies the server wiring from personalNoticesGo -> threadshttp.NoticePost
// (created bool) -> personal.Agent.OnNoticePosted -> bots.Orchestrator.OnRoomNoticePosted.
func TestServerPersonalNoticeRoomWakeWiring(t *testing.T) {
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	ctx := context.Background()

	s := &Server{cfg: Config{DataDir: dir}, db: db, Registry: router.New(""), Cron: &cron.Service{}}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }

	ths := &threadshttp.Service{
		DB:         s.DB,
		Busy:       func(string) bool { return false },
		BeginWrite: func(string) (func(), bool) { return func() {}, true },
		Reindex:    func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
		ThreadSync: func(ctx context.Context, typ string, data any) error {
			return s.Threads.Broadcast(ctx, typ, data, nil)
		},
	}

	h := &personal.NodeHost{
		DB: s.DB,
		Call: func(context.Context, any, bool) (any, error) {
			return nil, nil
		},
	}
	s.Personal = &personal.Service{Node: h}
	s.personalNoticesGo(h, ths)
	s.initBots(ths, nil)

	if s.Personal.OnNoticePosted == nil {
		t.Fatal("initBots did not wire s.Personal.OnNoticePosted")
	}

	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	dev, err := s.Bots.Registry.CreateBotFromTemplate(ctx, "developer", bots.CreateBotInput{})
	if err != nil {
		t.Fatal(err)
	}
	room, err := s.Bots.CreateRoom(ctx, bots.CreateRoomInput{
		Title:        "Wake Room",
		MemberBotIDs: []string{bots.DefaultBotID, dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GoPostNotice propagates created=true on fresh insert, false on pn-<key>
	// idempotent retry, and false on burst duplicate.
	meta := jsonx.NewObject()
	meta.Set("type", "message")
	meta.Set("status", "done")
	meta.Set("botId", dev.ID)

	id1, created1, ok1 := h.GoPostNotice(ctx, room.ThreadID, "First herdr report", "abcd1234efgh5678", meta, nil)
	if !ok1 || !created1 || id1 != room.ThreadID+"--pn-abcd1234efgh5678" {
		t.Fatalf("first GoPostNotice: id=%q created=%v ok=%v", id1, created1, ok1)
	}
	id2, created2, ok2 := h.GoPostNotice(ctx, room.ThreadID, "First herdr report", "abcd1234efgh5678", meta, nil)
	if !ok2 || created2 || id2 != id1 {
		t.Fatalf("idempotent GoPostNotice: id=%q created=%v ok=%v", id2, created2, ok2)
	}
	id3, created3, ok3 := h.GoPostNotice(ctx, room.ThreadID, "Burst report", "", meta, nil)
	if !ok3 || !created3 || id3 == "" {
		t.Fatalf("unkeyed GoPostNotice: id=%q created=%v ok=%v", id3, created3, ok3)
	}
	id4, created4, ok4 := h.GoPostNotice(ctx, room.ThreadID, "Burst report", "", meta, nil)
	if !ok4 || created4 || id4 != id3 {
		t.Fatalf("burst duplicate GoPostNotice: id=%q created=%v ok=%v", id4, created4, ok4)
	}

	// 2. AttachIdle propagates OnNoticePosted to the Agent and bridges a newly
	// inserted notice to Bots.OnRoomNoticePosted (verified deterministically via
	// roomBudgetSpent auto-pausing an over-budget room).
	budget := 1.0
	if _, err := s.Bots.UpdateRoom(ctx, room.ThreadID, bots.UpdateRoomInput{BudgetUsd: &budget}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE bot_rooms SET spent_usd = 1.0 WHERE thread_id = ?`, room.ThreadID); err != nil {
		t.Fatal(err)
	}

	pdir := t.TempDir()
	// Pre-seed a queued notice for the room so AttachIdle flushes it through
	// GoPostNotice -> threadshttp.NoticePost -> OnNoticePosted -> OnRoomNoticePosted.
	stateJSON := `{"settings":{"threadId":"` + room.ThreadID + `","reportResults":true},"queue":[{"noticeId":"wakerun123456789","threadId":"` + room.ThreadID + `","text":"Herdr finished, @alma please check","meta":{"type":"message","kind":"dispatch","status":"done","botId":"` + dev.ID + `"}}]}`
	if err := os.WriteFile(filepath.Join(pdir, "state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	a := s.Personal.AttachIdle(ctx, pdir)
	if a == nil {
		t.Fatal("AttachIdle returned nil")
	}
	if a.OnNoticePosted == nil {
		t.Fatal("AttachIdle did not propagate OnNoticePosted")
	}

	// Wait for the async OnRoomNoticePosted callback to run roomBudgetSpent and pause the room.
	// Allow headroom above AttachIdle's 4s flushRetry timer under CI load.
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, err := s.Bots.GetRoom(ctx, room.ThreadID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh != nil && fresh.Paused {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for wired OnRoomNoticePosted to auto-pause over-budget room")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
