package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

func boardRoomStore(t *testing.T) (*Orchestrator, *fakeHost, *BotRoomSummary) {
	t.Helper()
	ctx := t.Context()
	db, dir := openTestDB(t)
	db.SetMaxOpenConns(1)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	bot, err := reg.CreateBot(ctx, CreateBotInput{Slug: "writer", Name: "Writer"})
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{db: db}
	o := NewOrchestrator(reg)
	o.Attach(h)
	room, err := o.CreateRoom(ctx, CreateRoomInput{Title: "Docs", MemberBotIDs: []string{bot.ID, DefaultBotID}})
	if err != nil {
		t.Fatal(err)
	}
	return o, h, room
}

func TestBoardGoalConcurrentStart(t *testing.T) {
	ctx := t.Context()
	o, h, room := boardRoomStore(t)
	in := BoardGoal{Title: "写一份设计审阅意见", Objective: "Review the mockups and suggest edits."}
	// Each caller saw the same empty room before it was sent to the
	// dispatch queue. Only one may publish an objective and a task.
	var wg sync.WaitGroup
	started := make(chan string, 6)
	for range cap(started) {
		wg.Go(func() {
			id, err := o.StartBoardGoal(ctx, room, in)
			if err != nil {
				var target *Error
				if !errors.As(err, &target) || target.Status != 409 {
					t.Errorf("unexpected failure: %v", err)
				}
				return
			}
			started <- id
		})
	}
	wg.Wait()
	if len(started) != 1 || len(h.dispatched) != 1 {
		t.Fatalf("goals=%d dispatches=%d", len(started), len(h.dispatched))
	}
	goalID := <-started
	g, err := o.Goals.GetActiveGoal(ctx, room.ThreadID)
	if err != nil || g.ID != goalID || g.Title != in.Title || len(g.Tasks) != 1 || g.Tasks[0].Status != "running" || g.Tasks[0].RunID == nil {
		t.Fatalf("partial goal %+v %v", g, err)
	}
	if err := o.ApproveBoardResult(ctx, room.ThreadID, goalID, ""); err == nil {
		t.Fatal("accepted a running goal")
	}
	h.mu.Lock()
	task := h.dispatched[0]
	h.mu.Unlock()
	if !strings.Contains(task.Task, in.Objective) || !strings.Contains(task.Task, "@alma") {
		t.Fatalf("missing objective and peers %+v", task)
	}
}

