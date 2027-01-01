package turns

// Task (electron/tools/task.ts) in Go: the call's task record — a new one
// as taskManager.createTask builds it, or a resumed one (resumeTask) — its
// agent-crew rows (registerTaskCrewContext, internal/agentcrew) and its
// metadata (updateTaskMetadata) are made here, and the answer is task.ts's.
// Node keeps what only it has: the turn's subagent context (op "begin").
// The subagent's run is Go's too for the built-in lanes (task_run.go);
// otherwise op "run" (executeAgentWithCurrentModel, or the background one,
// on the record Go hands it) reports progress on the parent's tool part
// and writes the record's status and result.
//
// The call goes to Node unchanged for a mission harness (handoff.harness),
// a resume of a task Go's copy does not hold, a summary Go cannot cut as
// Node does, and whatever input resolution leaves to Node; each
// hand-off says why in the wake reason (G428). The call's own max_steps
// and reasoning_effort are Go's (G428): they land on the record as
// task.ts puts them.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/agentcrew"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/tasks"
)

// TaskBridge is the Node side of the native Task (*nodebridge.Client).
type TaskBridge interface {
	TurnTask(ctx context.Context, req nodebridge.TurnTaskRequest) (*nodebridge.TurnTaskResponse, error)
}

// TaskResolveInput is what the Task call's input resolution reads
// (resolveTaskInputs: agent_id, subagent_type, model, the boundary thread).
type TaskResolveInput struct {
	AgentID, SubagentType, Model, ThreadID string
}

// TaskResolveAgent is the managed agent profile a call resolved to.
type TaskResolveAgent struct {
	ID, Name, ExecutionMode string
	ReasoningEffort         string // "" when the profile has none
}

// TaskResolveResult is the resolution: the execution lane, the model
// ("" for none: the subagent inherits the conversation's), whether it is
// the caller's own choice, and the managed agent.
type TaskResolveResult struct {
	SubagentType string
	Model        string
	FromCaller   bool
	Agent        *TaskResolveAgent
}

// ErrTaskResolveNode from Runner.TaskResolve hands the call to Node.
var ErrTaskResolveNode = errors.New("task resolve: Node resolves this call")

// taskUUID is crypto.randomUUID().
func taskUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func taskNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// strOrUndef is a string field that is undefined when absent.
func strOrUndef(p *string) any {
	if p == nil {
		return jsjson.Undefined
	}
	return *p
}

func nonEmptyOrUndef(s string) any {
	if s == "" {
		return jsjson.Undefined
	}
	return s
}

// jsOr is a || b.
func jsOr(a, b any) any {
	if jsTruthy(a) {
		return a
	}
	return b
}

func taskField(rec *jsjson.Object, k string) any {
	v, ok := rec.Get(k)
	if !ok {
		return jsjson.Undefined
	}
	return v
}

// taskResolvableInGo: Runner.TaskResolve reads agent_id, subagent_type and
// model as strings; a field that is present but not a string, or holds
// U+FFFD (what a lone surrogate in the model's arguments decodes to), is
// resolved by Node's `begin`, which reads the arguments as JS does.
func taskResolvableInGo(in *jsjson.Object) bool {
	for _, k := range []string{"agent_id", "subagent_type", "model"} {
		v, ok := in.Get(k)
		if !ok || jsjson.IsUndefined(v) {
			continue
		}
		s, isStr := v.(string)
		if !isStr || strings.ContainsRune(s, utf8.RuneError) {
			return false
		}
	}
	return true
}

// taskNeedsNode: the parts of task.ts Go leaves to Node.
func taskNeedsNode(in *jsjson.Object) bool { return taskNodeWhy(in) != "" }

// taskNodeWhy is why Go leaves a Task call to Node ("" when it does not),
// a fixed phrase for the wake reason (G428).
func taskNodeWhy(in *jsjson.Object) string {
	if h, ok := in.Get("handoff"); ok && !jsjson.IsUndefined(h) {
		if ho, ok := h.(*jsjson.Object); ok {
			if harness, ok := ho.Get("harness"); ok && !jsjson.IsUndefined(harness) {
				return "mission harness"
			}
		}
	}
	for _, k := range []string{"description", "prompt"} {
		if v, _ := in.Get(k); !isString(v) {
			return k + " not a string"
		}
	}
	// A run's own step budget and reasoning effort land on the record
	// (G428); a value taskInputSchema refuses is Node's to answer.
	if _, ok := taskCallSteps(in); !ok {
		return "max_steps"
	}
	if _, ok := taskCallEffort(in); !ok {
		return "reasoning_effort"
	}
	return ""
}

