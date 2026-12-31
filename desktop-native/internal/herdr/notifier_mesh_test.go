package herdr

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// A terminal is the same one across the computers of an hc mesh where the
// core it lives on and its address there agree, never by its title
// (electron/herdr/core-ids.ts).
func TestPaneMeshKey(t *testing.T) {
	own := Pane{ID: "hc:t1", TerminalID: "t1", MachineID: "core-b"}
	if k, isOwn := own.MeshKey(); k != "core-b|t1" || !isOwn {
		t.Fatalf("own = %q, %v", k, isOwn)
	}
	copy := Pane{ID: "hc:2.100/t1", TerminalID: "2.100/t1", MachineID: "core-b"}
	if k, isOwn := copy.MeshKey(); k != "core-b|t1" || isOwn {
		t.Fatalf("copy = %q, %v", k, isOwn)
	}
	for _, p := range []Pane{
		{ID: "hc:t1", TerminalID: "t1"},
		{ID: "hc:t1", MachineID: "core-b"},
		{ID: "w1:p1"},
		{ID: "hc:2.100/", TerminalID: "2.100/", MachineID: "core-b"},
	} {
		if k, _ := p.MeshKey(); k != "" {
			t.Fatalf("%+v: mesh key %q, want none", p, k)
		}
	}
	s := ParseSnapshotJSON([]byte(`{"panes":[{"pane_id":"hc:2.100/t1","workspace_id":"w1","tab_id":"t1","terminal_id":"2.100/t1","machine_id":"core-b"}]}`))
	if len(s.Panes) != 1 || s.Panes[0].TerminalID != "2.100/t1" || s.Panes[0].MachineID != "core-b" {
		t.Fatalf("parsed pane = %+v", s.Panes)
	}
	if k, own := s.Panes[0].MeshKey(); k != "core-b|t1" || own {
		t.Fatalf("parsed mesh key = %q, %v", k, own)
	}
}

// One chat on a computer that is both a local hc SSH machine and a paired
// computer: only the computer it lives on tells the user it finished, so
// the same turn is not told twice (#1097). The same holds the other way
// round when a paired computer sees this computer's chat over the mesh.
func TestNotifierMeshAlertsOnce(t *testing.T) {
	cases := []struct {
		name     string
		local    Pane
		remote   Pane
		wantHost string
		wantPane string
		wantSub  string
	}{
		{
			name:     "the paired computer owns the chat",
			local:    meshTestPane("hc:2.100/t1", "2.100/t1", "core-b"),
			remote:   meshTestPane("hc:t1", "t1", "core-b"),
			wantHost: "remote",
			wantPane: "hc:t1",
			wantSub:  "标签页 3 · lolr-orion · 2.100",
		},
		{
			name:     "this computer owns the chat",
			local:    meshTestPane("hc:t1", "t1", "core-a"),
			remote:   meshTestPane("hc:mac/t1", "mac/t1", "core-a"),
			wantHost: LocalHostID,
			wantPane: "hc:t1",
			wantSub:  "标签页 3 · lolr-orion",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, local, remote, alerts := meshTestNotifier(t)
			set := func(s *Store, p Pane, status AgentStatus) {
				p.AgentStatus = status
				s.update(func(st *State) {
					st.Connected, st.Live, st.HerdrOnline = true, true, true
					st.Snapshot = Snapshot{
						Workspaces: []Workspace{{ID: "w1", Label: "lolr-orion"}},
						Tabs:       []Tab{{ID: "t1", WorkspaceID: "w1", Number: 3, Label: "标签页 3"}},
						Panes:      []Pane{p},
					}
					st.Seq++
				})
			}
			set(local, c.local, StatusWorking)
			set(remote, c.remote, StatusWorking)
			// The local SSH poll can see the end of the turn before the
			// paired computer's own snapshot does.
			set(local, c.local, StatusDone)
			time.Sleep(20 * time.Millisecond)
			set(remote, c.remote, StatusDone)

			deadline := time.Now().Add(4 * time.Second)
			for len(alerts()) == 0 && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(150 * time.Millisecond) // let the other goroutine (wrongly) alert too
			got := alerts()
			if len(got) != 1 {
				t.Fatalf("same mesh terminal alerted %d times, want 1: %+v", len(got), got)
			}
			if got[0].HostID != c.wantHost || got[0].PaneID != c.wantPane {
				t.Fatalf("alert came from %s/%s, want %s/%s", got[0].HostID, got[0].PaneID, c.wantHost, c.wantPane)
			}
			if got[0].Subtitle != c.wantSub {
				t.Fatalf("subtitle = %q, want %q", got[0].Subtitle, c.wantSub)
			}
		})
	}
}

