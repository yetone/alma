package herdr

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type dedupFakeRemote struct {
	hosts []RemoteHost
}

func (f dedupFakeRemote) Info() (string, bool, []RemoteHost, error) {
	return "tok", true, f.hosts, nil
}
func (f dedupFakeRemote) Status(string) (TunnelStatus, error) {
	return TunnelStatus{State: TunnelReady, Route: "direct"}, nil
}
func (f dedupFakeRemote) Connect(string) error   { return nil }
func (f dedupFakeRemote) Reconnect(string) error { return nil }

func newDedupTestStore(hostID string) *Store {
	return NewStore(&Backend{
		HostID: hostID,
		Base:   "http://127.0.0.1:1",
		HTTP:   &http.Client{Timeout: 50 * time.Millisecond},
	})
}

func newDedupRig(t *testing.T, pairedLabel string) (*Notifier, *Store, *Store, func() []Alert, func()) {
	t.Helper()
	oldSettle, oldDelay := doneSettle, lastWordsDelay
	doneSettle = 30 * time.Millisecond
	lastWordsDelay = 10 * time.Millisecond
	t.Cleanup(func() { doneSettle, lastWordsDelay = oldSettle, oldDelay })

	pairedID := "a7642e7536053c8a"
	reg := NewRegistry("http://127.0.0.1:1", dedupFakeRemote{
		hosts: []RemoteHost{{ID: pairedID, Label: pairedLabel}},
	}, nil)
	reg.set(func(st *HostsState) {
		st.Ready = true
		st.Hosts = []Host{
			{ID: LocalHostID},
			{ID: pairedID, Label: pairedLabel, Remote: true},
		}
	})

	localStore := newDedupTestStore(LocalHostID)
	pairedStore := newDedupTestStore(pairedID)
	reg.mu.Lock()
	reg.stores[LocalHostID] = localStore
	reg.stores[pairedID] = pairedStore
	reg.mu.Unlock()

	var mu sync.Mutex
	var got []Alert
	n := &Notifier{
		reg:     reg,
		watched: map[string]func(){},
		stores: map[string]*Store{
			LocalHostID: localStore,
			pairedID:    pairedStore,
		},
		last: -1,
		alert: func(a Alert) {
			mu.Lock()
			got = append(got, a)
			mu.Unlock()
		},
	}
	stopLocal := n.watch(LocalHostID, localStore)
	stopPaired := n.watch(pairedID, pairedStore)
	alerts := func() []Alert {
		mu.Lock()
		defer mu.Unlock()
		out := make([]Alert, len(got))
		copy(out, got)
		return out
	}
	stop := func() {
		stopLocal()
		stopPaired()
		reg.Close()
	}
	return n, localStore, pairedStore, alerts, stop
}

func pushDedupSnap(s *Store, connected, live, herdrOnline bool, ws Workspace, tabs []Tab, panes []Pane, mutedWS map[string]bool) {
	s.update(func(st *State) {
		st.Connected = connected
		st.Live = live
		st.HerdrOnline = herdrOnline
		st.Muted = mutedWS
		st.Snapshot = Snapshot{
			Workspaces: []Workspace{ws},
			Tabs:       tabs,
			Panes:      panes,
		}
		st.Seq++
	})
}

func waitForAlerts(t *testing.T, alerts func() []Alert, want int) []Alert {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := alerts(); len(got) >= want {
			return got
		}
		time.Sleep(15 * time.Millisecond)
	}
	return alerts()
}

func settleNoMoreAlerts(alerts func() []Alert) []Alert {
	// Wait past doneSettle + lastWordsDelay + fetchLastWords HTTP timeout so any duplicate would land.
	time.Sleep(250 * time.Millisecond)
	return alerts()
}