func TestBoardGoalTaskApproval(t *testing.T) {
	ctx := t.Context()
	o, h, room := boardRoomStore(t)
	id := room.ThreadID
	g, err := o.Goals.UpsertGoal(ctx, id, UpsertGoalInput{Title: "Manual", Status: "executing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.StartBoardGoal(ctx, room, BoardGoal{Title: "override"}); err == nil {
		t.Fatal("overwrote a native goal using a stale room snapshot")
	}
	add := func(title string, deps ...string) *BotGoalTask {
		t.Helper()
		n, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: title, OwnerBotID: room.Members[0].BotID, DependsOn: deps})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	one := add("draft")
	two := add("review", one.ID)
	review := "review"
	if _, err := o.Goals.UpdateTask(ctx, one.ID, UpdateGoalTaskInput{Status: &review}); err != nil {
		t.Fatal(err)
	}
	if err := o.ApproveBoardResult(ctx, id, "unrelated", one.ID); err == nil {
		t.Fatal("accepted a different goal")
	}
	if _, err := o.PauseRoom(ctx, id, "waiting"); err != nil {
		t.Fatal(err)
	}
	if err := o.ApproveBoardResult(ctx, id, g.ID, one.ID); err != nil {
		t.Fatal(err)
	}
	if len(h.dispatched) != 0 {
		t.Fatal("approval started a sibling while paused")
	}
	paused := false
	if _, err := o.UpdateRoom(ctx, id, UpdateRoomInput{Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	if len(h.dispatched) != 1 || h.dispatched[0].GoalTaskID != two.ID {
		t.Fatalf("cascade %+v", h.dispatched)
	}
	if err := o.ApproveBoardResult(ctx, id, g.ID, ""); err == nil {
		t.Fatal("approved a pending sibling")
	}
	// Rework only the selected task. The other task keeps its own run.
	room, err = o.GetRoom(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.StartBoardGoal(ctx, room, BoardGoal{GoalID: g.ID, TaskID: one.ID, Feedback: "also include examples"}); err != nil {
		t.Fatal(err)
	}
	if len(h.dispatched) != 2 || h.dispatched[1].GoalTaskID != one.ID || !strings.Contains(h.dispatched[1].Task, "also include examples") {
		t.Fatalf("wrong rework %+v", h.dispatched)
	}
	if latest, err := o.Goals.GetTaskByID(ctx, two.ID); err != nil || latest.Status != "running" || *latest.RunID != "run_"+two.ID {
		t.Fatalf("sibling %+v %v", latest, err)
	}
}

func TestBoardGoalCascadeRespectsLimits(t *testing.T) {
	for _, limit := range []string{"paused", "room budget", "bot budget"} {
		t.Run(limit, func(t *testing.T) {
			ctx := t.Context()
			o, h, room := boardRoomStore(t)
			id := room.ThreadID
			defer o.StopRoom(id)
			goalID, err := o.StartBoardGoal(ctx, room, BoardGoal{Title: "Draft", Objective: "Write a release note"})
			if err != nil || len(h.dispatched) != 1 {
				t.Fatalf("start: %v, %d dispatches", err, len(h.dispatched))
			}
			first := h.dispatched[0].GoalTaskID
			next, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{
				Title: "Publish", OwnerBotID: DefaultBotID, DependsOn: []string{first},
			})
			if err != nil {
				t.Fatal(err)
			}
			zero := 0.0
			switch limit {
			case "paused":
				_, err = o.PauseRoom(ctx, id, "hold")
			case "room budget":
				_, err = o.UpdateRoom(ctx, id, UpdateRoomInput{BudgetUsd: &zero})
			case "bot budget":
				_, err = o.Registry.UpdateBot(ctx, next.OwnerBotID, UpdateBotInput{DailyBudgetUsd: &zero})
			}
			if err != nil {
				t.Fatal(err)
			}
			o.OnBackgroundRunFinished(ctx, id, first, "run_"+first, "th_"+first, "done", "Draft ready", "")
			blocked, err := o.Goals.GetTaskByID(ctx, next.ID)
			if err != nil || blocked == nil || blocked.RunID != nil || len(h.dispatched) != 1 {
				t.Fatalf("dispatched despite %s: %+v, %v", limit, blocked, err)
			}
			if limit == "bot budget" {
				if blocked.Status != "failed" || blocked.ResultSummary == nil || !strings.Contains(*blocked.ResultSummary, "daily budget") {
					t.Fatalf("missing retry reason: %+v", blocked)
				}
				if _, err := o.Registry.UpdateBot(ctx, next.OwnerBotID, UpdateBotInput{ClearDailyBudget: true}); err != nil {
					t.Fatal(err)
				}
				room, err := o.GetRoom(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := o.StartBoardGoal(ctx, room, BoardGoal{GoalID: goalID}); err != nil {
					t.Fatal(err)
				}
			} else {
				if blocked.Status != "todo" {
					t.Fatalf("lost pending task: %+v", blocked)
				}
				o.mu.Lock()
				state := o.rooms[id]
				woke := state != nil && state.activeLocked()
				o.mu.Unlock()
				if woke {
					t.Fatal("woke room members while the room was paused or out of budget")
				}
				resume := false
				var wg sync.WaitGroup
				for range 2 {
					wg.Go(func() {
						if _, err := o.UpdateRoom(ctx, id, UpdateRoomInput{Paused: &resume, ClearBudget: true}); err != nil {
							t.Error(err)
						}
					})
				}
				wg.Wait()
			}
			if len(h.dispatched) != 2 || h.dispatched[1].GoalTaskID != next.ID {
				t.Fatalf("expected one continuation: %+v", h.dispatched)
			}
		})
	}
}

func TestBoardGoalHTTPTaskCascadeWhilePaused(t *testing.T) {
	ctx := t.Context()
	o, h, room := boardRoomStore(t)
	id := room.ThreadID
	defer o.StopRoom(id)
	if _, err := o.StartBoardGoal(ctx, room, BoardGoal{Title: "Draft"}); err != nil {
		t.Fatal(err)
	}
	call := roomRouteCaller(t, o)
	path := "/api/rooms/" + id
	add := func(title string, deps ...string) BotGoalTask {
		t.Helper()
		rec := call("POST", path+"/goal/tasks", map[string]any{"title": title, "dependsOn": deps}, nil)
		var task BotGoalTask
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &task) != nil || task.ID == "" {
			t.Fatalf("add %s: %d %s", title, rec.Code, rec.Body.String())
		}
		return task
	}
	// A coordinator adds a parallel task via alma room task add. Its
	// completion must not count as an explicit Room Start.
	parallel := add("Review")
	next := add("Publish", parallel.ID)
	if parallel.Status != "running" || next.Status != "todo" || len(h.dispatched) != 2 {
		t.Fatalf("unexpected initial tasks: %+v %+v", parallel, next)
	}
	if _, err := o.PauseRoom(ctx, id, "hold"); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{h.dispatched[0].GoalTaskID, parallel.ID} {
		o.OnBackgroundRunFinished(ctx, id, task, "run_"+task, "th_"+task, "done", "Ready", "")
	}
	blocked, err := o.Goals.GetTaskByID(ctx, next.ID)
	if err != nil || blocked == nil || blocked.Status != "todo" || blocked.RunID != nil || len(h.dispatched) != 2 {
		t.Fatalf("cascade during pause: %+v %v", blocked, err)
	}
	// The room stays paused across a restart, even when another ready
	// task arrives before its coordinator resumes it.
	o = NewOrchestrator(o.Registry)
	o.Attach(h)
	defer o.StopRoom(id)
	call = roomRouteCaller(t, o)
	extra := add("Proofread")
	if extra.Status != "todo" || extra.RunID != nil || len(h.dispatched) != 2 {
		t.Fatalf("task started during pause: %+v", extra)
	}
	for range 2 {
		if rec := call("POST", path+"/resume", nil, nil); rec.Code != 200 {
			t.Fatalf("resume: %d %s", rec.Code, rec.Body.String())
		}
	}
	count := map[string]int{}
	for _, run := range h.dispatched {
		count[run.GoalTaskID]++
	}
	if len(h.dispatched) != 4 || count[next.ID] != 1 || count[extra.ID] != 1 {
		t.Fatalf("expected each pending task once: %v", count)
	}
}

func TestBoardGoalStopDoesNotResume(t *testing.T) {
	g := newGroupFixture(t)
	o, ctx, id := g.orch, g.ctx, g.room.ThreadID
	if _, err := o.StartBoardGoal(ctx, g.room, BoardGoal{Title: "Draft"}); err != nil || len(g.host.dispatched) != 1 {
		t.Fatalf("start: %v, %d dispatches", err, len(g.host.dispatched))
	}
	first := g.host.dispatched[0].GoalTaskID
	next, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Publish", DependsOn: []string{first}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.PauseRoom(ctx, id, "hold"); err != nil {
		t.Fatal(err)
	}
	o.OnBackgroundRunFinished(ctx, id, first, "run_"+first, "th_"+first, "done", "Ready", "")
	for _, text := range []string{"等一下", "@developer 先停一下", "@all Please stop."} {
		g.owner(t, text)
		task, err := o.Goals.GetTaskByID(ctx, next.ID)
		if err != nil || task == nil || task.Status != "todo" || task.RunID != nil || len(g.host.dispatched) != 1 {
			t.Fatalf("%q dispatched the pending task: %+v, %v", text, task, err)
		}
		room, err := o.GetRoom(ctx, id)
		if err != nil || room == nil || !room.Paused || room.PauseReason == nil || *room.PauseReason != "hold" {
			t.Fatalf("%q lifted the pause: %v", text, err)
		}
		if len(o.GeneratingRooms()) != 0 || len(g.started()) != 0 {
			t.Fatalf("%q woke a paused room", text)
		}
	}
	// An ordinary message resumes the goal once. Only the addressed
	// member should wake to answer it in the room.
	g.owner(t, "@developer 继续")
	if got := g.waitTurns(t, 1); len(got) != 1 || got[0] != g.dev.ID {
		t.Fatalf("wrong members woke: %v", got)
	}
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	if runs := g.host.dispatched; len(runs) != 2 || runs[1].GoalTaskID != next.ID {
		t.Fatalf("expected one continuation: %+v", runs)
	}
}

func TestBoardGoalAutomaticDispatchChecksMemberBudget(t *testing.T) {
	for _, trigger := range []string{"add task", "complete task", "goal status", "room reply"} {
		t.Run(trigger, func(t *testing.T) {
			ctx := t.Context()
			o, h, room := boardRoomStore(t)
			id := room.ThreadID
			defer o.StopRoom(id)
			goalID, err := o.StartBoardGoal(ctx, room, BoardGoal{Title: "Draft"})
			if err != nil || len(h.dispatched) != 1 {
				t.Fatalf("start: %v, %d dispatches", err, len(h.dispatched))
			}
			zero := 0.0
			if _, err := o.Registry.UpdateBot(ctx, DefaultBotID, UpdateBotInput{DailyBudgetUsd: &zero}); err != nil {
				t.Fatal(err)
			}
			call := roomRouteCaller(t, o)
			request := func(method, path string, body any) {
				t.Helper()
				rec := call(method, "/api/rooms/"+id+"/goal/"+path, body, nil)
				if rec.Code != 200 {
					t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
				}
			}
			first := h.dispatched[0].GoalTaskID
			if trigger == "room reply" || trigger == "goal status" {
				if _, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Review"}); err != nil {
					t.Fatal(err)
				}
			}
			switch trigger {
			case "add task":
				request("POST", "tasks", map[string]string{"title": "Review"})
			case "complete task":
				request("POST", "tasks", map[string]any{"title": "Review", "dependsOn": []string{first}})
				request("PUT", "tasks/"+first, map[string]string{"status": "done"})
			case "goal status":
				request("POST", "status", map[string]string{"status": "executing"})
			case "room reply":
				o.afterRoomPost(ctx, h, id, room.Members[0].BotID)
			}
			goal, err := o.Goals.GetGoalByID(ctx, goalID)
			if err != nil || goal == nil || len(goal.Tasks) != 2 || len(h.dispatched) != 1 {
				t.Fatalf("expected only the original run: %d dispatches, %v", len(h.dispatched), err)
			}
			for _, task := range goal.Tasks {
				if task.ID == first {
					continue
				}
				if task.Status != "failed" || task.RunID != nil || task.ResultSummary == nil || !strings.Contains(*task.ResultSummary, "daily budget") {
					t.Fatalf("missing budget failure: %+v", task)
				}
			}
		})
	}
}