// When the computer the terminal lives on isn't answering, the SSH copy
// still tells the user: nothing is lost to deduplication.
func TestNotifierMeshCopyAlertsWhenOwnerAway(t *testing.T) {
	_, local, remote, alerts := meshTestNotifier(t)
	set := func(s *Store, p Pane, status AgentStatus, connected bool) {
		p.AgentStatus = status
		s.update(func(st *State) {
			st.Connected, st.Live, st.HerdrOnline = connected, true, true
			st.Snapshot = Snapshot{Panes: []Pane{p}}
			st.Seq++
		})
	}
	set(local, meshTestPane("hc:2.100/t1", "2.100/t1", "core-b"), StatusWorking, true)
	// The paired computer is away while its own pane is still known.
	set(remote, meshTestPane("hc:t1", "t1", "core-b"), StatusWorking, false)
	set(local, meshTestPane("hc:2.100/t1", "2.100/t1", "core-b"), StatusDone, true)

	deadline := time.Now().Add(4 * time.Second)
	for len(alerts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	got := alerts()
	if len(got) != 1 || got[0].HostID != LocalHostID || got[0].PaneID != "hc:2.100/t1" {
		t.Fatalf("alerts = %+v, want the local copy", got)
	}
}

// The paired computer reconnecting during the done settle primes its first
// snapshot (no alert from it). The copy already fired when the paired
// computer was away, so it must still tell the user: no turn is lost.
func TestNotifierMeshCopySurvivesOwnerReconnect(t *testing.T) {
	_, local, remote, alerts := meshTestNotifier(t)
	// The settle is long enough to reconnect the paired computer while the
	// copy is waiting to tell it.
	doneSettle = 120 * time.Millisecond

	set := func(s *Store, p Pane, status AgentStatus, connected bool) {
		p.AgentStatus = status
		s.update(func(st *State) {
			st.Connected, st.Live, st.HerdrOnline = connected, true, true
			st.Snapshot = Snapshot{Panes: []Pane{p}}
			st.Seq++
		})
	}
	localPane := meshTestPane("hc:2.100/t1", "2.100/t1", "core-b")
	remotePane := meshTestPane("hc:t1", "t1", "core-b")
	set(local, localPane, StatusWorking, true)
	set(remote, remotePane, StatusWorking, true)
	// Drop the paired computer without a new snapshot: its next check
	// forgets what it saw, as a reconnect's first snapshot primes.
	remote.update(func(st *State) { st.Connected = false })

	set(local, localPane, StatusDone, true) // the copy fires now, while the owner is away
	// The paired computer comes back during the settle with the same turn
	// already done: its first snapshot primes instead of firing.
	set(remote, remotePane, StatusDone, true)

	deadline := time.Now().Add(4 * time.Second)
	for len(alerts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	got := alerts()
	if len(got) != 1 || got[0].HostID != LocalHostID || got[0].PaneID != "hc:2.100/t1" {
		t.Fatalf("alerts = %+v, want one from the local copy", got)
	}
}

// The dock badge counts a blocked mesh terminal once, not once per
// computer listing it.
func TestNotifierWithoutMirrored(t *testing.T) {
	n, local, remote, _ := meshTestNotifier(t)
	blocked := func(p Pane) Pane {
		p.AgentStatus = StatusBlocked
		return p
	}
	snap := func(p Pane) Snapshot {
		return Snapshot{
			Workspaces: []Workspace{{ID: "w1", Label: "lolr-orion"}},
			Tabs:       []Tab{{ID: "t1", WorkspaceID: "w1", Number: 3}},
			Panes:      []Pane{p},
		}
	}
	set := func(s *Store, p Pane) {
		s.update(func(st *State) {
			st.Connected, st.Live, st.HerdrOnline = true, true, true
			st.Snapshot = snap(p)
			st.Seq++
		})
	}
	set(local, blocked(meshTestPane("hc:2.100/t1", "2.100/t1", "core-b")))
	set(remote, blocked(meshTestPane("hc:t1", "t1", "core-b")))

	if got := AttentionCount(n.withoutMirrored(LocalHostID, local.State().Snapshot), nil); got != 0 {
		t.Fatalf("local copy counted %d, want 0 (the paired computer counts it)", got)
	}
	if got := AttentionCount(n.withoutMirrored("remote", remote.State().Snapshot), nil); got != 1 {
		t.Fatalf("owner counted %d, want 1", got)
	}
	// The owner away: the copy counts again.
	remote.update(func(st *State) { st.Connected = false })
	if got := AttentionCount(n.withoutMirrored(LocalHostID, local.State().Snapshot), nil); got != 1 {
		t.Fatalf("local copy counted %d with owner away, want 1", got)
	}
}

func meshTestPane(id, terminalID, machineID string) Pane {
	return Pane{
		ID: id, TerminalID: terminalID, MachineID: machineID,
		WorkspaceID: "w1", TabID: "t1", Agent: "claude", TurnTitle: "你好",
	}
}

func meshTestNotifier(t *testing.T) (*Notifier, *Store, *Store, func() []Alert) {
	t.Helper()
	oldSettle, oldDelay := doneSettle, lastWordsDelay
	doneSettle, lastWordsDelay = 20*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { doneSettle, lastWordsDelay = oldSettle, oldDelay })
	reg := NewRegistry("http://127.0.0.1:1", nil, nil)
	local := NewStore(&Backend{HostID: LocalHostID, Base: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: 100 * time.Millisecond}})
	remote := NewStore(&Backend{HostID: "remote", Base: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: 100 * time.Millisecond}})
	reg.mu.Lock()
	reg.st = HostsState{Ready: true, Hosts: []Host{{ID: LocalHostID}, {ID: "remote", Label: "2.100", Remote: true}}}
	reg.stores = map[string]*Store{LocalHostID: local, "remote": remote}
	reg.mu.Unlock()

	var mu sync.Mutex
	var got []Alert
	n := &Notifier{
		reg: reg, watched: map[string]func(){},
		stores: map[string]*Store{LocalHostID: local, "remote": remote}, last: -1,
		alert: func(a Alert) { mu.Lock(); got = append(got, a); mu.Unlock() },
	}
	stopLocal := n.watch(LocalHostID, local)
	stopRemote := n.watch("remote", remote)
	t.Cleanup(func() {
		stopLocal()
		stopRemote()
		local.Stop()
		remote.Stop()
	})
	return n, local, remote, func() []Alert {
		mu.Lock()
		defer mu.Unlock()
		return append([]Alert(nil), got...)
	}
}