func TestPaneMeshKeyAndParseSnapshot(t *testing.T) {
	snap := ParseSnapshot(map[string]any{
		"panes": []any{
			map[string]any{"pane_id": "hc:t1", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "t1", "machine_id": "core-b"},
			map[string]any{"pane_id": "hc:2.100/t1", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "2.100/t1", "machine_id": "core-b"},
			map[string]any{"pane_id": "hc:t2", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "t2"},
			map[string]any{"pane_id": "hc:t3", "workspace_id": "w1", "tab_id": "t1", "machine_id": "core-b"},
			map[string]any{"pane_id": "hc:/t4", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "/t4", "machine_id": "core-b"},
			map[string]any{"pane_id": "hc:2.100/", "workspace_id": "w1", "tab_id": "t1", "terminal_id": "2.100/", "machine_id": "core-b"},
		},
	})
	if len(snap.Panes) != 6 {
		t.Fatalf("panes = %d, want 6", len(snap.Panes))
	}
	if k, own, ok := snap.Panes[0].MeshKey(); !ok || !own || k != "core-b|t1" {
		t.Fatalf("own pane MeshKey = (%q, %v, %v), want (core-b|t1, true, true)", k, own, ok)
	}
	if k, own, ok := snap.Panes[1].MeshKey(); !ok || own || k != "core-b|t1" {
		t.Fatalf("ssh mirror MeshKey = (%q, %v, %v), want (core-b|t1, false, true)", k, own, ok)
	}
	for i := 2; i < 6; i++ {
		if k, own, ok := snap.Panes[i].MeshKey(); ok {
			t.Fatalf("pane %d MeshKey = (%q, %v, %v), want ok=false", i, k, own, ok)
		}
	}
}

func TestNotifierDedupSSHMirroredByPairedHost(t *testing.T) {
	_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
	defer stop()

	localWS := Workspace{ID: "hc:ws-remote", Label: "lolr-orion", Machine: "2.100"}
	pairedWS := Workspace{ID: "hc:ws-local", Label: "lolr-orion"}
	tabs := []Tab{{ID: "hc:tab3", WorkspaceID: "hc:ws-local", Number: 3}}
	localTabs := []Tab{{ID: "hc:tab3-r", WorkspaceID: "hc:ws-remote", Number: 3}}

	localPane := func(st AgentStatus) Pane {
		return Pane{ID: "hc:2.100/t1", WorkspaceID: localWS.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: st}
	}
	pairedPane := func(st AgentStatus) Pane {
		return Pane{ID: "hc:t1", WorkspaceID: pairedWS.ID, TabID: tabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: st}
	}

	// Prime both stores with working.
	pushDedupSnap(pairedStore, true, true, true, pairedWS, tabs, []Pane{pairedPane(StatusWorking)}, nil)
	pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{localPane(StatusWorking)}, nil)

	// Transition both to done (local first, matching a faster SSH mirror update).
	pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{localPane(StatusDone)}, nil)
	pushDedupSnap(pairedStore, true, true, true, pairedWS, tabs, []Pane{pairedPane(StatusDone)}, nil)

	waitForAlerts(t, alerts, 1)
	got := settleNoMoreAlerts(alerts)
	if len(got) != 1 {
		t.Fatalf("done alerts = %d (%+v), want 1 from paired host", len(got), got)
	}
	if got[0].HostID != "a7642e7536053c8a" || got[0].PaneID != "hc:t1" || got[0].MeshKey != "core-2-100|t1" {
		t.Fatalf("unexpected alert: %+v", got[0])
	}
	if !strings.Contains(got[0].Subtitle, "2.100") {
		t.Fatalf("expected paired host label in subtitle, got %q", got[0].Subtitle)
	}

	// Also verify blocked (needs input / approval) only fires once from paired host.
	pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{localPane(StatusBlocked)}, nil)
	pushDedupSnap(pairedStore, true, true, true, pairedWS, tabs, []Pane{pairedPane(StatusBlocked)}, nil)

	waitForAlerts(t, alerts, 2)
	got = settleNoMoreAlerts(alerts)
	if len(got) != 2 {
		t.Fatalf("total alerts after blocked = %d (%+v), want 2", len(got), got)
	}
	if got[1].HostID != "a7642e7536053c8a" || !got[1].NeedsYou || !strings.Contains(got[1].Subtitle, "2.100") {
		t.Fatalf("unexpected blocked alert: %+v", got[1])
	}
}

