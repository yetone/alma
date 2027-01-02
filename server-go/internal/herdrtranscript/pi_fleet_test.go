package herdrtranscript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Synthetic Pi v3 sessions and nicobailon/pi-subagents v0.91.0 records.
type fleetRow = map[string]any

func fleetWrite(t *testing.T, path string, rows ...fleetRow) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, row := range rows {
		if err := json.NewEncoder(f).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
}

func fleetSession(t *testing.T) (*Transcript, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PI_SUBAGENTS_TEMP_ROOT", dir)
	tr := &Transcript{Format: Pi, Path: filepath.Join(dir, "stamp_parent.jsonl")}
	fleetWrite(t, tr.Path, fleetRow{"type": "session", "version": 3, "id": "parent"})
	return tr, filepath.Join(dir, "async-subagent-runs")
}

func fleetChild(t *testing.T, file, parent, task string) {
	t.Helper()
	fleetWrite(t, file, fleetRow{"type": "session", "id": "child", "parentSession": parent},
		fleetRow{"type": "message", "id": "u", "message": fleetRow{"role": "user", "content": task}},
		fleetRow{"type": "message", "id": "a", "message": fleetRow{"role": "assistant", "content": []any{fleetRow{"type": "text", "text": "found it"}}}})
}

func fleetCall(id, name string, args fleetRow) fleetRow {
	return fleetRow{"type": "message", "id": "msg-" + id, "message": fleetRow{"role": "assistant", "content": []any{fleetRow{"type": "toolCall", "id": id, "name": name, "arguments": args}}}}
}

func fleetResult(id, name string, details fleetRow) fleetRow {
	return fleetRow{"type": "message", "id": "result-" + id, "message": fleetRow{"role": "toolResult", "toolName": name, "toolCallId": id, "details": details, "content": "launch reply"}}
}

func fleetNotice(runs ...fleetRow) fleetRow {
	return fleetRow{"type": "custom_message", "customType": "subagent-notify", "display": false, "content": "done", "details": fleetRow{"runs": runs}}
}

