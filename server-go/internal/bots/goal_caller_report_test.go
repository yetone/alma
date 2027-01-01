package bots

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/router"
)

func doGoalReq(t *testing.T, r *router.Registry, method, path, body, threadHeader string) *httptest.ResponseRecorder {
	t.Helper()
	raw := []byte(body)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if threadHeader != "" {
		req.Header.Set("X-Alma-Thread-Id", threadHeader)
	}
	rec := httptest.NewRecorder()
	rt := r.Lookup(req)
	if rt == nil {
		t.Fatalf("route not found: %s %s", method, path)
	}
	if err := rt.Handler(rec, req, raw, false); err != nil {
		t.Fatalf("handler error on %s %s: %v", method, path, err)
	}
	return rec
}

var validGoalNoticeKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func setupGoalCallerRoom(t *testing.T, paused bool) (context.Context, *sql.DB, *Orchestrator, *fakeHost, *BotRoomSummary, *BotProfile, *BotProfile) {
	t.Helper()
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	des, err := reg.CreateBot(ctx, CreateBotInput{Name: "Des", Slug: "des"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := reg.CreateBot(ctx, CreateBotInput{Name: "Dev", Slug: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	orch := NewOrchestrator(reg)
	fastRoomTiming(t, orch)
	host := &fakeHost{db: db, msgTexts: map[string]string{}, orch: orch}
	orch.Attach(host)

	room, err := orch.CreateRoom(ctx, CreateRoomInput{
		Title:        "Delivery Room",
		MemberBotIDs: []string{des.ID, dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if paused {
		if _, err := orch.PauseRoom(ctx, room.ThreadID, "test"); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, db, orch, host, room, des, dev
}

func TestGoalCallerReportOnDoneNoIntermediateOrDuplicateReview(t *testing.T) {
	ctx, _, orch, host, room, des, dev := setupGoalCallerRoom(t, false)
	host.smallReply = `{"actionable":true,"reason":"goal ready for review","promptNote":"wrap up and mark done"}`
	release := make(chan struct{})
	host.turnFn = func(opts StartBotTurnOpts, stop <-chan struct{}) (string, string) {
		select {
		case <-release:
		case <-stop:
			return "", ""
		}
		_, err := orch.Goals.SetGoalStatus(context.Background(), room.ThreadID, "done")
		if err != nil {
			t.Errorf("SetGoalStatus done: %v", err)
		}
		return "Wrap-up finished, goal marked done.", ""
	}

	g, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{
		Title:          "Ship Report Flow",
		Objective:      "Finish tasks and report back once",
		SourceThreadID: "th_caller",
	})
	if err != nil {
		t.Fatal(err)
	}
	if g.SourceThreadID == nil || *g.SourceThreadID != "th_caller" {
		t.Fatalf("expected sourceThreadId=th_caller, got %v", g.SourceThreadID)
	}

	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Design", OwnerBotID: des.ID})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Implement", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	art := BotGoalArtifact{Label: "spec", URI: "https://example.com/spec"}
	if _, err := orch.Goals.UpdateTask(ctx, t2.ID, UpdateGoalTaskInput{AddArtifact: &art}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := orch.ApproveAndStartGoal(ctx, room.ThreadID); err != nil {
		t.Fatal(err)
	}

	// Intermediate child task completion must not notify the external caller.
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "done", "Mockup ready", "")
	host.mu.Lock()
	if len(host.callerNotices) != 0 {
		t.Fatalf("expected no caller notice after intermediate task, got %+v", host.callerNotices)
	}
	host.mu.Unlock()

	// Final task moves goal to review and wakes room bots; wrap-up marks goal done.
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t2.ID, "run_"+t2.ID, "th_"+t2.ID, "done", "Patch complete", "")
	close(release)

	waitForCondition(t, 2*time.Second, func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.callerNotices) >= 1
	})
	waitForCondition(t, 2*time.Second, func() bool {
		r, _ := orch.GetRoom(ctx, room.ThreadID)
		return r != nil && len(r.Runtime.ThinkingBotIDs) == 0
	})
	// Allow any idle callback to settle.
	time.Sleep(50 * time.Millisecond)

	// Repeat done must remain idempotent.
	if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, "done"); err != nil {
		t.Fatal(err)
	}

	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.callerNotices) != 1 {
		t.Fatalf("expected exactly 1 caller notice, got %d: %+v", len(host.callerNotices), host.callerNotices)
	}
	n := host.callerNotices[0]
	if n.ThreadID != "th_caller" || n.Phase != "done" || n.GoalID != g.ID || n.RoomThreadID != room.ThreadID {
		t.Fatalf("unexpected notice metadata: %+v", n)
	}
	if !validGoalNoticeKeyRE.MatchString(n.NoticeKey) {
		t.Fatalf("invalid NoticeKey: %q", n.NoticeKey)
	}
	for _, want := range []string{"Ship Report Flow", "Mockup ready", "Patch complete", "spec: https://example.com/spec", "done"} {
		if !strings.Contains(n.Text, want) {
			t.Fatalf("notice text missing %q:\n%s", want, n.Text)
		}
	}
}

func TestGoalCallerReportReviewIdleFallback(t *testing.T) {
	ctx, _, orch, host, room, des, _ := setupGoalCallerRoom(t, true)
	g, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{
		Title:          "Paused Review Goal",
		Objective:      "Fallback to review notice when no wrap-up runs",
		SourceThreadID: "th_caller",
	})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Audit", OwnerBotID: des.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := orch.ApproveAndStartGoal(ctx, room.ThreadID); err != nil {
		t.Fatal(err)
	}
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "done", "All checks passed", "")

	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.callerNotices) != 1 {
		t.Fatalf("expected 1 review fallback notice, got %d: %+v", len(host.callerNotices), host.callerNotices)
	}
	n := host.callerNotices[0]
	if n.ThreadID != "th_caller" || n.Phase != "review" || n.GoalID != g.ID {
		t.Fatalf("unexpected review notice: %+v", n)
	}
	if !strings.Contains(n.Text, "All checks passed") || !strings.Contains(n.Text, "Ready for Review") {
		t.Fatalf("unexpected review notice text:\n%s", n.Text)
	}
}

