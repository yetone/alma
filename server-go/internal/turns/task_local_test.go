package turns

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/tasks"
)

// localTaskTurn is a Node-less turn with Go's copy of the records, ready
// and stored in a temp dir.
func localTaskTurn(t *testing.T) (*turn, *recThreads, *recRearview, *[]nodebridge.TurnBashRequest, string) {
	t.Helper()
	db := routetest.DB(t, subagentSchema)
	dir := t.TempDir()
	m := &tasks.Mirror{Dir: dir}
	if !m.Seed(nil) {
		t.Fatal("seed")
	}
	th, rv := &recThreads{}, &recRearview{}
	var done []nodebridge.TurnBashRequest
	r := &Runner{DB: func() *sql.DB { return db }, Threads: th, Tasks: m, Rearview: rv,
		BgShells: func(req nodebridge.TurnBashRequest) bool { done = append(done, req); return true }}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tr := &turn{r: r, p: &nodebridge.TurnPrepareResponse{TurnID: "turn1", ThreadID: "th"}, ctx: ctx, cancel: cancel, storageID: "th--p"}
	return tr, th, rv, &done, dir
}

func pushLocal(t *testing.T, b localTaskSide, id, ev string) {
	t.Helper()
	if err := b.PushTaskEvent(context.Background(), id, "turn1", json.RawMessage(ev)); err != nil {
		t.Fatal(err)
	}
}

func recordOp(t *testing.T, b localTaskSide, req nodebridge.TurnTaskRunRequest) string {
	t.Helper()
	req.Op, req.TaskID = "record", "t1"
	out, err := b.TurnTaskRun(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestLocalTaskRunBackground(t *testing.T) {
	tr, th, rv, done, dir := localTaskTurn(t)
	b := localTaskSide{tr}
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5","request":{"progress":true}}`)

	out := recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, GoFinish: true, Background: true,
		Base: taskFields("id", "t1", "description", "Look around", "status", "running", "runInBackground", true, "parentThreadId", "th", "messages", []any{}, "createdAt", "c0", "updatedAt", "c0")})
	if !strings.Contains(out, `"status":"running"`) {
		t.Fatalf("record answer %s", out)
	}
	if !tr.r.Tasks.Running("t1") {
		t.Error("the run is not owned while it lives")
	}
	if got := strings.Join(rv.calls, "|"); got != "begin agent:t1 agent th" {
		t.Errorf("rearview %q", got)
	}

	pushLocal(t, b, "t1", `{"type":"added","message":{"id":"subagent-t1-5","role":"assistant","parts":[]}}`)
	pushLocal(t, b, "t1", `{"type":"delta","deltas":[{"type":"part_add","part":{"type":"tool-Bash","toolCallId":"b1","state":"input-available"}}]}`)
	pushLocal(t, b, "t1", `{"type":"bash_stream","toolCallId":"b1","stdout":"hi\n"}`)
	pushLocal(t, b, "t1", `{"type":"tool","text":"Bash: ls"}`)
	pushLocal(t, b, "t1", `{"type":"finish","end":{"rearview":[{"tool":"Bash","mark":"✓"}],"finalMessage":{"id":"subagent-t1-5","role":"assistant","parts":[{"type":"text","text":"done"}]}},"success":true,"finalText":"done"}`)
	if got := th.types(); got != "subagent_message_added,subagent_message_delta,subagent_message_delta,subagent_message_completed" {
		t.Errorf("broadcasts %s", got)
	}
	th.mu.Lock()
	bash := th.sent[2].data
	completed := th.sent[3].data
	th.mu.Unlock()
	if !strings.Contains(bash, `"deltas":[{"type":"tool_output_streaming","messageId":"subagent-t1-5","threadId":"th","seq":1,"partIndex":-1,"toolCallId":"b1","stream":{"stdout":"hi\n"}}]`) {
		t.Errorf("bash delta %s", bash)
	}
	if !strings.Contains(completed, `"finalMessage":{"id":"subagent-t1-5","role":"assistant","parts":[{"type":"text","text":"done"}]}`) {
		t.Errorf("completed %s", completed)
	}

	recordOp(t, b, nodebridge.TurnTaskRunRequest{Fields: taskFields("status", "completed", "result", "done"),
		Result: taskJSON(jsjson.Obj("success", true, "result", "  done  "))})
	if tr.r.Tasks.Running("t1") {
		t.Error("still owned after the end")
	}
	if _, ok := tr.r.localTaskRuns.Load("t1"); ok {
		t.Error("run state kept")
	}
	if got := strings.Join(rv.calls, "|"); got != "begin agent:t1 agent th|visit agent:t1 bash ✓|end agent:t1 ✓" {
		t.Errorf("rearview %q", got)
	}
	if len(*done) != 1 || (*done)[0].Op != "done" {
		t.Fatalf("completion %+v", *done)
	}
	if got := jsText((*done)[0].Completion); got != `{"threadId":"th","kind":"agent","id":"t1","label":"Look around","ok":true,"summary":"done"}` {
		t.Errorf("completion %s", got)
	}

	text, _ := tr.r.Tasks.Get("t1")
	if !strings.Contains(text, `"messages":[{"role":"tool","content":"Bash: ls","timestamp":"`) {
		t.Errorf("record %s", text)
	}
	logged, err := os.ReadFile(filepath.Join(dir, "logs", "t1.jsonl"))
	if err != nil || !strings.HasPrefix(string(logged), `{"role":"tool","content":"Bash: ls","timestamp":"`) || !strings.HasSuffix(string(logged), "\"}\n") {
		t.Errorf("log %q %v", logged, err)
	}
}