func TestBoardGoalDirectCompletionChecksOwner(t *testing.T) {
	ctx := t.Context()
	o, h, room := boardRoomStore(t)
	id := room.ThreadID
	defer o.StopRoom(id)
	if _, err := o.PauseRoom(ctx, id, "quiet"); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Goals.UpsertGoal(ctx, id, UpsertGoalInput{Title: "Direct start"}); err != nil {
		t.Fatal(err)
	}
	first, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Draft"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Publish", DependsOn: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	call := roomRouteCaller(t, o)
	start := func(headers map[string]string) []DispatchedRunInfo {
		t.Helper()
		rec := call("POST", "/api/rooms/"+id+"/goal/start", nil, headers)
		var result struct{ Dispatched []DispatchedRunInfo }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
			t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
		}
		return result.Dispatched
	}
	token := o.Tokens.Issue(TurnTokenIdentity{BotID: DefaultBotID, RoomThreadID: id})
	for _, headers := range []map[string]string{{"X-Alma-Turn-Token": token}, {"X-Alma-Tool-Call-Id": "tool"}} {
		if runs := start(headers); len(runs) != 0 || len(h.dispatched) != 0 {
			t.Fatalf("tool overrode pause: %+v", runs)
		}
	}
	runs := start(nil)
	if len(runs) != 1 {
		t.Fatalf("native start: %+v", runs)
	}
	run := runs[0]
	o.OnBackgroundRunFinished(ctx, "wrong-room", first.ID, run.ID, run.ThreadID, "done", "stale", "")
	o.OnBackgroundRunFinished(ctx, id, first.ID, run.ID, "wrong-thread", "done", "stale", "")
	if len(h.dispatched) != 1 {
		t.Fatal("invalid completion advanced the goal")
	}
	o.OnBackgroundRunFinished(ctx, id, first.ID, run.ID, run.ThreadID, "done", "ready", "")
	if len(h.dispatched) != 2 || h.dispatched[1].GoalTaskID != next.ID {
		t.Fatalf("lost the explicit native start: %+v", h.dispatched)
	}
}

