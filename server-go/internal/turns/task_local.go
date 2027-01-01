package turns

// G32c, part 2: Node's side of a Go-driven Task run (go-task-run.ts) in Go,
// for a Node-less turn's Task. The run (task_run.go) talks to Node through
// two seams, TaskRunBridge (the record, event, call and finish ops) and
// TaskEventPusher (the pushed events); localTaskSide answers both:
//
//   - setup (the pushed `setup` event): the run's state, as run-setup
//     leaves it (the subagent stream's context: the parent thread, the
//     turn's row, the Task call, the subagent message id Go chose);
//   - record (startRun, applyRecord): Go's copy took the write already
//     (recordInGo, or the op here); a start begins the rearview chain
//     agent:<id>, owns the record while the run lives (tasks.Mirror.Own:
//     isAgentRunning, and a Node woken mid-run leaves it alone) and ties
//     the run to the parent turn's stop (cancelGoSubagentRun); the result
//     runs the completion listener (server.ts setupBackgroundTaskResume:
//     a background run's completion resumes the parent thread, G28b's
//     queue) and endRun;
//   - the events (handleEvent): added, delta and the end's completed go to
//     the subagent stream (subagent_stream.go), the tool lines to the
//     task's messages, bash_stream to the subagent's card;
//   - finish (finishRun): the end's rearview visits, the completed frame
//     (a failure's: the failure line in the task's messages and the
//     unfinished tool parts marked output-error).
//
// Tracing and usage are Go's (goFinish). fireSubagentDidCompleteHook is
// plugins' only: a Node-less turn has none. The run's calls (validate, the
// Bash gate, the tool result clean) are G32d's (call, below).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/agentcrew"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/rearview"
	"github.com/yetone/alma/server-go/internal/subagentprompt"
)

// localTaskSide answers a Node-less turn's Task runs' Node seams.
type localTaskSide struct{ t *turn }

var (
	_ TaskRunBridge   = localTaskSide{}
	_ TaskEventPusher = localTaskSide{}
)

// localTaskRun is go-task-run.ts's RunState.
type localTaskRun struct {
	taskID   string
	threadID string
	stream   *subagentStream // nil: no progress (no parent row)

	mu            sync.Mutex
	lastMessage   *jsjson.Object
	started       bool
	background    bool
	goFinish      bool
	streamErrored bool
	stopAbort     func() bool
	subShellID    string

	// request is the setup's SubagentRequest (its compaction gate and model);
	// lastCompactionStep the step compaction last rewrote (nil: none yet).
	request            *SubagentRequest
	lastCompactionStep *int
	compactThrash      subagentCompactThrash
}

func (r *localTaskRun) isBackground() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.background
}

// abortedReason is String(new AbortController().abort()'s reason): the
// turn's stop gives none.
const abortedReason = "AbortError: This operation was aborted"

func (b localTaskSide) run(taskID string) *localTaskRun {
	v, ok := b.t.r.localTaskRuns.Load(taskID)
	if !ok {
		return nil
	}
	return v.(*localTaskRun)
}

// PushTaskEvent is goTaskEventPushed: setup, record, then the run's events.
func (b localTaskSide) PushTaskEvent(_ context.Context, taskID, _ string, raw json.RawMessage) error {
	v, err := jsjson.Decode(raw)
	if err != nil {
		return err
	}
	ev, ok := v.(*jsjson.Object)
	if !ok {
		return fmt.Errorf("task event: not an object")
	}
	b.event(taskID, ev)
	return nil
}

// Fence: the events are handled as they are pushed.
func (b localTaskSide) Fence(context.Context) error { return nil }

func (b localTaskSide) event(taskID string, ev *jsjson.Object) {
	switch ev.GetString("type") {
	case "setup":
		b.setup(taskID, ev)
		return
	case "record":
		if _, err := b.applyRecord(taskID, ev); err != nil {
			log.Printf("[GoTaskRun] record %s: %v", taskID, err)
		}
		return
	}
	run := b.run(taskID)
	if run == nil {
		log.Printf("[GoTaskRun] %s event for task %s: no run", ev.GetString("type"), taskID)
		return
	}
	b.handleEvent(run, ev)
}

