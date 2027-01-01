package bots

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/yetone/alma/server-go/internal/personal"
)

// BoardGoal describes a card entering the room. With no GoalID it may
// only create a fresh goal. A retry names the original goal (and, for a
// card following one particular task, that task).
type BoardGoal struct {
	Title, Objective, Feedback string
	GoalID, TaskID             string
}

// StartBoardGoal publishes the objective and its first task together.
// The normal goal editor upserts the current objective, which would let a
// second card replace work the room already has. Compare the active id
// instead, and dispatch only after the transaction closes.
func (o *Orchestrator) StartBoardGoal(ctx context.Context, room *BotRoomSummary, in BoardGoal) (string, error) {
	if o.getHost() == nil {
		return "", errRoomNotReady
	}
	if room.Paused {
		return "", berr(409, "Resume the room before starting a task")
	}
	if room.BudgetUsd != nil && room.SpentUsd >= *room.BudgetUsd {
		return "", berr(409, "The room has reached its budget")
	}
	g := room.Goal
	fresh := g == nil || g.Status == "done" || g.Status == "cancelled"
	if !fresh && g.ID != in.GoalID {
		return "", berr(409, "This room already has a goal. Link "+g.ID+" or finish it first")
	}
	var priorOwner string
	if in.TaskID != "" && fresh {
		// Never reopen all the siblings of a closed goal just to redo a
		// single linked task. Keep the original worker and instructions
		// in a new, independent objective in this room.
		task, err := o.Goals.GetTaskByID(ctx, in.TaskID)
		if err != nil {
			return "", err
		}
		if task == nil || task.GoalID != in.GoalID || task.RoomThreadID != room.ThreadID {
			return "", berr(409, "The original room task is no longer available")
		}
		if task.Status == "running" || task.Status == "waiting_approval" {
			return "", berr(409, "The original room task is still active")
		}
		priorOwner = task.OwnerBotID
		in.Title = task.Title
		in.Objective += "\n\nOriginal room task:\n" + task.Description
	}
	id := in.GoalID
	// A review sent back to the room gets a new coordinating task. A
	// failed run is retried on its original task, preserving dependencies.
	add := fresh
	if fresh {
		id = "goal_" + shortID()
	} else if in.TaskID == "" && g.Status == "review" {
		add = true
		for _, task := range g.Tasks {
			if task.Status == "failed" {
				add = false
				break
			}
		}
	}
	var owner, description string
	if add {
		var err error
		owner, description, err = o.boardCoordinator(ctx, room, priorOwner)
		if err != nil {
			return "", err
		}
	}
	db, err := o.Registry.db(ctx)
	if err != nil {
		return "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	now := nowISO()
	previous := ""
	if room.ActiveGoalID != nil {
		previous = *room.ActiveGoalID
	}
	// No nested database reads while holding a connection (postmortem 415).
	err = boardUpdate(tx.ExecContext(ctx, `
		UPDATE bot_rooms SET active_goal_id = ?, updated_at = ?
		WHERE thread_id = ? AND COALESCE(active_goal_id, '') = ?
		  AND paused = 0 AND (budget_usd IS NULL OR spent_usd < budget_usd)`,
		id, now, room.ThreadID, previous))
	if err != nil {
		return "", err
	}
	title := personal.Clip(strings.TrimSpace(in.Title), 140)
	if fresh {
		err = boardUpdate(tx.ExecContext(ctx, `
			INSERT INTO bot_goals (id, room_thread_id, title, objective, status, lead_bot_id, created_at, updated_at)
			SELECT ?, ?, ?, ?, 'executing', ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM bot_goals WHERE id = ? AND status NOT IN ('done','cancelled'))
			AND NOT EXISTS (SELECT 1 FROM bot_goal_tasks WHERE goal_id = ? AND status IN ('running','waiting_approval'))`,
			id, room.ThreadID, title, personal.Clip(in.Objective, 4000), owner, now, now, previous, previous))
	} else {
		err = boardUpdate(tx.ExecContext(ctx, `
			UPDATE bot_goals SET status = 'executing', updated_at = ?
			WHERE id = ? AND room_thread_id = ? AND status IN ('review', 'executing') AND status = ?`,
			now, id, room.ThreadID, g.Status))
	}
	if err != nil {
		return "", err
	}
	if add {
		err = boardUpdate(tx.ExecContext(ctx, `
			INSERT INTO bot_goal_tasks (id, goal_id, title, description, owner_bot_id, created_at, updated_at)
			SELECT ?, ?, ?, ?, ?, ?, ?
			WHERE EXISTS (SELECT 1 FROM bot_room_members m JOIN bots b ON m.bot_id = b.id
			              WHERE room_thread_id = ? AND m.bot_id = ? AND b.enabled = 1)`,
			"gtask_"+shortID(), id, title, in.Objective+"\n\n"+description, owner, now, now, room.ThreadID, owner))
	} else {
		feedback := ""
		if text := strings.TrimSpace(in.Feedback); text != "" {
			feedback = "\n\nFeedback from the board:\n" + text
		}
		err = boardUpdate(tx.ExecContext(ctx, `
			UPDATE bot_goal_tasks SET status = 'todo', description = description || ?, run_id = NULL,
				run_thread_id = NULL, result_summary = NULL, updated_at = ?
			WHERE goal_id = ? AND (
				(? = '' AND status = 'failed') OR (id = ? AND status IN ('done', 'review', 'failed'))
			)`, feedback, now, id, in.TaskID, in.TaskID))
	}
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	o.Goals.emit(room.ThreadID)
	o.dispatchReadyGoalTasks(ctx, room.ThreadID, id, true)
	return id, nil
}

func boardUpdate(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return berr(409, "The room or goal has changed. Check its current tasks before trying again")
	}
	return err
}

