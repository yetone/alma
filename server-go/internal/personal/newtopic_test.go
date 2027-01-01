package personal

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// topicTestHost is a host that can start the main conversation over.
type topicTestHost struct {
	textHost
	mu      sync.Mutex
	started []string
	sent    []string
	answer  string
	err     error
	tasks   int
}

func (h *topicTestHost) LastUserMessage(_ context.Context, threadID string) string {
	return "ask-" + threadID
}

func (h *topicTestHost) StartTopic(_ context.Context, threadID, from string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.started = append(h.started, threadID+"|"+from)
	return h.answer, h.err
}

func (h *topicTestHost) Broadcast(typ string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, typ+" "+string(jsonx.Marshal(data)))
}

func (h *topicTestHost) BackgroundTasks(string) int { return h.tasks }

func (h *topicTestHost) calls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.started...)
}

func topicAgent(t *testing.T, st string) (*Agent, *topicTestHost) {
	t.Helper()
	a, fake, _ := newTurnAgent(t, st)
	h := &topicTestHost{textHost: textHost{fake}, answer: "fresh"}
	a.host = h
	return a, h
}

func endTurn(a *Agent, typ, threadID string) {
	d := jsonx.NewObject()
	d.Set("threadId", threadID)
	d.Set("assistantMessageId", "reply")
	a.ThreadEvent(context.Background(), typ, d)
}

func waitTopic(t *testing.T, h *topicTestHost, n int) {
	t.Helper()
	for i := 0; i < 200 && len(h.calls()) < n; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.calls(); len(got) != n {
		t.Fatalf("started over %d times (%v), want %d", len(got), got, n)
	}
}

const topicOn = `{"settings":{"threadId":"main","newTopics":true},"runs":[{"id":"r1","status":"running","kind":"dispatch","threadId":"bg","reportThreadId":"main"}]}`