// TurnTaskRun is goTaskRunOp.
func (b localTaskSide) TurnTaskRun(ctx context.Context, req nodebridge.TurnTaskRunRequest) (json.RawMessage, error) {
	switch req.Op {
	case "record":
		// The copy did not take it in recordInGo (no recordPush): here.
		rec, ok := b.t.r.Tasks.Adopt(req.TaskID, taskFieldsOf(req.Base), taskFieldsOf(req.Fields))
		if !ok {
			return taskJSON(jsjson.Obj("error", "task "+req.TaskID+": Go's copy of the records cannot take it")), nil
		}
		raw, ok := recordEvent(req)
		if !ok {
			return taskJSON(jsjson.Obj("error", "task "+req.TaskID+": bad record")), nil
		}
		ev, _ := jsjson.Decode(raw)
		if _, err := b.applyRecord(req.TaskID, ev.(*jsjson.Object)); err != nil {
			return taskJSON(jsjson.Obj("error", err.Error())), nil
		}
		return json.Marshal(recordState(rec))
	case "event":
		v, err := jsjson.Decode(req.Event)
		if err != nil {
			return nil, err
		}
		if ev, ok := v.(*jsjson.Object); ok {
			b.event(req.TaskID, ev)
		}
		return json.RawMessage(`{}`), nil
	case "finish":
		run := b.run(req.TaskID)
		if run == nil {
			return taskJSON(jsjson.Obj("error", "no run for task "+req.TaskID)), nil
		}
		ev := jsjson.Obj("type", "finish")
		if v, err := jsjson.Decode(req.End); err == nil {
			ev.Set("end", v)
		}
		if req.Success {
			ev.Set("success", true)
			ev.Set("finalText", req.FinalText)
		}
		if len(req.Failure) > 0 {
			if v, err := jsjson.Decode(req.Failure); err == nil {
				ev.Set("failure", v)
			}
		}
		if req.Stack != "" {
			ev.Set("stack", req.Stack)
		}
		if stack := b.finishRun(run, ev); stack != "" {
			return taskJSON(jsjson.Obj("stack", stack)), nil
		}
		return json.RawMessage(`{}`), nil
	case "call":
		return b.call(ctx, req.TaskID, req.CallOp, req.Req)
	}
	return taskJSON(jsjson.Obj("error", "unknown task-run op "+req.Op)), nil
}

// setup is goTaskRunSetup's state for the request Go built: the subagent
// stream's context (createSubagentContext with Go's message id).
func (b localTaskSide) setup(taskID string, ev *jsjson.Object) {
	t := b.t
	run := &localTaskRun{taskID: taskID, threadID: t.p.ThreadID}
	if v, ok := ev.Get("request"); ok {
		if raw, err := jsjson.Marshal(v); err == nil {
			var in SubagentRequest
			if json.Unmarshal(raw, &in) == nil {
				run.request = &in
			}
		}
	}
	parentMessageID := t.messageStorageID()
	if run.threadID != "" && parentMessageID != "" {
		c := subagentStreamCtx{TaskID: taskID, ThreadID: run.threadID, ParentMessageID: parentMessageID,
			ParentToolCallID: ev.GetString("toolCallId"), SubagentMessageID: ev.GetString("subagentMessageId")}
		if v, ok := ev.Get("goFinish"); ok {
			if gf, ok := v.(*jsjson.Object); ok {
				c.Model = gf.GetString("usageModel") // Go's setup never sends an effort
			}
		}
		overflow := t.p.NativeTools != nil && t.p.NativeTools.Overflow
		run.stream = t.r.newSubagentStream(c, t.p.OverflowDir, overflow)
	}
	t.r.localTaskRuns.Store(taskID, run)
}

// applyRecord is the record op's: Go's copy took the write already.
func (b localTaskSide) applyRecord(taskID string, ev *jsjson.Object) (*localTaskRun, error) {
	run := b.run(taskID)
	if v, _ := ev.Get("start"); v == true {
		if run == nil {
			return nil, fmt.Errorf("no run for task %s", taskID)
		}
		b.startRun(run, ev)
	} else if run != nil {
		if bg, _ := ev.Get("background"); bg == true {
			run.mu.Lock()
			run.background = true
			run.mu.Unlock()
		}
	}
	res, _ := ev.Get("result")
	if result, ok := res.(*jsjson.Object); ok {
		if v, _ := ev.Get("crewResult"); v == true {
			b.syncCrew(taskID, result)
		}
		b.notifyCompletion(taskID, result)
		b.endRun(run, taskID, result)
	}
	return run, nil
}