// taskCallSteps is normalizeSubagentMaxSteps(max_steps): 0 when the call
// has none, ok false for a value the schema refuses (z.number().positive()
// after a digit string is read as a number).
func taskCallSteps(in *jsjson.Object) (int, bool) {
	v, has := in.Get("max_steps")
	if !has || jsjson.IsUndefined(v) {
		return 0, true
	}
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	if !(n > 0) || math.IsInf(n, 0) {
		return 0, false
	}
	return settings.NormalizeSubagentMaxSteps(n)
}

// taskEfforts is the schema's reasoning_effort enum.
var taskEfforts = []string{"off", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

// taskCallEffort is the call's reasoning_effort ("" when it has none), ok
// false for a value outside the enum.
func taskCallEffort(in *jsjson.Object) (string, bool) {
	v, has := in.Get("reasoning_effort")
	if !has || jsjson.IsUndefined(v) {
		return "", true
	}
	s, _ := v.(string)
	return s, slices.Contains(taskEfforts, s)
}

func (t *turn) nativeTask(ctx context.Context, tb TaskBridge, m *tasks.Mirror, in *jsjson.Object, toolCallID string) (any, error) {
	if tb == nil {
		return nil, fallbackBecause("no task bridge")
	}
	if why := taskNodeWhy(in); why != "" {
		return nil, fallbackBecause(why)
	}
	description := in.GetString("description")
	prompt := in.GetString("prompt")
	maxSteps, _ := taskCallSteps(in)
	callEffort, _ := taskCallEffort(in)
	var handoff *jsjson.Object
	if h, ok := in.Get("handoff"); ok {
		handoff, _ = h.(*jsjson.Object)
	}
	sums, ok := agentcrew.Prepare(description, prompt, handoff)
	if !ok {
		return nil, fallbackBecause("summary cut")
	}
	// The agent reads the handoff too, not only the crew timeline
	// (Discord: jujuxia, #786); a harness call is Node's (taskNodeWhy).
	runPrompt := taskPromptWithHandoff(prompt, handoff)
	var resumed *jsjson.Object
	resume := in.GetString("resume")
	if resume != "" {
		// resumeTask on a record the copy holds; one it does not hold (a push
		// on its way, or none: Node creates a new task) stays with Node.
		if resumed, ok = taskRecord(m, resume); !ok {
			return nil, fallbackBecause("resume of a task Go does not hold")
		}
		// A resume of a run still going: Node knows whether it really is,
		// and says so instead of starting a second run over it (Discord:
		// SongRenShuo).
		if st := resumed.GetString("status"); st == "running" || st == "resumed" || st == "created" {
			return nil, fallbackBecause("resume of a running task")
		}
		// A run on a role's own model: Node checks the role again (roleModels.ts).
		if resumed.GetString("agentRole") != "" {
			return nil, fallbackBecause("resume of a role task")
		}
		// Without Go's own resolver nothing here can tell whether a role has
		// taken the record's agent since; Node's checkRoleResume can.
		if t.r.TaskResolve == nil && resumed.GetString("agentProfileId") != "" {
			return nil, fallbackBecause("resume with no agent resolver")
		}
	}
	runInBackground, hasBG := in.Get("run_in_background")
	if !hasBG {
		runInBackground = jsjson.Undefined
	}
	if _, isBool := runInBackground.(bool); !isBool && !jsjson.IsUndefined(runInBackground) {
		return nil, fallbackBecause("run_in_background not a boolean")
	}

	resolveInput := TaskResolveInput{AgentID: in.GetString("agent_id"), SubagentType: in.GetString("subagent_type"), Model: in.GetString("model")}
	rawInput, _ := json.Marshal(map[string]string{"agent_id": resolveInput.AgentID, "subagent_type": resolveInput.SubagentType, "model": resolveInput.Model})
	goResolve := t.r.TaskResolve != nil && taskResolvableInGo(in)
	begin, err := t.taskBegin(ctx, goResolve)
	if begin == nil && err == nil {
		begin, err = tb.TurnTask(ctx, nodebridge.TurnTaskRequest{Op: "begin", TurnID: t.p.TurnID, ToolCallID: toolCallID, Resolve: !goResolve, Input: rawInput})
	}
	if err != nil {
		log.Printf("[turns] task begin: %v (Node runs the call)", err)
		return nil, fallbackBecause("begin failed")
	}
	if begin.Aborted {
		return nil, &nativeToolError{Aborted: true}
	}
	if begin.Fallback {
		return nil, fallbackBecause("Node's begin")
	}
	if begin.Error != "" {
		return nil, &nativeToolError{Msg: begin.Error}
	}
	// An earlier run of an agent whose role has its own model since: Node
	// refuses it (checkRoleResume), where Go would go on with the old model.
	if resumed != nil {
		if id := resumed.GetString("agentProfileId"); id != "" {
			if _, _, err := t.r.TaskResolve(ctx, TaskResolveInput{AgentID: id, ThreadID: begin.BoundaryThreadID}); err != nil {
				return nil, fallbackBecause("resume under a role")
			}
		}
	}
	var res *TaskResolveResult
	if goResolve {
		resolveInput.ThreadID = begin.BoundaryThreadID
		r, errText, err := t.r.TaskResolve(ctx, resolveInput)
		switch {
		case err != nil:
			return nil, fallbackBecause("agent resolve")
		case errText != "":
			return nil, &nativeToolError{Msg: errText}
		}
		res = r
	} else if r := begin.Resolved; r != nil {
		res = &TaskResolveResult{SubagentType: r.SubagentType, FromCaller: r.FromCaller}
		if r.Model != nil {
			res.Model = *r.Model
		}
		if a := r.Agent; a != nil {
			res.Agent = &TaskResolveAgent{ID: a.ID, Name: a.Name, ExecutionMode: a.ExecutionMode}
			if a.ReasoningEffort != nil {
				res.Agent.ReasoningEffort = *a.ReasoningEffort
			}
		}
	}
	if res == nil {
		return nil, fallbackBecause("no resolved agent")
	}
	threadID := strOrUndef(begin.ThreadID)
	parentMessageID := strOrUndef(begin.ParentMessageID)
	model := nonEmptyOrUndef(res.Model)
	agent := res.Agent
	agentField := func(get func(*TaskResolveAgent) string) any {
		if agent == nil {
			return jsjson.Undefined
		}
		return get(agent)
	}

	// From here on the call is Go's: no fallback.
	var rec *jsjson.Object
	if resumed != nil {
		rec = resumed
		rec.Set("prompt", resumedTaskPrompt(rec.GetString("prompt"), rec, runPrompt))
		rec.Set("status", "resumed")
		// The last run's result is that run's: kept, TaskOutput would tell
		// the new run as running with the old run's error (Discord:
		// SongRenShuo).
		rec.Set("result", jsjson.Undefined)
		rec.Set("runInBackground", runInBackground)
		rec.Set("updatedAt", taskNow())
		// G428: the call's own budget and effort (task.ts after resumeTask).
		if maxSteps > 0 {
			rec.Set("maxSteps", maxSteps)
		}
		if callEffort != "" {
			rec.Set("reasoningEffort", callEffort)
			rec.Set("reasoningEffortFromCaller", true)
		}
	} else {
		var effort any = jsjson.Undefined
		switch {
		case callEffort != "": // the call's own wins (Discord: youngw)
			effort = callEffort
		case agent != nil && !res.FromCaller && agent.ReasoningEffort != "":
			effort = agent.ReasoningEffort
		}
		now := taskNow()
		rec = jsjson.NewObject()
		for _, kv := range []struct {
			k string
			v any
		}{
			{"id", taskUUID()},
			{"description", description},
			{"prompt", runPrompt},
			{"subagentType", res.SubagentType},
			{"agentProfileId", agentField(func(a *TaskResolveAgent) string { return a.ID })},
			{"agentProfileName", agentField(func(a *TaskResolveAgent) string { return a.Name })},
			{"agentExecutionMode", agentField(func(a *TaskResolveAgent) string { return a.ExecutionMode })},
			{"missionId", jsjson.Undefined},
			{"runId", jsjson.Undefined},
			{"handoffId", jsjson.Undefined},
			{"model", model},
			{"reasoningEffort", effort},
			{"resumeFrom", jsjson.Undefined},
			{"runInBackground", runInBackground},
			{"parentThreadId", threadID},
			{"parentMessageId", parentMessageID},
			{"parentToolCallId", toolCallID},
			{"workspacePath", begin.WorkspacePath},
			{"status", "created"},
			{"createdAt", now},
			{"updatedAt", now},
		} {
			rec.Set(kv.k, kv.v)
			if kv.k == "reasoningEffort" && callEffort != "" {
				rec.Set("reasoningEffortFromCaller", true)
			}
		}
		if maxSteps > 0 { // last and only when set (createTask)
			rec.Set("maxSteps", maxSteps)
		}
	}
	taskID := rec.GetString("id")

	// G32e: a Node-less turn's run is Go's whole, decided before anything
	// is written; a run that needs Node runs on its tool shell (G31).
	var pre *taskSetupPre
	if t.nodeLess() {
		var why string
		if pre, why = t.nodeLessTaskSetup(ctx, rec, taskID, toolCallID); pre == nil {
			return nil, fallbackBecause("Node-less setup: " + why)
		}
	}

	// registerTaskCrewContext.
	effectiveType := res.SubagentType
	crewAgentID, crewAgentName, crewMode := effectiveType, effectiveType, effectiveType
	if agent != nil {
		crewAgentID = jsToString(jsOr(agent.ID, effectiveType))
		crewAgentName = jsToString(jsOr(agent.Name, effectiveType))
		crewMode = jsToString(jsOr(agent.ExecutionMode, effectiveType))
	}
	var crew agentcrew.Context
	if t.r.DB != nil {
		tid, _ := threadID.(string)
		root, _ := parentMessageID.(string)
		crew, err = agentcrew.RegisterTask(ctx, t.r.DB(), agentcrew.TaskParams{
			TaskID: taskID, ThreadID: tid, RootMessageID: root,
			AgentID: crewAgentID, AgentName: crewAgentName, ExecutionMode: crewMode,
			Model: res.Model, ParentTaskID: begin.ParentTaskID, Summaries: sums,
		})
		if err != nil {
			log.Printf("[AgentCrew] Failed to register task crew context: %v", err)
			crew = agentcrew.Context{}
		}
	}

	// updateTaskMetadata.
	meta := []struct {
		k string
		v any
	}{
		{"agentProfileId", jsOr(agentField(func(a *TaskResolveAgent) string { return a.ID }), taskField(rec, "agentProfileId"))},
		{"agentProfileName", jsOr(agentField(func(a *TaskResolveAgent) string { return a.Name }), taskField(rec, "agentProfileName"))},
		{"agentExecutionMode", jsOr(agentField(func(a *TaskResolveAgent) string { return a.ExecutionMode }), taskField(rec, "agentExecutionMode"))},
		{"missionId", nonEmptyOrUndef(crew.MissionID)},
		{"runId", nonEmptyOrUndef(crew.RunID)},
		{"handoffId", nonEmptyOrUndef(crew.HandoffID)},
		{"parentThreadId", jsOr(threadID, taskField(rec, "parentThreadId"))},
		{"parentMessageId", jsOr(parentMessageID, taskField(rec, "parentMessageId"))},
		{"parentToolCallId", jsOr(nonEmptyOrUndef(toolCallID), taskField(rec, "parentToolCallId"))},
	}
	for _, kv := range meta {
		rec.Set(kv.k, kv.v)
	}
	rec.Set("updatedAt", taskNow())

	// The record for taskManager's map: all of it for a new task; for a
	// resumed one the keys resumeTask and updateTaskMetadata set (its
	// messages may have grown since the copy was pushed).
	keys := rec.Keys()
	if resumed != nil {
		keys = []string{"prompt", "status", "result", "runInBackground"}
		if maxSteps > 0 {
			keys = append(keys, "maxSteps")
		}
		if callEffort != "" {
			keys = append(keys, "reasoningEffort", "reasoningEffortFromCaller")
		}
		for _, kv := range meta {
			keys = append(keys, kv.k)
		}
		keys = append(keys, "updatedAt")
	}
	fields := make([]nodebridge.TurnTaskField, 0, len(keys))
	for _, k := range keys {
		v, _ := rec.Get(k)
		f := nodebridge.TurnTaskField{K: k}
		if !jsjson.IsUndefined(v) {
			raw, err := jsjson.Marshal(v)
			if err != nil {
				return nil, &nativeToolError{Msg: err.Error()}
			}
			f.V = raw
		}
		fields = append(fields, f)
	}
	background := runInBackground == true
	var ran *nodebridge.TurnTaskResponse
	handled := false
	if rb, ok := t.taskRunsInGo(rec); ok {
		ran, handled, err = t.runTaskPre(ctx, tb, rb, taskID, fields, background, toolCallID, rec, pre)
	}
	if !handled {
		ran, err = tb.TurnTask(ctx, nodebridge.TurnTaskRequest{Op: "run", TurnID: t.p.TurnID, ToolCallID: toolCallID, TaskID: taskID, Fields: fields, Background: background})
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, &nativeToolError{Aborted: true}
		}
		return nil, &nativeToolError{Msg: err.Error()}
	}
	if ran.Aborted {
		return nil, &nativeToolError{Aborted: true}
	}
	if ran.Error != "" {
		return nil, &nativeToolError{Msg: ran.Error}
	}
	return taskAnswer(taskID, background, ran), nil
}

func rawValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return jsjson.Undefined
	}
	v, err := jsjson.Decode(raw)
	if err != nil {
		return jsjson.Undefined
	}
	return v
}

// taskAnswer is task.ts's return for a background start or a finished run.
func taskAnswer(taskID string, background bool, ran *nodebridge.TurnTaskResponse) *jsjson.Object {
	out := jsjson.NewObject()
	out.Set("taskId", taskID)
	set := func(k string, v any) {
		if !jsjson.IsUndefined(v) {
			out.Set(k, v)
		}
	}
	if ran.Promoted {
		out.Set("status", "running")
		set("createdAt", rawValue(ran.CreatedAt))
		set("updatedAt", rawValue(ran.UpdatedAt))
		if ran.TimedOut {
			out.Set("message", taskTimeoutPromotedMessage(taskID))
		} else {
			out.Set("message", taskPromotedMessage)
		}
		return out
	}
	if background {
		if ran.Started {
			out.Set("status", "running")
		} else {
			out.Set("status", "failed")
			out.Set("error", "Failed to start background agent - no model available")
		}
		set("createdAt", rawValue(ran.CreatedAt))
		set("updatedAt", rawValue(ran.UpdatedAt))
		if ran.Started {
			out.Set("message", "Agent started in background. If you have nothing else to do meanwhile, wait for it with TaskOutput (block: true) instead of ending your turn; the conversation resumes automatically when it finishes.")
		} else {
			out.Set("message", "Failed to start background agent.")
		}
		return out
	}
	set("status", rawValue(ran.Status))
	if r := rawValue(ran.Result); jsTruthy(r) {
		out.Set("result", r)
	}
	errv := rawValue(ran.ErrorText)
	if jsTruthy(errv) {
		out.Set("error", errv)
	}
	set("createdAt", rawValue(ran.CreatedAt))
	set("updatedAt", rawValue(ran.UpdatedAt))
	if ran.Success {
		out.Set("message", "Agent completed successfully.")
	} else {
		text := "Unknown error"
		if jsTruthy(errv) {
			text = jsToString(errv)
		}
		out.Set("message", taskFailedMessage(taskID, text))
	}
	return out
}

