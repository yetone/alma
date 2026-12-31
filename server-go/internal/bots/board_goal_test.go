package bots

import (
	"context"
	"database/sql"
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