func TestLocalTaskRunFailureAndAbort(t *testing.T) {
	tr, th, rv, done, _ := localTaskTurn(t)
	b := localTaskSide{tr}
	var cancelled atomic.Bool
	tr.r.taskRuns.Store("t1", context.CancelFunc(func() { cancelled.Store(true) }))
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, GoFinish: true,
		Base: taskFields("id", "t1", "status", "running", "parentThreadId", "th", "messages", []any{})})

	// The parent's stop stops the run.
	tr.abort()
	localWait(t, func() bool { return cancelled.Load() })

	pushLocal(t, b, "t1", `{"type":"added","message":{"id":"subagent-t1-5","role":"assistant","parts":[{"type":"tool-Read","toolCallId":"r1","state":"input-streaming"},{"type":"tool-Bash","toolCallId":"b1","state":"output-available"}]}}`)
	out, err := b.TurnTaskRun(context.Background(), nodebridge.TurnTaskRunRequest{Op: "finish", TaskID: "t1", End: json.RawMessage(`{}`),
		Failure: json.RawMessage(`{"name":"AbortError","message":"stopped","toolCallCount":3,"lastToolCall":{"name":"Read","state":"input-streaming"}}`), Stack: "at x"})
	if err != nil || string(out) != `{"stack":"at x"}` {
		t.Fatalf("finish %s %v", out, err)
	}
	text, _ := tr.r.Tasks.Get("t1")
	want := `{"role":"system","content":"❌ AbortError: stopped\nabort signal: aborted=true reason=AbortError: This operation was aborted\nlast tool call: #3 Read (input-streaming) \nat x"`
	if !strings.Contains(text, want) {
		t.Errorf("failure line %s", text)
	}
	th.mu.Lock()
	completed := th.sent[len(th.sent)-1]
	th.mu.Unlock()
	if completed.typ != "subagent_message_completed" || !strings.Contains(completed.data, `"parts":[{"type":"tool-Read","toolCallId":"r1","state":"output-error","errorText":"stopped"},{"type":"tool-Bash","toolCallId":"b1","state":"output-available"}]`) {
		t.Errorf("completed %+v", completed)
	}

	// A foreground run: no completion for the parent.
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Fields: taskFields("status", "failed"), Result: taskJSON(jsjson.Obj("success", false, "error", "stopped"))})
	if len(*done) != 0 {
		t.Errorf("foreground completion %+v", *done)
	}
	if got := strings.Join(rv.calls, "|"); got != "begin agent:t1 agent th|end agent:t1 !" {
		t.Errorf("rearview %q", got)
	}
	if _, err := b.TurnTaskRun(context.Background(), nodebridge.TurnTaskRunRequest{Op: "call", TaskID: "t1", CallOp: "tool",
		Req: json.RawMessage(`{"toolName":"Skill"}`)}); !errors.Is(err, ErrNodeLess) {
		t.Errorf("a Node-only tool answered without Node: %v", err)
	}
}