// taskPromotedMessage is task.ts's PROMOTED_TASK_MESSAGE: the answer of a
// foreground run a steer moved to the background.
const taskPromotedMessage = "The user sent a new message while this agent was working, so the agent was moved to the background to let you answer it. It is still running, the user can still see its progress, and the conversation resumes automatically with its result when it finishes. Read the user's new message and respond to it now. If it changes what the agent should do, say so (you can stop waiting for it, or start a new Task with the corrected instructions); if you need the agent's result to answer, wait for it with TaskOutput (block: true)."

// taskTimeoutPromotedMessage is foregroundTaskPromotion.ts timeoutPromotedTaskMessage:
// the answer of a foreground run moved to the background when the parent stream timed out.
func taskTimeoutPromotedMessage(taskID string) string {
	return `The foreground wait timed out while this agent was still working, so the agent was moved to the background. It is still running (taskId: "` + taskID + `"), the user can still see its progress, and the conversation resumes automatically with its result when it finishes. Call TaskOutput(task_id: "` + taskID + `", block: true) to wait for its result.`
}

// taskStoppedError is the error of a run stopped before it finished.
const taskStoppedError = "Generation stopped"

// taskFailedMessage is task.ts's failure message. A run that was stopped
// keeps its record and transcript, and the message says how to continue
// it: a bare "Generation stopped" left the model nothing to retry with
// (Discord: iuengei).
func taskFailedMessage(taskID, errText string) string {
	if errText == taskStoppedError {
		return "Agent failed: " + errText + ". The subagent was interrupted before it finished; its work so far is saved. Continue it with the Task tool and resume: \"" + taskID + "\"."
	}
	return "Agent failed: " + errText
}

