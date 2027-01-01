package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// nativeRig records calls at the boundary to Bot Ask, Rooms and Legion.
// It intentionally has no herdr host or workspace requirement.
type nativeRig struct {
	mu                             sync.Mutex
	starts                         []ExecutionRequest
	accepted                       []Execution
	records                        map[string]Execution
	startErr, lookupErr, acceptErr error
	onStart, onInspect             func()
	commanderPane                  string
}

func newNativeRig() *nativeRig {
	return &nativeRig{records: map[string]Execution{}}
}

func (n *nativeRig) Resolve(_ context.Context, t Executor) (Executor, error) {
	if t.ID == "unknown" {
		return Executor{}, errors.New("unknown executor")
	}
	if t.ID == "researcher" {
		t.ID = "bot-1"
	}
	t.Name = "Name of " + t.ID
	return t, nil
}

func (n *nativeRig) Start(_ context.Context, req ExecutionRequest) (Execution, error) {
	n.mu.Lock()
	n.starts = append(n.starts, req)
	id := itoa(len(n.starts))
	hook, err := n.onStart, n.startErr
	n.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return Execution{}, err
	}
	e := Execution{Kind: req.Target.Kind, ID: req.Target.ID, Name: req.Target.Name, Status: "running", ThreadID: "thread-" + id}
	switch req.Target.Kind {
	case "bot":
		e.RunID = "run-" + id
	case "room":
		e.GoalID, e.ThreadID = "goal-"+id, req.Target.ID
	case "squad":
		e.OperationID = "op-" + id
		e.PaneID = n.commanderPane
	}
	n.put(e)
	return e, nil
}

func (n *nativeRig) put(e Execution) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.records[e.ref()] = e
	if e.ThreadID != "" && e.TaskID == "" {
		n.records[e.ThreadID] = e
	}
}

func (n *nativeRig) Inspect(_ context.Context, ref Execution) (Execution, error) {
	n.mu.Lock()
	e, ok := n.records[ref.ref()]
	hook, err := n.onInspect, n.lookupErr
	n.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return Execution{}, err
	}
	if !ok {
		return Execution{}, errors.New("no such execution")
	}
	return e, nil
}

func (n *nativeRig) Approve(_ context.Context, ref Execution) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.acceptErr != nil {
		return n.acceptErr
	}
	n.accepted = append(n.accepted, ref)
	return nil
}

func targetInput(kind string) *jsonx.Object {
	return in("kind", kind, "id", kind+"-1")
}

func objField(t *testing.T, o *jsonx.Object, k string) *jsonx.Object {
	t.Helper()
	v, ok := jsonx.AsObject(o.Val(k))
	if !ok {
		t.Fatalf("missing object %s in %s", k, jsonx.Marshal(o))
	}
	return v
}

func TestCardExecutors(t *testing.T) {
	for _, kind := range []string{"bot", "room", "squad"} {
		t.Run(kind, func(t *testing.T) {
			n := newNativeRig()
			r := newRig(t, Options{Executors: n, File: filepath.Join(t.TempDir(), "boards.json")})
			r.herdr.offline = true
			b := r.board("workspace", "", "agent", "pi", "squadId", "board-default", "worktrees", true,
				"autopilot", in("enabled", true), "verify", in("command", "should-not-run"))
			a, err := r.svc.StageAttachment("spec.txt", []byte("details"), "text/plain")
			if err != nil {
				t.Fatal(err)
			}
			res, err := r.svc.AddCard(t.Context(), b, in("title", "Login", "body", "Refactor it",
				"attach", []string{str(a, "id")}, "executor", targetInput(kind), "column", "doing"), From{ThreadID: "caller"})
			if err != nil {
				t.Fatal(err)
			}
			c := objField(t, res, "card")
			id := str(c, "id")
			eq(t, str(c, "column"), "doing")
			eq(t, str(objField(t, c, "executor"), "kind"), kind)
			eq(t, str(objField(t, c, "execution"), "status"), "running")
			eq(t, len(n.starts), 1)
			req := n.starts[0]
			if req.CardID != id || req.BoardID != b || req.ThreadID != "caller" || req.Previous != nil ||
				!strings.HasPrefix(req.Task, "Login\n\nRefactor it") || !strings.Contains(req.Task, "spec.txt") {
				t.Fatalf("dispatch: %#v", req)
			}
			if c.Has("chat") || c.Has("runSummary") || c.Has("autopilot") || c.Has("verify") {
				t.Fatal("inherited an agent path", string(jsonx.Marshal(c)))
			}
			_, err = r.svc.StartCardRun(id, in("verify", in("command", "never")))
			wantErr(t, err, "coding agent")
			_, err = r.svc.RunCard(id, in("pane", "w1:p9"), From{})
			wantErr(t, err, "coding agent")
			_, err = r.svc.RunCard(id, in(), From{})
			wantErr(t, err, "already")
			_, err = r.svc.SendCard(id, in("text", "retry"), From{})
			wantErr(t, err, "after")
			for _, col := range []string{"todo", "review", "done"} {
				_, err = r.svc.UpdateCard(id, in("column", col), From{})
				wantErr(t, err, "existing execution")
			}
			_, err = r.svc.UpdateCard(id, in("executor", in("kind", "agent")), From{})
			wantErr(t, err, "already")
			eq(t, len(n.starts), 1)
			e := n.records[map[string]string{"bot": "run-1", "room": "goal-1", "squad": "op-1"}[kind]]
			eq(t, str(objField(t, r.svc.ByThread(e.ThreadID), "card"), "id"), id)
			e.Status, e.Result = "waiting", "Please confirm"
			n.put(e)
			r.svc.Sweep()
			c = r.card(id)
			if c.Val("needsYou") != true || str(c, "column") != "doing" || str(c, "lastReply") != "Please confirm" {
				t.Fatal("waiting", string(jsonx.Marshal(c)))
			}
			eq(t, numOf(objField(t, r.svc.Overview(), "counts"), "needsYou"), 1)
			eq(t, len(r.svc.Waiting()), 0)
			e.Status, e.Result = "review", "Tests pass"
			n.put(e)
			r.svc.Sweep()
			c = r.card(id)
			eq(t, str(c, "column"), "review")
			eq(t, str(c, "lastReply"), "Tests pass")
			if c.Val("needsYou") != false || !c.Has("finishedAt") {
				t.Fatal("review", string(jsonx.Marshal(c)))
			}
			// A finished card needs its own Inbox row without a Herdr chat.
			w := r.svc.Waiting()
			if len(w) != 1 || w[0].ID != id || w[0].Review == 0 || w[0].Pane != "" || w[0].Agent != e.Name || w[0].Reply != e.Result {
				t.Fatalf("waiting for review: %+v", w)
			}
			n.acceptErr = errors.New("approval denied")
			_, err = r.svc.UpdateCard(id, in("column", "done"), From{})
			wantErr(t, err, "approval denied")
			eq(t, str(r.card(id), "column"), "review")
			eq(t, len(r.svc.Waiting()), 1)
			n.acceptErr = nil
			res, err = r.svc.SendCard(id, in("text", "cover errors"), From{})
			if err != nil {
				t.Fatal(err)
			}
			eq(t, str(objField(t, res, "card"), "column"), "doing")
			eq(t, len(n.starts), 2)
			eq(t, n.starts[1].Note, "cover errors")
			eq(t, len(r.svc.Waiting()), 0)
			eq(t, *n.starts[1].Previous, e)
			e = n.records[map[string]string{"bot": "run-2", "room": "goal-2", "squad": "op-2"}[kind]]
			e.Status, e.Result = "review", "All checks pass"
			n.put(e)
			r.svc.Sweep()
			c = r.card(id)
			eq(t, str(c, "column"), "review")
			c, _ = r.update(id, "column", "done")
			eq(t, str(c, "column"), "done")
			eq(t, len(n.accepted), 1)
			eq(t, n.accepted[0], e)
			eq(t, len(r.svc.Waiting()), 0)
			eq(t, len(r.herdr.starts()), 0)
		})
	}
}