// A group room has no permanent lead. Its first enabled member coordinates
// this one objective. The other members receive distinct work through the
// room's usual task dispatch and posts, never a copy of the entire job.
func (o *Orchestrator) boardCoordinator(ctx context.Context, room *BotRoomSummary, priorOwner string) (string, string, error) {
	owner := ""
	var peers []string
	for _, m := range room.Members {
		if !m.Enabled || priorOwner != "" && m.BotID != priorOwner {
			continue
		}
		peers = append(peers, "@"+m.Slug)
		if owner == "" || (room.LeadBotID != nil && *room.LeadBotID == m.BotID) {
			owner = m.BotID
		}
	}
	if owner == "" {
		if priorOwner != "" {
			return "", "", berr(409, "The original worker is no longer an enabled member of this room")
		}
		return "", "", berr(409, "This room needs an enabled member")
	}
	bot, err := o.Registry.GetBot(ctx, owner)
	if err != nil {
		return "", "", err
	}
	if bot == nil || !bot.Enabled || o.Registry.IsOverBudget(bot) {
		return "", "", berr(409, "The coordinating bot is unavailable or has reached its daily budget")
	}
	if len(peers) == 1 {
		return owner, "Complete this objective and return the result for review on the board.", nil
	}
	return owner, fmt.Sprintf("Coordinate this objective with the room (%s). Use `alma room post` to consult a peer or `alma room task add` to delegate distinct work. Return the result for review on the board.", strings.Join(peers, ", ")), nil
}

// ApproveBoardResult acknowledges only the exact work the card displays.
// Accepting one task must not complete its siblings or a later goal.
func (o *Orchestrator) ApproveBoardResult(ctx context.Context, roomID, goalID, taskID string) error {
	db, err := o.Registry.db(ctx)
	if err != nil {
		return err
	}
	now := nowISO()
	if taskID != "" {
		if err := boardUpdate(db.ExecContext(ctx, `
			UPDATE bot_goal_tasks SET status = 'done', updated_at = ?
			WHERE id = ? AND goal_id = ? AND status IN ('review','done')
			AND EXISTS (SELECT 1 FROM bot_goals WHERE id = ? AND room_thread_id = ? AND status != 'cancelled')`,
			now, taskID, goalID, goalID, roomID)); err != nil {
			return err
		}
		o.dispatchReadyGoalTasks(ctx, roomID, goalID, true)
		o.Goals.reviewIfComplete(ctx, roomID, goalID)
	} else if err := boardUpdate(db.ExecContext(ctx, `
		UPDATE bot_goals SET status = 'done', updated_at = ?
		WHERE id = ? AND room_thread_id = ? AND (status = 'done' OR
		  (status = 'review' AND NOT EXISTS
		   (SELECT 1 FROM bot_goal_tasks WHERE goal_id = ? AND status NOT IN ('done','review'))))`,
		now, goalID, roomID, goalID)); err != nil {
		return err
	}
	o.Goals.emit(roomID)
	return nil
}
