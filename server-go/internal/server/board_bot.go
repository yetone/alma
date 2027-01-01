package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
)

func (e boardExecutors) startBot(ctx context.Context, req board.ExecutionRequest) (board.Execution, error) {
	if e.s.Bots == nil {
		return board.Execution{}, boardUnavailable("Bot Ask")
	}
	b, err := e.s.Bots.Registry.GetBot(ctx, req.Target.ID)
	if err != nil {
		return board.Execution{}, err
	}
	if b == nil || b.ID != req.Target.ID {
		return board.Execution{}, boardUnknown("bot", req.Target.ID)
	}
	if !b.Enabled {
		return board.Execution{}, fmt.Errorf("Bot %q is disabled", b.Name)
	}
	if e.s.Bots.Registry.IsOverBudget(b) {
		return board.Execution{}, fmt.Errorf("Bot %q has reached its daily budget", b.Name)
	}
	source := req.ThreadID
	prev := req.Previous
	if prev != nil && prev.ThreadID != "" {
		source = prev.ThreadID
	}
	// A rejected handoff (for example, a disabled Bot) leaves a completed
	// Ask behind. Retry the feedback in that Ask. A failed run or a direct
	// chat supplies context to a new Ask without writing into the old DM.
	a := e.s.personalAgentNow()
	var runStatus string
	if prev != nil {
		runStatus = strField(boardRun(a, prev.RunID), "status")
	}
	switch runStatus {
	case "running", "waiting":
		return board.Execution{}, boardConflict("The conversation has resumed or changed. Check its latest result")
	case "done":
		// A deleted work thread can never accept a follow-up. Only an
		// explicit retry after a failed handoff may replace it. A read
		// error is not evidence that the thread was deleted.
		if db := e.s.DB(); prev.LaunchFailed && db != nil && prev.ThreadID != "" {
			var one int
			err := db.QueryRowContext(ctx, `SELECT 1 FROM chat_threads WHERE id = ?`, prev.ThreadID).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
		}
		input := personal.SendInput{RunID: prev.RunID, Text: boardTask(req), SourceThreadID: req.ThreadID}
		if b.ReasoningEffort != nil {
			input.ReasoningEffort = *b.ReasoningEffort
		}
		if _, _, err := a.Send(ctx, input); err != nil {
			return board.Execution{}, err
		}
		return board.Execution{Kind: "bot", ID: b.ID, Name: b.Name, Status: "running", RunID: prev.RunID, ThreadID: prev.ThreadID}, nil
	}
	title, _, _ := strings.Cut(req.Task, "\n")
	info, err := e.s.askBotDispatch(ctx, bots.AskBotRequest{
		Target: b, CallerLabel: "Board", Title: title, Task: boardTask(req),
		SourceThreadID: source, ReportThreadID: req.ThreadID,
	})
	if err != nil {
		return board.Execution{}, err
	}
	return board.Execution{Kind: "bot", ID: b.ID, Name: b.Name, Status: "running", RunID: info.ID, ThreadID: info.ThreadID}, nil
}

// Personal's CLI accepts prefixes. A persistent binding must be exact.
func boardRun(a *personal.Agent, id string) *jsonx.Object {
	if a != nil && id != "" {
		if run := a.GetRun(id); run != nil && strField(run, "id") == id {
			return run
		}
	}
	return nil
}