func fleetCards(t *testing.T, tr *Transcript, want int) []*Item {
	t.Helper()
	page, err := tr.ReadBefore(-1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var cards []*Item
	for _, it := range page.Items {
		if it.Tool != nil && it.Tool.Name() == "Agent" {
			cards = append(cards, it)
		}
	}
	if len(cards) != want {
		t.Fatalf("got %d Agent cards, want %d: %+v", len(cards), want, page.JS())
	}
	return cards
}

func TestPiFleetParallel(t *testing.T) {
	tr, _ := fleetSession(t)
	dir := strings.TrimSuffix(tr.Path, ".jsonl")
	first := filepath.Join(dir, "fg", "run-0", "session.jsonl")
	other := filepath.Join(dir, "fg", "run-1", "session.jsonl")
	fleetChild(t, first, tr.Path, "one")
	fleetChild(t, other, tr.Path+".other", "two")
	fleetWrite(t, tr.Path, fleetCall("p", "subagent", fleetRow{"async": false, "tasks": []any{
		fleetRow{"agent": "scout", "task": "one"}, fleetRow{"agent": "scout", "task": "two"},
	}}))
	tools := map[string]*Item{}
	start, offset, err := tr.ReadFrom(0, tools)
	if err != nil || len(start) != 2 || start[0].Tool.Name() != "Agent" || start[0].Tool.Done() || start[0].Tool.ID() == start[1].Tool.ID() {
		t.Fatalf("running parallel cards: %v %v", start, err)
	}
	fleetWrite(t, tr.Path, fleetResult("p", "subagent", fleetRow{"mode": "parallel", "runId": "fg", "results": []any{
		fleetRow{"index": 1, "agent": "scout", "task": "two", "exitCode": 1, "error": "failed", "sessionFile": other},
		fleetRow{"index": 0, "agent": "scout", "task": "one", "exitCode": 0, "finalOutput": "ok", "sessionFile": first},
	}}))
	end, _, err := tr.ReadFrom(offset, tools)
	if err != nil || len(end) != 2 || end[0].ID != start[0].ID || end[1].ID != start[1].ID || start[0].Tool.Done() {
		t.Fatalf("parallel update: %v %v", end, err)
	}
	cards := fleetCards(t, tr, 2)
	if !cards[0].Tool.Done() || cards[0].Tool.IsError() || cards[0].Tool.Result() != "ok" || !cards[1].Tool.IsError() || cards[1].Tool.Summary() != "two" {
		t.Fatal("result index, status or task mixed up")
	}
	if sub, err := FindPiSubagent(tr.Path, cards[0].Tool.ID()); err != nil || sub == nil || !sub.Finished || sub.File != first {
		t.Fatalf("first child: %+v %v", sub, err)
	}
	if sub, err := FindPiSubagent(tr.Path, cards[1].Tool.ID()); err != nil || sub != nil {
		t.Fatalf("wrong parent: %+v %v", sub, err)
	}
}

func TestPiFleetBackground(t *testing.T) {
	tr, _ := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "bg", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "check")
	fleetWrite(t, tr.Path, fleetCall("launch", "subagent", fleetRow{"agent": "reviewer", "task": "check"}),
		fleetResult("launch", "subagent", fleetRow{"mode": "single", "results": []any{}, "asyncId": "bg"}))
	tools := map[string]*Item{}
	start, offset, err := tr.ReadFrom(0, tools)
	if err != nil || len(start) != 1 || start[0].Tool.Name() != "Agent" || start[0].Tool.Done() || !start[0].Tool.Background() {
		t.Fatalf("launch reply ended background child: %v %v", start, err)
	}
	id := start[0].Tool.ID()
	if sub, err := FindPiSubagent(tr.Path, id); err != nil || sub == nil || sub.Finished || sub.File != file {
		t.Fatalf("running child: %+v %v", sub, err)
	}
	notice := fleetNotice(fleetRow{"runId": "bg", "status": "completed", "agent": "reviewer", "sessionLabel": "Session file", "sessionValue": file})
	fleetWrite(t, tr.Path, notice, notice)
	end, _, err := tr.ReadFrom(offset, tools)
	if err != nil || len(end) != 1 || end[0].ID != start[0].ID || !end[0].Tool.Done() || start[0].Tool.Done() {
		t.Fatalf("hidden notification must update one card: %v %v", end, err)
	}
	cards := fleetCards(t, tr, 1)
	if !cards[0].Tool.Done() || cards[0].Tool.IsError() || get(cards[0].Tool.Input(), "subagent_type") != "reviewer" {
		t.Fatal("wrong final card")
	}
	sub, err := FindPiSubagent(tr.Path, id)
	if err != nil || sub == nil || !sub.Finished || sub.File != file {
		t.Fatalf("finished child: %+v %v", sub, err)
	}
	page, err := (&Transcript{Format: Pi, Path: sub.File}).ReadBefore(-1, 10)
	if err != nil || len(page.Items) != 2 || page.Items[1].Text != "found it" {
		t.Fatalf("cannot read child steps: %+v %v", page, err)
	}
}

func TestPiFleetWorkflowLocalIndexes(t *testing.T) {
	tr, _ := fleetSession(t)
	args := fleetRow{"async": false, "tasks": []any{
		fleetRow{"agent": "reviewer", "task": "check UI"}, fleetRow{"agent": "reviewer", "task": "check API"},
	}}
	ui := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "ui", "run-0", "session.jsonl")
	api := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "api", "run-0", "session.jsonl")
	fleetChild(t, ui, tr.Path, "check UI")
	fleetChild(t, api, tr.Path, "check API")
	// structured-workflow-scripts.ts assigns task-N, workflowDetailsResults
	// flattens independent single runs without renumbering their index: 0.
	fleetWrite(t, tr.Path, fleetCall("w", "subagent", args), fleetResult("w", "subagent", fleetRow{
		"mode": "workflow", "runId": "workflow", "results": []any{
			fleetRow{"index": 0, "workflowKey": "task-2", "runId": "api", "agent": "reviewer", "task": "check API", "exitCode": 1, "error": "broken", "sessionFile": api},
			fleetRow{"index": 0, "workflowKey": "task-1", "runId": "ui", "agent": "reviewer", "task": "check UI", "exitCode": 0, "finalOutput": "works", "sessionFile": ui},
		},
	}))
	cards := fleetCards(t, tr, 2)
	if cards[0].Tool.Summary() != "check UI" || cards[0].Tool.Result() != "works" || cards[1].Tool.Summary() != "check API" || !cards[1].Tool.IsError() {
		t.Fatalf("local child indices collided: %v", ItemsJS(cards))
	}
	for i, file := range []string{ui, api} {
		if sub, err := FindPiSubagent(tr.Path, cards[i].Tool.ID()); err != nil || sub == nil || sub.File != file {
			t.Fatalf("child %d: %+v %v", i, sub, err)
		}
	}
}