func TestNotifierDedupRenamedPairedHostLabel(t *testing.T) {
	_, localStore, pairedStore, alerts, stop := newDedupRig(t, "Office Linux")
	defer stop()

	localWS := Workspace{ID: "hc:ws-r", Label: "lolr-orion", Machine: "2.100"}
	pairedWS := Workspace{ID: "hc:ws-l", Label: "lolr-orion"}
	localTabs := []Tab{{ID: "hc:t-r", WorkspaceID: localWS.ID, Number: 3}}
	pairedTabs := []Tab{{ID: "hc:t-l", WorkspaceID: pairedWS.ID, Number: 3}}

	localPane := func(st AgentStatus) Pane {
		return Pane{ID: "hc:2.100/t1", WorkspaceID: localWS.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "build", AgentStatus: st}
	}
	pairedPane := func(st AgentStatus) Pane {
		return Pane{ID: "hc:t1", WorkspaceID: pairedWS.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "build", AgentStatus: st}
	}

	pushDedupSnap(pairedStore, true, true, true, pairedWS, pairedTabs, []Pane{pairedPane(StatusWorking)}, nil)
	pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{localPane(StatusWorking)}, nil)
	pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{localPane(StatusDone)}, nil)
	pushDedupSnap(pairedStore, true, true, true, pairedWS, pairedTabs, []Pane{pairedPane(StatusDone)}, nil)

	waitForAlerts(t, alerts, 1)
	got := settleNoMoreAlerts(alerts)
	if len(got) != 1 {
		t.Fatalf("alerts = %d (%+v), want 1", len(got), got)
	}
	if got[0].HostID != "a7642e7536053c8a" || !strings.Contains(got[0].Subtitle, "Office Linux") {
		t.Fatalf("expected renamed paired host alert, got %+v", got[0])
	}
}

func TestNotifierSSHFiresWhenPairedHostUnavailable(t *testing.T) {
	cases := []struct {
		name        string
		connected   bool
		live        bool
		herdrOnline bool
		includePane bool
	}{
		{name: "disconnected", connected: false, live: true, herdrOnline: true, includePane: true},
		{name: "not-live", connected: true, live: false, herdrOnline: true, includePane: true},
		{name: "herdr-offline", connected: true, live: true, herdrOnline: false, includePane: true},
		{name: "pane-missing", connected: true, live: true, herdrOnline: true, includePane: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
			defer stop()

			localWS := Workspace{ID: "hc:ws-r", Label: "lolr-orion", Machine: "2.100"}
			pairedWS := Workspace{ID: "hc:ws-l", Label: "lolr-orion"}
			localTabs := []Tab{{ID: "hc:t-r", WorkspaceID: localWS.ID, Number: 3}}
			pairedTabs := []Tab{{ID: "hc:t-l", WorkspaceID: pairedWS.ID, Number: 3}}

			var pairedPanes []Pane
			if tc.includePane {
				pairedPanes = []Pane{{ID: "hc:t1", WorkspaceID: pairedWS.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusWorking}}
			}
			pushDedupSnap(pairedStore, tc.connected, tc.live, tc.herdrOnline, pairedWS, pairedTabs, pairedPanes, nil)
			pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{
				{ID: "hc:2.100/t1", WorkspaceID: localWS.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusWorking},
			}, nil)
			pushDedupSnap(localStore, true, true, true, localWS, localTabs, []Pane{
				{ID: "hc:2.100/t1", WorkspaceID: localWS.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusDone},
			}, nil)

			got := waitForAlerts(t, alerts, 1)
			if len(got) != 1 || got[0].HostID != LocalHostID || got[0].PaneID != "hc:2.100/t1" {
				t.Fatalf("expected fallback SSH alert, got %+v", got)
			}
		})
	}
}

