package app

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A reply notifies only once its thread has gone quiet: a run that
// starts within the grace (a background task's wake, a queued message)
// drops the earlier one, and only the last run's end notifies (T3Code's
// inbox, ThreadNotificationCoordinator).
func TestReplyNotifiesOnceWorkSettles(t *testing.T) {
	defer func(o *App, g time.Duration, f func(*App, string, string, string)) {
		qwNt.owner, qwNtSettleGrace, qwNtFireReply = o, g, f
	}(qwNt.owner, qwNtSettleGrace, qwNtFireReply)
	var mu sync.Mutex
	var fired []string
	qwNtFireReply = func(_ *App, _, msg, _ string) {
		mu.Lock()
		fired = append(fired, msg)
		mu.Unlock()
	}
	qwNtSettleGrace = 80 * time.Millisecond
	var amu sync.Mutex
	a := &App{threads: []api.Thread{{ID: "w"}}, generating: map[string]bool{}}
	a.post = func(fn func()) { amu.Lock(); fn(); amu.Unlock() }
	qwNt.owner = nil
	send := func(typ string, d map[string]any) {
		b, _ := json.Marshal(d)
		amu.Lock()
		a.qwNtOnEvent(api.Event{Type: typ, Data: b})
		amu.Unlock()
	}
	send("generation_completed", map[string]any{"threadId": "w", "assistantMessageId": "step1"})
	send("thread_generating", map[string]any{"id": "w", "isGenerating": true})
	send("generation_completed", map[string]any{"threadId": "w", "assistantMessageId": "step2"})
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	got := append([]string(nil), fired...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "step2" {
		t.Fatalf("notified %v, want only the last step", got)
	}
}

// A background run's end and its report in the main conversation told the
// same result twice, once from a thread nobody opened (X: @T_t__biu,
// postmortem 823): only the report notifies.
func TestBackgroundRunNotifiesOnceFromItsReport(t *testing.T) {
	defer func(o *App, g time.Duration, f func(*App, string, string, string)) {
		qwNt.owner, qwNtSettleGrace, qwNtFireReply = o, g, f
	}(qwNt.owner, qwNtSettleGrace, qwNtFireReply)
	var mu sync.Mutex
	var fired []string
	qwNtFireReply = func(_ *App, thread, msg, _ string) {
		mu.Lock()
		fired = append(fired, thread+"/"+msg)
		mu.Unlock()
	}
	qwNtSettleGrace = 40 * time.Millisecond
	var amu sync.Mutex
	a := &App{threads: []api.Thread{{ID: "main"}}, generating: map[string]bool{}}
	a.post = func(fn func()) { amu.Lock(); fn(); amu.Unlock() }
	send := func(typ string, d map[string]any) {
		b, _ := json.Marshal(d)
		amu.Lock()
		a.qwNtOnEvent(api.Event{Type: typ, Data: b})
		amu.Unlock()
	}
	report := func(id, role string, personal map[string]any) {
		meta := map[string]any{}
		if personal != nil {
			meta["personal"] = personal
		}
		send("message_added", map[string]any{"id": id, "threadId": "main", "metadata": meta, "message": map[string]any{
			"id": id, "role": role, "parts": []any{map[string]any{"type": "text", "text": "Done."}}}})
	}
	for _, c := range []struct {
		name string
		do   func()
		want string
	}{
		{"the run's own end", func() {
			send("generation_completed", map[string]any{"threadId": "run", "assistantMessageId": "r1", "source": "dispatch", "reportedInMain": true})
		}, ""},
		{"its report", func() {
			send("generation_completed", map[string]any{"threadId": "run", "assistantMessageId": "r1", "source": "dispatch", "reportedInMain": true})
			report("n1", "assistant", map[string]any{"type": "message", "runId": "x", "status": "done"})
		}, "main/n1"},
		{"the user goes on in the run's thread", func() {
			send("generation_completed", map[string]any{"threadId": "run", "assistantMessageId": "r2"})
		}, "run/r2"},
		{"progress", func() {
			report("n2", "assistant", map[string]any{"type": "message", "runId": "x", "status": "progress"})
		}, ""},
		{"an approval, told by its own notification", func() {
			report("n3", "assistant", map[string]any{"type": "approval", "runId": "x"})
		}, ""},
		{"an ordinary reply row", func() { report("n4", "assistant", nil) }, ""},
		{"the main conversation takes it up", func() {
			report("n5", "assistant", map[string]any{"type": "message", "runId": "x", "status": "done"})
			send("thread_generating", map[string]any{"id": "main", "isGenerating": true})
		}, ""},
	} {
		qwNt.owner = nil
		mu.Lock()
		fired = nil
		mu.Unlock()
		c.do()
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		got := strings.Join(fired, " ")
		mu.Unlock()
		if got != c.want {
			t.Errorf("%s: notified %q, want %q", c.name, got, c.want)
		}
	}
}