type boardImmediateHost struct {
	*fakeHost
	orch *Orchestrator
}

func (h boardImmediateHost) DispatchTask(ctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
	run, err := h.fakeHost.DispatchTask(ctx, in)
	h.orch.OnBackgroundRunFinished(ctx, in.RoomThreadID, in.GoalTaskID, run.ID, run.ThreadID, "done", "already finished", "")
	return run, err
}

func TestBoardGoalConcurrentDispatch(t *testing.T) {
	ctx := t.Context()
	o, h, room := boardRoomStore(t)
	o.Attach(boardImmediateHost{h, o})
	if _, err := o.PauseRoom(ctx, room.ThreadID, "quiet"); err != nil {
		t.Fatal(err)
	}
	g, err := o.Goals.UpsertGoal(ctx, room.ThreadID, UpsertGoalInput{Title: "Write", Status: "executing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Goals.AddTask(ctx, room.ThreadID, AddGoalTaskInput{Title: "Manual"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { o.DispatchReadyGoalTasks(ctx, room.ThreadID) })
	}
	wg.Wait()
	if len(h.dispatched) != 1 {
		t.Fatalf("ready task launched %d times", len(h.dispatched))
	}
	got, err := o.Goals.GetGoalByID(ctx, g.ID)
	if err != nil || got.Status != "review" || got.Tasks[0].Status != "done" || got.Tasks[0].ResultSummary == nil || *got.Tasks[0].ResultSummary != "already finished" {
		t.Fatalf("late dispatch reply overwrote completion %+v %v", got, err)
	}
}

type boardRetryHost struct {
	*fakeHost
	orch  *Orchestrator
	quick bool
}

func (h boardRetryHost) DispatchTask(ctx context.Context, in DispatchGoalTaskInput) (*DispatchedRunInfo, error) {
	run, err := h.fakeHost.DispatchTask(ctx, in)
	if h.quick {
		h.orch.OnBackgroundRunFinished(ctx, in.RoomThreadID, in.GoalTaskID, run.ID, run.ThreadID, "done", "new result", "")
	}
	// The previous worker reports after the retry claimed this task but
	// before the host returns the retry's run id.
	h.orch.OnBackgroundRunFinished(ctx, in.RoomThreadID, in.GoalTaskID, "old", "old-thread", "done", "stale", "")
	return run, err
}

func TestBoardGoalLateCompletionDuringRetry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quick bool
	}{{"running", false}, {"already finished", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			o, h, room := boardRoomStore(t)
			o.Attach(boardRetryHost{h, o, tc.quick})
			id := room.ThreadID
			defer o.StopRoom(id)
			g, err := o.Goals.UpsertGoal(ctx, id, UpsertGoalInput{Title: "Manual", Status: "executing"})
			if err != nil {
				t.Fatal(err)
			}
			task, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Draft", OwnerBotID: room.Members[0].BotID})
			if err != nil {
				t.Fatal(err)
			}
			// A stale completion must not unlock work that needs the new result.
			if !tc.quick {
				if _, err := o.Goals.AddTask(ctx, id, AddGoalTaskInput{Title: "Publish", DependsOn: []string{task.ID}}); err != nil {
					t.Fatal(err)
				}
			}
			failed, run, thread := "failed", "old", "old-thread"
			old, err := o.Goals.UpdateTask(ctx, task.ID, UpdateGoalTaskInput{Status: &failed, RunID: &run, RunThreadID: &thread})
			if err != nil {
				t.Fatal(err)
			}
			room, err = o.GetRoom(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := o.StartBoardGoal(ctx, room, BoardGoal{GoalID: g.ID, TaskID: task.ID, Feedback: "Revise"}); err != nil {
				t.Fatal(err)
			}
			// A callback that already read the old row must also lose the
			// race to the new run at the point where it writes its result.
			if o.Goals.finishTaskRun(ctx, old, run, thread, "done", "stale") {
				t.Fatal("a delayed write overwrote the new attempt")
			}
			got, err := o.Goals.GetTaskByID(ctx, task.ID)
			if err != nil || got == nil || got.RunID == nil || *got.RunID != "run_"+task.ID || got.RunThreadID == nil || *got.RunThreadID != "th_"+task.ID {
				t.Fatalf("lost the retry's worker: %+v %v", got, err)
			}
			if len(h.dispatched) != 1 {
				t.Fatalf("unexpected dispatches: %+v", h.dispatched)
			}
			if tc.quick {
				if got.Status != "done" || got.ResultSummary == nil || *got.ResultSummary != "new result" {
					t.Fatalf("lost the fast completion: %+v", got)
				}
			} else if got.Status != "running" || got.ResultSummary != nil {
				t.Fatalf("old worker completed the retry: %+v", got)
			}
		})
	}
}
