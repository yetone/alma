package herdr

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

// Every change of an agent is told once: a start, a question, an end that
// stays. The first look at a computer, a done between two tool calls, an
// answer and a muted workspace are no changes.
func TestNotifierMoves(t *testing.T) {
	old := doneSettle
	doneSettle = 150 * time.Millisecond
	defer func() { doneSettle = old }()

	var mu sync.Mutex
	var got []string
	n := &Notifier{reg: NewRegistry("http://127.0.0.1:1", nil, nil), watched: map[string]func(){}, stores: map[string]*Store{}, last: -1}
	n.alert = func(Alert) {}
	n.OnMove(func(m Move) { mu.Lock(); got = append(got, m.PaneID+" "+string(m.Now)); mu.Unlock() })
	store := NewStore(&Backend{HostID: LocalHostID, Base: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: 200 * time.Millisecond}})
	set := func(st AgentStatus) {
		store.update(func(s *State) {
			s.Connected, s.Live = true, true
			s.Muted = map[string]bool{"quiet": true}
			s.Snapshot = Snapshot{Panes: []Pane{
				{ID: "p1", WorkspaceID: "w1", TabID: "t1", Agent: "claude", AgentStatus: st},
				{ID: "p2", WorkspaceID: "quiet", TabID: "t2", Agent: "claude", AgentStatus: st},
				{ID: "sh", WorkspaceID: "w1", TabID: "t3", AgentStatus: st},
			}}
			s.Seq++
		})
	}
	stop := n.watch(LocalHostID, store)
	defer stop()
	want := func(step string, w ...string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			ok := len(got) >= len(w)
			mu.Unlock()
			if ok {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(got, w) {
			t.Fatalf("%s: told %q, want %q", step, got, w)
		}
		got = nil
	}

	set(StatusIdle)
	want("the first look")
	set(StatusWorking)
	want("a start", "p1 working")
	set(StatusDone)
	time.Sleep(40 * time.Millisecond)
	set(StatusWorking)
	time.Sleep(300 * time.Millisecond)
	want("a done between two tool calls")
	set(StatusBlocked)
	want("a question", "p1 blocked")
	set(StatusWorking)
	time.Sleep(100 * time.Millisecond)
	want("its answer")
	set(StatusDone)
	want("an end", "p1 done")
	time.Sleep(200 * time.Millisecond)
	set(StatusWorking)
	want("the next start", "p1 working")
}