// The main conversation starts over when the model says the topic is a new
// one (X: @T_t__biu), once its answer has ended, with that exchange; clients
// are told where it went on, and the work that reports back follows.
func TestNewTopicStartsOverWhenTheAnswerEnds(t *testing.T) {
	a, h := topicAgent(t, topicOn)
	s := &Service{Agent: a}
	h.generating = 1
	if code, body := serve(t, s, "POST", "/api/personal/new-topic", `{"threadId":"main"}`); code != 200 || body != `{"ok":true}` {
		t.Fatal(code, body)
	}
	if got := h.calls(); len(got) != 0 {
		t.Fatalf("moved while the answer was being written: %v", got)
	}
	endTurn(a, "generation_completed", "other") // not its turn
	endTurn(a, "generation_completed", "main")
	waitTopic(t, h, 1)
	if got := h.calls()[0]; got != "main|ask-main" {
		t.Fatal(got)
	}
	for i := 0; i < 200; i++ {
		h.mu.Lock()
		n := len(h.sent)
		h.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.mu.Lock()
	said := strings.Join(h.sent, "\n")
	h.mu.Unlock()
	if said != `personal_topic_started {"fromThreadId":"main","threadId":"fresh"}` {
		t.Fatal(said)
	}
	a.mu.Lock()
	to := sv(a.st.runs[0], "reportThreadId")
	a.mu.Unlock()
	if to != "fresh" {
		t.Fatalf("the run reports to %q", to)
	}
	// Asked for once: the next answer ends without it.
	endTurn(a, "generation_completed", "main")
	time.Sleep(50 * time.Millisecond)
	waitTopic(t, h, 1)
}

// It stays where it is when it is off, asked from elsewhere, or when
// something in the conversation still waits or runs.
func TestNewTopicIsRefused(t *testing.T) {
	pending := `{"settings":{"threadId":"main","newTopics":true},"approvals":[{"id":"a1","status":"pending","action":"send","runId":"r1","createdAt":"2026-11-12T09:59:00.000Z"}]}`
	for _, c := range []struct {
		name, state, thread string
		busy, tasks         int
		want                string
	}{
		{"off", `{"settings":{"threadId":"main"}}`, "main", 1, 0, "is off"},
		{"another thread", topicOn, "other", 1, 0, "Only the main conversation"},
		{"no thread", topicOn, "", 1, 0, "Only the main conversation"},
		{"nothing being written", topicOn, "main", 0, 0, "No answer is being written"},
		{"an approval waits", pending, "main", 1, 0, "approval is waiting"},
		{"a task runs", topicOn, "main", 1, 2, "still running"},
	} {
		a, h := topicAgent(t, c.state)
		h.generating, h.tasks = c.busy, c.tasks
		code, body := serve(t, &Service{Agent: a}, "POST", "/api/personal/new-topic", `{"threadId":"`+c.thread+`"}`)
		if code < 400 || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
		endTurn(a, "generation_completed", "main")
		time.Sleep(20 * time.Millisecond)
		if got := h.calls(); len(got) != 0 {
			t.Errorf("%s: started over: %v", c.name, got)
		}
	}
}

// An answer that failed or was stopped leaves the conversation as it is, and
// so does one after which the conversation is in use again.
func TestNewTopicNeedsAnAnswerThatEnded(t *testing.T) {
	for _, typ := range []string{"generation_error", "generation_stopped"} {
		a, h := topicAgent(t, topicOn)
		h.generating = 1
		if err := a.NewTopic(context.Background(), "main"); err != nil {
			t.Fatal(err)
		}
		endTurn(a, typ, "main")
		endTurn(a, "generation_completed", "main")
		time.Sleep(50 * time.Millisecond)
		waitTopic(t, h, 0)
	}
	for _, c := range []func(h *topicTestHost){
		func(h *topicTestHost) { h.fakeHost.mu.Lock(); h.generating = 9; h.fakeHost.mu.Unlock() },
		func(h *topicTestHost) { h.tasks = 1 },
	} {
		a, h := topicAgent(t, topicOn)
		h.generating = 1
		if err := a.NewTopic(context.Background(), "main"); err != nil {
			t.Fatal(err)
		}
		c(h)
		endTurn(a, "generation_completed", "main")
		time.Sleep(50 * time.Millisecond)
		waitTopic(t, h, 0)
	}
	// The change did not come about: nobody is told it did.
	a, h := topicAgent(t, topicOn)
	h.generating, h.answer, h.err = 1, "", errors.New("no")
	if err := a.NewTopic(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	endTurn(a, "generation_completed", "main")
	waitTopic(t, h, 1)
	time.Sleep(30 * time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.sent) != 0 {
		t.Fatal(h.sent)
	}
}

// The model hears of the command only while the setting is on and nothing
// waits for the person.
func TestNewTopicIsToldOnlyWhileItIsOn(t *testing.T) {
	ctx := context.Background()
	a, _ := topicAgent(t, `{"settings":{"threadId":"main"}}`)
	if c, _ := a.ContextFor(ctx, "main", ""); strings.Contains(c, "new-topic") {
		t.Fatal("told while it is off")
	}
	s := &Service{Agent: a}
	if code, body := serve(t, s, "PUT", "/api/personal/settings", `{"newTopics":true}`); code != 200 || !strings.Contains(body, `"newTopics":true`) {
		t.Fatal(code, body)
	}
	if c, _ := a.ContextFor(ctx, "main", ""); !strings.HasSuffix(c, newTopicLine) {
		t.Fatal("not told while it is on")
	}
	if c, _ := a.ContextFor(ctx, "main", "cron"); strings.Contains(c, "new-topic") {
		t.Fatal("a background turn is told")
	}
	if code, body := serve(t, s, "PUT", "/api/personal/settings", `{"newTopics":false}`); code != 200 || strings.Contains(body, "newTopics") {
		t.Fatal(code, body)
	}
}
