package herdr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// A chat that comes alone is asked for the same way: its page's last item
// may be a recap written while it sat idle, which would win over the
// server's time (Conversations takes the later) and put it first.
func TestActivityReadsOneTimeAsTheBatch(t *testing.T) {
	const reply, recap = "2026-12-20T10:00:00Z", "2026-12-20T10:03:00Z"
	at := func(s string) int64 {
		tm, _ := time.Parse(time.RFC3339, s)
		return tm.UnixMilli()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/herdr/chat/last" {
			_, _ = w.Write([]byte(`{"last":{"p1":{"id":"r1","time":"` + reply + `"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"page":{"items":[{"id":"r1","kind":"recap","time":"` + recap + `"}]}}`))
	}))
	defer srv.Close()
	s := NewStore(&Backend{HostID: "h", Base: srv.URL, HTTP: srv.Client()})
	a := NewActivity(s, nil)
	pane := Pane{ID: "p1", TabID: "t1", Agent: "claude", AgentStatus: StatusIdle, SessionAgent: "claude", SessionKind: "id", SessionID: "s1", LastActive: at(reply)}
	s.update(func(x *State) {
		x.Live = true
		x.Seq++
		x.Snapshot = Snapshot{Tabs: []Tab{{ID: "t1"}}, Panes: []Pane{pane}}
	})
	deadline := time.Now().Add(5 * time.Second)
	for a.State().Times["p1"] == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no time read")
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := a.State()
	if cv := Conversations(s.State().Snapshot, &st, ""); len(cv) != 1 || cv[0].Time != at(reply) {
		t.Fatalf("conversations %+v, want the reply's time", cv)
	}
}

// A Claude Code chat resumed with nothing said may read as working for a
// moment: it goes back to its last message's time and place once that ends,
// and isn't news. A run with a message in it moves the chat as before, and
// so does any run of another agent.
func TestActivityEmptyRunMovesNothing(t *testing.T) {
	var mu sync.Mutex
	last := map[string]int64{}
	say := func(id string, at int64) { mu.Lock(); last[id] = at; mu.Unlock() }
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Panes []string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		out := map[string]any{}
		mu.Lock()
		for _, p := range in.Panes {
			asked[p]++
			out[p] = map[string]any{"id": "i", "time": time.UnixMilli(last[p]).UTC().Format(time.RFC3339Nano)}
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"last": out})
	}))
	defer srv.Close()
	begun := time.Now().UnixMilli()
	hour := int64(3_600_000)
	say("a", begun-72*hour)
	say("b", begun-48*hour)
	say("x", begun-24*hour)
	s := NewStore(&Backend{HostID: "h", Base: srv.URL, HTTP: srv.Client()})
	a := NewActivity(s, nil)
	set := func(id string, st AgentStatus) {
		s.update(func(x *State) {
			x.Live = true
			x.Seq++
			panes := []Pane{}
			for _, p := range []Pane{{ID: "a", SessionAgent: "claude"}, {ID: "b", SessionAgent: "claude"}, {ID: "x", SessionAgent: "codex"}} {
				p.TabID, p.Agent, p.SessionKind, p.SessionID, p.AgentStatus = "t"+p.ID, p.SessionAgent, "id", "s-"+p.ID, StatusIdle
				if p.ID == id {
					p.AgentStatus = st
				}
				panes = append(panes, p)
			}
			x.Snapshot = Snapshot{Tabs: []Tab{{ID: "ta"}, {ID: "tb"}, {ID: "tx"}}, Panes: panes}
		})
	}
	order := func() string {
		st := a.State()
		cv := Conversations(s.State().Snapshot, &st, "")
		sort.SliceStable(cv, func(i, j int) bool { return cv[i].Time > cv[j].Time })
		out := ""
		for _, c := range cv {
			out += c.Pane.ID
		}
		return out
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: order %s, times %v", what, order(), a.State().Times)
			}
		}
	}
	set("", StatusIdle)
	until("at first", func() bool { return len(a.State().Times) == 3 && order() == "xba" })

	set("a", StatusWorking)
	set("a", StatusDone)
	until("nothing said", func() bool { return order() == "xba" && a.State().Times["a"] == begun-72*hour })
	st := a.State()
	if IsUnread(&st, Pane{ID: "a", Agent: "claude", AgentStatus: StatusDone}) {
		t.Fatal("a run with nothing said is news")
	}

	mu.Lock()
	n := asked["b"]
	mu.Unlock()
	set("b", StatusWorking)
	set("b", StatusDone)
	say("b", time.Now().UnixMilli()) // written a moment after the run ended
	until("a message", func() bool { mu.Lock(); defer mu.Unlock(); return asked["b"] > n })
	time.Sleep(50 * time.Millisecond) // the answer taken in
	if st = a.State(); order() != "bxa" || st.Times["b"] < begun || !IsUnread(&st, Pane{ID: "b", Agent: "claude", AgentStatus: StatusDone}) {
		t.Fatalf("a message: order %s, times %v", order(), st.Times)
	}

	set("x", StatusWorking)
	set("x", StatusIdle)
	time.Sleep(50 * time.Millisecond)
	if order() != "xba" || a.State().Times["x"] < begun {
		t.Fatalf("codex: order %s, times %v", order(), a.State().Times)
	}
}