func TestNotifierKeepsDistinctMachinesAndPanes(t *testing.T) {
	t.Run("same-terminal-and-workspace-different-cores", func(t *testing.T) {
		_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
		defer stop()

		wsLocal := Workspace{ID: "hc:ws1", Label: "my-app"}
		wsPaired := Workspace{ID: "hc:ws1", Label: "my-app"}
		tabs := []Tab{{ID: "hc:tab1", WorkspaceID: "hc:ws1", Number: 1}}

		pushDedupSnap(localStore, true, true, true, wsLocal, tabs, []Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws1", TabID: "hc:tab1", TerminalID: "t1", MachineID: "core-mac", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(pairedStore, true, true, true, wsPaired, tabs, []Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws1", TabID: "hc:tab1", TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, tabs, []Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws1", TabID: "hc:tab1", TerminalID: "t1", MachineID: "core-mac", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)
		pushDedupSnap(pairedStore, true, true, true, wsPaired, tabs, []Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws1", TabID: "hc:tab1", TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)

		got := waitForAlerts(t, alerts, 2)
		if len(got) != 2 {
			t.Fatalf("expected 2 alerts for distinct machines, got %d (%+v)", len(got), got)
		}
	})

	t.Run("same-terminal-number-distinct-ssh-and-paired-cores", func(t *testing.T) {
		_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
		defer stop()

		wsLocal := Workspace{ID: "hc:ws-other", Label: "my-app", Machine: "other"}
		wsPaired := Workspace{ID: "hc:ws-paired", Label: "my-app"}
		localTabs := []Tab{{ID: "hc:tab-o", WorkspaceID: wsLocal.ID, Number: 1}}
		pairedTabs := []Tab{{ID: "hc:tab-p", WorkspaceID: wsPaired.ID, Number: 1}}

		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
			{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
			{ID: "hc:other/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "other/t1", MachineID: "core-other", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
			{ID: "hc:other/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "other/t1", MachineID: "core-other", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)
		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
			{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)

		got := waitForAlerts(t, alerts, 2)
		if len(got) != 2 {
			t.Fatalf("expected 2 alerts for distinct remote cores, got %d (%+v)", len(got), got)
		}
	})

	t.Run("same-machine-two-panes", func(t *testing.T) {
		_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
		defer stop()

		wsLocal := Workspace{ID: "hc:ws-r", Label: "my-app", Machine: "2.100"}
		wsPaired := Workspace{ID: "hc:ws-l", Label: "my-app"}
		localTabs := []Tab{{ID: "hc:t1r", WorkspaceID: wsLocal.ID, Number: 1}, {ID: "hc:t2r", WorkspaceID: wsLocal.ID, Number: 2}}
		pairedTabs := []Tab{{ID: "hc:t1l", WorkspaceID: wsPaired.ID, Number: 1}, {ID: "hc:t2l", WorkspaceID: wsPaired.ID, Number: 2}}

		makeLocal := func(st AgentStatus) []Pane {
			return []Pane{
				{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "one", AgentStatus: st},
				{ID: "hc:2.100/t2", WorkspaceID: wsLocal.ID, TabID: localTabs[1].ID, TerminalID: "2.100/t2", MachineID: "core-2-100", Agent: "claude", TurnTitle: "two", AgentStatus: st},
			}
		}
		makePaired := func(st AgentStatus) []Pane {
			return []Pane{
				{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "one", AgentStatus: st},
				{ID: "hc:t2", WorkspaceID: wsPaired.ID, TabID: pairedTabs[1].ID, TerminalID: "t2", MachineID: "core-2-100", Agent: "claude", TurnTitle: "two", AgentStatus: st},
			}
		}

		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, makePaired(StatusWorking), nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, makeLocal(StatusWorking), nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, makeLocal(StatusDone), nil)
		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, makePaired(StatusDone), nil)

		waitForAlerts(t, alerts, 2)
		got := settleNoMoreAlerts(alerts)
		if len(got) != 2 {
			t.Fatalf("expected 2 alerts (one per pane), got %d (%+v)", len(got), got)
		}
		for _, a := range got {
			if a.HostID != "a7642e7536053c8a" {
				t.Fatalf("expected paired host alert, got %+v", a)
			}
		}
	})

	t.Run("missing-machine-id-does-not-suppress", func(t *testing.T) {
		_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
		defer stop()

		wsLocal := Workspace{ID: "hc:ws-r", Label: "2.100", Machine: "2.100"}
		wsPaired := Workspace{ID: "hc:ws-l", Label: "2.100"}
		localTabs := []Tab{{ID: "hc:tr", WorkspaceID: wsLocal.ID, Number: 1}}
		pairedTabs := []Tab{{ID: "hc:tl", WorkspaceID: wsPaired.ID, Number: 1}}

		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
			{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
			{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
		}, nil)
		pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
			{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)
		pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
			{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
		}, nil)

		got := waitForAlerts(t, alerts, 2)
		if len(got) != 2 {
			t.Fatalf("expected 2 alerts without machine_id, got %d (%+v)", len(got), got)
		}
	})
}

func TestNotifierMirroredRespectsOwnerMute(t *testing.T) {
	_, localStore, pairedStore, alerts, stop := newDedupRig(t, "2.100")
	defer stop()

	wsLocal := Workspace{ID: "hc:ws-r", Label: "lolr-orion", Machine: "2.100"}
	wsPaired := Workspace{ID: "hc:ws-l", Label: "lolr-orion"}
	localTabs := []Tab{{ID: "hc:tr", WorkspaceID: wsLocal.ID, Number: 1}}
	pairedTabs := []Tab{{ID: "hc:tl", WorkspaceID: wsPaired.ID, Number: 1}}
	muted := map[string]bool{wsPaired.ID: true}

	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
		{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
	}, muted)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
		{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusWorking},
	}, nil)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
		{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
	}, nil)
	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
		{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "task", AgentStatus: StatusDone},
	}, muted)

	if got := settleNoMoreAlerts(alerts); len(got) != 0 {
		t.Fatalf("muted owner leaked %d alert(s): %+v", len(got), got)
	}
}