// startRun: rearview.begin, the run owned (trackGoAgentRun's
// isAgentRunning, for any run Go drives here), the parent's stop.
func (b localTaskSide) startRun(run *localTaskRun, ev *jsjson.Object) {
	t := b.t
	id := run.taskID
	threadID := run.threadID
	if threadID == "" {
		threadID = b.recordString(id, "parentThreadId")
	}
	if t.r.Rearview != nil {
		t.r.Rearview.Begin("agent:"+id, "agent", threadID)
	}
	t.r.Tasks.Own(id, true)
	run.mu.Lock()
	gf, _ := ev.Get("goFinish")
	bg, _ := ev.Get("background")
	run.goFinish = gf == true
	run.background = bg == true
	run.started = true
	// The parent's explicit abort (user Stop) stops the run, a background
	// one too, as cancelGoSubagentRun does. A normal turn exit or retry
	// attempt exit cancels t.ctx with t.isAborted()==false and must leave
	// background / timeout-promoted runs alive.
	r := t.r
	run.stopAbort = context.AfterFunc(t.ctx, func() {
		if !t.isAborted() {
			return
		}
		if c, ok := r.taskRuns.Load(id); ok {
			c.(context.CancelFunc)()
		}
	})
	run.mu.Unlock()
	if !run.goFinish {
		log.Printf("[Subagent %s] Node-less run without goFinish: its trace is not written", id)
	}
	log.Printf("[Subagent %s] runs in Go (Go drives the task, Node-less)", id)
}

// endRun: rearview.end, the parent's stop let go, the run no longer owned.
func (b localTaskSide) endRun(run *localTaskRun, taskID string, result *jsjson.Object) {
	r := b.t.r
	if run != nil {
		run.mu.Lock()
		started, stop, subShellID := run.started, run.stopAbort, run.subShellID
		run.subShellID = ""
		run.mu.Unlock()
		if subShellID != "" {
			if c, ok := r.Bridge.(interface {
				TurnShellClose(ctx context.Context, turnID string, aborted bool) (bool, error)
			}); ok {
				ctx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
				_, _ = c.TurnShellClose(ctx, subShellID, b.t.isAborted())
				cancel()
			}
		}
		if started && r.Rearview != nil {
			mark := rearviewFail
			if s, _ := result.Get("success"); jsTruthy(s) {
				mark = rearviewOK
			}
			r.Rearview.End("agent:"+taskID, mark)
		}
		if stop != nil {
			stop()
		}
		if started {
			r.Tasks.Own(taskID, false)
		}
	}
	r.localTaskRuns.Delete(taskID)
}

// syncCrew is syncTaskResultToCrew: the crew run's status and summary.
func (b localTaskSide) syncCrew(taskID string, result *jsjson.Object) {
	if b.t.r.DB == nil {
		return
	}
	status := "failed"
	if s, _ := result.Get("success"); jsTruthy(s) {
		status = "completed"
	}
	text := jsToString(jsOr(jsOr(taskField(result, "result"), taskField(result, "error")), ""))
	var summary *string
	if s, ok := agentcrew.SummarizeMarkdown(text, 280); ok {
		summary = &s
	} else {
		// A cut through a surrogate pair Node would store as is: the
		// status alone.
		log.Printf("[AgentCrew] task %s: the result's summary is left out", taskID)
	}
	if err := agentcrew.UpdateRunByTask(context.Background(), b.t.r.DB(), taskID, status, summary); err != nil {
		log.Printf("[AgentCrew] Failed to sync task result: %v", err)
	}
}

func (b localTaskSide) record(taskID string) *jsjson.Object {
	text, ok := b.t.r.Tasks.Get(taskID)
	if !ok {
		return nil
	}
	v, err := jsjson.DecodeString(text)
	if err != nil {
		return nil
	}
	o, _ := v.(*jsjson.Object)
	return o
}

func (b localTaskSide) recordString(taskID, key string) string {
	if rec := b.record(taskID); rec != nil {
		return rec.GetString(key)
	}
	return ""
}