func TestPiFleetGroupedNotify(t *testing.T) {
	tr, root := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "r1", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "one")
	fleetWrite(t, filepath.Join(root, "group", "status.json"), fleetRow{
		"sessionId": "parent", "runId": "group", "state": "running", "steps": []any{
			fleetRow{"runId": "r1", "status": "running", "sessionFile": file},
			fleetRow{"runId": "r2", "status": "running"},
		},
	})
	fleetWrite(t, tr.Path, fleetCall("group-call", "subagent", fleetRow{"tasks": []any{
		fleetRow{"agent": "scout", "task": "one"}, fleetRow{"agent": "scout", "task": "two"},
	}}), fleetResult("group-call", "subagent", fleetRow{"mode": "workflow", "asyncId": "group", "results": []any{}}))
	before, err := tr.ReadBefore(-1, 40)
	if err != nil || len(before.Items) != 2 {
		t.Fatalf("before reconnect: %+v %v", before, err)
	}
	tools := map[string]*Item{}
	for _, it := range before.Items {
		tools[it.Tool.ID()] = it
	}
	// The completion can be grouped, reordered, replayed and followed by a
	// separate notification for a child already accounted for.
	notice := fleetNotice(fleetRow{"runId": "group", "status": "failed", "childRuns": []any{
		fleetRow{"runId": "r2", "status": "failed"}, fleetRow{"runId": "r1", "status": "completed"},
	}}, fleetRow{"runId": "r1", "status": "completed"})
	fleetWrite(t, tr.Path, notice, notice)
	updates, _, err := tr.ReadFrom(before.End, tools)
	if err != nil || len(updates) != 2 {
		t.Fatalf("duplicate or missing rows: %v %v", updates, err)
	}
	cards := fleetCards(t, tr, 2)
	if !cards[0].Tool.Done() || cards[0].Tool.IsError() || !cards[1].Tool.IsError() {
		t.Fatal("group outcome overwrote the child outcomes")
	}
	if sub, err := FindPiSubagent(tr.Path, cards[0].Tool.ID()); err != nil || sub == nil || !sub.Finished || sub.File != file {
		t.Fatalf("grouped child: %+v %v", sub, err)
	}
}

func TestPiFleetDetachedForeground(t *testing.T) {
	tr, _ := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "fg", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "check")
	fleetWrite(t, tr.Path, fleetCall("f", "subagent", fleetRow{"agent": "scout", "task": "check", "async": false}),
		fleetResult("f", "subagent", fleetRow{"mode": "single", "runId": "fg", "results": []any{
			fleetRow{"agent": "scout", "task": "check", "index": 0, "detached": true, "exitCode": -2, "sessionFile": file},
		}}))
	before := fleetCards(t, tr, 1)[0]
	if before.Tool.Done() || before.Tool.IsError() || !before.Tool.Background() {
		t.Fatal("detach receipt is not a failure")
	}
	fleetWrite(t, tr.Path, fleetNotice(fleetRow{"runId": "fg", "source": "foreground", "status": "completed", "agent": "scout"}))
	after := fleetCards(t, tr, 1)[0]
	if !after.Tool.Done() || after.Tool.IsError() || after.ID != before.ID {
		t.Fatal("detached run did not finish on its own notice")
	}
}

func TestPiFleetNoticeBeforeReceipt(t *testing.T) {
	tr, _ := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "fast", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "look")
	fleetWrite(t, tr.Path, fleetCall("fast-call", "subagent", fleetRow{"agent": "scout", "task": "look"}),
		fleetNotice(fleetRow{"runId": "fast", "agent": "scout", "status": "completed"}))
	tools := map[string]*Item{}
	start, off, err := tr.ReadFrom(0, tools)
	if err != nil || len(start) != 1 {
		t.Fatalf("early notification created a duplicate: %v %v", start, err)
	}
	fleetWrite(t, tr.Path, fleetResult("fast-call", "subagent", fleetRow{"mode": "single", "asyncId": "fast", "results": []any{}}))
	end, _, err := tr.ReadFrom(off, tools)
	if err != nil || len(end) != 1 || end[0].ID != start[0].ID || !end[0].Tool.Done() || end[0].Tool.IsError() {
		t.Fatalf("late receipt: %v %v", end, err)
	}
	card := fleetCards(t, tr, 1)[0]
	if sub, err := FindPiSubagent(tr.Path, card.Tool.ID()); err != nil || !card.Tool.Done() || sub == nil || !sub.Finished || sub.File != file {
		t.Fatalf("late receipt lookup: %+v %v", sub, err)
	}
}