func TestExecutorValidationAndSwitch(t *testing.T) {
	n := newNativeRig()
	r := newRig(t, Options{Executors: n})
	b := r.board("parallel", 2)
	for _, input := range []*jsonx.Object{
		in("executor", nil), in("executor", "bot"), in("executor", in("kind", "bot")),
		in("executor", in("kind", "agent", "id", "pi")), in("executor", targetInput("other")),
		in("executor", in("kind", "room", "id", "unknown")), in("executor", targetInput("bot"), "agent", "pi"),
		in("executor", targetInput("room"), "model", "opus"), in("executor", targetInput("squad"), "autopilot", in("enabled", true)),
		in("executor", targetInput("bot"), "verify", in("command", "never")), in("executor", targetInput("room"), "column", "done"),
		in("hold", true, "column", "doing"), in("hold", "yes"), in("botId", "bot-1"), in("operationId", "legion"),
		in("link", in("operationId", "op-1"), "executor", targetInput("squad")), in("link", in("threadId", "non-bot")),
		in("link", in("goalId", "g", "taskId", "t")), in("link", in("paneId", "gone")),
	} {
		input.Set("title", "No")
		if _, err := r.svc.AddCard(t.Context(), b, input, From{}); err == nil {
			t.Fatalf("accepted %s", jsonx.Marshal(input))
		}
	}
	eq(t, len(r.cards(b)), 0)
	c, _ := r.add(b, "title", "Draft", "hold", true, "agent", "pi", "cwd", "/tmp", "model", "m",
		"autopilot", in("enabled", true), "verify", in("command", "never"))
	id := str(c, "id")
	c, _ = r.update(id, "executor", in("kind", "bot", "id", "researcher"))
	eq(t, str(objField(t, c, "executor"), "id"), "bot-1")
	if c.Has("agent") || c.Has("model") || c.Has("cwd") || c.Has("autopilot") || c.Has("verify") {
		t.Fatal("stale agent fields", string(jsonx.Marshal(c)))
	}
	_, err := r.svc.UpdateCard(id, in("title", "Partial", "agent", "pi", "hold", false), From{})
	wantErr(t, err, "coding agent")
	eq(t, str(r.card(id), "title"), "Draft")
	c, _ = r.update(id, "executor", targetInput("room"))
	eq(t, str(objField(t, c, "executor"), "kind"), "room")
	c, _ = r.update(id, "executor", in("kind", "agent"), "agent", "codex")
	if c.Has("executor") || c.Val("hold") != true {
		t.Fatal("wrong path", string(jsonx.Marshal(c)))
	}
	eq(t, len(n.starts), 0)
	eq(t, len(r.herdr.starts()), 0)
	r.update(id, "hold", false)
	eq(t, len(r.herdr.starts()), 1)
	eq(t, str(r.herdr.last(), "agent"), "codex")
	_, err = r.svc.UpdateCard(id, in("executor", targetInput("bot")), From{})
	wantErr(t, err, "already")
	_, err = r.svc.RunCard(id, in(), From{})
	wantErr(t, err, "active coding agent")
}