func TestGoalCallerReportOnStalledFailureAndStartBackfill(t *testing.T) {
	ctx, _, orch, host, room, des, dev := setupGoalCallerRoom(t, false)
	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})

	// Create goal WITHOUT sourceThreadId (simulating set from outside a tracked thread).
	w := doGoalReq(t, r, "PUT", "/api/rooms/"+room.ThreadID+"/goal", `{"title":"Build Feature","objective":"Ship it"}`, "")
	if w.Code != 200 {
		t.Fatalf("PUT goal: %d %s", w.Code, w.Body.String())
	}
	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Step 1", OwnerBotID: des.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Step 2", OwnerBotID: dev.ID, DependsOn: []string{t1.ID}}); err != nil {
		t.Fatal(err)
	}

	// Start from external caller thread -> backfills sourceThreadId.
	w = doGoalReq(t, r, "POST", "/api/rooms/"+room.ThreadID+"/goal/start", `{"sourceThreadId":"th_ext_start"}`, "")
	if w.Code != 200 {
		t.Fatalf("POST start: %d %s", w.Code, w.Body.String())
	}
	g, _ := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
	if g == nil || g.SourceThreadID == nil || *g.SourceThreadID != "th_ext_start" {
		t.Fatalf("expected backfilled sourceThreadId=th_ext_start, got %+v", g)
	}

	// t1 fails, leaving t2 blocked with no active tasks -> notifies caller immediately.
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "failed", "", "Compiler crashed")
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.callerNotices) != 1 {
		t.Fatalf("expected 1 failed notice, got %d: %+v", len(host.callerNotices), host.callerNotices)
	}
	n := host.callerNotices[0]
	if n.ThreadID != "th_ext_start" || n.Phase != "failed" {
		t.Fatalf("unexpected failed notice: %+v", n)
	}
	if !strings.Contains(n.Text, "Compiler crashed") || !strings.Contains(n.Text, "1 failed") {
		t.Fatalf("unexpected failed notice text:\n%s", n.Text)
	}
}