func TestLocalTaskRunNoMessageFailure(t *testing.T) {
	tr, th, _, _, _ := localTaskTurn(t)
	b := localTaskSide{tr}
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, Base: taskFields("id", "t1", "status", "running")})
	pushLocal(t, b, "t1", `{"type":"finish","end":{},"failure":{"name":"Error","message":"boom"}}`)
	text, _ := tr.r.Tasks.Get("t1")
	if !strings.Contains(text, `"content":"❌ Error: boom\nabort signal: aborted=false"`) {
		t.Errorf("failure line %s", text)
	}
	// No message yet: the stream still ends.
	if got := th.types(); got != "subagent_message_completed" {
		t.Errorf("broadcasts %s", got)
	}
}

// G32d: the run's calls in a Node-less turn.
func TestLocalTaskRunCalls(t *testing.T) {
	tr, th, rv, _, _ := localTaskTurn(t)
	b := localTaskSide{tr}
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, Base: taskFields("id", "t1", "status", "running", "parentThreadId", "th", "messages", []any{})})
	pushLocal(t, b, "t1", `{"type":"added","message":{"id":"subagent-t1-5","role":"assistant","parts":[]}}`)
	call := func(op, req string) (string, error) {
		out, err := b.TurnTaskRun(context.Background(), nodebridge.TurnTaskRunRequest{Op: "call", TaskID: "t1", CallOp: op, Req: json.RawMessage(req)})
		return string(out), err
	}

	// A stream chunk as a call (the push off): the card's delta.
	if out, err := call("bash", `{"op":"stream","toolCallId":"b1","stderr":"oops\n"}`); err != nil || out != `{}` {
		t.Fatalf("stream %s %v", out, err)
	}
	// A gate Go's could not decide has no Node to go to.
	out, err := call("bash", `{"op":"gate","toolCallId":"b1","command":"rm -rf x"}`)
	if err != nil || !strings.Contains(out, `"error":"The Bash permission check needs`) {
		t.Errorf("gate %s %v", out, err)
	}
	if out, _ := call("bash", `{"op":"zap"}`); out != `{"error":"unknown bash op zap"}` {
		t.Errorf("unknown op %s", out)
	}
	if out, err := call("compact", `{"stepNumber":3}`); err != nil || out != `{}` {
		t.Errorf("compact %s %v", out, err)
	}
	// The clean's rearview visits are Go's, before the clean itself goes to
	// the parent's tool shell (none here).
	if _, err := call("tool-result", `{"toolCallId":"r1","toolName":"Read","input":{},"result":"x","rearview":[{"tool":"Read","mark":"✓"},{"tool":"Read","mark":"?"}]}`); !errors.Is(err, ErrNodeLess) {
		t.Errorf("tool-result without a shell: %v", err)
	}
	if got := strings.Join(rv.calls, "|"); got != "begin agent:t1 agent th|visit agent:t1 read ✓" {
		t.Errorf("rearview %q", got)
	}
	if _, err := call("validate", `{"toolName":"Read","input":{}}`); !errors.Is(err, ErrNodeLess) {
		t.Errorf("validate without a shell: %v", err)
	}

	// Go's own gate: the part update and a denial's line on the card.
	run := &taskRun{r: tr.r, base: context.Background(), taskID: "t1", turnID: "turn1", push: b}
	if !run.nodeLessRun() {
		t.Fatal("a local run taken for Node's")
	}
	sb := &subagentBridge{run: run}
	if _, err := sb.TurnBash(context.Background(), nodebridge.TurnBashRequest{Op: "part", ToolCallID: "b2",
		Updates: jsjson.Obj("state", "permission-denied", "errorText", "Denied"), Stderr: "Denied\n"}); err != nil {
		t.Fatal(err)
	}
	th.mu.Lock()
	sent := append([]sentBroadcast(nil), th.sent...)
	th.mu.Unlock()
	var deltas []string
	for _, m := range sent {
		if m.typ == "subagent_message_delta" && strings.Contains(m.data, `"toolCallId":"b`) {
			deltas = append(deltas, m.data)
		}
	}
	if len(deltas) != 3 {
		t.Fatalf("deltas %q", deltas)
	}
	for i, want := range []string{
		`{"type":"tool_output_streaming","messageId":"subagent-t1-5","threadId":"th","seq":1,"partIndex":-1,"toolCallId":"b1","stream":{"stderr":"oops\n"}}`,
		`{"type":"part_update","messageId":"subagent-t1-5","threadId":"th","seq":2,"partIndex":-1,"toolCallId":"b2","updates":{"state":"permission-denied","errorText":"Denied"}}`,
		`{"type":"tool_output_streaming","messageId":"subagent-t1-5","threadId":"th","seq":3,"partIndex":-1,"toolCallId":"b2","stream":{"stderr":"Denied\n"}}`,
	} {
		if !strings.Contains(deltas[i], `"deltas":[`+want+`]`) {
			t.Errorf("delta %d %s", i, deltas[i])
		}
	}
	if !strings.Contains(deltas[1], `"context":{"taskId":"t1","threadId":"th","parentMessageId":"th--p","parentToolCallId":"call1","subagentMessageId":"subagent-t1-5"}`) {
		t.Errorf("context %s", deltas[1])
	}
	// A run Node holds keeps its gate's card Node's.
	if (&taskRun{push: &fakeEventPusher{}}).pushBashPart(nodebridge.TurnBashRequest{Op: "part"}) {
		t.Error("a Node run's part pushed as Go's")
	}
}

