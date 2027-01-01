package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cvTodosJSON(list []api.CVIndTodo) string {
	b, _ := json.Marshal(map[string]any{"todos": list})
	return string(b)
}

// TestThreadTodosRestoredOnEntry: a thread's saved list comes back from
// GET /api/todos?threadId= when the chat is opened with no TodoWrite part in
// its history (the list was written through the API and persists in
// todos.json), and again after a reconnect that may have missed the
// realtime todo_update (GitHub: dompling, alma-releases#1009).
func TestThreadTodosRestoredOnEntry(t *testing.T) {
	var asked []string
	list := []api.CVIndTodo{
		{Content: "Read the config", Status: "completed"},
		{Content: "Fix the panel", Status: "in_progress"},
		{Content: "Run the tests", Status: "pending"},
	}
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/todos" {
			fmt.Fprint(w, `{}`)
			return
		}
		asked = append(asked, r.URL.Query().Get("threadId"))
		if fail {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, cvTodosJSON(list))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(srv.URL)
	a.connected = true
	a.current = "t0"
	ts := &threadState{id: "t0"}
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.For(false)
		ui.Column(c).Fill().Background(p.Background).TextColor(p.Foreground).Children(func() {
			ui.Box(c.Key("messages")).Grow(1).MinHeight(0)
			ui.Column(c.Key("below")).Shrink(0).Padding(0, 9.75).Children(func() { a.cvIndAbove(c, p, ts) })
		})
	}, 760, 480)
	frames := func(n int) {
		t.Helper()
		for range n {
			for more := true; more; {
				select {
				case fn := <-posted:
					fn()
				default:
					more = false
				}
			}
			tt.Invalidate()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	waitText := func(want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; frames(1) {
			if strings.Contains(strings.Join(tt.Texts(), "\n"), want) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no %q; texts=%q asked=%v", want, tt.Texts(), asked)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	frames(1)
	waitText("1 out of 3 tasks completed")
	if len(asked) == 0 || asked[0] != "t0" {
		t.Fatalf("GET /api/todos threadId = %v, want [t0]", asked)
	}

	// The socket drops; while it is down the list changes on the server.
	a.connected = false
	frames(1)
	list = []api.CVIndTodo{
		{Content: "Read the config", Status: "completed"},
		{Content: "Fix the panel", Status: "completed"},
		{Content: "Run the tests", Status: "completed"},
	}
	before := len(asked)
	a.connected = true
	waitText("3 out of 3 tasks completed")
	if len(asked) <= before {
		t.Fatalf("no refetch after reconnect: asked=%v", asked)
	}
}

// TestThreadTodosFallbackKeepsTodoWriteParts: an old server without the list
// (or a thread with no saved file) keeps showing the TodoWrite parts, and
// never shows a blank panel for an empty saved list.
func TestThreadTodosFallbackKeepsTodoWriteParts(t *testing.T) {
	var list []api.CVIndTodo
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/todos" {
			fmt.Fprint(w, `{}`)
			return
		}
		if fail {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, cvTodosJSON(list))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(srv.URL)
	a.connected = true
	a.current = "t1"
	ts := &threadState{id: "t1"}
	parts := []api.Part{{
		Type:   "tool-TodoWrite",
		Output: json.RawMessage(`{"todos":[{"content":"From TodoWrite","status":"in_progress"}]}`),
	}}
	ts.data = &api.ThreadWithMessages{Messages: []api.Message{{Message: api.UIMessage{Role: "assistant", Parts: parts}}}}
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.For(false)
		ui.Column(c).Fill().Background(p.Background).TextColor(p.Foreground).Children(func() {
			ui.Box(c.Key("messages")).Grow(1).MinHeight(0)
			ui.Column(c.Key("below")).Shrink(0).Padding(0, 9.75).Children(func() { a.cvIndAbove(c, p, ts) })
		})
	}, 760, 480)
	frames := func(n int) {
		for range n {
			for more := true; more; {
				select {
				case fn := <-posted:
					fn()
				default:
					more = false
				}
			}
			tt.Invalidate()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	wait := func(want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !strings.Contains(strings.Join(tt.Texts(), "\n"), want); frames(1) {
			if time.Now().After(end) {
				t.Fatalf("no %q; texts=%q", want, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	frames(1)
	wait("0 out of 1 tasks completed")
	waitIdle := func() {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); a.cvIndThread("t1").todoBusy; frames(1) {
			if time.Now().After(end) {
				t.Fatal("todo fetch did not finish")
			}
			time.Sleep(5 * time.Millisecond)
		}
		frames(1)
	}

	// The server answers with an empty list (no todos.json): the part stays.
	list = nil
	a.cvIndFetchTodos("t1")
	waitIdle()
	wait("0 out of 1 tasks completed")
	if t2 := a.cvIndThread("t1"); t2.hasRT {
		t.Fatalf("an empty saved list replaced the TodoWrite parts: %+v", t2.rt)
	}

	// A failed read leaves the parts in place too.
	fail = true
	a.cvIndFetchTodos("t1")
	waitIdle()
	wait("0 out of 1 tasks completed")

	// A list saved on the server replaces the parts' list.
	fail = false
	list = []api.CVIndTodo{{Content: "Saved on server", Status: "completed"}, {Content: "Saved pending", Status: "pending"}}
	a.cvIndFetchTodos("t1")
	waitIdle()
	wait("1 out of 2 tasks completed")
}
