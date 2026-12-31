package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/legion"
)

// A board is registered with Go's herdr runtime, but none of these paths
// needs an online hub, a pane or a coding agent installed on this computer.
type boardExecutors struct{ s *Server }

func (s *Server) boardExecutionsChanged() {
	if s.boards != nil {
		s.boards.ExecutionsChanged()
	}
}

// The thread hub holds its own lock here. Only signal a refresh, and never
// unmarshal the (potentially very large) content of a streaming turn.
// A sweep also refreshes cards on startup and when an event is missed.
func boardExecutionEvent(frame []byte) bool {
	rest, ok := bytes.CutPrefix(frame, []byte(`{"type":"`))
	if !ok {
		return false
	}
	i := bytes.IndexByte(rest, '"')
	if i < 0 {
		return false
	}
	switch string(rest[:i]) {
	case "personal_state_changed", "room_state_changed", "legion_changed", "bot_state_changed", "thread_generating",
		"generation_completed", "generation_stopped", "generation_error", "thread_deleted":
		return true
	}
	return false
}

func boardUnavailable(what string) error {
	return &board.Error{Status: 503, Code: "executor_unavailable", Message: what + " is unavailable on this computer"}
}

func boardUnknown(what, id string) error {
	return &board.Error{Status: 404, Code: "not_found", Message: "No such " + what + ": " + id}
}

func boardConflict(message string) error {
	return &board.Error{Status: 409, Code: "execution_conflict", Message: message}
}

// Resolve accepts an exact native id, a Bot slug, or an unambiguous name.
// Start uses the stored id only, even after the target is renamed or deleted.
func (e boardExecutors) Resolve(ctx context.Context, target board.Executor) (board.Executor, error) {
	key := strings.TrimSpace(target.ID)
	if key == "" {
		return board.Executor{}, errors.New("an executor id is required")
	}
	switch target.Kind {
	case "bot":
		if e.s.Bots == nil {
			return board.Executor{}, boardUnavailable("Bot Ask")
		}
		reg := e.s.Bots.Registry
		b, err := reg.GetBot(ctx, key)
		if err != nil {
			return board.Executor{}, err
		}
		if b == nil {
			list, err := reg.ListBots(ctx, true)
			if err != nil {
				return board.Executor{}, err
			}
			for i := range list {
				if strings.EqualFold(list[i].Name, key) {
					if b != nil {
						return board.Executor{}, boardConflict("More than one bot named " + key + ", use its id")
					}
					b = &list[i]
				}
			}
		}
		if b == nil {
			return board.Executor{}, boardUnknown("bot", key)
		}
		if !b.Enabled {
			return board.Executor{}, fmt.Errorf("Bot %q is disabled", b.Name)
		}
		return board.Executor{Kind: "bot", ID: b.ID, Name: b.Name}, nil
	case "room":
		if e.s.Bots == nil {
			return board.Executor{}, boardUnavailable("Room")
		}
		room, err := e.s.Bots.GetRoomHeader(ctx, key)
		if err != nil {
			return board.Executor{}, err
		}
		if room == nil {
			list, err := e.s.Bots.ListRooms(ctx)
			if err != nil {
				return board.Executor{}, err
			}
			for i := range list {
				if strings.EqualFold(list[i].Title, key) {
					if room != nil {
						return board.Executor{}, boardConflict("More than one room named " + key + ", use its id")
					}
					room = &list[i]
				}
			}
		}
		if room == nil {
			return board.Executor{}, boardUnknown("room", key)
		}
		return board.Executor{Kind: "room", ID: room.ThreadID, Name: room.Title}, nil
	case "squad":
		if e.s.legion == nil {
			return board.Executor{}, boardUnavailable("Legion")
		}
		id, name, err := e.s.legion.BoardSquad(key)
		if err != nil {
			return board.Executor{}, boardLegionError(err)
		}
		return board.Executor{Kind: "squad", ID: id, Name: name}, nil
	}
	return board.Executor{}, errors.New("unknown executor")
}

func (e boardExecutors) Start(ctx context.Context, req board.ExecutionRequest) (board.Execution, error) {
	if strings.TrimSpace(req.Target.ID) == "" || strings.TrimSpace(req.Task) == "" {
		return board.Execution{}, errors.New("the execution needs both a target and a task")
	}
	if p := req.Previous; p != nil {
		if p.Kind != req.Target.Kind || p.ID != req.Target.ID {
			return board.Execution{}, boardConflict("Cannot retry on a different executor")
		}
		if p.Status != "failed" && p.Status != "review" {
			return board.Execution{}, boardConflict("This task is already in progress")
		}
		if err := e.checkConversation(ctx, *p, false); err != nil {
			return board.Execution{}, err
		}
	}
	switch req.Target.Kind {
	case "bot":
		return e.startBot(ctx, req)
	case "room":
		return e.startRoom(ctx, req)
	case "squad":
		if e.s.legion == nil {
			return board.Execution{}, boardUnavailable("Legion")
		}
		id, _, err := e.s.legion.BoardSquad(req.Target.ID)
		if err != nil {
			return board.Execution{}, boardLegionError(err)
		}
		if id != req.Target.ID {
			return board.Execution{}, boardUnknown("squad", req.Target.ID)
		}
		opID, err := e.s.legion.DeployForBoard(ctx, id, boardTask(req))
		if err != nil {
			return board.Execution{}, boardLegionError(err)
		}
		return e.operation(ctx, board.Execution{Kind: "squad", ID: id, OperationID: opID})
	}
	return board.Execution{}, errors.New("unknown executor")
}