// A dedicated Bot Ask thread and its run id identify the same work. Prefer
// the run over the last chat message: an approval, a milestone or the end
// of one turn is not necessarily the end of the run.
func (e boardExecutors) inspectBot(ctx context.Context, ref board.Execution) (board.Execution, error) {
	if e.s.Bots == nil {
		return board.Execution{}, boardUnavailable("Bot Ask")
	}
	if ref.RunID == "" && ref.ThreadID != "" {
		if meta := e.s.threadMetadataForFollow(ctx, ref.ThreadID); meta != nil {
			run, _ := jsonx.AsObject(meta.Val("personalRun"))
			ref.RunID = strField(run, "runId")
		}
	}
	if ref.RunID == "" {
		return e.botChat(ctx, ref.ThreadID)
	}
	a := e.s.personalAgentNow()
	if a == nil {
		return board.Execution{}, boardUnavailable("Bot Ask")
	}
	run := boardRun(a, ref.RunID)
	if run == nil {
		// Personal retains a finite history. Evicting an old, finished
		// run must not destroy its stored result or prevent acceptance.
		if ref.Status == "review" || ref.Status == "failed" {
			return ref, nil
		}
		return board.Execution{}, boardUnknown("bot run", ref.RunID)
	}
	if strField(run, "roomThreadId") != "" || strField(run, "goalTaskId") != "" {
		return board.Execution{}, boardConflict("Link the room goal or task for this run")
	}
	v := board.Execution{Kind: "bot", ID: strField(run, "botId"), ThreadID: strField(run, "threadId"), RunID: ref.RunID}
	if v.ID == "" || v.ThreadID == "" {
		return board.Execution{}, errors.New("this is not a Bot Ask run with a chat")
	}
	if ref.ThreadID != "" && v.ThreadID != ref.ThreadID {
		return board.Execution{}, boardConflict("This run belongs to a different thread")
	}
	b, err := e.s.Bots.Registry.GetBot(ctx, v.ID)
	if err != nil {
		return board.Execution{}, err
	}
	v.Name = ref.Name
	if b != nil && b.ID == v.ID {
		v.Name = b.Name
	} else if v.Name == "" {
		v.Name = v.ID
	}
	v.Result = strField(run, "summary")
	switch strField(run, "status") {
	case "done":
		v.Status = "review"
	case "failed", "skipped":
		v.Status, v.Error = "failed", strField(run, "error")
		if v.Error == "" {
			v.Error = v.Result
		}
	case "running", "waiting":
		v.Status = strField(run, "status")
		if e.waiting(ctx, v.ThreadID) {
			v.Status = "waiting"
		}
		v.Result = strField(run, "milestone")
	default:
		return board.Execution{}, errors.New("unknown bot run status")
	}
	return v, nil
}

// A DM or an existing bot chat can also be followed without sending to it.
// Use the same activity, active message path and outcome as alma thread wait.
func (e boardExecutors) botChat(ctx context.Context, threadID string) (board.Execution, error) {
	if e.s.DB() == nil {
		return board.Execution{}, boardUnavailable("Bot chat")
	}
	id, room, ok := e.s.threadBot(ctx, threadID)
	if err := ctx.Err(); err != nil {
		return board.Execution{}, err
	}
	if !ok || room || id == "" {
		return board.Execution{}, boardUnknown("bot chat", threadID)
	}
	b, err := e.s.Bots.Registry.GetBot(ctx, id)
	if err != nil {
		return board.Execution{}, err
	}
	if b == nil || b.ID != id {
		return board.Execution{}, boardUnknown("bot", id)
	}
	v := board.Execution{Kind: "bot", ID: b.ID, Name: b.Name, ThreadID: threadID}
	if e.waiting(ctx, threadID) {
		v.Status = "waiting"
		return v, nil
	}
	code, result := e.s.selfCall(ctx, http.MethodGet, threadPath(threadID, "/run-status?reply=1"), nil)
	payload, ok := jsonx.AsObject(result)
	if code != http.StatusOK || !ok {
		return board.Execution{}, boardUnavailable("Bot chat status")
	}
	switch state := strField(payload, "state"); state {
	case "running":
		v.Status = "running"
	case "idle":
		v.Status = "todo"
	case "done":
		reply, _ := jsonx.AsObject(payload.Val("reply"))
		v.Status, v.Result = "review", strField(reply, "text")
	case "error", "stopped":
		v.Status, v.Error = "failed", errorText(payload, state)
	default:
		return board.Execution{}, errors.New("unknown bot chat state")
	}
	return v, nil
}