func TestNotifierStartNotifierEndToEnd(t *testing.T) {
	oldSettle, oldDelay := doneSettle, lastWordsDelay
	doneSettle = 30 * time.Millisecond
	lastWordsDelay = 10 * time.Millisecond
	t.Cleanup(func() { doneSettle, lastWordsDelay = oldSettle, oldDelay })

	pairedID := "a7642e7536053c8a"
	reg := NewRegistry("http://127.0.0.1:1", dedupFakeRemote{
		hosts: []RemoteHost{{ID: pairedID, Label: "2.100"}},
	}, nil)
	defer reg.Close()

	var mu sync.Mutex
	var got []Alert
	n := StartNotifier(reg, func(a Alert) {
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
	}, nil)
	defer n.Stop()

	deadline := time.Now().Add(2 * time.Second)
	var localStore, pairedStore *Store
	for time.Now().Before(deadline) {
		n.mu.Lock()
		localStore = n.stores[LocalHostID]
		pairedStore = n.stores[pairedID]
		n.mu.Unlock()
		if localStore != nil && pairedStore != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if localStore == nil || pairedStore == nil {
		t.Fatalf("stores not registered: local=%v paired=%v", localStore, pairedStore)
	}

	wsLocal := Workspace{ID: "hc:ws-r", Label: "lolr-orion", Machine: "2.100"}
	wsPaired := Workspace{ID: "hc:ws-l", Label: "lolr-orion"}
	localTabs := []Tab{{ID: "hc:tr", WorkspaceID: wsLocal.ID, Number: 3}}
	pairedTabs := []Tab{{ID: "hc:tl", WorkspaceID: wsPaired.ID, Number: 3}}

	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
		{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusWorking},
	}, nil)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
		{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusWorking},
	}, nil)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{
		{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusDone},
	}, nil)
	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{
		{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", TurnTitle: "hello", AgentStatus: StatusDone},
	}, nil)

	alerts := func() []Alert {
		mu.Lock()
		defer mu.Unlock()
		out := make([]Alert, len(got))
		copy(out, got)
		return out
	}
	waitForAlerts(t, alerts, 1)
	res := settleNoMoreAlerts(alerts)
	if len(res) != 1 || res[0].HostID != pairedID || !strings.Contains(res[0].Subtitle, "2.100") {
		t.Fatalf("StartNotifier alerts = %+v, want 1 paired alert", res)
	}
}