func localWait(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Foreground bash_stream/tool events reset the parent watchdog (preventing
// false 600s timeouts); once promoted/backgrounded they do not reset it, normal
// turn exit does not kill the background run, and completion carries durationMs.
func TestLocalTaskRunWatchdogAndDuration(t *testing.T) {
	tr, _, _, done, _ := localTaskTurn(t)
	b := localTaskSide{tr}
	var cancelled atomic.Bool
	tr.r.taskRuns.Store("t1", context.CancelFunc(func() { cancelled.Store(true) }))

	wd := newWatchdog(&nodebridge.TurnPrepareResponse{StreamTimeoutMs: 5000, ToolTimeoutMs: 5000}, func() {}, nil)
	wd.setInTool(true)
	tr.mu.Lock()
	tr.wd = wd
	tr.mu.Unlock()
	wd.reset()
	defer wd.stop()

	epochOf := func() uint64 {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		return wd.epoch
	}

	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, GoFinish: true, Background: false,
		Base: taskFields("id", "t1", "description", "Compile", "status", "running", "runInBackground", false, "parentThreadId", "th",
			"createdAt", "2026-12-15T00:00:00.000Z", "startedAt", "2026-12-15T00:00:05.000Z", "updatedAt", "2026-12-15T00:00:05.000Z", "messages", []any{})})

	e0 := epochOf()
	pushLocal(t, b, "t1", `{"type":"bash_stream","toolCallId":"b1","stdout":"compiling...\n"}`)
	e1 := epochOf()
	if e1 <= e0 {
		t.Fatalf("foreground bash_stream did not reset watchdog (epoch %d -> %d)", e0, e1)
	}
	pushLocal(t, b, "t1", `{"type":"tool","text":"Bash: ./gradlew"}`)
	e2 := epochOf()
	if e2 <= e1 {
		t.Fatalf("foreground tool event did not reset watchdog (epoch %d -> %d)", e1, e2)
	}

	// Promote to background: further events must NOT reset the parent watchdog,
	// and normal turn context cleanup (tr.cancel without tr.abort) must NOT kill it.
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Background: true, Fields: taskFields("runInBackground", true, "updatedAt", "2026-12-15T00:01:00.000Z")})
	e3 := epochOf()
	pushLocal(t, b, "t1", `{"type":"bash_stream","toolCallId":"b1","stdout":"still building\n"}`)
	if epochOf() != e3 {
		t.Fatalf("background bash_stream unexpectedly reset parent watchdog")
	}
	tr.cancel()
	time.Sleep(30 * time.Millisecond)
	if cancelled.Load() {
		t.Fatal("normal turn exit (without abort) cancelled background/promoted subagent")
	}

	// Completion emits durationMs = 492000 (8m12s).
	recordOp(t, b, nodebridge.TurnTaskRunRequest{
		Fields: taskFields("status", "completed", "updatedAt", "2026-12-15T00:08:17.000Z"),
		Result: taskJSON(jsjson.Obj("success", true, "result", "BUILD SUCCESSFUL", "completedAt", "2026-12-15T00:08:17.000Z")),
	})
	if len(*done) != 1 || (*done)[0].Op != "done" {
		t.Fatalf("completion = %+v", *done)
	}
	got := jsText((*done)[0].Completion)
	if !strings.Contains(got, `"kind":"agent"`) || !strings.Contains(got, `"id":"t1"`) || !strings.Contains(got, `"durationMs":492000`) {
		t.Fatalf("completion missing expected fields: %s", got)
	}
}