func TestExecutorAutoRunPauseFailureRetry(t *testing.T) {
	n := newNativeRig()
	r := newRig(t, Options{Executors: n})
	r.herdr.offline = true
	b := r.board("parallel", 1, "pause", "09:00-11:00")
	r.add(b, "title", "Agent offline")
	h, _ := r.add(b, "title", "Parked", "executor", targetInput("room"), "hold", true)
	first, _ := r.add(b, "title", "A", "executor", targetInput("bot"))
	second, _ := r.add(b, "title", "B", "executor", targetInput("squad"))
	eq(t, len(n.starts), 0)
	r.clock.advance(r.svc, 2*time.Hour)
	r.svc.Sweep()
	id := str(first, "id")
	eq(t, str(r.card(id), "column"), "doing")
	eq(t, len(n.starts), 1)
	n.lookupErr = errors.New("temporarily unavailable")
	r.svc.Sweep()
	eq(t, str(r.card(id), "column"), "doing")
	n.lookupErr = nil
	e := n.records["run-1"]
	e.Status, e.Error = "failed", "budget exhausted"
	n.put(e)
	r.svc.Sweep()
	c := r.card(id)
	eq(t, str(c, "error"), "budget exhausted")
	eq(t, str(c, "column"), "todo")
	eq(t, len(n.starts), 2)
	eq(t, str(r.card(str(second, "id")), "column"), "doing")
	eq(t, str(r.card(str(h, "id")), "column"), "todo")
	r.update(id, "title", "Try later")
	r.svc.AutoRun(b)
	r.svc.Wait()
	eq(t, len(n.starts), 2)
	n.startErr = errors.New("failed to launch")
	res, err := r.svc.RunCard(id, in(), From{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(res, "error"), "failed to launch")
	eq(t, str(objField(t, r.card(id), "execution"), "runId"), "run-1")
	n.startErr = nil
	res, err = r.svc.RunCard(id, in(), From{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(objField(t, res, "card"), "column"), "doing")
	eq(t, len(n.starts), 4)
	eq(t, n.starts[3].Previous.RunID, "run-1")
	eq(t, str(objField(t, r.card(id), "execution"), "runId"), "run-4")
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorHTTPLinks(t *testing.T) {
	n := newNativeRig()
	n.put(Execution{Kind: "bot", ID: "b", ThreadID: "ask-chat", RunID: "ask-run", Status: "review", Result: "Already investigated"})
	n.put(Execution{Kind: "room", ID: "r", ThreadID: "r", GoalID: "g", RunThreadID: "worker", Status: "running"})
	n.put(Execution{Kind: "room", ID: "r", ThreadID: "r", GoalID: "g", TaskID: "t", Status: "todo"})
	n.put(Execution{Kind: "squad", ID: "s", ThreadID: "commander", OperationID: "op", Status: "waiting", Name: "R&D"})
	r := newRig(t, Options{Executors: n})
	b := r.board("parallel", 10)
	reg := router.New("")
	r.svc.Register(reg, "board")
	add := "/api/boards/" + b + "/cards/dispatch"
	c := objField(t, routetest.Obj(t, reg, "POST", add, `{"title":"Held","executor":{"kind":"room","id":"r"},"hold":true}`, 200), "card")
	id := str(c, "id")
	base := "/api/boards/cards/" + id
	routetest.Want(t, reg, "PATCH", base+"/dispatch", `{"executor":{"kind":"agent"},"agent":"pi"}`, 200)
	routetest.Want(t, reg, "POST", base+"/link", `{"operationId":"missing","title":"Lost edit"}`, 400)
	eq(t, str(r.card(id), "title"), "Held")
	c = objField(t, routetest.Obj(t, reg, "POST", base+"/link", `{"operationId":"op","thread_id":"caller","title":"Login","body":"UI and API"}`, 200), "card")
	eq(t, str(c, "title"), "Login")
	eq(t, str(c, "body"), "UI and API")
	eq(t, c.Val("needsYou"), any(true))
	eq(t, str(objField(t, c, "execution"), "operationId"), "op")
	if c.Has("agent") || c.Has("hold") {
		t.Fatal("linked operation retained a second execution path")
	}
	eq(t, str(objField(t, routetest.Obj(t, reg, "GET", "/api/boards/by-thread/commander", "", 200), "card"), "id"), id)
	routetest.Want(t, reg, "POST", base+"/run", `{}`, 409)
	routetest.Want(t, reg, "POST", base+"/link", `{"operationId":"op"}`, 409)
	duplicate := func(body, owner string) {
		t.Helper()
		e := objField(t, routetest.Obj(t, reg, "POST", add, body, 409), "error")
		eq(t, str(e, "code"), "execution_conflict")
		eq(t, str(e, "cardId"), owner)
	}
	duplicate(`{"link":{"operationId":"op"}}`, id)
	c = objField(t, routetest.Obj(t, reg, "POST", add, `{"link":{"threadId":"ask-chat"}}`, 200), "card")
	eq(t, str(c, "column"), "review")
	eq(t, str(c, "lastReply"), "Already investigated")
	eq(t, str(objField(t, c, "execution"), "runId"), "ask-run")
	duplicate(`{"link":{"runId":"ask-run"}}`, str(c, "id"))
	c = objField(t, routetest.Obj(t, reg, "POST", add, `{"link":{"roomId":"r"}}`, 200), "card")
	eq(t, str(objField(t, c, "execution"), "goalId"), "g")
	goalID := str(c, "id")
	duplicate(`{"link":{"goalId":"g"}}`, goalID)
	routetest.Want(t, reg, "POST", add, `{"link":{"paneId":"missing"}}`, 404)
	c = objField(t, routetest.Obj(t, reg, "POST", add, `{"link":{"taskId":"t"}}`, 200), "card")
	eq(t, str(c, "column"), "todo")
	taskID := str(c, "id")
	routetest.Want(t, reg, "POST", "/api/boards/cards/"+taskID+"/run", `{}`, 409)
	routetest.Want(t, reg, "PATCH", "/api/boards/cards/"+taskID, `{"column":"doing"}`, 409)
	e := n.records["t"]
	e.Status, e.RunThreadID = "running", "worker"
	n.put(e)
	r.svc.Sweep()
	eq(t, str(r.card(taskID), "column"), "doing")
	eq(t, str(objField(t, r.svc.ByThread("worker"), "card"), "id"), taskID)
	eq(t, str(objField(t, r.svc.ByThread("r"), "card"), "id"), goalID)
	eq(t, len(r.cards(b)), 4)
	eq(t, len(n.starts), 0)
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorLinksAgentPane(t *testing.T) {
	r := newRig(t, Options{})
	b := r.board("parallel", 5, "archiveDone", true)
	r.herdr.panes = []*Pane{
		{PaneID: "idle", WorkspaceID: "w", Agent: "pi", AgentStatus: "idle", TurnTitle: "Audit"},
		{PaneID: "busy", WorkspaceID: "w", Agent: "codex", AgentStatus: "blocked"},
	}
	r.herdr.replies["idle"] = "No issues"
	c, _ := r.add(b, "link", in("paneId", "idle"))
	eq(t, str(c, "column"), "review")
	eq(t, str(c, "lastReply"), "No issues")
	eq(t, c.Val("tracked"), any(true))
	eq(t, str(objField(t, c, "chat"), "agent"), "pi")
	r.update(str(c, "id"), "column", "done")
	eq(t, len(r.herdr.archived), 0)
	c, _ = r.add(b, "link", in("paneId", "busy"))
	eq(t, str(c, "column"), "doing")
	eq(t, c.Val("needsYou"), any(true))
	_, err := r.svc.AddCard(t.Context(), b, in("link", in("paneId", "busy")), From{})
	wantErr(t, err, "already")
	r.status("busy", "working")
	r.status("busy", "done")
	r.clock.advance(r.svc, SettleTime)
	eq(t, str(r.card(str(c, "id")), "column"), "review")
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorRestartAndDuplicateStart(t *testing.T) {
	n := newNativeRig()
	file := filepath.Join(t.TempDir(), "boards.json")
	r := newRig(t, Options{File: file, Executors: n})
	b := r.board("parallel", 3)
	start, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	n.onStart = func() {
		close(start)
		<-release
	}
	c, _ := r.add(b, "title", "Large operation", "executor", targetInput("squad"), "hold", true)
	id := str(c, "id")
	done := make(chan error, 1)
	go func() {
		_, err := r.svc.RunCard(id, in(), From{})
		done <- err
	}()
	select {
	case <-start:
	case <-time.After(5 * time.Second):
		t.Fatal("execution never started")
	}
	c, err := r.svc.Card(id)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(objField(t, c, "execution"), "status"), "starting")
	_, err = r.svc.RunCard(id, in(), From{})
	wantErr(t, err, "starting")
	_, err = r.svc.UpdateCard(id, in("executor", in("kind", "agent"), "column", "doing"), From{})
	wantErr(t, err, "starting")
	_, err = r.svc.SendCard(id, in("text", "again"), From{})
	wantErr(t, err, "starting")
	_, err = r.svc.LinkCard(t.Context(), id, in("operationId", "other"))
	wantErr(t, err, "no execution")
	_, err = r.svc.StartCardRun(id, in())
	wantErr(t, err, "coding agent")
	wantErr(t, r.svc.DeleteCard(id), "starting")
	wantErr(t, r.svc.DeleteBoard(b), "starting")
	// Simulate a restart in the narrow launch/record gap. A missing id
	// needs the user's attention. Never fill that slot with another run.
	crash := newRig(t, Options{File: file, Executors: n})
	crash.svc.Sweep()
	c = crash.card(id)
	eq(t, str(c, "column"), "todo")
	if !strings.Contains(str(c, "error"), "stopped during launch") {
		t.Fatalf("lost pending launch: %s", jsonx.Marshal(c))
	}
	eq(t, len(n.starts), 1)
	once.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.svc.Stop()
	r.svc.Wait()
	e := n.records["op-1"]
	e.Status, e.Result = "review", strings.Repeat("a", replyMax+80)
	n.put(e)
	reopen := newRig(t, Options{File: file, Executors: n})
	c = reopen.card(id)
	eq(t, str(c, "column"), "review")
	eq(t, str(objField(t, c, "execution"), "operationId"), "op-1")
	eq(t, len16(str(c, "lastReply")), replyMax)
	eq(t, len(n.starts), 1)
}

func TestExecutorSharedProjectAndCorruptRecord(t *testing.T) {
	dir := t.TempDir()
	n := newNativeRig()
	r := newRig(t, Options{File: filepath.Join(t.TempDir(), "boards.json"), Executors: n})
	b := r.board("cwd", dir, "project", true)
	c, _ := r.add(b, "title", "Room work", "executor", targetInput("room"), "hold", true)
	id := str(c, "id")
	raw, err := os.ReadFile(ProjectFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind": "room"`) || strings.Contains(string(raw), "room-1") {
		t.Fatalf("project lost kind or leaked target: %s", raw)
	}
	other := newRig(t, Options{File: filepath.Join(t.TempDir(), "boards.json"), Executors: n})
	other.herdr.spaces = []Workspace{{ID: "w", Folder: dir}}
	if _, err := other.svc.UpdateBoard(b, in("parallel", 1)); err != nil {
		t.Fatal(err)
	}
	c = other.card(id)
	eq(t, str(objField(t, c, "executor"), "kind"), "room")
	eq(t, c.Val("hold"), any(true))
	eq(t, len(other.herdr.starts()), 0)
	eq(t, len(n.starts), 0)
	other.update(id, "executor", targetInput("room"), "hold", false)
	eq(t, len(n.starts), 1)
	eq(t, len(other.herdr.starts()), 0)
	for _, v := range []any{nil, "bad", in("kind", "squad")} {
		var damaged Card
		damaged.loadExecution(in("executor", v))
		if damaged.Executor == nil || !damaged.Hold || damaged.Error == nil {
			t.Fatal("unsafe fallback for damaged execution")
		}
	}
}

func TestExecutorEventsAndNativeRework(t *testing.T) {
	n := newNativeRig()
	changed := make(chan string, 32)
	r := newRig(t, Options{Executors: n, Changed: func(id string) { changed <- id }})
	b := r.board()
	c, _ := r.add(b, "title", "Discuss", "executor", targetInput("room"), "column", "doing")
	id := str(c, "id")
	e := n.records["goal-1"]
	e.Status, e.Result = "review", "Initial proposal"
	n.put(e)
	// A command immediately following native completion returns fresh state.
	res, err := r.svc.CardWithBoard(id)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(objField(t, res, "card"), "column"), "review")
	for len(changed) != 0 {
		<-changed
	}
	// A user can also return the task in the native room. The test clock
	// has a one-hour sweep, so only a native notification advances it.
	e.Status, e.Result, e.RunThreadID = "running", "", "rework-chat"
	n.put(e)
	for range 100 {
		r.svc.ExecutionsChanged()
	}
	select {
	case board := <-changed:
		eq(t, board, b)
	case <-time.After(3 * time.Second):
		t.Fatal("native event did not wake the board")
	}
	c = r.card(id)
	eq(t, str(c, "column"), "doing")
	eq(t, str(objField(t, r.svc.ByThread("rework-chat"), "card"), "id"), id)
	eq(t, c.Has("lastReply"), false)
	eq(t, len(n.starts), 1)
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorStaleRefreshCannotSwitchAttempts(t *testing.T) {
	n := newNativeRig()
	r := newRig(t, Options{Executors: n})
	b := r.board()
	c, _ := r.add(b, "title", "Discuss", "executor", targetInput("room"), "column", "doing")
	id := str(c, "id")
	e := n.records["goal-1"]
	e.Status = "waiting"
	n.put(e)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	first := make(chan struct{}, 1)
	first <- struct{}{}
	n.onInspect = func() {
		select {
		case <-first:
			close(entered)
			<-release
		default:
		}
	}
	r.svc.Sweep()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("inspect not entered")
	}
	// A later, faster read and a manual return finish first.
	e.Status = "review"
	n.put(e)
	if _, err := r.svc.CardWithBoard(id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.SendCard(id, in("text", "Revise"), From{}); err != nil {
		t.Fatal(err)
	}
	r.svc.Sweep() // coalesced behind the first pass
	once.Do(func() { close(release) })
	c = r.card(id)
	eq(t, str(objField(t, c, "execution"), "goalId"), "goal-2")
	eq(t, c.Val("needsYou"), any(false))
	eq(t, len(n.starts), 2)
}

func TestExecutorMustPersistBeforeLaunch(t *testing.T) {
	n := newNativeRig()
	file := filepath.Join(t.TempDir(), "boards.json")
	r := newRig(t, Options{Executors: n, File: file})
	b := r.board()
	c, _ := r.add(b, "title", "A", "executor", targetInput("bot"))
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	// This works even when a CI job has permission to write read-only files.
	if err := os.Mkdir(file, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := r.svc.RunCard(str(c, "id"), in(), From{})
	if err != nil {
		t.Fatal(err)
	}
	if str(res, "error") == "" {
		t.Fatal("unrecorded start succeeded")
	}
	eq(t, len(n.starts), 0)
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorDoesNotFallBackWithoutBridge(t *testing.T) {
	file := filepath.Join(t.TempDir(), "boards.json")
	r := newRig(t, Options{File: file, Executors: newNativeRig()})
	b := r.board()
	c, _ := r.add(b, "title", "A", "executor", targetInput("bot"))
	r.svc.Stop()
	without := newRig(t, Options{File: file})
	_, err := without.svc.AddCard(t.Context(), b, in("title", "B", "executor", targetInput("room")), From{})
	wantErr(t, err, "unavailable")
	_, err = without.svc.LinkCard(t.Context(), str(c, "id"), in("operationId", "op"))
	wantErr(t, err, "unavailable")
	got, msg := without.update(str(c, "id"), "column", "doing")
	eq(t, str(got, "column"), "todo")
	if !strings.Contains(msg, "unavailable") {
		t.Fatal("missing bridge must explain failure")
	}
	eq(t, len(without.herdr.starts()), 0)
}

func TestExecutorDragRetry(t *testing.T) {
	n := newNativeRig()
	n.startErr = errors.New("missing host")
	r := newRig(t, Options{Executors: n})
	b := r.board()
	c, _ := r.add(b, "title", "A", "executor", targetInput("squad"))
	id := str(c, "id")
	_, err := r.svc.UpdateCard(id, in("column", "review"), From{})
	wantErr(t, err, "start or link")
	c, msg := r.update(id, "column", "doing")
	eq(t, msg, "missing host")
	eq(t, str(c, "column"), "todo")
	_, err = r.svc.UpdateCard(id, in("column", "done"), From{})
	wantErr(t, err, "existing execution")
	n.startErr = nil
	c, _ = r.update(id, "column", "doing")
	eq(t, str(c, "column"), "doing")
	e := n.records["op-2"]
	e.Status = "review"
	n.put(e)
	r.svc.Sweep()
	eq(t, str(r.card(id), "column"), "review")
	c, _ = r.update(id, "column", "doing")
	eq(t, str(objField(t, c, "execution"), "operationId"), "op-3")
	eq(t, len(n.starts), 3)
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorGitHubSyncKeepsNativeProgress(t *testing.T) {
	t.Run("issue", func(t *testing.T) {
		p := newIssueRig(t)
		n := newNativeRig()
		p.svc.o.Executors = n
		p.gh.open(4, "Fix login", "Safari")
		b := p.create("name", "Ship", "cwd", p.proj, "project", true, "parallel", 0, "issues", true)
		bid := str(b, "id")
		p.sync(bid)
		id := IssueCardID(bid, ghKey(4))
		p.update(id, "executor", targetInput("room"), "column", "doing")
		p.gh.setOpen(4, false)
		p.sync(bid)
		c := p.card(id)
		eq(t, str(c, "column"), "doing")
		eq(t, issueOf(c).Val("closed"), any(true))
		e := n.records["goal-1"]
		e.Status, e.Result = "review", "Ready for review"
		n.put(e)
		p.svc.Sweep()
		eq(t, str(p.card(id), "column"), "review")
		eq(t, len(n.accepted), 0)
		p.update(id, "column", "done")
		eq(t, len(n.accepted), 1)
		p.gh.setOpen(4, true)
		p.sync(bid)
		eq(t, str(p.card(id), "column"), "done")
		eq(t, len(n.starts), 1)
	})
	t.Run("project", func(t *testing.T) {
		p := newProjectRig(t)
		n := newNativeRig()
		p.svc.o.Executors = n
		item := p.gh.add(ghItem{kind: "issue", number: 3, title: "Crash", status: "Todo"})
		bid := p.linked()
		id := str(byItem(p.cards(bid), item), "id")
		p.update(id, "executor", targetInput("squad"), "column", "doing")
		p.sync(bid)
		eq(t, str(itemOf(p.card(id)), "status"), "In Progress")
		p.gh.set(item, "Done", p.clock.Now().Add(time.Second))
		p.sync(bid)
		eq(t, str(p.card(id), "column"), "doing")
		e := n.records["op-1"]
		e.Status, e.Error = "failed", "Aborted"
		n.put(e)
		p.svc.Sweep()
		p.svc.Wait()
		p.sync(bid)
		c := p.card(id)
		eq(t, str(c, "column"), "todo")
		eq(t, str(c, "error"), "Aborted")
		eq(t, len(n.starts), 1)
		eq(t, len(n.accepted), 0)
	})
}

func TestExecutorExternalResumeBeforeAction(t *testing.T) {
	for _, action := range []string{"send", "retry", "drag", "accept"} {
		t.Run(action, func(t *testing.T) {
			n := newNativeRig()
			r := newRig(t, Options{Executors: n})
			b := r.board()
			e := Execution{Kind: "bot", ID: "b", RunID: "ask", ThreadID: "chat", Status: "review", Result: "Earlier result"}
			if action == "retry" {
				e.Status, e.Error = "failed", "First failure"
			}
			n.put(e)
			c, _ := r.add(b, "link", in("runId", e.RunID))
			id := str(c, "id")
			// personal send can revive a finished Bot Ask run before the
			// board receives the event. An older UI still shows Review.
			e.Status, e.Error, e.Result = "running", "", ""
			n.put(e)
			var err error
			switch action {
			case "send":
				_, err = r.svc.SendCard(id, in("text", "More"), From{})
			case "retry":
				_, err = r.svc.RunCard(id, in(), From{})
			case "drag":
				_, err = r.svc.UpdateCard(id, in("column", "doing"), From{})
			case "accept":
				_, err = r.svc.UpdateCard(id, in("column", "done"), From{})
			}
			wantErr(t, err, "execution changed")
			eq(t, str(r.card(id), "column"), "doing")
			eq(t, len(n.starts), 0)
			eq(t, len(n.accepted), 0)
			e.Status, e.Result = "review", "New result"
			n.put(e)
			r.svc.Sweep()
			eq(t, str(r.card(id), "lastReply"), "New result")
			e.Status = "waiting"
			n.put(e)
			r.svc.Sweep()
			eq(t, r.card(id).Val("needsYou"), any(true))
		})
	}
}

func TestExecutorFailedReworkKeepsError(t *testing.T) {
	n := newNativeRig()
	r := newRig(t, Options{File: filepath.Join(t.TempDir(), "boards.json"), Executors: n})
	b := r.board()
	e := Execution{Kind: "room", ID: "r", ThreadID: "r", GoalID: "goal", Status: "review", Result: "Plan"}
	n.put(e)
	c, _ := r.add(b, "link", in("goalId", "goal"))
	id := str(c, "id")
	n.startErr = errors.New("room is paused")
	res, err := r.svc.SendCard(id, in("text", "Revise"), From{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(res, "error"), "room is paused")
	r.svc.Sweep()
	c = r.card(id)
	eq(t, str(c, "column"), "todo")
	eq(t, str(c, "error"), "room is paused")
	eq(t, str(c, "lastReply"), "Plan")
	n.startErr = nil
	res, err = r.svc.RunCard(id, in(), From{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, str(objField(t, res, "card"), "column"), "doing")
	eq(t, len(n.starts), 2)
	eq(t, n.starts[1].Note, "Revise")
}

func TestExecutorActionsDoNotIgnoreSelectors(t *testing.T) {
	r := newRig(t, Options{Executors: newNativeRig()})
	b := r.board()
	c, _ := r.add(b, "title", "A")
	id := str(c, "id")
	_, err := r.svc.RunCard(id, in("link", in("operationId", "op")), From{})
	wantErr(t, err, "edit or link")
	_, err = r.svc.SendCard(id, in("executor", targetInput("squad"), "text", "again"), From{})
	wantErr(t, err, "edit or link")
	_, err = r.svc.StartCardRun(id, in("botId", "b"))
	wantErr(t, err, "executor or link")
	eq(t, len(r.herdr.starts()), 0)
}

func TestExecutorCatchUpLinkedPaneAfterRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "boards.json")
	r := newRig(t, Options{File: file})
	b := r.board()
	r.herdr.panes = []*Pane{{PaneID: "p", Agent: "codex", AgentStatus: "working"}}
	c, _ := r.add(b, "link", in("paneId", "p"))
	id := str(c, "id")
	r.svc.Stop()
	reopen := newRig(t, Options{File: file})
	reopen.herdr.panes = []*Pane{{PaneID: "p", Agent: "codex", AgentStatus: "idle"}}
	reopen.herdr.replies["p"] = "Finished while offline"
	reopen.svc.Sweep()
	reopen.clock.advance(reopen.svc, SettleTime)
	c = reopen.card(id)
	eq(t, str(c, "column"), "review")
	eq(t, str(c, "lastReply"), "Finished while offline")
	eq(t, len(reopen.herdr.starts()), 0)
}

func TestExecutorAutopilotCannotSpawnAnotherPath(t *testing.T) {
	dir := initTestGitRepo(t)
	n := newNativeRig()
	r := newRig(t, Options{File: filepath.Join(t.TempDir(), "boards.json"), Executors: n})
	b := r.board("cwd", dir, "workspace", "")
	c, _ := r.add(b, "title", "Score", "hold", true, "verify", in("command", "cat score.txt"))
	id := str(c, "id")
	if _, err := r.svc.StartCardRun(id, in()); err != nil {
		t.Fatal(err)
	}
	c = r.card(id)
	eq(t, c.Has("hold"), false)
	pane := str(objField(t, c, "chat"), "paneId")
	eq(t, len(r.herdr.starts()), 1)
	_, err := r.svc.AddCard(t.Context(), b, in("link", in("paneId", pane)), From{})
	wantErr(t, err, "Autopilot")
	if _, err := r.svc.PauseCardRun(id, in()); err != nil {
		t.Fatal(err)
	}
	eq(t, r.card(id).Val("needsYou"), any(true))
	// Herdr missing the primary pane does not mean the run has stopped.
	r.herdr.remove(pane)
	_, err = r.svc.SendCard(id, in("text", "More"), From{})
	wantErr(t, err, "Autopilot")
	_, err = r.svc.RunCard(id, in("pane", "other"), From{})
	wantErr(t, err, "active coding agent")
	_, err = r.svc.StartCardRun(id, in())
	wantErr(t, err, "active execution")
	_, err = r.svc.UpdateCard(id, in("executor", targetInput("squad")), From{})
	wantErr(t, err, "already")
	eq(t, len(n.starts), 0)
	eq(t, len(r.herdr.starts()), 1)
	if _, err := r.svc.StopCardRun(id, in()); err != nil {
		t.Fatal(err)
	}
	r.herdr.panes = []*Pane{{PaneID: pane, Agent: "codex", AgentStatus: "idle"}}
	if _, err := r.svc.StartCardRun(id, in()); err != nil {
		t.Fatal(err)
	}
	c = r.card(id)
	if newPane := str(objField(t, c, "chat"), "paneId"); newPane == "" || newPane == pane {
		t.Fatalf("restart bound to previous pane: %s", jsonx.Marshal(c))
	}
	eq(t, len(r.herdr.starts()), 2)
}

// A Herdr snapshot can include the pane before its creator receives the
// start response. Keep the first response pending to exercise that gap.
type publishingHost struct {
	*fakeHerdr
	published, release chan struct{}
	onEnsure, onStart  func()
}

func (h *publishingHost) EnsureOnline() {
	if f := h.onEnsure; f != nil {
		h.onEnsure = nil
		f()
	}
}

func (h *publishingHost) Start(body *jsonx.Object, follow string) (Started, error) {
	if f := h.onStart; f != nil {
		h.onStart = nil
		f()
	}
	v, err := h.fakeHerdr.Start(body, follow)
	if h.published != nil && v.PaneID == "w1:p1" && str(body, "pane") == "" {
		h.mu.Lock()
		h.panes[0].AgentStatus = "idle"
		h.mu.Unlock()
		close(h.published)
		<-h.release
	}
	return v, err
}

func TestExecutorPaneOwnershipDuringLaunch(t *testing.T) {
	for _, kind := range []string{"agent", "squad"} {
		t.Run(kind, func(t *testing.T) {
			n := newNativeRig()
			r := newRig(t, Options{Executors: n})
			h := &publishingHost{fakeHerdr: r.herdr, published: make(chan struct{}), release: make(chan struct{})}
			r.svc.o.Host = func() Host { return h }
			var once sync.Once
			defer once.Do(func() { close(h.release) })
			b := r.board()
			kvs := []any{"title", "New work"}
			if kind == "squad" {
				n.commanderPane = "w1:p1"
				n.onStart = func() { _, _ = h.Start(in(), "") }
				kvs = append(kvs, "executor", targetInput("squad"))
			}
			c, _ := r.add(b, kvs...)
			other, _ := r.add(b, "title", "Another task")
			id, otherID := str(c, "id"), str(other, "id")
			done := make(chan error, 1)
			go func() {
				_, err := r.svc.RunCard(id, in(), From{})
				done <- err
			}()
			select {
			case <-h.published:
			case <-time.After(3 * time.Second):
				t.Fatal("Herdr did not publish the pane")
			}
			_, err := r.svc.AddCard(t.Context(), b, in("link", in("paneId", "w1:p1")), From{})
			wantErr(t, err, "pane is starting")
			_, err = r.svc.LinkCard(t.Context(), otherID, in("paneId", "w1:p1"))
			wantErr(t, err, "pane is starting")
			_, err = r.svc.RunCard(otherID, in("pane", "w1:p1"), From{})
			wantErr(t, err, "pane is starting")
			_, err = r.svc.Gather(b, From{})
			wantErr(t, err, "pane is starting")
			once.Do(func() { close(h.release) })
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			eq(t, str(objField(t, r.svc.ByPane("w1:p1"), "card"), "id"), id)
			_, err = r.svc.AddCard(t.Context(), b, in("link", in("paneId", "w1:p1")), From{})
			wantErr(t, err, "already")
			if _, err := r.svc.Gather(b, From{}); err != nil {
				t.Fatal(err)
			}
			eq(t, len(r.cards(b)), 2)
			eq(t, len(h.starts()), 1)
		})
	}
}

func TestExecutorPaneReuseRequiresAcceptance(t *testing.T) {
	r := newRig(t, Options{})
	h := &publishingHost{fakeHerdr: r.herdr}
	r.svc.o.Host = func() Host { return h }
	b := r.board()
	r.herdr.panes = []*Pane{{PaneID: "p", WorkspaceID: "w", Agent: "pi", AgentStatus: "idle"}}
	r.herdr.replies["p"] = "First result"
	second, _ := r.add(b, "title", "Second task")
	secondID := str(second, "id")
	var firstID string
	h.onEnsure = func() {
		// A link wins the race while the run waits for Herdr.
		first, _ := r.add(b, "link", in("paneId", "p"))
		firstID = str(first, "id")
	}
	res, err := r.svc.RunCard(secondID, in("pane", "p"), From{})
	if err != nil || !strings.Contains(str(res, "error"), "already") {
		t.Fatalf("run did not recheck ownership: %v, %v", res, err)
	}
	_, err = r.svc.RunCard(secondID, in("pane", "p"), From{})
	wantErr(t, err, "already")
	eq(t, str(r.card(firstID), "column"), "review")
	eq(t, len(r.herdr.starts()), 0)
	r.update(firstID, "column", "done")
	h.onStart = func() {
		// The old owner must not send a second task during handover.
		_, err := r.svc.SendCard(firstID, in("text", "More"), From{})
		wantErr(t, err, "pane is starting")
	}
	if _, err := r.svc.RunCard(secondID, in("pane", "p"), From{}); err != nil {
		t.Fatal(err)
	}
	eq(t, str(objField(t, r.svc.ByPane("p"), "card"), "id"), secondID)
	_, err = r.svc.SendCard(firstID, in("text", "More"), From{})
	wantErr(t, err, "already")
	_, err = r.svc.UpdateCard(firstID, in("column", "review"), From{})
	wantErr(t, err, "already")
	r.herdr.replies["p"] = "Second result"
	r.status("p", "done")
	r.clock.advance(r.svc, SettleTime)
	eq(t, str(r.card(firstID), "column"), "done")
	eq(t, str(r.card(firstID), "lastReply"), "First result")
	eq(t, str(r.card(secondID), "lastReply"), "Second result")
	eq(t, len(r.herdr.starts()), 1)
}

func TestExecutorAutopilotSecondaryPaneAfterRestart(t *testing.T) {
	for _, status := range []string{"paused", "needs_you"} {
		t.Run(status, func(t *testing.T) {
			dir, file := initTestGitRepo(t), filepath.Join(t.TempDir(), "boards.json")
			r := newRig(t, Options{File: file})
			b := r.board("cwd", dir, "workspace", "")
			c, _ := r.add(b, "title", "Parallel tracks", "verify", in("command", "cat score.txt"))
			id := str(c, "id")
			tracks := []any{in("id", "t1", "agent", "pi"), in("id", "t2", "agent", "pi")}
			if _, err := r.svc.StartCardRun(id, in("autopilot", in("enabled", true, "tracks", tracks))); err != nil {
				t.Fatal(err)
			}
			primary := paneOf(r.card(id))
			panes := r.herdr.Panes()
			eq(t, len(panes), 2)
			secondary := "w1:p1"
			if primary == secondary {
				secondary = "w1:p2"
			}
			if status == "paused" {
				if _, err := r.svc.PauseCardRun(id, in()); err != nil {
					t.Fatal(err)
				}
			} else {
				r.status(secondary, "blocked")
			}
			eq(t, str(objField(t, r.card(id), "runSummary"), "status"), status)
			r.svc.Stop()

			reopen := newRig(t, Options{File: file})
			panes[secondary].AgentStatus = "idle"
			reopen.herdr.panes = []*Pane{panes[primary], panes[secondary]}
			_, err := reopen.svc.AddCard(t.Context(), b, in("link", in("paneId", secondary)), From{})
			wantErr(t, err, "Autopilot")
			if _, err := reopen.svc.Gather(b, From{}); err != nil {
				t.Fatal(err)
			}
			eq(t, len(reopen.cards(b)), 1)
			if _, err := reopen.svc.PauseCardRun(id, in("resume", true)); err != nil {
				t.Fatal(err)
			}
			reopen.status(secondary, "blocked")
			eq(t, str(objField(t, reopen.card(id), "runSummary"), "status"), "needs_you")
			if _, err := reopen.svc.StopCardRun(id, in()); err != nil {
				t.Fatal(err)
			}
			adopted, _ := reopen.add(b, "link", in("paneId", secondary))
			eq(t, paneOf(adopted), secondary)
		})
	}
}

func TestExecutorSharedTargetChanged(t *testing.T) {
	for _, target := range []string{"room", "squad", "agent", "legacy", "malformed"} {
		t.Run(target, func(t *testing.T) {
			n := newNativeRig()
			p := newProjRig(t)
			p.svc.o.Executors = n
			b := p.board("cwd", p.proj, "project", true)
			c, _ := p.add(b, "title", "Original", "executor", targetInput("bot"))
			id := str(c, "id")
			p.edit(func(root *jsonx.Object) {
				entry := entryCards(entries(root)[0])[0]
				entry.Set("title", "Instructions for another executor")
				switch target {
				case "legacy":
					entry.Delete("executor")
					entry.Set("agent", "codex")
				case "malformed":
					entry.Set("executor", nil)
				default:
					// A remote id may never choose a local target.
					entry.Set("executor", in("kind", target, "id", "elsewhere"))
				}
			})
			if _, err := p.svc.UpdateBoard(b, in("parallel", 1)); err != nil {
				t.Fatal(err)
			}
			c = p.card(id)
			eq(t, str(c, "title"), "Instructions for another executor")
			eq(t, str(c, "column"), "todo")
			eq(t, c.Val("hold"), any(true))
			if target == "agent" || target == "legacy" {
				eq(t, c.Has("executor"), false)
				if target == "legacy" {
					eq(t, str(c, "agent"), "codex")
				}
			} else {
				ex := objField(t, c, "executor")
				if target != "malformed" {
					eq(t, str(ex, "kind"), target)
				}
				eq(t, str(ex, "id"), "")
				eq(t, ex.Has("name"), false)
			}
			eq(t, len(n.starts), 0)
			eq(t, len(p.herdr.starts()), 0)
			p.svc.Stop()
			reopen := newRig(t, Options{File: p.file, Executors: n})
			reopen.svc.Sweep()
			eq(t, reopen.card(id).Val("hold"), any(true))
			eq(t, len(n.starts), 0)
			eq(t, len(reopen.herdr.starts()), 0)
		})
	}
}

func TestExecutorSharedTargetKeepsLocalBinding(t *testing.T) {
	n := newNativeRig()
	p := newProjRig(t)
	p.svc.o.Executors = n
	b := p.board("cwd", p.proj, "project", true)
	c, _ := p.add(b, "title", "First", "executor", targetInput("bot"))
	id := str(c, "id")
	// An unchanged kind keeps the target this computer selected.
	p.edit(func(root *jsonx.Object) {
		entryCards(entries(root)[0])[0].Set("title", "Edited for the same bot")
	})
	if _, err := p.svc.UpdateBoard(b, in("parallel", 1)); err != nil {
		t.Fatal(err)
	}
	p.svc.Wait()
	eq(t, len(n.starts), 1)
	eq(t, n.starts[0].Target.ID, "bot-1")
	eq(t, n.starts[0].Task, "Edited for the same bot")
	// An existing execution remains authoritative even if a teammate
	// changes both the executor and column in the project.
	p.edit(func(root *jsonx.Object) {
		entry := entryCards(entries(root)[0])[0]
		entry.Set("executor", in("kind", "room"))
		entry.Set("column", "todo")
	})
	p.svc.Sweep()
	c = p.card(id)
	eq(t, str(c, "column"), "doing")
	eq(t, str(objField(t, c, "executor"), "id"), "bot-1")
	eq(t, str(objField(t, c, "execution"), "runId"), "run-1")
	eq(t, len(n.starts), 1)
}

func TestExecutorReworkCrashRetainsOwner(t *testing.T) {
	for _, e := range []Execution{
		{Kind: "bot", ID: "b", RunID: "ask", ThreadID: "chat"},
		{Kind: "room", ID: "r", ThreadID: "r", GoalID: "g", TaskID: "t", RunID: "worker", RunThreadID: "worker-chat"},
		{Kind: "squad", ID: "s", OperationID: "op", PaneID: "commander"},
	} {
		t.Run(e.Kind, func(t *testing.T) {
			n := newNativeRig()
			e.Status, e.Result = "review", "First result"
			n.put(e)
			file := filepath.Join(t.TempDir(), "boards.json")
			r := newRig(t, Options{File: file, Executors: n})
			b := r.board("parallel", 1)
			key := map[string]string{"bot": "runId", "room": "taskId", "squad": "operationId"}[e.Kind]
			link := in(key, e.ref())
			c, _ := r.add(b, "link", link)
			id := str(c, "id")
			var snapshot []byte
			n.onStart = func() {
				var err error
				snapshot, err = os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := r.svc.SendCard(id, in("text", "Revise"), From{}); err != nil {
				t.Fatal(err)
			}
			r.svc.Stop()
			n.onStart = nil
			// Restart with only the persisted intent and the old native
			// result. Neither auto-run nor a stale read can clear the error.
			if err := os.WriteFile(file, snapshot, 0o600); err != nil {
				t.Fatal(err)
			}
			reopen := newRig(t, Options{File: file, Executors: n})
			reopen.svc.Sweep()
			c = reopen.card(id)
			ex := objField(t, c, "execution")
			eq(t, str(c, "column"), "todo")
			eq(t, str(c, "lastReply"), e.Result)
			eq(t, str(ex, "status"), "failed")
			eq(t, ex.Val("launchFailed"), any(true))
			eq(t, str(ex, "pendingNote"), "Revise")
			eq(t, str(ex, key), e.ref())
			eq(t, str(ex, "threadId"), e.ThreadID)
			eq(t, str(ex, "runId"), e.RunID)
			eq(t, str(ex, "runThreadId"), e.RunThreadID)
			eq(t, str(ex, "goalId"), e.GoalID)
			eq(t, str(ex, "paneId"), e.PaneID)
			_, err := reopen.svc.AddCard(t.Context(), b, in("link", link), From{})
			wantErr(t, err, "already")
			eq(t, len(n.starts), 1)
			if e.Kind == "squad" {
				return // debriefed operations cannot restart in place
			}
			// If the handoff did take effect, the original Bot/Room id
			// resumes ownership. A retry must not dispatch another job.
			e.Status, e.Result = "running", ""
			n.put(e)
			reopen.svc.Sweep()
			c = reopen.card(id)
			eq(t, str(c, "column"), "doing")
			eq(t, c.Has("error"), false)
			eq(t, objField(t, c, "execution").Has("pendingNote"), false)
			_, err = reopen.svc.RunCard(id, in(), From{})
			wantErr(t, err, "already")
			eq(t, len(n.starts), 1)
		})
	}
}