func TestPiFleetCodemodeExpiredIndex(t *testing.T) {
	tr, _ := fleetSession(t)
	fleetWrite(t, tr.Path, fleetCall("cm", "codemode", fleetRow{}), fleetResult("cm", "codemode", fleetRow{"calls": []any{
		fleetRow{"id": "cm/1", "name": "subagent", "status": "ok", "args": `{"agent":"reviewer","task":"review"}`},
	}}), fleetNotice(fleetRow{"runId": "finished", "status": "completed", "agent": "reviewer"}))
	if card := fleetCards(t, tr, 1)[0]; !card.Tool.Done() || card.Tool.IsError() {
		t.Fatal("expired index left a phantom running card")
	}
}

func TestPiFleetChildRunsAfterCleanup(t *testing.T) {
	tr, _ := fleetSession(t)
	root := strings.TrimSuffix(tr.Path, ".jsonl")
	files := []string{filepath.Join(root, "ui", "run-0", "session.jsonl"), filepath.Join(root, "api", "run-0", "session.jsonl")}
	fleetChild(t, files[0], tr.Path, "UI")
	fleetChild(t, files[1], tr.Path, "API")
	fleetWrite(t, tr.Path, fleetCall("p", "subagent", fleetRow{"tasks": []any{
		fleetRow{"agent": "reviewer", "task": "UI"}, fleetRow{"agent": "reviewer", "task": "API"},
	}}), fleetResult("p", "subagent", fleetRow{"asyncId": "wf", "results": []any{}}),
		fleetNotice(fleetRow{"runId": "wf", "agent": "workflow", "status": "completed", "childRuns": []any{
			fleetRow{"workflowKey": "task-2", "runId": "api", "agent": "reviewer", "status": "completed"},
			fleetRow{"workflowKey": "task-1", "runId": "ui", "agent": "reviewer", "status": "completed"},
		}}))
	cards := fleetCards(t, tr, 2)
	for i, card := range cards {
		if sub, err := FindPiSubagent(tr.Path, card.Tool.ID()); err != nil || sub == nil || sub.File != files[i] || !sub.Finished {
			t.Errorf("child %d after status cleanup: %+v %v", i, sub, err)
		}
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	fleetChild(t, files[0], tr.Path+".foreign", "UI")
	if sub, err := FindPiSubagent(tr.Path, cards[0].Tool.ID()); err != nil || sub != nil {
		t.Fatalf("replaced child belongs to a different parent: %+v %v", sub, err)
	}
}

func TestPiFleetDispatchComplete(t *testing.T) {
	tr, root := fleetSession(t)
	steps := []any{
		fleetRow{"runId": "r1", "workflowKey": "task-1", "status": "running", "agent": "worker"},
		fleetRow{"runId": "r2", "workflowKey": "task-2", "status": "completed", "agent": "worker"},
	}
	fleetWrite(t, filepath.Join(root, "wf", "status.json"), fleetRow{"runId": "wf", "sessionId": tr.Path, "state": "complete", "steps": steps})
	fleetWrite(t, tr.Path, fleetCall("c", "subagent", fleetRow{"tasks": []any{
		fleetRow{"agent": "worker", "task": "one"}, fleetRow{"agent": "worker", "task": "two"},
	}}), fleetResult("c", "subagent", fleetRow{"mode": "workflow", "asyncId": "wf", "results": []any{}}),
		fleetNotice(fleetRow{"runId": "wf", "agent": "workflow", "status": "completed", "taskInfo": " (dispatch complete; 1 child running or uncollected)", "childRuns": steps}))
	cards := fleetCards(t, tr, 2)
	if cards[0].Tool.Done() || !cards[1].Tool.Done() {
		t.Fatal("dispatch completed before its first child")
	}
	if updates, err := RefreshPiSubagents(tr.Path, cards[:1]); err != nil || len(updates) != 0 || cards[0].Tool.Done() {
		t.Fatalf("a refresh closed the running child: %+v %v", updates, err)
	}
	// The aggregate status can be available without the per-child steps.
	if err := os.WriteFile(filepath.Join(root, "wf", "status.json"), []byte(`{"runId":"wf","sessionId":"parent","state":"complete"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cards = fleetCards(t, tr, 2)
	if updates, err := RefreshPiSubagents(tr.Path, cards[:1]); err != nil || len(updates) != 0 || cards[0].Tool.Done() {
		t.Fatalf("aggregate state overrode the notification: %+v %v", updates, err)
	}
	fleetWrite(t, tr.Path, fleetNotice(fleetRow{"runId": "r1", "agent": "worker", "status": "failed"}))
	if done := fleetCards(t, tr, 2); !done[0].Tool.Done() || !done[0].Tool.IsError() || done[1].Tool.IsError() {
		t.Fatal("the later child notification did not settle just its own card")
	}
}

func TestPiFleetRepeatedLaunch(t *testing.T) {
	tr, _ := fleetSession(t)
	call := fleetCall("call", "subagent", fleetRow{"agent": "worker", "task": "look"})
	fleetWrite(t, tr.Path, call, fleetResult("call", "subagent", fleetRow{"asyncId": "run"}), call,
		fleetNotice(fleetRow{"runId": "run", "agent": "worker", "status": "completed"}))
	if card := fleetCards(t, tr, 1)[0]; !card.Tool.Done() || card.Tool.ID() != "call" || !card.Tool.Background() {
		t.Fatal("duplicate launch discarded the acknowledged run")
	}
}

func TestPiFleetEvictedAndUnterminatedRows(t *testing.T) {
	tr, _ := fleetSession(t)
	child := filepath.Join(filepath.Dir(tr.Path), "legacy.jsonl")
	fleetChild(t, child, tr.Path, "review")
	fleetWrite(t, tr.Path, fleetCall("old", "Agent", fleetRow{"description": "review"}),
		fleetResult("old", "Agent", fleetRow{"agentId": "legacy", "status": "background"}),
		fleetRow{"type": "custom", "customType": "subagents:record", "data": fleetRow{"id": "legacy", "status": "completed", "sessionFile": child}},
		fleetCall("past", "subagent", fleetRow{"agent": "worker", "task": "review"}),
		fleetResult("past", "subagent", fleetRow{"runId": "past-run", "results": []any{fleetRow{"index": 0, "sessionFile": child, "exitCode": 0}}}))
	rows := make([]fleetRow, piRowLimit+5)
	for i := range rows {
		rows[i] = fleetCall("other"+strconv.Itoa(i), "subagent", fleetRow{"agent": "reviewer", "task": "other"})
	}
	fleetWrite(t, tr.Path, rows...)
	for _, call := range []string{"old", "past"} {
		if sub, err := FindPiSubagent(tr.Path, call); err != nil || sub == nil || sub.File != child || !sub.Finished {
			t.Errorf("evicted %s: %+v %v", call, sub, err)
		}
	}
	tr, _ = fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "fg", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "review")
	fleetWrite(t, tr.Path, fleetCall("last", "subagent", fleetRow{"agent": "worker", "task": "review"}))
	b, _ := json.Marshal(fleetResult("last", "subagent", fleetRow{"runId": "fg", "results": []any{fleetRow{"index": 0, "exitCode": 0, "sessionFile": file}}}))
	f, err := os.OpenFile(tr.Path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(b[:len(b)-1]); err != nil {
		t.Fatal(err)
	}
	if sub, err := FindPiSubagent(tr.Path, "last"); err != nil || sub != nil {
		t.Fatalf("incomplete result: %+v %v", sub, err)
	}
	if _, err := f.Write(b[len(b)-1:]); err != nil {
		t.Fatal(err)
	}
	if sub, err := FindPiSubagent(tr.Path, "last"); err != nil || sub == nil || sub.File != file || !sub.Finished {
		t.Fatalf("valid result without newline: %+v %v", sub, err)
	}
}

func TestPiFleetLongParentLookup(t *testing.T) {
	tr, _ := fleetSession(t)
	var tasks []any
	for i := range 8 {
		tasks = append(tasks, fleetRow{"agent": "worker", "task": strconv.Itoa(i)})
		fleetChild(t, filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "run", "run-"+strconv.Itoa(i), "session.jsonl"), tr.Path, strconv.Itoa(i))
	}
	fleetWrite(t, tr.Path, fleetCall("call", "subagent", fleetRow{"tasks": tasks}), fleetResult("call", "subagent", fleetRow{"asyncId": "run"}))
	padding := fleetRow{"type": "message", "message": fleetRow{"role": "user", "content": strings.Repeat("x", 8192)}}
	rows := make([]fleetRow, 1024)
	for i := range rows {
		rows[i] = padding
	}
	fleetWrite(t, tr.Path, rows...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := range 8 {
		sub, err := FindPiSubagent(tr.Path, piChildID("call", i))
		if err != nil || sub == nil || sub.Finished {
			t.Fatalf("missing child %d: %+v %v", i, sub, err)
		}
	}
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("eight lookups, 8 MiB parent: %.2f MiB allocated", float64(allocated)/(1<<20))
	if allocated > 32<<20 {
		t.Errorf("eight lookups allocated %d bytes", allocated)
	}
	fleetWrite(t, tr.Path, fleetNotice(fleetRow{"runId": "run", "agent": "worker", "status": "completed"}))
	if sub, err := FindPiSubagent(tr.Path, "call"); err != nil || sub == nil || !sub.Finished {
		t.Fatalf("append did not invalidate lookup: %+v %v", sub, err)
	}
	if err := os.WriteFile(tr.Path, []byte(`{"type":"session","id":"new"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sub, err := FindPiSubagent(tr.Path, "call"); err != nil || sub != nil {
		t.Fatalf("truncated parent returned old child: %+v %v", sub, err)
	}
}

func TestPiFleetNotificationOnly(t *testing.T) {
	tr, _ := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "detached", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "done")
	notice := fleetNotice(fleetRow{"runId": "detached", "agent": "worker", "status": "completed", "sessionLabel": "Session file", "sessionValue": file})
	fleetWrite(t, tr.Path, notice, notice, fleetCall("status", "subagent", fleetRow{"action": "status"}),
		fleetResult("status", "subagent", fleetRow{"mode": "management", "results": []any{}, "asyncId": "detached"}),
		fleetCall("code", "codemode", fleetRow{"code": "tools.subagent({})"}),
		fleetResult("code", "codemode", fleetRow{"calls": []any{fleetRow{"name": "read", "id": "code/1"}}}))
	card := fleetCards(t, tr, 1)[0]
	if sub, err := FindPiSubagent(tr.Path, card.Tool.ID()); err != nil || sub == nil || !sub.Finished || sub.File != file || sub.AgentType != "worker" {
		t.Fatalf("notification-only lookup: %+v %v", sub, err)
	}
}

func TestPiFleetCodemode(t *testing.T) {
	tr, root := fleetSession(t)
	file := filepath.Join(strings.TrimSuffix(tr.Path, ".jsonl"), "run", "run-0", "session.jsonl")
	fleetChild(t, file, tr.Path, "look")
	for _, id := range []string{"foreign", "run"} {
		parent := tr.Path
		if id == "foreign" {
			parent += ".other"
		}
		fleetWrite(t, filepath.Join(root, ".active-runs", "tool-calls", "cm%2F1", id))
		fleetWrite(t, filepath.Join(root, id, "status.json"), fleetRow{"sessionId": parent, "runId": id, "toolCallId": "cm/1", "state": "running", "steps": []any{fleetRow{"agent": id, "description": "look", "status": "running", "sessionFile": file}}})
	}
	fleetWrite(t, tr.Path, fleetCall("cm", "codemode", fleetRow{"code": "ignored"}), fleetResult("cm", "codemode", fleetRow{"calls": []any{
		fleetRow{"id": "cm/1", "name": "subagent", "args": `{"task":"look…`, "status": "ok"},
		fleetRow{"id": "cm/2", "name": "read", "args": `{}`, "status": "ok"},
	}}))
	cards := fleetCards(t, tr, 1)
	if cards[0].Tool.Done() || get(cards[0].Tool.Input(), "subagent_type") != "run" {
		t.Fatal("Codemode launch or session ownership incorrect")
	}
	if page, err := tr.ReadBefore(-1, 10); err != nil || len(page.Items) != 2 || !page.Items[0].Tool.Done() {
		t.Fatalf("lost outer Codemode: %+v %v", page, err)
	}
	fleetWrite(t, tr.Path, fleetNotice(fleetRow{"runId": "run", "agent": "run", "status": "failed"}))
	closed := fleetCards(t, tr, 1)[0]
	if closed.ID != cards[0].ID || !closed.Tool.Done() || !closed.Tool.IsError() {
		t.Fatal("nested call did not settle on its own notification")
	}
	if sub, err := FindPiSubagent(tr.Path, closed.Tool.ID()); err != nil || sub == nil || !sub.Finished || sub.File != file {
		t.Fatalf("Codemode lookup: %+v %v", sub, err)
	}
}