func TestNotifierCountBadgeDedup(t *testing.T) {
	pairedID := "a7642e7536053c8a"
	reg := NewRegistry("http://127.0.0.1:1", dedupFakeRemote{
		hosts: []RemoteHost{{ID: pairedID, Label: "2.100"}},
	}, nil)
	localStore := newDedupTestStore(LocalHostID)
	pairedStore := newDedupTestStore(pairedID)
	reg.mu.Lock()
	reg.stores[LocalHostID] = localStore
	reg.stores[pairedID] = pairedStore
	reg.mu.Unlock()
	defer reg.Close()

	var mu sync.Mutex
	badges := []int{}
	n := &Notifier{
		reg:     reg,
		watched: map[string]func(){},
		stores: map[string]*Store{
			LocalHostID: localStore,
			pairedID:    pairedStore,
		},
		last: -1,
		badge: func(c int) {
			mu.Lock()
			badges = append(badges, c)
			mu.Unlock()
		},
	}
	lastBadge := func() int {
		mu.Lock()
		defer mu.Unlock()
		if len(badges) == 0 {
			return -1
		}
		return badges[len(badges)-1]
	}

	wsLocal := Workspace{ID: "hc:ws-r", Label: "lolr-orion", Machine: "2.100"}
	wsPaired := Workspace{ID: "hc:ws-l", Label: "lolr-orion"}
	localTabs := []Tab{{ID: "hc:tr", WorkspaceID: wsLocal.ID, Number: 1}}
	pairedTabs := []Tab{{ID: "hc:tl", WorkspaceID: wsPaired.ID, Number: 1}}
	localBlocked := Pane{ID: "hc:2.100/t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "2.100/t1", MachineID: "core-2-100", Agent: "claude", AgentStatus: StatusBlocked}
	pairedBlocked := Pane{ID: "hc:t1", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t1", MachineID: "core-2-100", Agent: "claude", AgentStatus: StatusBlocked}

	// Dual SSH + paired host both reporting the same blocked terminal -> badge 1.
	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{pairedBlocked}, nil)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{localBlocked}, nil)
	n.countBadge()
	if got := lastBadge(); got != 1 {
		t.Fatalf("dual SSH+paired blocked badge = %d, want 1", got)
	}

	// Paired host disconnected while retaining its stale blocked snapshot -> still 1.
	pushDedupSnap(pairedStore, false, true, true, wsPaired, pairedTabs, []Pane{pairedBlocked}, nil)
	n.countBadge()
	if got := lastBadge(); got != 1 {
		t.Fatalf("paired disconnected (stale snapshot) badge = %d, want 1", got)
	}

	// Paired host disconnected with empty snapshot -> local SSH still counts as 1.
	pushDedupSnap(pairedStore, false, false, true, wsPaired, nil, nil, nil)
	n.countBadge()
	if got := lastBadge(); got != 1 {
		t.Fatalf("paired disconnected (empty snapshot) badge = %d, want 1", got)
	}

	// Paired host reconnects with its own distinct blocked terminal -> badge 2.
	pairedOther := Pane{ID: "hc:t2", WorkspaceID: wsPaired.ID, TabID: pairedTabs[0].ID, TerminalID: "t2", MachineID: "core-2-100", Agent: "claude", AgentStatus: StatusBlocked}
	localOwn := Pane{ID: "hc:t1", WorkspaceID: wsLocal.ID, TabID: localTabs[0].ID, TerminalID: "t1", MachineID: "core-mac", Agent: "claude", AgentStatus: StatusBlocked}
	pushDedupSnap(pairedStore, true, true, true, wsPaired, pairedTabs, []Pane{pairedOther}, nil)
	pushDedupSnap(localStore, true, true, true, wsLocal, localTabs, []Pane{localOwn}, nil)
	n.countBadge()
	if got := lastBadge(); got != 2 {
		t.Fatalf("two distinct blocked machines badge = %d, want 2", got)
	}
}

