package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Hold a completed request just before the UI sees it. The test can then
// deliver a newer response or a socket event first, without racing a timer.
func lgGraphClient(t *testing.T, handler http.Handler) (*App, func() func()) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	chIsolateLocal(t)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a := New()
	t.Cleanup(a.cancel)
	a.client = api.NewClient(srv.URL)
	posted := make(chan func(), 8)
	a.post = func(fn func()) { posted <- fn }
	return a, func() func() {
		t.Helper()
		select {
		case fn := <-posted:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for Legion response")
			return nil
		}
	}
}

func TestLegionGraphSaveDuringRefresh(t *testing.T) {
	s := lgGraphFixture(t)
	graph := lgGraphSuggestion(&s)
	s.Formation, s.Graph = "graph", &graph
	var mu sync.Mutex
	reads := 0
	a, next := lgGraphClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		emit := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/legion/squads":
			reads++
			emit(map[string]any{"squads": []api.LegionSquad{s}})
		case "/api/legion/roster":
			emit(map[string]any{"units": []api.LegionUnit{}})
		case "/api/legion/graph/set":
			var b api.LegionGraphView
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.UpdatedAt != s.UpdatedAt || b.Graph == nil {
				t.Errorf("save: %+v, err=%v", b, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			s.UpdatedAt++
			s.Graph = b.Graph
			emit(api.LegionGraphView{Squad: s.ID, Formation: s.Formation, Graph: s.Graph, UpdatedAt: s.UpdatedAt})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	st := a.lg()
	st.fetched, st.squadID, st.squads = true, s.ID, []api.LegionSquad{s}
	g := newLGGraphEditor(st.squad())
	g.add()
	a.lgFetch()
	old := next()
	a.lgSaveGraph(g)
	saved := next()
	saved()
	checkSaved := func() {
		t.Helper()
		got := st.squad()
		if g.open || got == nil || got.UpdatedAt != g.revision+1 || got.Graph == nil || len(got.Graph.Nodes) != 5 {
			t.Fatalf("lost the saved graph: %+v", got)
		}
	}
	checkSaved()
	old()
	checkSaved()
	if !st.fetching {
		t.Fatal("missing refresh after save")
	}

	// A second client edits the graph while the replacement fetch is
	// underway. Several events need only one more read.
	old = next()
	mu.Lock()
	s.UpdatedAt++
	s.Graph.Nodes[0].Title = "Updated elsewhere"
	mu.Unlock()
	for range 3 {
		a.lgOnEvent(api.Event{Type: "legion_changed"})
	}
	old()
	checkSaved()
	for range 10 {
		a.lgFetch() // the sidebar may request the list on every frame
	}
	latest := next()
	latest()
	mu.Lock()
	defer mu.Unlock()
	if st.fetching || reads != 3 || st.squad().Graph.Nodes[0].Title != "Updated elsewhere" {
		t.Fatalf("refresh did not settle on the latest graph: fetching=%v reads=%d graph=%+v", st.fetching, reads, st.squad().Graph)
	}
}

// A member chat and the squad page share an operation. A socket event
// can invalidate a chat's pending poll while the user opens the page.
func TestLegionGraphEventDuringPoll(t *testing.T) {
	fs := &lgOpServer{view: lgGraphOpFixture(t)}
	a, next := lgGraphClient(t, fs)
	st := a.lgb()
	a.lgOpWant("ref:alma:t9")
	old := next()
	fs.mu.Lock()
	fs.view.Op.Graph.Nodes[0].Attempt = 2
	fs.mu.Unlock()
	a.lgOnEvent(api.Event{Type: "legion_changed"})
	a.lgOpWant("op:op1")
	latest := next()
	latest()
	old()
	page := st.ops["op:op1"]
	if page.view == nil || page.view.Op.Graph.Nodes[0].Attempt != 2 {
		t.Fatal("late chat poll restored the old attempt on the squad page")
	}
	a.lgOpWant("ref:alma:t9")
	refreshed := next()
	refreshed()
	chat := st.ops["ref:alma:t9"]
	if chat.stale || chat.view != page.view || chat.view.Op.Graph.Nodes[0].Attempt != 2 {
		t.Fatal("the chat and page did not settle on the new attempt")
	}
}

// A pause can land before its socket event. The first lookup by chat ref
// has no cached operation ID yet, so it cannot be invalidated by key.
func TestLegionGraphPauseDuringFirstChatLookup(t *testing.T) {
	fs := &lgStopServer{lgOpServer{view: lgGraphOpFixture(t), bodies: map[string]map[string]any{}}}
	a, next := lgGraphClient(t, fs)
	view := lgGraphOpFixture(t)
	page := &lgOpEntry{view: &view, at: time.Now()}
	a.lgb().ops["op:op1"] = page
	a.lgOpWant("ref:alma:t9")
	old := next()
	a.lgOpDo(page.view, "pause", "pause", map[string]any{"paused": true}, nil)
	paused := next()
	paused()
	if !page.view.Op.Paused {
		t.Fatal("the squad page did not show the pause")
	}
	old()
	if !page.view.Op.Paused {
		t.Fatal("a late chat lookup reversed the pause")
	}
	a.lgOpWant("ref:alma:t9")
	refreshed := next()
	refreshed()
	if chat := a.lgb().ops["ref:alma:t9"]; chat.view != page.view || !chat.view.Op.Paused {
		t.Fatal("the chat did not catch up with the pause")
	}
}