func boardTask(req board.ExecutionRequest) string {
	text := req.Task
	// Keep the correction near the title, ahead of the original details
	// and results that a native service may truncate (Legion taskMax).
	if note := strings.TrimSpace(req.Note); note != "" {
		title, body, _ := strings.Cut(text, "\n")
		text = title + "\n\nFeedback:\n" + note
		if body = strings.TrimSpace(body); body != "" {
			text += "\n\nTask details:\n" + body
		}
	}
	if p := req.Previous; p != nil && p.Result != "" {
		text += "\n\nPrevious result:\n" + p.Result
	}
	return text
}

func (e boardExecutors) Inspect(ctx context.Context, ref board.Execution) (board.Execution, error) {
	var v board.Execution
	var err error
	switch ref.Kind {
	case "bot":
		v, err = e.inspectBot(ctx, ref)
	case "room":
		v, err = e.inspectRoom(ctx, ref)
	case "squad":
		v, err = e.operation(ctx, ref)
	default:
		err = errors.New("unknown executor")
	}
	if err != nil {
		// A deleted record is conclusive. A temporarily offline service or
		// a database error is not. Never dispatch work from this read path.
		var missing *board.Error
		if ref.Status != "" && errors.As(err, &missing) && missing.Status == 404 {
			ref.Status, ref.Error = "failed", err.Error()
			return ref, nil
		}
		return board.Execution{}, err
	}
	if ref.ID != "" && v.ID != ref.ID {
		return board.Execution{}, boardConflict("The execution belongs to a different executor")
	}
	return v, nil
}

func (e boardExecutors) Approve(ctx context.Context, ref board.Execution) error {
	if err := e.checkConversation(ctx, ref, true); err != nil {
		return err
	}
	if ref.Kind == "room" && ref.GoalID != "" {
		if e.s.Bots == nil {
			return boardUnavailable("Room")
		}
		return boardRoomError(e.s.Bots.ApproveBoardResult(ctx, ref.ThreadID, ref.GoalID, ref.TaskID))
	}
	return nil
}

// A personal send can reopen a finished run. Direct chats and room
// discussions can also start a new turn before the next board event.
// This includes personal runs behind room tasks. Debriefed operations
// are immutable.
func (e boardExecutors) checkConversation(ctx context.Context, ref board.Execution, approval bool) error {
	if ref.ThreadID == "" || ref.Kind == "squad" {
		return nil
	}
	now, err := e.Inspect(ctx, ref)
	if err != nil {
		return err
	}
	if now.Status != "review" && (approval || now.Status != "failed") {
		return boardConflict("The conversation has resumed or changed. Check its latest result")
	}
	return nil
}

func (e boardExecutors) waiting(ctx context.Context, threadID string) bool {
	if threadID == "" {
		return false
	}
	h := &leadHost{s: e.s}
	waiting, _ := h.WaitsOnUser(ctx, threadID)
	// A room member's clock waits on its hidden lane, but the question
	// on screen is addressed to the room itself.
	return waiting || h.almaAsk(threadID) != nil
}

func boardLegionError(err error) error {
	var native *legion.Error
	if errors.As(err, &native) {
		return &board.Error{Status: native.Status, Code: "legion", Message: native.Msg}
	}
	return err
}

func (e boardExecutors) operation(ctx context.Context, ref board.Execution) (board.Execution, error) {
	if e.s.legion == nil {
		return board.Execution{}, boardUnavailable("Legion")
	}
	op, err := e.s.legion.BoardOperation(ref.OperationID)
	if err != nil {
		return board.Execution{}, boardLegionError(err)
	}
	v := board.Execution{Kind: "squad", ID: op.SquadID, Name: op.Name, OperationID: ref.OperationID, Result: op.Result}
	if p := lead.ParseRef(op.Lead); p != nil {
		v.ThreadID, v.PaneID = p.ThreadID, p.Pane
		if p.ComputerID != "" {
			v.PaneID = p.ComputerID + "/" + p.Pane
		}
	}
	switch op.State {
	case "won":
		v.Status = "review"
	case "lost", "ended":
		v.Status, v.Error = "failed", op.Result
	case "active":
		v.Status = "running"
		if op.Waiting || e.waiting(ctx, v.ThreadID) {
			v.Status = "waiting"
		} else if v.PaneID != "" && e.s.leads != nil {
			// A Herdr commander has no chat thread. Read its approval
			// state through Lead after releasing the operation lock.
			if state, ok := e.s.leads.StateOf(ctx, op.Lead); ok && state == "needs_you" {
				v.Status = "waiting"
			}
		}
	default:
		return board.Execution{}, errors.New("unknown Legion operation state")
	}
	return v, nil
}