// Two hosts naming one mesh terminal with different pane ids still dedupe
// by the terminal; a different status, terminal or core does not.
func TestAlertGateDedupsMeshTerminal(t *testing.T) {
	now := time.Unix(1000, 0)
	g := &AlertGate{Now: func() time.Time { return now }}
	localPath := PaneRoute(LocalHostID, "hc:2.100/t1")
	a := Alert{Key: "local:hc:2.100/t1:done", MeshKey: "core-b|t1", Body: "Finished", Path: localPath}
	b := Alert{Key: "remote:hc:t1:done", MeshKey: "core-b|t1", Body: "Finished", Path: PaneRoute("remote", "hc:t1")}
	if !g.Allow(a, "") {
		t.Fatal("first alert refused")
	}
	if g.Allow(b, "") {
		t.Fatal("same mesh terminal alerted twice")
	}
	blocked := Alert{Key: "local:hc:2.100/t1:blocked", MeshKey: "core-b|t1", NeedsYou: true, Body: "Needs your input", Path: localPath}
	if !g.Allow(blocked, "") {
		t.Fatal("blocked after done refused")
	}
	other := Alert{Key: "local:hc:2.100/t2:done", MeshKey: "core-b|t2", Body: "Finished", Path: PaneRoute(LocalHostID, "hc:2.100/t2")}
	if !g.Allow(other, "") {
		t.Fatal("different terminal refused")
	}
	otherCore := Alert{Key: "local:hc:t1:done", MeshKey: "core-a|t1", Body: "Finished", Path: PaneRoute(LocalHostID, "hc:t1")}
	if !g.Allow(otherCore, "") {
		t.Fatal("same terminal number on another core refused")
	}
}
