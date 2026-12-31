package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/bots"
)

func (e boardExecutors) startRoom(ctx context.Context, req board.ExecutionRequest) (board.Execution, error) {
	if e.s.Bots == nil {
		return board.Execution{}, boardUnavailable("Room")
	}
	room, err := e.s.Bots.GetRoom(ctx, req.Target.ID)
	if err != nil {
		return board.Execution{}, err
	}
	if room == nil {
		return board.Execution{}, boardUnknown("room", req.Target.ID)
	}
	// A user can mark a goal done or cancelled independently of its
	// personal workers. Don't start a second goal on top of such a run.
	if g := room.Goal; g != nil && (g.Status == "done" || g.Status == "cancelled") {
		var current board.Execution
		e.roomProgress(ctx, room, g, &current)
		if current.Status == "waiting" {
			return board.Execution{}, boardConflict(current.Result)
		}
	}
	title, _, _ := strings.Cut(req.Task, "\n")
	in := bots.BoardGoal{Title: title, Objective: boardTask(req), Feedback: req.Note}
	if p := req.Previous; p != nil {
		in.GoalID, in.TaskID = p.GoalID, p.TaskID
		// Failed tasks keep their descriptions and owners. Include edits
		// and new attachments in the feedback sent with a retried goal.
		if p.Status == "failed" && p.TaskID == "" && room.Goal != nil && req.Task != room.Goal.Objective {
			in.Feedback = in.Objective
		}
	}
	id, err := e.s.Bots.StartBoardGoal(ctx, room, in)
	if err != nil {
		return board.Execution{}, boardRoomError(err)
	}
	v := board.Execution{Kind: "room", ID: room.ThreadID, Name: room.Title, ThreadID: room.ThreadID, GoalID: id, TaskID: in.TaskID, Status: "running"}
	if id != in.GoalID {
		v.TaskID = "" // a reissued task has its own new goal
	}
	if next, err := e.inspectRoom(ctx, v); err == nil {
		return next, nil
	}
	// The goal is already durable. A read failure must not drop its id.
	return v, nil
}

func boardRoomError(err error) error {
	var native *bots.Error
	if errors.As(err, &native) {
		return &board.Error{Status: native.Status, Code: "room", Message: native.Msg}
	}
	return err
}

func (e boardExecutors) inspectRoom(ctx context.Context, ref board.Execution) (board.Execution, error) {
	o := e.s.Bots
	if o == nil {
		return board.Execution{}, boardUnavailable("Room")
	}
	if ref.TaskID != "" && ref.GoalID == "" {
		t, err := o.Goals.GetTaskByID(ctx, ref.TaskID)
		if err != nil {
			return board.Execution{}, err
		}
		if t == nil {
			return board.Execution{}, boardUnknown("room task", ref.TaskID)
		}
		ref.GoalID = t.GoalID
	}
	var goal *bots.BotGoal
	var err error
	switch {
	case ref.GoalID != "":
		goal, err = o.Goals.GetGoalByID(ctx, ref.GoalID)
	case ref.Status == "":
		// Resolve a room's active goal once, at link time. A card following
		// its discussion stays there even if someone adds a new goal.
		goal, err = o.Goals.GetActiveGoal(ctx, ref.ThreadID)
		if goal != nil && (goal.Status == "done" || goal.Status == "cancelled") {
			goal = nil
		}
	}
	if err != nil {
		return board.Execution{}, err
	}
	if goal == nil && ref.GoalID != "" {
		return board.Execution{}, boardUnknown("room goal", ref.GoalID)
	}
	if goal != nil {
		if ref.ThreadID != "" && ref.ThreadID != goal.RoomThreadID {
			return board.Execution{}, boardConflict("The goal belongs to another room")
		}
		ref.ThreadID, ref.GoalID = goal.RoomThreadID, goal.ID
	}
	room, err := o.GetRoomHeader(ctx, ref.ThreadID)
	if err != nil {
		return board.Execution{}, err
	}
	if room == nil {
		return board.Execution{}, boardUnknown("room", ref.ThreadID)
	}
	v := board.Execution{Kind: "room", ID: room.ThreadID, Name: room.Title, ThreadID: room.ThreadID, GoalID: ref.GoalID, TaskID: ref.TaskID}
	if goal == nil {
		return e.roomDiscussion(ctx, room, v), nil
	}
	if v.TaskID != "" {
		i := slices.IndexFunc(goal.Tasks, func(t bots.BotGoalTask) bool { return t.ID == v.TaskID })
		if i < 0 {
			return board.Execution{}, boardUnknown("room task", v.TaskID)
		}
		goal.Tasks = goal.Tasks[i : i+1]
	}
	e.roomProgress(ctx, room, goal, &v)
	return v, nil
}

