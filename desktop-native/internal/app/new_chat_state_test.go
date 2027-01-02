package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// openChats is a day's work: n chats opened, each with its messages loaded.
func openChats(a *App, n int) {
	for i := range n {
		id := fmt.Sprint("old", i)
		th := api.Thread{ID: id, Title: "Chat " + id, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		a.threads = append(a.threads, th)
		ts := a.state(id)
		ts.data = &api.ThreadWithMessages{Thread: th}
		ts.usedAt = nowMs() - int64(1000*(n-i))
	}
}

// A chat asked for the first time was the least recently used of them all,
// so with maxLiveThreads open it was let go in the very call that made it:
// what its caller then wrote was written nowhere, and the new chat stood
// empty until the watchdog read it four seconds later.
func TestNewChatStateIsKept(t *testing.T) {
	a := New()
	defer a.Close()
	openChats(a, maxLiveThreads+1)
	ts := a.state("new")
	if a.states["new"] != ts {
		t.Fatal("the chat just asked for was let go")
	}
	if a.states["old0"] != nil || a.states["old12"] == nil {
		t.Fatalf("not the longest unused one went: %d kept", len(a.states))
	}
}

func newChatServer(t *testing.T, bodies *[]map[string]any, project string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/threads":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if bodies != nil {
				*bodies = append(*bodies, in)
			}
			_, _ = w.Write([]byte(`{"id":"made","title":"New Chat","workspaceId":"p1","createdAt":"2027-01-02T00:00:00Z","updatedAt":"2027-01-02T00:00:00Z"}`))
		case strings.HasSuffix(r.URL.Path, "/project-card"):
			if project == "" {
				http.Error(w, `{"error":"down"}`, http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(project))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A project's + with a dozen chats open.
func TestNewChatInProjectShowsAtOnce(t *testing.T) {
	a := New()
	defer a.Close()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(newChatServer(t, nil, `{}`).URL)
	openChats(a, maxLiveThreads+1)
	a.sbNewThreadIn("p1")
	drain(posted, 3*time.Second, func() bool { return a.current == "made" })
	if ts := a.states["made"]; a.current != "made" || ts == nil || ts.data == nil {
		t.Fatalf("on %q with no state of its own", a.current)
	}
}

// The first message sent from the home composer stays on screen.
func TestFirstMessageStaysWithManyChatsOpen(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	a.cmpInit()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client, a.socket = api.NewClient(newChatServer(t, nil, `{}`).URL), &api.Socket{}
	openChats(a, maxLiveThreads+1)
	a.cmpCreateAndSend("plan the trip", nil)
	drain(posted, 3*time.Second, func() bool { return a.current == "made" })
	ts := a.states["made"]
	if ts == nil || ts.data == nil || len(ts.data.Messages) != 1 {
		t.Fatalf("on %q, its state %+v", a.current, ts)
	}
}
