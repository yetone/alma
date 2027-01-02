package herdr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestCodexTurnAndQueuedScreen(t *testing.T) {
	mk := func(typ string, payload map[string]any) string {
		b, err := json.Marshal(map[string]any{"type": typ, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Blocking request_user_input pending -> Asks: true.
	syncPending := []string{
		mk("event_msg", map[string]any{"type": "task_started"}),
		mk("response_item", map[string]any{"type": "function_call", "name": "request_user_input", "call_id": "c1", "arguments": `{"questions":[{"id":"q","question":"Pick?"}]}`}),
	}
	if got := CodexTurn(syncPending); got == nil || got.State != "working" || !got.ToolPending || !got.Asks {
		t.Fatalf("syncPending = %+v, want working+toolPending+asks", got)
	}

	// Non-blocking request_user_input_async (2 questions), accepted -> AsyncAsks: true even after task_complete.
	asyncArgs := `{"questions":[{"title":"Q1?","options":["A","B"]},{"title":"Q2?"}]}`
	asyncCall := mk("response_item", map[string]any{"type": "function_call", "name": "request_user_input_async", "call_id": "c_async", "arguments": asyncArgs})
	asyncAck := mk("response_item", map[string]any{"type": "function_call_output", "call_id": "c_async", "output": `{"accepted":true}`})
	asyncWorking := []string{
		mk("event_msg", map[string]any{"type": "task_started"}),
		asyncCall,
		asyncAck,
		mk("response_item", map[string]any{"type": "function_call", "name": "sleep", "call_id": "c_sleep", "arguments": `{"duration_ms":5000}`}),
	}
	if got := CodexTurn(asyncWorking); got == nil || got.State != "working" || !got.AsyncAsks {
		t.Fatalf("asyncWorking = %+v, want working+asyncAsks", got)
	}

	// Partial answer (Q1 only) + task_complete -> Q2 still unanswered, AsyncAsks stays true.
	replyQ1 := mk("response_item", map[string]any{
		"type": "message", "role": "user",
		"content": []map[string]any{{"type": "input_text", "text": `<send_user_message_question_reply>[{"questionItemId":"[\"request_user_input_async\",\"c_async\",0]","question":"Q1?","answer":"A"}]</send_user_message_question_reply>`}},
	})
	asyncPartial := []string{
		mk("event_msg", map[string]any{"type": "task_started"}),
		asyncCall,
		asyncAck,
		replyQ1,
		mk("event_msg", map[string]any{"type": "task_complete"}),
	}
	if got := CodexTurn(asyncPartial); got == nil || got.State != "done" || !got.AsyncAsks {
		t.Fatalf("asyncPartial = %+v, want done+asyncAsks", got)
	}

	// Both Q1 and Q2 answered -> AsyncAsks clears.
	replyQ2 := mk("response_item", map[string]any{
		"type": "message", "role": "user",
		"content": []map[string]any{{"type": "input_text", "text": `<send_user_message_question_reply>[{"questionItemId":"[\"request_user_input_async\",\"c_async\",1]","question":"Q2?","answer":"hello"}]</send_user_message_question_reply>`}},
	})
	asyncDone := append(append([]string{}, asyncPartial[:4]...), replyQ2, mk("event_msg", map[string]any{"type": "task_complete"}))
	if got := CodexTurn(asyncDone); got == nil || got.State != "done" || got.AsyncAsks {
		t.Fatalf("asyncDone = %+v, want done without asyncAsks", got)
	}

	// New turn after unanswered async question -> AsyncAsks does not leak.
	nextTurn := append(append([]string{}, asyncPartial...),
		mk("event_msg", map[string]any{"type": "task_started"}),
		mk("response_item", map[string]any{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "move on"}}}),
		mk("event_msg", map[string]any{"type": "task_complete"}),
	)
	if got := CodexTurn(nextTurn); got == nil || got.State != "done" || got.AsyncAsks {
		t.Fatalf("nextTurn = %+v, want done without asyncAsks", got)
	}

	// Screen detection for Codex queued question indicator.
	screen := "• Queued follow-up inputs\n  ? 2 questions\n    ⇧← to answer\n\n› \n"
	if !WaitsOnPerson(screen) {
		t.Fatal("WaitsOnPerson should return true for Codex queued question indicator")
	}
	if !DialogShows(screen) || InputBoxShows(screen) {
		t.Fatalf("DialogShows=%v InputBoxShows=%v, want true/false", DialogShows(screen), InputBoxShows(screen))
	}
	if p := parsePrompt(screen); p == nil || p.question == nil || *p.question != "2 questions waiting" {
		t.Fatalf("parsePrompt = %+v", p)
	}

	// CoreStatus.InferStatus marks a Codex pane blocked (kind=ask) while the
	// queued indicator is on screen, and clears once dismissed from screen.
	dir := t.TempDir()
	sid := "0199aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee"
	day := filepath.Join(dir, ".codex", "sessions", "2026", "12", "26")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(day, "rollout-2026-12-26T17-11-03-"+sid+".jsonl")
	if err := os.WriteFile(rollout, []byte(strings.Join(asyncPartial, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := 1_700_000_000_000.0
	var cs *CoreStatus
	var curScreen string
	var readAddrs []string
	sessions := NewCoreSessions(CoreSessionsDeps{Home: dir})
	claude := NewCoreClaude(CoreClaudeDeps{Home: dir})
	cs = NewCoreStatus(CoreStatusDeps{
		Home:       dir,
		Claude:     claude,
		Sessions:   sessions,
		CodexHomes: func() []string { return []string{filepath.Join(dir, ".codex")} },
		Now:        func() float64 { return now },
		ReadScreen: func(addr string) { readAddrs = append(readAddrs, addr) },
	})
	flushScreens := func() {
		for _, a := range readAddrs {
			cs.ScreenRead(a, curScreen)
		}
		readAddrs = nil
	}
	mkTerm := func() *jsonx.Object {
		labels := jsonx.NewObject()
		labels.Set("alma.session", "codex:id:"+sid)
		labels.Set("alma.session.by", "codex-3")
		st := jsonx.NewObject()
		st.Set("app", "codex")
		st.Set("state", "done")
		term := jsonx.NewObject()
		term.Set("address", "p1")
		term.Set("state", "live")
		term.Set("labels", labels)
		term.Set("status", st)
		return term
	}

	curScreen = screen
	t1 := mkTerm()
	cs.InferStatus([]*jsonx.Object{t1})
	if len(readAddrs) != 1 || readAddrs[0] != "p1" {
		t.Fatalf("expected async ReadScreen for p1, got %v", readAddrs)
	}
	flushScreens()
	t1 = mkTerm()
	cs.InferStatus([]*jsonx.Object{t1})
	st1 := objOf(t1.Val("status"))
	if st1 == nil || st1.Val("state") != "blocked" || st1.Val("kind") != "ask" {
		t.Fatalf("with queued screen: status = %v, want blocked/ask", st1)
	}

	// Dismissed with Esc: screen no longer shows indicator -> blocked clears.
	now += 3_000
	curScreen = "› \n  ? for shortcuts\n"
	t2 := mkTerm()
	cs.InferStatus([]*jsonx.Object{t2})
	flushScreens()
	t2 = mkTerm()
	cs.InferStatus([]*jsonx.Object{t2})
	st2 := objOf(t2.Val("status"))
	if st2 == nil || st2.Val("state") != "done" {
		t.Fatalf("after dismiss: status = %v, want done", st2)
	}
}