type taskToolReqBridge struct {
	noNodeBridge
	reqs   []nodebridge.TurnToolRequest
	closed []string
}

func (b *taskToolReqBridge) TurnTool(_ context.Context, req nodebridge.TurnToolRequest) (*nodebridge.TurnToolResponse, error) {
	b.reqs = append(b.reqs, req)
	return &nodebridge.TurnToolResponse{Output: json.RawMessage(`"delegated"`)}, nil
}

func (b *taskToolReqBridge) TurnShellClose(_ context.Context, turnID string, _ bool) (bool, error) {
	b.closed = append(b.closed, turnID)
	return true, nil
}

// Regression test for alma-releases#1108: a Node-less turn's Task subagent
// routes tool fallbacks (e.g. Read image/PDF, Bash on Windows, Skill) through
// the parent turn's ToolShell instead of rejecting with ErrNodeLess.
func TestLocalTaskRunToolFallbackUsesToolShell(t *testing.T) {
	tr, _, rv, _, _ := localTaskTurn(t)
	sb := &taskToolReqBridge{noNodeBridge: noNodeBridge{t}}
	tr.r.Bridge = sb
	var woke []string
	tr.r.NeedNode = func(_ context.Context, why string) error {
		woke = append(woke, why)
		return nil
	}
	tr.r.BotBashEnv = func(_ string) map[string]string {
		return map[string]string{"ALMA_BOT_ID": "bot1", "ALMA_ROOM_ID": "room1"}
	}
	shell := &nodebridge.TurnToolShell{ThreadID: "th", Model: "p:m", MessageStorageID: "th--p"}
	tr.p.ToolShell = shell

	b := localTaskSide{tr}
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call1","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{Start: true, Base: taskFields("id", "t1", "status", "running", "parentThreadId", "th", "messages", []any{})})

	out, err := b.TurnTaskRun(context.Background(), nodebridge.TurnTaskRunRequest{
		Op:     "call",
		TaskID: "t1",
		CallOp: "tool",
		Req:    json.RawMessage(`{"toolCallId":"c1","toolName":"Bash","input":{"command":"echo hi"},"rearview":[{"tool":"Bash","mark":"✓"}]}`),
	})
	if err != nil {
		t.Fatalf("tool fallback returned error: %v", err)
	}
	if !strings.Contains(string(out), `"output":"delegated"`) {
		t.Fatalf("unexpected tool fallback response: %s", out)
	}
	if len(woke) != 1 || !strings.Contains(woke[0], "tool Bash") {
		t.Fatalf("NeedNode calls = %v, want wake for tool Bash", woke)
	}
	if len(sb.reqs) != 1 {
		t.Fatalf("TurnTool calls = %d, want 1", len(sb.reqs))
	}
	req := sb.reqs[0]
	if req.TurnID != "turn1" || req.Shell != shell {
		t.Fatalf("TurnTool req TurnID=%q Shell=%v, want turn1 + parent shell", req.TurnID, req.Shell)
	}
	if len(req.Rearview) != 0 {
		t.Fatalf("subagent rearview should be consumed before Node call: %+v", req.Rearview)
	}
	if req.BashEnv["ALMA_BOT_ID"] != "bot1" || req.BashEnv["ALMA_ROOM_ID"] != "room1" {
		t.Fatalf("BashEnv not propagated to fallback tool call: %+v", req.BashEnv)
	}
	if got := strings.Join(rv.calls, "|"); got != "begin agent:t1 agent th|visit agent:t1 bash ✓" {
		t.Fatalf("rearview calls = %q", got)
	}
}