func TestGoalCallerReportParallelFailureWaitsUntilIdle(t *testing.T) {
	ctx, _, orch, host, room, des, dev := setupGoalCallerRoom(t, true)
	_, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{
		Title:          "Parallel Goal",
		Objective:      "Two parallel tasks",
		SourceThreadID: "th_caller",
	})
	if err != nil {
		t.Fatal(err)
	}
	t1, _ := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "A", OwnerBotID: des.ID})
	t2, _ := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "B", OwnerBotID: dev.ID})
	if _, _, err := orch.ApproveAndStartGoal(ctx, room.ThreadID); err != nil {
		t.Fatal(err)
	}

	// t1 fails while t2 is still running -> no premature notice yet.
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t1.ID, "run_"+t1.ID, "th_"+t1.ID, "failed", "", "Boom A")
	host.mu.Lock()
	if len(host.callerNotices) != 0 {
		t.Fatalf("expected no notice while parallel task is running, got %+v", host.callerNotices)
	}
	host.mu.Unlock()

	// t2 finishes -> consolidated failed notice sent once.
	orch.OnBackgroundRunFinished(ctx, room.ThreadID, t2.ID, "run_"+t2.ID, "th_"+t2.ID, "done", "Done B", "")
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.callerNotices) != 1 {
		t.Fatalf("expected 1 consolidated failed notice, got %d: %+v", len(host.callerNotices), host.callerNotices)
	}
	if host.callerNotices[0].Phase != "failed" || !strings.Contains(host.callerNotices[0].Text, "Boom A") || !strings.Contains(host.callerNotices[0].Text, "Done B") {
		t.Fatalf("unexpected notice: %+v", host.callerNotices[0])
	}
}

func TestGoalCallerReportSkippedForInRoomOrigins(t *testing.T) {
	ctx, _, orch, host, room, des, _ := setupGoalCallerRoom(t, true)
	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})

	// Register a fake lane belonging to this room.
	orch.mu.Lock()
	runner := &roomRunner{room: room.ThreadID, botID: des.ID, lane: "lane_in_room"}
	orch.laneOwners["lane_in_room"] = runner
	orch.rooms[room.ThreadID] = &roomLaneState{runners: map[string]*roomRunner{des.ID: runner}}
	orch.mu.Unlock()

	cases := []struct {
		name   string
		body   string
		header string
	}{
		{name: "empty", body: `{"title":"Internal Empty","objective":"No caller"}`},
		{name: "same_room", body: `{"title":"Internal Same Room","objective":"No caller","sourceThreadId":"` + room.ThreadID + `"}`},
		{name: "room_header", body: `{"title":"Internal Header","objective":"No caller"}`, header: room.ThreadID},
		{name: "room_lane_header", body: `{"title":"Internal Lane","objective":"No caller"}`, header: "lane_in_room"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doGoalReq(t, r, "PUT", "/api/rooms/"+room.ThreadID+"/goal", tc.body, tc.header)
			if w.Code != 200 {
				t.Fatalf("PUT goal: %d %s", w.Code, w.Body.String())
			}
			g, _ := orch.Goals.GetActiveGoal(ctx, room.ThreadID)
			if g == nil || g.SourceThreadID != nil {
				t.Fatalf("expected nil SourceThreadID for %s, got %+v", tc.name, g)
			}
			task, err := orch.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Work", OwnerBotID: des.ID})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := orch.ApproveAndStartGoal(ctx, room.ThreadID, tc.header); err != nil {
				t.Fatal(err)
			}
			orch.OnBackgroundRunFinished(ctx, room.ThreadID, task.ID, "run_"+task.ID, "th_"+task.ID, "failed", "", "err")
			if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, "done"); err != nil {
				t.Fatal(err)
			}
		})
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.callerNotices) != 0 {
		t.Fatalf("expected zero caller notices for in-room goals, got %+v", host.callerNotices)
	}
}

func TestGoalBoardLegacyMigrationAddsSourceThreadID(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS bot_goal_tasks; DROP TABLE IF EXISTS bot_goals;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE bot_goals (
			id TEXT PRIMARY KEY,
			room_thread_id TEXT NOT NULL REFERENCES bot_rooms(thread_id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			objective TEXT NOT NULL,
			acceptance_criteria TEXT NOT NULL DEFAULT '[]',
			decisions TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'planning',
			lead_bot_id TEXT,
			approval_id TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	if err := EnsureTables(ctx, db); err != nil {
		t.Fatalf("EnsureTables upgrade failed: %v", err)
	}
	if err := EnsureTables(ctx, db); err != nil {
		t.Fatalf("EnsureTables idempotent rerun failed: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('bot_goals') WHERE name = 'source_thread_id'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected source_thread_id column to exist once, got %d", count)
	}
	_ = dir
}

func TestGoalCallerNoticeKeyBounds(t *testing.T) {
	longID := "goal_" + strings.Repeat("a/b+c=", 20)
	key := goalCallerNoticeKey(longID, "review")
	if !validGoalNoticeKeyRE.MatchString(key) {
		t.Fatalf("notice key %q failed regex check", key)
	}
	if goalCallerNoticeKey(longID, "review") != key {
		t.Fatalf("notice key must be deterministic")
	}
}