// The panes' first times come in one POST /api/herdr/chat/last; a pane
// it leaves out, and every pane on a host without the route, is read
// with GET /api/herdr/chat as before.
func TestActivityReadsTimesInOneBatch(t *testing.T) {
	for _, batch := range []bool{true, false} {
		name := "batch"
		if !batch {
			name = "old host"
		}
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var posts, gets []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/api/herdr/chat/last":
					if !batch {
						http.NotFound(w, r)
						return
					}
					var in struct{ Panes []string }
					_ = json.NewDecoder(r.Body).Decode(&in)
					mu.Lock()
					posts = append(posts, strings.Join(in.Panes, ","))
					mu.Unlock()
					// p3 left to the chat route; p2 has no item.
					_, _ = w.Write([]byte(`{"last":{"p1":{"id":"i1","time":"2026-12-20T10:00:01Z"},"p2":null}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/herdr/chat":
					p := r.URL.Query().Get("pane")
					mu.Lock()
					gets = append(gets, p)
					mu.Unlock()
					items := `[{"id":"` + p + `-1","time":"2026-12-20T10:00:0` + p[1:] + `Z"}]`
					if p == "p2" {
						items = `[]`
					}
					_, _ = w.Write([]byte(`{"page":{"items":` + items + `}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			s := NewStore(&Backend{HostID: "h", Base: srv.URL, HTTP: srv.Client()})
			a := NewActivity(s, nil)
			s.update(func(x *State) {
				x.Live = true
				x.Seq++
				for _, id := range []string{"p1", "p2", "p3"} {
					x.Snapshot.Panes = append(x.Snapshot.Panes, Pane{ID: id, Agent: "claude", AgentStatus: StatusDone, SessionAgent: "claude", SessionKind: "id", SessionID: "s-" + id})
				}
			})
			want := map[string]string{"p1": "2026-12-20T10:00:01Z", "p3": "2026-12-20T10:00:03Z"}
			deadline := time.Now().Add(5 * time.Second)
			for {
				times := a.State().Times
				ok := len(times) == len(want)
				for id, ts := range want {
					tm, _ := time.Parse(time.RFC3339, ts)
					if times[id] != tm.UnixMilli() {
						ok = false
					}
				}
				if ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("times %v, want %v", times, want)
				}
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond) // any stray request in flight
			mu.Lock()
			defer mu.Unlock()
			sort.Strings(gets)
			if batch {
				if len(posts) != 1 || posts[0] != "p1,p2,p3" {
					t.Fatalf("posts %q, want one for p1,p2,p3", posts)
				}
				if strings.Join(gets, ",") != "p3" {
					t.Fatalf("gets %q, want p3 alone", gets)
				}
			} else if strings.Join(gets, ",") != "p1,p2,p3" {
				t.Fatalf("gets %q, want every pane", gets)
			}
		})
	}
}