// taskBegin is go-task-bridge's `begin` read off the turn (G3a,
// go-bridge(task-runtime)), nil when Node answers it. In the turn's tool
// context getSubagentExecutionInfo() is the turn's thread and its
// assistant row (openToolContext sets it once the row has an id), the
// boundary is the turn's thread, a main turn has no parent task, and
// getWorkspaceRoot() is the root Node sent. Subagents being off is
// TaskResolve's first check, with begin's text.
func (t *turn) taskBegin(ctx context.Context, goResolve bool) (*nodebridge.TurnTaskResponse, error) {
	nt := t.p.NativeTools
	if !goResolve || nt == nil || nt.Task == nil || nt.Task.Begin == nil || t.p.ThreadID == "" {
		return nil, nil
	}
	storageID := t.messageStorageID()
	if storageID == "" {
		return nil, nil
	}
	if ctx.Err() != nil {
		return &nodebridge.TurnTaskResponse{Aborted: true, Error: "Generation stopped"}, nil
	}
	threadID := t.p.ThreadID
	return &nodebridge.TurnTaskResponse{
		ThreadID:         &threadID,
		ParentMessageID:  &storageID,
		BoundaryThreadID: threadID,
		WorkspacePath:    nt.Task.Begin.WorkspacePath,
	}, nil
}