func (e boardExecutors) roomDiscussion(ctx context.Context, room *bots.BotRoomSummary, v board.Execution) board.Execution {
	switch {
	case room.Paused || e.waiting(ctx, room.ThreadID):
		v.Status = "waiting"
	case len(room.Runtime.ThinkingBotIDs) > 0 || slices.Contains(e.s.Bots.GeneratingRooms(), room.ThreadID):
		v.Status = "running"
	default:
		v.Status = "todo"
		log := (&serverBotHost{s: e.s}).RoomLog(ctx, room.ThreadID, 10)
		for _, line := range slices.Backward(log) {
			if line.Kind == "bot" {
				v.Status, v.Result = "review", line.Text
				break
			}
			if line.Kind == "human" {
				v.Status = "waiting"
				break
			}
		}
	}
	return v
}

// Read the whole goal or just the task the user selected. A failed
// prerequisite can leave unstarted dependents on an executing goal. Give
// the card a retry only once its other live runs have settled.
func (e boardExecutors) roomProgress(ctx context.Context, room *bots.BotRoomSummary, goal *bots.BotGoal, v *board.Execution) {
	var results, failures []string
	var running, waiting, pending, blocked, reviewing bool
	for _, t := range slices.Backward(goal.Tasks) {
		if len(goal.Tasks) == 1 {
			if t.RunID != nil {
				v.RunID = *t.RunID
			}
			if t.RunThreadID != nil {
				v.RunThreadID = *t.RunThreadID
			}
		}
		// Task edits don't stop a worker, and sending to the worker's
		// thread can resume it. Its actual activity takes precedence.
		if t.RunID != nil {
			if r := boardRun(e.s.personalAgentNow(), *t.RunID); r != nil &&
				strField(r, "goalTaskId") == t.ID && strField(r, "roomThreadId") == room.ThreadID {
				switch st := strField(r, "status"); st {
				case "running", "waiting":
					waiting = waiting || st == "waiting" || t.Status == "waiting_approval" || t.Status == "blocked"
					t.Status, t.ResultSummary = "running", nil
				case "done", "failed", "skipped":
					// If the server stopped between the two writes, a read
					// must never replay completion and dispatch siblings.
					if t.Status == "running" {
						waiting = true
						message := "The worker has finished. Confirm its task status in the room"
						t.ResultSummary = &message
					}
				}
			}
		}
		var text string
		if t.ResultSummary != nil {
			text = strings.TrimSpace(*t.ResultSummary)
		}
		for _, art := range t.Artifacts {
			text += "\n" + art.Label + ": " + art.URI
		}
		if text != "" {
			if len(goal.Tasks) > 1 {
				text = t.Title + ": " + text
			}
			results = append(results, text)
		}
		switch t.Status {
		case "failed":
			if text == "" {
				text = "Room task failed: " + t.Title
			}
			failures = append(failures, text)
		case "blocked":
			blocked = true
		case "waiting_approval":
			waiting = true
		case "running":
			running = true
			if t.RunThreadID != nil && e.waiting(ctx, *t.RunThreadID) {
				waiting = true
			}
		case "todo":
			pending = true
		case "review":
			reviewing = true
		}
	}
	v.Result = strings.Join(results, "\n")
	switch {
	case (goal.Status == "cancelled" || goal.Status == "done") && (running || waiting):
		v.Status, v.Result = "waiting", "The goal was closed while a room task was still running. Wait for the worker to finish or stop it first"
	case goal.Status == "cancelled":
		v.Status, v.Error = "failed", "The room goal was cancelled"
	case v.TaskID == "" && goal.Status == "done":
		v.Status = "review"
	case len(failures) > 0 && !running && !waiting:
		v.Status, v.Error = "failed", strings.Join(failures, "\n")
	case (v.TaskID != "" || goal.Status == "review") && !running && !waiting && !pending && !blocked:
		v.Status = "review"
	case blocked || waiting || room.Paused || goal.Status == "awaiting_plan_ok" || e.waiting(ctx, room.ThreadID):
		v.Status = "waiting"
	case room.BudgetUsd != nil && room.SpentUsd >= *room.BudgetUsd:
		v.Status, v.Result = "waiting", "The room has reached its budget"
	case running:
		v.Status = "running"
	case goal.Status == "planning" || (v.TaskID != "" && pending):
		v.Status = "todo"
	case pending && (goal.Status == "review" || reviewing):
		// An upstream task in review cannot release its dependents.
		v.Status = "waiting"
	case goal.Status == "executing" && !pending && len(goal.Tasks) != 0:
		// Manually marking the last task done after a missed callback
		// can leave the goal open. Reading the card must not close it.
		v.Status = "waiting"
		v.Result = strings.TrimSpace("Confirm the goal status in the room\n\n" + v.Result)
	default:
		v.Status = "running"
	}
}