func TestAlertGateDedupMeshKey(t *testing.T) {
	now := time.Unix(2000, 0)
	g := &AlertGate{Now: func() time.Time { return now }}

	localDone := Alert{Key: "local:hc:2.100/t1:done", MeshKey: "core-2-100|t1", Body: "All tests pass.", Path: "/agents/local/hc%3A2.100%2Ft1"}
	pairedDone := Alert{Key: "a7642e7536053c8a:hc:t1:done", MeshKey: "core-2-100|t1", Body: "Finished", Path: "/agents/a7642e7536053c8a/hc%3At1"}

	if !g.Allow(localDone, "") {
		t.Fatal("first mesh alert refused")
	}
	if g.Allow(pairedDone, "") {
		t.Fatal("duplicate mesh alert within 5s allowed")
	}

	// Mesh keys keep a 15s shown TTL to cover SSH polling jitter even when bodies differ.
	now = now.Add(6 * time.Second)
	if g.Allow(pairedDone, "") {
		t.Fatal("duplicate mesh alert at +6s (within 15s TTL) allowed")
	}
	now = now.Add(8 * time.Second) // +14s total
	if g.Allow(pairedDone, "") {
		t.Fatal("duplicate mesh alert at +14s (within 15s TTL) allowed")
	}
	now = now.Add(2 * time.Second) // +16s total
	if !g.Allow(pairedDone, "") {
		t.Fatal("new words on same mesh pane after 15s refused")
	}

	now = now.Add(30 * time.Second)
	pairedSameBody := pairedDone
	pairedSameBody.Body = "All tests pass."
	if g.Allow(pairedSameBody, "") {
		t.Fatal("duplicate mesh alert with same words within 2min allowed")
	}

	pairedNewBody := pairedDone
	pairedNewBody.Body = "Deployed."
	if !g.Allow(pairedNewBody, "") {
		t.Fatal("new words on same mesh pane after 15s refused")
	}

	blocked := Alert{Key: "a7642e7536053c8a:hc:t1:blocked", MeshKey: "core-2-100|t1", Body: "Approve?", NeedsYou: true, Path: "/agents/a7642e7536053c8a/hc%3At1"}
	if !g.Allow(blocked, "") {
		t.Fatal("blocked alert on same mesh pane refused after done")
	}

	otherCore := Alert{Key: "local:hc:t1:done", MeshKey: "core-mac|t1", Body: "All tests pass.", Path: "/agents/local/hc%3At1"}
	if !g.Allow(otherCore, "") {
		t.Fatal("distinct core with same terminal refused")
	}

	otherPane := Alert{Key: "a7642e7536053c8a:hc:t2:done", MeshKey: "core-2-100|t2", Body: "All tests pass.", Path: "/agents/a7642e7536053c8a/hc%3At2"}
	if !g.Allow(otherPane, "") {
		t.Fatal("distinct pane on same core refused")
	}

	// Focused-pane reconnect race: suppressing the focused paired alert must still
	// stamp the mesh key so the SSH fallback cannot leak a toast immediately after.
	fg := &AlertGate{Now: func() time.Time { return now }}
	if fg.Allow(pairedDone, pairedDone.Path) {
		t.Fatal("focused paired alert allowed")
	}
	if fg.Allow(localDone, pairedDone.Path) {
		t.Fatal("SSH fallback alert leaked after focused paired alert")
	}
	if fg.Allow(localDone, "") {
		t.Fatal("SSH fallback alert leaked within mesh TTL after focused paired alert")
	}

	// Concurrent delivery from local SSH mirror and paired host must allow exactly one.
	cg := &AlertGate{Now: func() time.Time { return now }}
	var wg sync.WaitGroup
	var allowedMu sync.Mutex
	allowed := 0
	for _, al := range []Alert{localDone, pairedDone} {
		wg.Add(1)
		go func(a Alert) {
			defer wg.Done()
			if cg.Allow(a, "") {
				allowedMu.Lock()
				allowed++
				allowedMu.Unlock()
			}
		}(al)
	}
	wg.Wait()
	if allowed != 1 {
		t.Fatalf("concurrent mesh Allow count = %d, want 1", allowed)
	}
}
