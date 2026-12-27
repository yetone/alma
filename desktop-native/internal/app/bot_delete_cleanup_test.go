package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A bot's chat whose bot no longer exists is not in the sidebar's chat list
// (or the other lists drawn from a.threads), while the bot list is known;
// before it is read nothing is hidden.
func TestOrphanBotThreadsAreHidden(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	dm := func(id string) json.RawMessage {
		return json.RawMessage(`{"botDm":{"botId":"` + id + `"}}`)
	}
	newApp := func(listed bool) *App {
		a := &App{unread: map[string]bool{}, states: map[string]*threadState{}, generating: map[string]bool{}, goneThreads: map[string]bool{}}
		a.sidebarMode = "chrono"
		a.bots.listed = listed
		a.bots.bots = []api.BotProfile{{ID: "b1", Slug: "writer", Name: "Writer", Enabled: true}}
		a.threads = []api.Thread{
			{ID: "plain", Title: "Plain", UpdatedAt: now},
			{ID: "dm1", Title: "Writer", UpdatedAt: now, Metadata: dm("b1")},
			{ID: "orphan", Title: "Gone Bot", UpdatedAt: now, Metadata: dm("b2")},
		}
		return a
	}

	a := newApp(true)
	if got := a.visibleThreads(); len(got) != 2 || got[0].ID != "plain" || got[1].ID != "dm1" {
		t.Fatalf("visibleThreads = %+v, want plain and dm1", got)
	}
	vis := a.sbVisible()
	if len(vis) != 2 || a.threads[vis[0]].ID != "plain" || a.threads[vis[1]].ID != "dm1" {
		t.Fatalf("sbVisible = %v, want plain and dm1", vis)
	}
	// A thread_updated for the orphan does not show it in the list.
	a.mergeThreadMeta(api.Thread{ID: "orphan2", Title: "Gone Bot 2", UpdatedAt: now, Metadata: dm("b3")})
	if got := a.visibleThreads(); len(got) != 2 || got[0].ID != "plain" || got[1].ID != "dm1" {
		t.Fatalf("after thread_updated: visibleThreads = %+v, want plain and dm1", got)
	}
	if vis := a.sbVisible(); len(vis) != 2 || a.threads[vis[0]].ID != "plain" || a.threads[vis[1]].ID != "dm1" {
		t.Fatalf("after thread_updated: sbVisible = %v", vis)
	}

	// Before the bot list is read, a bot's chat is not hidden.
	b := newApp(false)
	if got := b.visibleThreads(); len(got) != 3 {
		t.Fatalf("before the bot list: visibleThreads = %+v, want 3", got)
	}
}

// Deleting a bot refreshes the thread list, so its chat leaves the sidebar
// at once even before the server's thread_deleted arrives.
func TestBotsDeleteRefreshesThreads(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	var mu sync.Mutex
	deleted := false
	threadsCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "DELETE" && r.URL.Path == "/api/bots/b1":
			deleted = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/bots":
			bots := []map[string]any{{"id": "alma", "slug": "alma", "name": "Alma", "isDefault": true, "enabled": true}}
			if !deleted {
				bots = append(bots, map[string]any{"id": "b1", "slug": "writer", "name": "Writer", "enabled": true})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"bots": bots, "proposals": []any{}})
		case r.URL.Path == "/api/rooms":
			_, _ = w.Write([]byte(`{"rooms":[]}`))
		case r.URL.Path == "/api/bots/templates":
			_, _ = w.Write([]byte(`{"templates":[]}`))
		case r.URL.Path == "/api/groups/targets":
			_, _ = w.Write([]byte(`{"targets":[],"memberships":[],"bindings":[]}`))
		case r.URL.Path == "/api/threads":
			threadsCalls++
			threads := []map[string]any{{"id": "plain", "title": "Plain", "updatedAt": now}}
			if !deleted {
				threads = append(threads, map[string]any{"id": "dm1", "title": "Writer", "updatedAt": now, "metadata": map[string]any{"botDm": map[string]any{"botId": "b1"}}})
			}
			_ = json.NewEncoder(w).Encode(threads)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	posted := make(chan func(), 64)
	a := New()
	a.client = api.NewClient(srv.URL)
	a.post = func(fn func()) { posted <- fn }
	a.bots.listed, a.bots.loaded = true, true
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true},
		{ID: "b1", Slug: "writer", Name: "Writer", Enabled: true},
	}
	a.threads = []api.Thread{
		{ID: "plain", Title: "Plain", UpdatedAt: now},
		{ID: "dm1", Title: "Writer", UpdatedAt: now, Metadata: json.RawMessage(`{"botDm":{"botId":"b1"}}`)},
	}
	a.threadsReady = true
	a.sbTouch()

	st := &botsSettingsState{}
	a.botsDelete(st, "b1")
	deadline := time.After(5 * time.Second)
	for {
		mu.Lock()
		done := !st.busy && a.botByID("b1") == nil && len(a.threads) == 1 && a.threads[0].ID == "plain" && threadsCalls >= 1
		mu.Unlock()
		if done {
			break
		}
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			mu.Lock()
			t.Fatalf("timed out: busy=%v bots=%+v threads=%+v calls=%d err=%q", st.busy, a.bots.bots, a.threads, threadsCalls, st.err)
			mu.Unlock()
		}
	}
	if st.err != "" || !strings.Contains(st.msg, "Deleted") {
		t.Fatalf("delete message: err=%q msg=%q", st.err, st.msg)
	}
}