// notifyCompletion is setupBackgroundTaskResume's onTaskCompletion
// listener: a background run's completion for its parent thread, to G28b's
// queue (or Node's, woken, when Go's is not taking them).
func (b localTaskSide) notifyCompletion(taskID string, result *jsjson.Object) {
	rec := b.record(taskID)
	if rec == nil {
		return
	}
	bg, _ := rec.Get("runInBackground")
	parent := rec.GetString("parentThreadId")
	if !jsTruthy(bg) || parent == "" {
		return
	}
	label := taskID
	if d, _ := rec.Get("description"); jsTruthy(d) {
		label = jsToString(d)
	}
	text := jsOr(jsOr(taskField(result, "result"), taskField(result, "error")), "")
	var summary any = jsjson.Undefined
	if s := jsonx.TrimJS(jsToString(text)); s != "" {
		if s = cutUnits(s, 200); s != "" {
			summary = s
		}
	}
	ok, _ := result.Get("success")
	c := jsjson.Obj("threadId", parent, "kind", "agent", "id", taskID, "label", cutUnits(label, 80), "ok", jsTruthy(ok), "summary", summary)
	if durMs, hasDur := subagentCompletionDurationMs(rec, result); hasDur {
		c.Set("durationMs", float64(durMs))
	}
	if _, err := (localBridge{b.t}).TurnBash(context.Background(), nodebridge.TurnBashRequest{Op: "done", Completion: c}); err != nil {
		log.Printf("[BGResume] task completion listener error: %v", err)
	}
}

func subagentCompletionDurationMs(rec, result *jsjson.Object) (int64, bool) {
	startStr := rec.GetString("startedAt")
	if startStr == "" {
		startStr = rec.GetString("createdAt")
	}
	endStr := ""
	if result != nil {
		endStr = result.GetString("completedAt")
	}
	if endStr == "" {
		endStr = rec.GetString("updatedAt")
	}
	if startStr == "" || endStr == "" {
		return 0, false
	}
	s, err1 := time.Parse(time.RFC3339Nano, startStr)
	e, err2 := time.Parse(time.RFC3339Nano, endStr)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	ms := e.Sub(s).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	return ms, true
}

// appendMessage is appendTaskMessage.
func (b localTaskSide) appendMessage(taskID, role, content string) {
	b.t.r.Tasks.AppendMessage(taskID, role, content, taskNow())
}

// handleEvent is go-task-run.ts's.
func (b localTaskSide) handleEvent(run *localTaskRun, ev *jsjson.Object) {
	noteWatchdog := func() {
		NoteSubagentActivity(run.taskID)
		if !run.isBackground() {
			b.t.resetWatchdog()
		}
	}
	switch ev.GetString("type") {
	case "added":
		msg, _ := mustGet(ev, "message").(*jsjson.Object)
		run.mu.Lock()
		run.lastMessage = msg
		run.mu.Unlock()
		noteWatchdog()
		if run.stream != nil && msg != nil {
			run.stream.Added(msg)
		}
	case "delta":
		noteWatchdog()
		if run.stream != nil {
			deltas, _ := mustGet(ev, "deltas").([]any)
			if deltas == nil {
				deltas = []any{}
			}
			run.stream.Delta(deltas)
		}
	case "tool":
		noteWatchdog()
		b.appendMessage(run.taskID, "tool", jsToString(jsOr(mustGet(ev, "text"), "")))
	case "stream_error":
		run.mu.Lock()
		run.streamErrored = true
		run.mu.Unlock()
		raw, _ := jsjson.Marshal(mustGet(ev, "error"))
		log.Printf("[Subagent] Stream error: %s", raw)
	case "bash_stream":
		noteWatchdog()
		b.bashStream(run, ev)
	case "bash_part":
		noteWatchdog()
		b.bashPart(run, ev)
	case "finish":
		b.finishRun(run, ev)
	}
}

// bashStream is the subagent bash streaming context's broadcastBashStream:
// the chunk on the subagent's card.
func (b localTaskSide) bashStream(run *localTaskRun, ev *jsjson.Object) {
	chunk := jsjson.NewObject()
	if out, _ := mustGet(ev, "stdout").(string); out != "" {
		chunk.Set("stdout", out)
	}
	if errOut, _ := mustGet(ev, "stderr").(string); errOut != "" {
		chunk.Set("stderr", errOut)
	}
	b.bashDelta(run, "tool_output_streaming", jsToString(jsOr(mustGet(ev, "toolCallId"), "")), "stream", chunk)
}

// bashPart is Go's own gate on the subagent's card (G32d): the part update
// (broadcastBashPartUpdate), then a denial's stderr line.
func (b localTaskSide) bashPart(run *localTaskRun, ev *jsjson.Object) {
	id := jsToString(jsOr(mustGet(ev, "toolCallId"), ""))
	b.bashDelta(run, "part_update", id, "updates", mustGet(ev, "updates"))
	if errOut, _ := mustGet(ev, "stderr").(string); errOut != "" {
		b.bashDelta(run, "tool_output_streaming", id, "stream", jsjson.Obj("stderr", errOut))
	}
}

