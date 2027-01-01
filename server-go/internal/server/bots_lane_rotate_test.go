package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// e2eRotateBotHost wraps the real SQLite-backed serverBotHost and stubs only
// StartBotTurn so lane turns complete deterministically without a live LLM.
type e2eRotateBotHost struct {
	*serverBotHost
	seq atomic.Int64
}

func (h *e2eRotateBotHost) StartBotTurn(ctx context.Context, opts bots.StartBotTurnOpts) error {
	db := h.s.DB()
	n := h.seq.Add(1)
	msgID := fmt.Sprintf("lane_asst_%d", n)
	reply := fmt.Sprintf("Reply #%d from %s", n, opts.ThreadID)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	msgJSON, _ := json.Marshal(map[string]any{
		"id":    msgID,
		"role":  "assistant",
		"parts": []map[string]any{{"type": "text", "text": reply}},
	})
	if _, err := db.ExecContext(ctx,
		`INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, ?, ?, '{}', ?, ?, ?)`,
		msgID, opts.ThreadID, string(msgJSON), now, now, now,
	); err != nil {
		return err
	}
	go func() {
		frame, _ := json.Marshal(map[string]any{
			"type": "generation_completed",
			"data": map[string]any{
				"threadId":           opts.ThreadID,
				"assistantMessageId": msgID,
				"model":              opts.Model,
			},
		})
		h.s.Bots.ObserveThreadEvent(frame)
	}()
	return nil
}

type e2eLeadTurn struct {
	threadID string
	text     string
}

// e2eRotateLeadHost embeds the real SQLite-backed leadHost (real Thread,
// CreateLeadThread, LinkLeadChild, AlmaMessages) and stubs only turn execution
// and run-status so child completion can be driven deterministically.
type e2eRotateLeadHost struct {
	*leadHost
	mu       sync.Mutex
	busy     bool
	statuses map[string]*lead.AlmaStatus
	turns    []e2eLeadTurn
}

func (h *e2eRotateLeadHost) SendAlma(_ context.Context, id, _, _, _, _ string) (int, any) {
	h.mu.Lock()
	if h.statuses == nil {
		h.statuses = map[string]*lead.AlmaStatus{}
	}
	h.statuses[id] = &lead.AlmaStatus{State: "running"}
	h.mu.Unlock()
	o := jsonx.NewObject()
	o.Set("ok", true)
	return 202, o
}

func (h *e2eRotateLeadHost) AlmaStatus(ctx context.Context, id string) *lead.AlmaStatus {
	return h.AlmaStatusOpt(ctx, id, true)
}

func (h *e2eRotateLeadHost) AlmaStatusOpt(_ context.Context, id string, _ bool) *lead.AlmaStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.statuses[id]
	if st == nil {
		return nil
	}
	cp := *st
	return &cp
}

func (h *e2eRotateLeadHost) setChildStatus(id, state, reply string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.statuses == nil {
		h.statuses = map[string]*lead.AlmaStatus{}
	}
	r := reply
	h.statuses[id] = &lead.AlmaStatus{State: state, Reply: &r, Answered: reply != ""}
}

func (h *e2eRotateLeadHost) LeadTurn(_ context.Context, id, text string) (string, error) {
	h.mu.Lock()
	busy := h.busy
	if !busy {
		h.turns = append(h.turns, e2eLeadTurn{threadID: id, text: text})
	}
	h.mu.Unlock()
	if busy {
		return "busy", nil
	}
	return "started", nil
}

func (h *e2eRotateLeadHost) setBusy(busy bool) {
	h.mu.Lock()
	h.busy = busy
	h.mu.Unlock()
}

func (h *e2eRotateLeadHost) deliveredTurns() []e2eLeadTurn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]e2eLeadTurn(nil), h.turns...)
}

func (h *e2eRotateLeadHost) Changed([]string) {}