// resumeAnswerLimit is the most of an earlier run's answer a resume carries
// back, in UTF-16 units as Node's RESUME_ANSWER_LIMIT counts.
const resumeAnswerLimit = 20_000

// resumedTaskPrompt is what a resumed agent is told: its own earlier
// instructions and answer, then the follow-up. The model call starts from the
// prompt alone, so a resume that only swapped the prompt left the agent with
// no memory of its run, while the Task tool promises its context is kept
// (Discord: jujuxia, issue #786). Mirrors taskManager.ts resumedTaskPrompt;
// rec is the record before the resume, its "result" the last run's.
func resumedTaskPrompt(earlier string, rec *jsjson.Object, followUp string) string {
	if strings.TrimSpace(earlier) == "" {
		return followUp
	}
	answer := ""
	if v, ok := rec.Get("result"); ok {
		if res, ok := v.(*jsjson.Object); ok {
			success, _ := res.Get("success")
			if ok, _ := success.(bool); ok {
				if text := res.GetString("result"); text != "" {
					if u := utf16.Encode([]rune(text)); len(u) > resumeAnswerLimit {
						text = string(utf16.Decode(u[:resumeAnswerLimit])) + "\n[…cut]"
					}
					answer = "<your_answer>\n" + text + "\n</your_answer>"
				}
			} else if e := res.GetString("error"); e != "" {
				answer = "<how_it_ended>\nThe run stopped before it finished: " + e + "\nIts work so far may be in the workspace; check before repeating anything with side effects.\n</how_it_ended>"
			}
		}
	}
	run := "<earlier_run>\n<instructions>\n" + earlier + "\n</instructions>"
	if answer != "" {
		run += "\n" + answer
	}
	run += "\n</earlier_run>"
	return strings.Join([]string{
		"You are continuing your own earlier run of this task. Below is what you were asked then and what you answered; treat it as your memory of that run.",
		run,
		"Follow-up instructions:",
		followUp,
	}, "\n\n")
}