// bashDelta is broadcastSubagentBashDelta: one delta for the card, when its
// stream has an accumulator, numbered by the global subagentBashSeq.
func (b localTaskSide) bashDelta(run *localTaskRun, typ, toolCallID, key string, v any) {
	if run.stream == nil {
		return
	}
	sv, ok := b.t.r.subStreams.Load(run.stream.ctx.SubagentMessageID)
	if !ok {
		return
	}
	s := sv.(*subagentStream)
	d := jsjson.Obj("type", typ, "messageId", s.ctx.SubagentMessageID, "threadId", s.ctx.ThreadID,
		"seq", float64(b.t.r.subagentBashSeq.Add(1)), "partIndex", float64(-1), "toolCallId", toolCallID, key, v)
	s.broadcast("subagent_message_delta", jsjson.Obj("context", s.ctx.js(), "deltas", []any{d}))
}

// call is answerGoSubagentCall for a Node-less run (G32d). validate, tool
// fallbacks, and the tool result's clean use the parent turn's localBridge
// (Go's first, waking Node's tool shell on demand when ToolShell is set); the
// Bash gate is Go's (bashGateGo with a local bashCtx), so a gate call here is
// one Go could not decide.
func (b localTaskSide) call(ctx context.Context, taskID, op string, raw json.RawMessage) (json.RawMessage, error) {
	t := b.t
	switch op {
	case "validate":
		var req nodebridge.TurnValidateRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		req.TurnID = t.p.TurnID
		resp, err := (localBridge{t}).TurnValidate(ctx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	case "tool-result":
		var req nodebridge.TurnToolResultRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		b.visit(taskID, req.Rearview)
		req.Rearview = nil
		req.TurnID = t.p.TurnID
		resp, err := (localBridge{t}).TurnToolResult(ctx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	case "tool":
		var req nodebridge.TurnToolRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		b.visit(taskID, req.Rearview)
		req.Rearview = nil
		req.TurnID = t.p.TurnID
		if req.BashEnv == nil {
			req.BashEnv = t.nodeBashEnv(req.ToolName)
		}
		resp, err := b.callTool(ctx, taskID, req)
		if err != nil {
			if errors.Is(err, ErrNodeLess) {
				return nil, fmt.Errorf("%w: a Task run's tool %s", err, req.ToolName)
			}
			return nil, err
		}
		return json.Marshal(resp)
	case "bash":
		var req nodebridge.TurnBashRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		switch req.Op {
		case "stream":
			if run := b.run(taskID); run != nil {
				ev := jsjson.Obj("toolCallId", req.ToolCallID, "stdout", req.Stdout, "stderr", req.Stderr)
				b.bashStream(run, ev)
			}
			return json.RawMessage(`{}`), nil
		case "gate":
			if t.ctx.Err() != nil {
				return taskJSON(jsjson.Obj("aborted", true, "error", "Generation stopped")), nil
			}
			return taskJSON(jsjson.Obj("error", "The Bash permission check needs Alma's Node side, which this run does not have.")), nil
		}
		return taskJSON(jsjson.Obj("error", "unknown bash op "+req.Op)), nil
	case "compact":
		return b.compact(ctx, taskID, raw)
	}
	return json.RawMessage(`{}`), nil
}

// callTool delegates a subagent's Node tool fallback to the parent turn's
// ToolShell when that shell includes req.ToolName; otherwise it builds a
// subagent-scoped shell carrying the subagent's tool keys and closes it on
// endRun.
func (b localTaskSide) callTool(ctx context.Context, taskID string, req nodebridge.TurnToolRequest) (*nodebridge.TurnToolResponse, error) {
	t := b.t
	parent := t.p.ToolShell
	if parent == nil || len(parent.Tools) == 0 || slices.Contains(parent.Tools, req.ToolName) {
		return (localBridge{t}).TurnTool(ctx, req)
	}
	if t.r.Bridge == nil {
		return nil, ErrNodeLess
	}
	if need := t.r.NeedNode; need != nil {
		if err := need(ctx, "go turn subagent tool "+req.ToolName); err != nil {
			return nil, err
		}
	}
	extra := []string{req.ToolName}
	if typ := b.recordString(taskID, "subagentType"); typ != "" {
		if keys, ok := subagentprompt.ToolSet(typ); ok {
			extra = append(extra, keys...)
		}
	}
	shell := *parent
	shell.EffectiveToolKeys = mergeUniqueStrings(parent.EffectiveToolKeys, extra)
	if !slices.Contains(parent.ToolKeys, "__auto__") {
		shell.ToolKeys = mergeUniqueStrings(parent.ToolKeys, extra)
	}
	shell.ActiveTools = nil
	shell.Tools = nil
	subTurnID := t.p.TurnID + ":sub:" + taskID
	if run := b.run(taskID); run != nil {
		run.mu.Lock()
		run.subShellID = subTurnID
		run.mu.Unlock()
	}
	req.TurnID = subTurnID
	req.Shell = &shell
	return t.r.Bridge.TurnTool(ctx, req)
}

func mergeUniqueStrings(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(base)+len(extra))
	for _, s := range base {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// visit is handlers.visitRearview: a tool's visits on the run's chain.
func (b localTaskSide) visit(taskID string, visits []nodebridge.RearviewVisit) {
	rv := b.t.r.Rearview
	if rv == nil {
		return
	}
	for _, v := range visits {
		if v.Mark != rearviewOK && v.Mark != rearviewFail {
			continue
		}
		if w := rearview.ToolWaypoint(v.Tool); w != "" {
			rv.Visit("agent:"+taskID, w, v.Mark)
		}
	}
}

// finishRun is go-task-run.ts's, Go tracing (goFinish): the stack is Go's.
func (b localTaskSide) finishRun(run *localTaskRun, ev *jsjson.Object) string {
	t := b.t
	end, _ := mustGet(ev, "end").(*jsjson.Object)
	if end == nil {
		end = jsjson.NewObject()
	}
	if visits, _ := mustGet(end, "rearview").([]any); len(visits) > 0 {
		vs := make([]nodebridge.RearviewVisit, 0, len(visits))
		for _, v := range visits {
			if o, _ := v.(*jsjson.Object); o != nil {
				vs = append(vs, nodebridge.RearviewVisit{Tool: o.GetString("tool"), Mark: o.GetString("mark")})
			}
		}
		b.visit(run.taskID, vs)
	}
	run.mu.Lock()
	if fm, _ := mustGet(end, "finalMessage").(*jsjson.Object); fm != nil {
		run.lastMessage = fm
	}
	last := run.lastMessage
	run.mu.Unlock()
	if s, _ := ev.Get("success"); s == true {
		if run.stream != nil {
			run.stream.Completed(last)
		}
		return ""
	}
	failure, _ := mustGet(ev, "failure").(*jsjson.Object)
	if failure == nil {
		failure = jsjson.NewObject()
	}
	stack, _ := mustGet(ev, "stack").(string)
	errorMessage := jsToString(jsOr(mustGet(failure, "message"), ""))
	signal := "aborted=false"
	if t.ctx.Err() != nil {
		signal = "aborted=true reason=" + abortedReason
	}
	var line strings.Builder
	line.WriteString("❌ " + jsToString(mustGet(failure, "name")) + ": " + errorMessage)
	line.WriteString("\nabort signal: " + signal)
	if lt, _ := mustGet(failure, "lastToolCall").(*jsjson.Object); lt != nil {
		in := mustGet(lt, "input")
		if in == nil || jsjson.IsUndefined(in) {
			in = ""
		}
		line.WriteString(fmt.Sprintf("\nlast tool call: #%s %s (%s) %s", jsToString(mustGet(failure, "toolCallCount")),
			jsToString(mustGet(lt, "name")), jsToString(mustGet(lt, "state")), jsToString(in)))
	}
	if stack != "" {
		line.WriteString("\n" + stack)
	}
	b.appendMessage(run.taskID, "system", line.String())
	if run.stream != nil {
		if last == nil {
			// A run stopped before its first message still ends its stream.
			run.stream.Completed(nil)
		} else {
			run.stream.Completed(failedFinal(last, errorMessage))
		}
	}
	return stack
}

// failedFinal is the last message with its unfinished tool parts marked
// output-error.
func failedFinal(last *jsjson.Object, errorMessage string) *jsjson.Object {
	msg := last.Clone()
	parts, _ := mustGet(last, "parts").([]any)
	fixed := make([]any, len(parts))
	for i, p := range parts {
		fixed[i] = p
		po, ok := p.(*jsjson.Object)
		if !ok {
			continue
		}
		state := po.GetString("state")
		if strings.HasPrefix(po.GetString("type"), "tool-") && (state == "input-available" || state == "input-streaming") {
			np := po.Clone()
			np.Set("state", "output-error")
			np.Set("errorText", errorMessage)
			fixed[i] = np
		}
	}
	if parts == nil {
		fixed = []any{}
	}
	msg.Set("parts", fixed)
	return msg
}