// TestRoomLaneRotateRebindsLeadEndToEnd verifies yetone/alma#1597 end-to-end:
// when a bot's hidden room lane L1 (which is an active lead with an Alma child)
// grows past 80 messages and rotates to L2, leads.json is rebound to L2, the
// child's metadata.leadParentId in SQLite is updated to L2, Status(alma:L2)
// succeeds, and child completion delivers <lead-report> to L2 instead of
// silently dropping it against the deleted L1 thread.
func TestRoomLaneRotateRebindsLeadEndToEnd(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)

	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Registry: router.New(""),
	}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }

	ths := &threadshttp.Service{
		DB: s.DB,
		ThreadSync: func(ctx context.Context, typ string, data any) error {
			return s.Threads.Broadcast(ctx, typ, data, nil)
		},
	}

	leadFile := filepath.Join(dir, "leads.json")
	lh := &e2eRotateLeadHost{leadHost: &leadHost{s: s}}
	s.leads = lead.New(lead.Options{
		File:    leadFile,
		Host:    lh,
		Tick:    time.Hour,
		NoHooks: true,
	})
	t.Cleanup(s.leads.Stop)

	s.initBots(ths, nil)
	botHost := &e2eRotateBotHost{serverBotHost: &serverBotHost{s: s, ths: ths}}
	s.Bots.Attach(botHost)

	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	model := "openai:gpt-5"
	dev, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{
		Name:  "Dev",
		Slug:  "dev",
		Model: &model,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	room, err := s.Bots.CreateRoom(ctx, bots.CreateRoomInput{
		Title:        "Engineering",
		MemberBotIDs: []string{dev.ID},
	})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	t.Cleanup(func() { s.Bots.StopRoom(room.ThreadID) })

	postHuman := func(id, text string) {
		t.Helper()
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		raw, _ := json.Marshal(map[string]any{
			"id":    id,
			"role":  "user",
			"parts": []map[string]any{{"type": "text", "text": text}},
		})
		if _, err := db.ExecContext(ctx,
			`INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, ?, ?, '{}', ?, ?, ?)`,
			id, room.ThreadID, string(raw), now, now, now,
		); err != nil {
			t.Fatalf("insert human message: %v", err)
		}
		if err := s.Bots.OnUserMessage(ctx, room.ThreadID, id, text); err != nil {
			t.Fatalf("OnUserMessage: %v", err)
		}
	}

	waitCond := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	roomAssistantCount := func() int {
		var n int
		_ = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM chat_messages WHERE thread_id = ? AND json_extract(message, '$.role') = 'assistant'`,
			room.ThreadID,
		).Scan(&n)
		return n
	}

	// Step 1: trigger initial turn so dev's room lane L1 is created.
	postHuman("u_1", "Start the release check")
	waitCond("first room reply", func() bool { return roomAssistantCount() >= 1 })

	lanes1 := botHost.RoomLanes(ctx, room.ThreadID)
	l1 := lanes1[dev.ID]
	if l1 == "" {
		t.Fatalf("expected initial lane for dev, got %v", lanes1)
	}

	// Step 2: start a lead on L1 and spawn an Alma child C1.
	startBody := jsonx.NewObject()
	startBody.Set("ref", lead.AlmaRef(l1))
	startBody.Set("goal", "Ship release")
	if _, err := s.leads.StartLead(ctx, startBody); err != nil {
		t.Fatalf("StartLead(%s): %v", l1, err)
	}
	spawnBody := jsonx.NewObject()
	spawnBody.Set("lead", lead.AlmaRef(l1))
	spawnBody.Set("title", "Run verification")
	spawnBody.Set("brief", "Verify the build and report back")
	childView, err := s.leads.Spawn(ctx, spawnBody)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	openObj, _ := jsonx.AsObject(childView.Val("open"))
	c1, _ := openObj.Val("threadId").(string)
	if c1 == "" {
		t.Fatalf("missing child threadId in %v", childView)
	}

	var parentBefore sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT json_extract(metadata, '$.leadParentId') FROM chat_threads WHERE id = ?`, c1).Scan(&parentBefore); err != nil {
		t.Fatalf("query leadParentId before rotation: %v", err)
	}
	if parentBefore.String != l1 {
		t.Fatalf("leadParentId before rotation = %q, want %q", parentBefore.String, l1)
	}
	s.leads.Sweep(ctx)

	// Step 3: grow L1 past roomLaneRotateAt (80) messages and trigger rotation to L2.
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for i := 0; i < 82; i++ {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, ?, '{"role":"user","parts":[{"type":"text","text":"filler"}]}', '{}', ?, ?, ?)`,
			fmt.Sprintf("fill_%s_%d", l1, i), l1, now, now, now,
		); err != nil {
			t.Fatalf("insert filler message %d: %v", i, err)
		}
	}

	postHuman("u_2", "Any update on the check?")
	waitCond("second room reply after lane rotation", func() bool { return roomAssistantCount() >= 2 })

	lanes2 := botHost.RoomLanes(ctx, room.ThreadID)
	l2 := lanes2[dev.ID]
	if l2 == "" || l2 == l1 {
		t.Fatalf("expected rotated lane L2 != %q, got %q", l1, l2)
	}

	// Verify L1 was deleted and L2 exists in SQLite.
	var l1Count, l2Count int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, l1).Scan(&l1Count)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_threads WHERE id = ?`, l2).Scan(&l2Count)
	if l1Count != 0 || l2Count != 1 {
		t.Fatalf("thread counts after rotation: L1=%d L2=%d, want L1=0 L2=1", l1Count, l2Count)
	}

	// Step 4: verify leads.json rebound to L2, Status(alma:L2) succeeds,
	// metadata.leadParentId updated to L2, and child completion reports to L2.
	rawLeads, err := os.ReadFile(leadFile)
	if err != nil {
		t.Fatalf("read leads.json: %v", err)
	}
	if !strings.Contains(string(rawLeads), lead.AlmaRef(l2)) || strings.Contains(string(rawLeads), lead.AlmaRef(l1)) {
		t.Fatalf("leads.json not rebound from %s to %s:\n%s", l1, l2, string(rawLeads))
	}

	statusQ := jsonx.NewObject()
	statusQ.Set("ref", lead.AlmaRef(l2))
	stObj, err := s.leads.Status(ctx, statusQ)
	if err != nil {
		t.Fatalf("Status(alma:%s) failed: %v", l2, err)
	}
	kids, _ := stObj.Val("children").([]any)
	if len(kids) != 1 {
		t.Fatalf("Status(alma:%s) children = %d, want 1", l2, len(kids))
	}

	oldQ := jsonx.NewObject()
	oldQ.Set("ref", lead.AlmaRef(l1))
	if _, err := s.leads.Status(ctx, oldQ); err == nil {
		t.Fatalf("expected Status(alma:%s) to fail after rotation", l1)
	}

	var parentAfter sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT json_extract(metadata, '$.leadParentId') FROM chat_threads WHERE id = ?`, c1).Scan(&parentAfter); err != nil {
		t.Fatalf("query leadParentId after rotation: %v", err)
	}
	if parentAfter.String != l2 {
		t.Fatalf("leadParentId after rotation = %q, want %q", parentAfter.String, l2)
	}

	// Complete the child and sweep: <lead-report> must be delivered to L2.
	lh.setChildStatus(c1, "done", "All build checks passed.")
	s.leads.Sweep(ctx)

	turns := lh.deliveredTurns()
	if len(turns) != 1 {
		t.Fatalf("delivered lead turns = %d (%+v), want 1 to %s", len(turns), turns, l2)
	}
	if turns[0].threadID != l2 {
		t.Fatalf("report delivered to %q, want %q", turns[0].threadID, l2)
	}
	if !strings.Contains(turns[0].text, "<lead-report>") || !strings.Contains(turns[0].text, "All build checks passed.") {
		t.Fatalf("unexpected report text: %q", turns[0].text)
	}
}

// TestRoomLaneRotateDeliversPendingReportEndToEnd verifies the race where a
// child finishes while the old lane L1 is busy (queuing a pending report), L1
// rotates to L2, and the queued report is then delivered to L2 on the next sweep.
func TestRoomLaneRotateDeliversPendingReportEndToEnd(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)

	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Registry: router.New(""),
	}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }

	ths := &threadshttp.Service{
		DB: s.DB,
		ThreadSync: func(ctx context.Context, typ string, data any) error {
			return s.Threads.Broadcast(ctx, typ, data, nil)
		},
	}

	leadFile := filepath.Join(dir, "leads.json")
	lh := &e2eRotateLeadHost{leadHost: &leadHost{s: s}}
	s.leads = lead.New(lead.Options{
		File:    leadFile,
		Host:    lh,
		Tick:    time.Hour,
		NoHooks: true,
	})
	t.Cleanup(s.leads.Stop)

	s.initBots(ths, nil)
	botHost := &e2eRotateBotHost{serverBotHost: &serverBotHost{s: s, ths: ths}}
	s.Bots.Attach(botHost)

	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	model := "openai:gpt-5"
	dev, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{
		Name:  "Dev",
		Slug:  "dev",
		Model: &model,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	room, err := s.Bots.CreateRoom(ctx, bots.CreateRoomInput{
		Title:        "Ops",
		MemberBotIDs: []string{dev.ID},
	})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	t.Cleanup(func() { s.Bots.StopRoom(room.ThreadID) })

	postHuman := func(id, text string) {
		t.Helper()
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		raw, _ := json.Marshal(map[string]any{
			"id":    id,
			"role":  "user",
			"parts": []map[string]any{{"type": "text", "text": text}},
		})
		if _, err := db.ExecContext(ctx,
			`INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, ?, ?, '{}', ?, ?, ?)`,
			id, room.ThreadID, string(raw), now, now, now,
		); err != nil {
			t.Fatalf("insert human message: %v", err)
		}
		if err := s.Bots.OnUserMessage(ctx, room.ThreadID, id, text); err != nil {
			t.Fatalf("OnUserMessage: %v", err)
		}
	}

	roomAssistantCount := func() int {
		var n int
		_ = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM chat_messages WHERE thread_id = ? AND json_extract(message, '$.role') = 'assistant'`,
			room.ThreadID,
		).Scan(&n)
		return n
	}

	waitCond := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	postHuman("p_1", "Kick off deploy")
	waitCond("first reply", func() bool { return roomAssistantCount() >= 1 })
	l1 := botHost.RoomLanes(ctx, room.ThreadID)[dev.ID]

	startBody := jsonx.NewObject()
	startBody.Set("ref", lead.AlmaRef(l1))
	if _, err := s.leads.StartLead(ctx, startBody); err != nil {
		t.Fatalf("StartLead: %v", err)
	}
	spawnBody := jsonx.NewObject()
	spawnBody.Set("lead", lead.AlmaRef(l1))
	spawnBody.Set("title", "Deploy worker")
	spawnBody.Set("brief", "Deploy to staging")
	childView, err := s.leads.Spawn(ctx, spawnBody)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	openObj, _ := jsonx.AsObject(childView.Val("open"))
	c1, _ := openObj.Val("threadId").(string)

	// Child finishes while L1 is busy: pending report queues on alma:L1.
	lh.setBusy(true)
	lh.setChildStatus(c1, "done", "Deployed to staging.")
	s.leads.Sweep(ctx)
	if len(lh.deliveredTurns()) != 0 {
		t.Fatalf("expected 0 turns while L1 busy, got %+v", lh.deliveredTurns())
	}

	// Rotate L1 -> L2 via >80 messages.
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for i := 0; i < 82; i++ {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO chat_messages (id, thread_id, message, metadata, timestamp, created_at, updated_at) VALUES (?, ?, '{"role":"user","parts":[{"type":"text","text":"filler"}]}', '{}', ?, ?, ?)`,
			fmt.Sprintf("pfill_%s_%d", l1, i), l1, now, now, now,
		); err != nil {
			t.Fatalf("insert filler %d: %v", i, err)
		}
	}
	postHuman("p_2", "Check deploy")
	waitCond("second reply after rotation", func() bool { return roomAssistantCount() >= 2 })

	l2 := botHost.RoomLanes(ctx, room.ThreadID)[dev.ID]
	if l2 == "" || l2 == l1 {
		t.Fatalf("expected L2 != %q, got %q", l1, l2)
	}

	// Unbusy and sweep: the already-queued report must be delivered to L2.
	lh.setBusy(false)
	s.leads.Sweep(ctx)

	turns := lh.deliveredTurns()
	if len(turns) != 1 || turns[0].threadID != l2 || !strings.Contains(turns[0].text, "Deployed to staging.") {
		t.Fatalf("pending report after rotation = %+v, want 1 turn to %s", turns, l2)
	}
}