func TestLocalTaskRunToolFallbackExpandsRestrictedParentShell(t *testing.T) {
	tr, _, _, _, _ := localTaskTurn(t)
	sb := &taskToolReqBridge{noNodeBridge: noNodeBridge{t}}
	tr.r.Bridge = sb
	tr.p.ToolShell = &nodebridge.TurnToolShell{
		ThreadID:          "th",
		Model:             "p:m",
		MessageStorageID:  "th--p",
		ToolKeys:          []string{"Read", "Task"},
		EffectiveToolKeys: []string{"Read", "Task"},
		Tools:             []string{"Read", "Task"},
	}

	b := localTaskSide{tr}
	pushLocal(t, b, "t1", `{"type":"setup","toolCallId":"call2","subagentMessageId":"subagent-t1-5"}`)
	recordOp(t, b, nodebridge.TurnTaskRunRequest{
		Start: true,
		Base:  taskFields("id", "t1", "subagentType", "Explore", "status", "running", "parentThreadId", "th", "messages", []any{}),
	})

	if _, err := b.TurnTaskRun(context.Background(), nodebridge.TurnTaskRunRequest{
		Op:     "call",
		TaskID: "t1",
		CallOp: "tool",
		Req:    json.RawMessage(`{"toolCallId":"c2","toolName":"Bash","input":{"command":"ls"}}`),
	}); err != nil {
		t.Fatalf("tool fallback returned error: %v", err)
	}
	if len(sb.reqs) != 1 {
		t.Fatalf("TurnTool calls = %d, want 1", len(sb.reqs))
	}
	req := sb.reqs[0]
	if req.TurnID != "turn1:sub:t1" {
		t.Fatalf("TurnID = %q, want turn1:sub:t1", req.TurnID)
	}
	if req.Shell == nil || req.Shell == tr.p.ToolShell {
		t.Fatalf("expected cloned subagent shell, got %v", req.Shell)
	}
	if req.Shell.Tools != nil {
		t.Fatalf("cloned subagent shell Tools = %v, want nil", req.Shell.Tools)
	}
	if !strings.Contains(strings.Join(req.Shell.ToolKeys, ","), "Bash") || !strings.Contains(strings.Join(req.Shell.EffectiveToolKeys, ","), "Bash") {
		t.Fatalf("cloned shell missing Bash: ToolKeys=%v EffectiveToolKeys=%v", req.Shell.ToolKeys, req.Shell.EffectiveToolKeys)
	}

	recordOp(t, b, nodebridge.TurnTaskRunRequest{
		Result: json.RawMessage(`{"success":true,"result":"ok"}`),
	})
	if len(sb.closed) != 1 || sb.closed[0] != "turn1:sub:t1" {
		t.Fatalf("closed shells = %v, want [turn1:sub:t1]", sb.closed)
	}
}
