package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func hdsAllTestApp(hostIDs ...string) *App {
	a := &App{}
	a.hds.swarms = map[string]*hdsSwarmHost{}
	a.hds.leadHosts = map[string]*hdsLeadHost{}
	a.hds.pinned = map[string][]string{}
	a.hds.later = map[string]map[string]int64{}
	for _, id := range hostIDs {
		a.hds.swarms[id] = &hdsSwarmHost{off: true}
		a.hds.leadHosts[id] = &hdsLeadHost{off: true}
		a.hds.pinned[id] = nil
		a.hds.later[id] = nil
	}
	return a
}

func hdsAllTestHostSel(host herdr.Host, st herdr.State, unreadPanes ...string) hdsSel {
	store := herdr.NewStore(nil)
	act := herdr.NewActivity(store, nil)
	for _, id := range unreadPanes {
		act.MarkUnread(id)
	}
	return hdsSel{
		Host:     &host,
		Store:    store,
		Activity: act,
		State:    st,
	}
}

func hdsAllLiveState(snap herdr.Snapshot, seq uint64) herdr.State {
	return herdr.State{
		Available:   herdr.AvailYes,
		Connected:   true,
		Live:        true,
		HerdrOnline: true,
		Snapshot:    snap,
		Seq:         seq,
	}
}

func hdsAllConvPaneIDs(rows []herdr.Conversation) []string {
	out := make([]string, len(rows))
	for i, cv := range rows {
		out[i] = cv.Pane.ID
	}
	return out
}

func hdsAllContains(slice []string, want string) bool {
	for _, s := range slice {
		if s == want {
			return true
		}
	}
	return false
}

func TestHdsAllHostsDedupSuppressesSSHMirrorWhenPairedLive(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:mac-ws", Label: "alma"},
			{ID: "hc:2.100/ws", Label: "server", Machine: "2.100"},
		},
		Tabs: []herdr.Tab{
			{ID: "hc:mac-tb1", WorkspaceID: "hc:mac-ws", Number: 1, Label: "Local Native Chat"},
			{ID: "hc:2.100/tb1", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Remote Paired Chat"},
		},
		Panes: []herdr.Pane{
			{
				ID: "hc:t1", WorkspaceID: "hc:mac-ws", TabID: "hc:mac-tb1",
				TerminalID: "t1", MachineID: "core-mac",
				Agent: "claude", AgentStatus: herdr.StatusDone, LastActive: now - 1000,
			},
			{
				ID: "hc:2.100/t1", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb1",
				TerminalID: "2.100/t1", MachineID: "core-2100",
				Agent: "codex", AgentStatus: herdr.StatusDone, LastActive: now - 2000,
			},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
		Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Remote Paired Chat"}},
		Panes: []herdr.Pane{
			{
				ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1",
				TerminalID: "t1", MachineID: "core-2100",
				Agent: "codex", AgentStatus: herdr.StatusDone, LastActive: now - 2000,
			},
		},
	}

	hss := []hdsSel{
		// Divergent unread state: SSH mirror on local is unread, paired host copy is already read.
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1), "hc:2.100/t1"),
		hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true, Status: &herdr.TunnelStatus{State: herdr.TunnelReady}}, hdsAllLiveState(remoteSnap, 1)),
	}

	rows := a.hdsAllCollectRows(hss, now)
	localIDs := hdsAllConvPaneIDs(rows[0].list)
	remoteIDs := hdsAllConvPaneIDs(rows[1].list)

	if len(localIDs) != 1 || localIDs[0] != "hc:t1" {
		t.Fatalf("local rows = %v, want [hc:t1] (SSH mirror should be suppressed)", localIDs)
	}
	if len(remoteIDs) != 1 || remoteIDs[0] != "hc:t1" {
		t.Fatalf("paired rows = %v, want [hc:t1]", remoteIDs)
	}
	if rows[1].list[0].Unread {
		t.Fatalf("paired row should keep its own read state")
	}

	owners := hdsAllMeshOwners(hss)
	if got := a.hdsAllUnreadIn(hss, owners, now); got != 0 {
		t.Fatalf("hdsAllUnreadIn = %d, want 0 (suppressed local unread mirror must not count)", got)
	}

	// Verify rendered UI shows "Remote Paired Chat" once (under 2.100) and "Local Native Chat" once (under This Mac).
	pal := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() {
			a.hdsAllPinned(c, pal, hss, rows, now)
			for i := range hss {
				hs, r := hss[i], rows[i]
				ui.Column(c.Key("all:" + hs.Host.ID)).Children(func() {
					a.hdsAllHost(c, pal, hs, r, now)
				})
			}
			a.hdsAllLater(c, pal, hss, rows, now)
			a.hdsAllDone(c, pal, hss, rows, now)
		})
	}, 280, 600)
	tt.Frame()
	if got := len(tt.FindAll("Remote Paired Chat")); got != 2 { // button label + text node for one row
		t.Fatalf("Remote Paired Chat rendered %d nodes (texts=%q), want 2 (1 row, no duplicate)", got, tt.Texts())
	}
	if got := len(tt.FindAll("Local Native Chat")); got != 2 {
		t.Fatalf("Local Native Chat rendered %d nodes (texts=%q), want 2 (1 row)", got, tt.Texts())
	}
}

func TestHdsAllHostsDedupAllSectionsAndUnreadAndActive(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:2.100/ws", Label: "server", Machine: "2.100"}},
		Tabs: []herdr.Tab{
			{ID: "hc:2.100/tb-pin", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Mirrored Pinned"},
			{ID: "hc:2.100/tb-later", WorkspaceID: "hc:2.100/ws", Number: 2, Label: "Mirrored Later"},
			{ID: "hc:2.100/tb-done", WorkspaceID: "hc:2.100/ws", Number: 3, Label: "Mirrored Done"},
			{ID: "hc:2.100/tb-main", WorkspaceID: "hc:2.100/ws", Number: 4, Label: "Mirrored Main"},
			{ID: "hc:2.100/tb-snooze", WorkspaceID: "hc:2.100/ws", Number: 5, Label: "Mirrored Snoozed"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:2.100/t1", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-pin", TerminalID: "2.100/t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:2.100/t2", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-later", TerminalID: "2.100/t2", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:2.100/t3", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-done", TerminalID: "2.100/t3", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:2.100/t4", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-main", TerminalID: "2.100/t4", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			// Local SSH mirror has no ScheduledResume even though paired host snoozed it.
			{ID: "hc:2.100/t5", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-snooze", TerminalID: "2.100/t5", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusBlocked},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb-pin", WorkspaceID: "hc:ws", Number: 1, Label: "Mirrored Pinned"},
			{ID: "hc:tb-later", WorkspaceID: "hc:ws", Number: 2, Label: "Mirrored Later"},
			{ID: "hc:tb-done", WorkspaceID: "hc:ws", Number: 3, Label: "Mirrored Done"},
			{ID: "hc:tb-main", WorkspaceID: "hc:ws", Number: 4, Label: "Mirrored Main"},
			{ID: "hc:tb-snooze", WorkspaceID: "hc:ws", Number: 5, Label: "Mirrored Snoozed"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb-pin", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t2", WorkspaceID: "hc:ws", TabID: "hc:tb-later", TerminalID: "t2", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t3", WorkspaceID: "hc:ws", TabID: "hc:tb-done", TerminalID: "t3", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t4", WorkspaceID: "hc:ws", TabID: "hc:tb-main", TerminalID: "t4", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{
				ID: "hc:t5", WorkspaceID: "hc:ws", TabID: "hc:tb-snooze", TerminalID: "t5", MachineID: "core-2100",
				Agent: "codex", AgentStatus: herdr.StatusBlocked,
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: now + 60_000, Reason: "usage_limit"},
			},
		},
	}

	// Put mirrored tabs in every section on both local and remote.
	a.hds.pinned[herdr.LocalHostID] = []string{"hc:2.100/tb-pin"}
	a.hds.pinned["paired-2100"] = []string{"hc:tb-pin"}
	a.hds.later[herdr.LocalHostID] = map[string]int64{"hc:2.100/tb-later": now + 60_000}
	a.hds.later["paired-2100"] = map[string]int64{"hc:tb-later": now + 60_000}

	localState := hdsAllLiveState(localSnap, 1)
	localState.DoneTabs = map[string]int64{"hc:2.100/tb-done": now - 100}
	remoteState := hdsAllLiveState(remoteSnap, 1)
	remoteState.DoneTabs = map[string]int64{"hc:tb-done": now - 100}

	// User currently has the local SSH mirror route for t4 open.
	a.cv.page = herdr.PaneRoute(herdr.LocalHostID, "hc:2.100/t4")

	// Mark both local mirror and paired host t1 unread; mark local mirror t4 unread while paired t4 is read.
	hss := []hdsSel{
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, localState, "hc:2.100/t1", "hc:2.100/t4"),
		hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true}, remoteState, "hc:t1"),
	}

	rows := a.hdsAllCollectRows(hss, now)

	// Local has 0 native chats left: every section must be empty.
	if len(rows[0].list) != 0 || len(rows[0].pinned) != 0 || len(rows[0].later) != 0 || len(rows[0].done) != 0 {
		t.Fatalf("local should have 0 rows in all sections, got list=%v pinned=%v later=%v done=%v",
			hdsAllConvPaneIDs(rows[0].list), hdsAllConvPaneIDs(rows[0].pinned),
			hdsAllConvPaneIDs(rows[0].later), hdsAllConvPaneIDs(rows[0].done))
	}
	if rows[0].activeTab != "" {
		t.Fatalf("local activeTab = %q, want empty (mirrored pane suppressed)", rows[0].activeTab)
	}
	// Paired host keeps canonical rows in each section (and snoozed t5 stays hidden on both).
	if got := hdsAllConvPaneIDs(rows[1].pinned); len(got) != 1 || got[0] != "hc:t1" {
		t.Fatalf("paired pinned = %v, want [hc:t1]", got)
	}
	if got := hdsAllConvPaneIDs(rows[1].later); len(got) != 1 || got[0] != "hc:t2" {
		t.Fatalf("paired later = %v, want [hc:t2]", got)
	}
	if got := hdsAllConvPaneIDs(rows[1].done); len(got) != 1 || got[0] != "hc:t3" {
		t.Fatalf("paired done = %v, want [hc:t3]", got)
	}
	if got := hdsAllConvPaneIDs(rows[1].list); len(got) != 1 || got[0] != "hc:t4" {
		t.Fatalf("paired list = %v, want [hc:t4]", got)
	}
	// Active route on local's suppressed SSH mirror highlights paired host's canonical row.
	if rows[1].activeTab != "hc:tb-main" {
		t.Fatalf("paired activeTab = %q, want hc:tb-main", rows[1].activeTab)
	}
	// Unread badge counts t1 ONCE (not twice for local+remote, and ignores suppressed local t4).
	if got := a.hdsAllUnreadIn(hss, hdsAllMeshOwners(hss), now); got != 1 {
		t.Fatalf("hdsAllUnreadIn = %d, want 1", got)
	}

	// Render local host section with 0 native rows: shows empty state, no phantom rows.
	pal := theme.Light()
	renderLocal := func() string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(280).Children(func() {
				a.hdsAllHost(c, pal, hss[0], rows[0], now)
			})
		}, 280, 200)
		tt.Frame()
		return strings.Join(tt.Texts(), " | ")
	}
	if got := renderLocal(); !strings.Contains(got, "No agents yet") || strings.Contains(got, "Mirrored") {
		t.Fatalf("empty local host render = %q, want No agents yet and no mirrored rows", got)
	}

	// With unreadOnly on: paired keeps unread pinned t1 and active t4; local stays empty ("All caught up").
	a.hds.unreadOnly = true
	rows = a.hdsAllCollectRows(hss, now)
	if len(rows[0].list) != 0 || len(rows[0].pinned) != 0 || len(rows[0].later) != 0 || len(rows[0].done) != 0 {
		t.Fatalf("unreadOnly local rows should be empty")
	}
	if got := hdsAllConvPaneIDs(rows[1].pinned); len(got) != 1 || got[0] != "hc:t1" {
		t.Fatalf("unreadOnly paired pinned = %v, want [hc:t1]", got)
	}
	if got := hdsAllConvPaneIDs(rows[1].list); len(got) != 1 || got[0] != "hc:t4" {
		t.Fatalf("unreadOnly paired list = %v, want [hc:t4] (active mirrored route keeps canonical row visible)", got)
	}
	if got := renderLocal(); !strings.Contains(got, "All caught up") {
		t.Fatalf("unreadOnly empty local render = %q, want All caught up", got)
	}
}

func TestHdsAllHostsDedupFallbackWhenPairedUnavailable(t *testing.T) {
	const now int64 = 1_700_000_000_000

	makeLocal := func(machineID string) herdr.Snapshot {
		return herdr.Snapshot{
			Workspaces: []herdr.Workspace{{ID: "hc:2.100/ws", Label: "server", Machine: "2.100"}},
			Tabs: []herdr.Tab{
				{ID: "hc:2.100/tb1", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Chat 1"},
				{ID: "hc:2.100/tb2", WorkspaceID: "hc:2.100/ws", Number: 2, Label: "Chat 2"},
			},
			Panes: []herdr.Pane{
				{ID: "hc:2.100/t1", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb1", TerminalID: "2.100/t1", MachineID: machineID, Agent: "claude", AgentStatus: herdr.StatusDone},
				{ID: "hc:2.100/t2", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb2", TerminalID: "2.100/t2", MachineID: machineID, Agent: "claude", AgentStatus: herdr.StatusDone},
			},
		}
	}
	remoteBoth := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Chat 1"},
			{ID: "hc:tb2", WorkspaceID: "hc:ws", Number: 2, Label: "Chat 2"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t2", WorkspaceID: "hc:ws", TabID: "hc:tb2", TerminalID: "t2", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
		},
	}

	cases := []struct {
		name         string
		localMachID  string
		remoteHost   herdr.Host
		remoteState  herdr.State
		wantLocalIDs []string
	}{
		{
			name:        "paired disconnected keeps cached snapshot",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: herdr.State{Available: herdr.AvailYes, Connected: false, Live: true, HerdrOnline: true, Snapshot: remoteBoth, Seq: 1},
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired not live yet",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: herdr.State{Available: herdr.AvailYes, Connected: true, Live: false, HerdrOnline: true, Snapshot: remoteBoth, Seq: 1},
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired herdr offline",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: herdr.State{Available: herdr.AvailYes, Connected: true, Live: true, HerdrOnline: false, Snapshot: remoteBoth, Seq: 1},
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired availability unknown",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: herdr.State{Available: herdr.AvailUnknown, Connected: true, Live: true, HerdrOnline: true, Snapshot: remoteBoth, Seq: 1},
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired tunnel error",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true, Status: &herdr.TunnelStatus{State: herdr.TunnelError}},
			remoteState: hdsAllLiveState(remoteBoth, 1),
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired tunnel closed",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true, Status: &herdr.TunnelStatus{State: herdr.TunnelClosed}},
			remoteState: hdsAllLiveState(remoteBoth, 1),
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired missing t2 only suppresses t1",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: hdsAllLiveState(herdr.Snapshot{
				Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
				Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Chat 1"}},
				Panes:      []herdr.Pane{{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone}},
			}, 1),
			wantLocalIDs: []string{"hc:2.100/t2"},
		},
		{
			name:        "local lacks machine_id",
			localMachID: "",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: hdsAllLiveState(remoteBoth, 1),
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired lacks machine_id",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: hdsAllLiveState(herdr.Snapshot{
				Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
				Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Chat 1"}},
				Panes:      []herdr.Pane{{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "", Agent: "claude", AgentStatus: herdr.StatusDone}},
			}, 1),
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
		{
			name:        "paired orphan pane without tab does not suppress",
			localMachID: "core-2100",
			remoteHost:  herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true},
			remoteState: hdsAllLiveState(herdr.Snapshot{
				Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
				Panes:      []herdr.Pane{{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:missing-tab", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone}},
			}, 1),
			wantLocalIDs: []string{"hc:2.100/t1", "hc:2.100/t2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := hdsAllTestApp(herdr.LocalHostID, tc.remoteHost.ID)
			hss := []hdsSel{
				hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(makeLocal(tc.localMachID), 1)),
				hdsAllTestHostSel(tc.remoteHost, tc.remoteState),
			}
			rows := a.hdsAllCollectRows(hss, now)
			got := hdsAllConvPaneIDs(rows[0].list)
			if len(got) != len(tc.wantLocalIDs) {
				t.Fatalf("local rows = %v, want %v", got, tc.wantLocalIDs)
			}
			for i, want := range tc.wantLocalIDs {
				if got[i] != want {
					t.Fatalf("local rows = %v, want %v", got, tc.wantLocalIDs)
				}
			}
		})
	}
}

func TestHdsAllHostsDedupRenamedHostAndBidirectional(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "host-uuid-99")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:mac", Label: "alma"},
			{ID: "hc:2.100/ws", Label: "srv", Machine: "2.100"},
			{ID: "hc:gpu/ws", Label: "train", Machine: "gpu-box"},
		},
		Tabs: []herdr.Tab{
			{ID: "hc:mac-tb1", WorkspaceID: "hc:mac", Number: 1, Label: "Mac Chat"},
			{ID: "hc:2.100/tb1", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Office Chat"},
			{ID: "hc:gpu/tb1", WorkspaceID: "hc:gpu/ws", Number: 1, Label: "Unpaired SSH Chat"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:mac", TabID: "hc:mac-tb1", TerminalID: "t1", MachineID: "core-mac", Agent: "claude", AgentStatus: herdr.StatusIdle},
			// SSH alias is "2.100" while paired host label is renamed to "Office Linux".
			{ID: "hc:2.100/t1", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb1", TerminalID: "2.100/t1", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle},
			// Unpaired SSH machine must stay visible under local.
			{ID: "hc:gpu/t1", WorkspaceID: "hc:gpu/ws", TabID: "hc:gpu/tb1", TerminalID: "gpu-box/t1", MachineID: "core-gpu", Agent: "claude", AgentStatus: herdr.StatusIdle},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:ws", Label: "srv"},
			{ID: "hc:macbook/ws", Label: "alma", Machine: "macbook"},
		},
		Tabs: []herdr.Tab{
			{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Office Chat"},
			{ID: "hc:macbook/tb1", WorkspaceID: "hc:macbook/ws", Number: 1, Label: "Mac Chat"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle},
			// Bidirectional SSH mirror pointing back to local Mac.
			{ID: "hc:macbook/t1", WorkspaceID: "hc:macbook/ws", TabID: "hc:macbook/tb1", TerminalID: "macbook/t1", MachineID: "core-mac", Agent: "claude", AgentStatus: herdr.StatusIdle},
		},
	}

	hss := []hdsSel{
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1)),
		hdsAllTestHostSel(herdr.Host{ID: "host-uuid-99", Label: "Office Linux", Remote: true}, hdsAllLiveState(remoteSnap, 1)),
	}

	rows := a.hdsAllCollectRows(hss, now)
	localIDs := hdsAllConvPaneIDs(rows[0].list)
	remoteIDs := hdsAllConvPaneIDs(rows[1].list)

	if len(localIDs) != 2 || !hdsAllContains(localIDs, "hc:t1") || !hdsAllContains(localIDs, "hc:gpu/t1") {
		t.Fatalf("local rows = %v, want [hc:t1, hc:gpu/t1]", localIDs)
	}
	if len(remoteIDs) != 1 || remoteIDs[0] != "hc:t1" {
		t.Fatalf("renamed paired host rows = %v, want [hc:t1] (bidirectional mirror should be suppressed)", remoteIDs)
	}
}

func TestHdsAllHostsDedupNoFalseSuppression(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	// Multi-pane tab on local: lead is native (hc:t1), split agent is mirrored (hc:2.100/t9).
	// Plus another mixed tab where lead is mirrored (hc:2.100/t8) and split agent is native (hc:t2).
	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:mac", Label: "alma"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb-native-lead", WorkspaceID: "hc:mac", Number: 1, Label: "Native Lead"},
			{ID: "hc:tb-mirror-lead", WorkspaceID: "hc:mac", Number: 2, Label: "Mirror Lead"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:mac", TabID: "hc:tb-native-lead", TerminalID: "t1", MachineID: "core-mac", Agent: "claude", AgentStatus: herdr.StatusIdle},
			{ID: "hc:2.100/t9", WorkspaceID: "hc:mac", TabID: "hc:tb-native-lead", TerminalID: "2.100/t9", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle},
			{ID: "hc:2.100/t8", WorkspaceID: "hc:mac", TabID: "hc:tb-mirror-lead", TerminalID: "2.100/t8", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusBlocked},
			{ID: "hc:t2", WorkspaceID: "hc:mac", TabID: "hc:tb-mirror-lead", TerminalID: "t2", MachineID: "core-mac", Agent: "codex", AgentStatus: herdr.StatusIdle},
		},
	}
	// Paired host has its own t1 (same terminal_id as local, DIFFERENT machine_id), plus t8 and t9.
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "server"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "Remote t1"},
			{ID: "hc:tb8", WorkspaceID: "hc:ws", Number: 2, Label: "Remote t8"},
			{ID: "hc:tb9", WorkspaceID: "hc:ws", Number: 3, Label: "Remote t9"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusIdle},
			{ID: "hc:t8", WorkspaceID: "hc:ws", TabID: "hc:tb8", TerminalID: "t8", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusBlocked},
			{ID: "hc:t9", WorkspaceID: "hc:ws", TabID: "hc:tb9", TerminalID: "t9", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle},
		},
	}

	localSel := hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1))
	remoteSel := hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true}, hdsAllLiveState(remoteSnap, 1))
	hss := []hdsSel{localSel, remoteSel}

	rows := a.hdsAllCollectRows(hss, now)
	localIDs := hdsAllConvPaneIDs(rows[0].list)
	remoteIDs := hdsAllConvPaneIDs(rows[1].list)

	// Local keeps BOTH native panes (hc:t1 and hc:t2), drops ONLY the two mirrored panes.
	if len(localIDs) != 2 || !hdsAllContains(localIDs, "hc:t1") || !hdsAllContains(localIDs, "hc:t2") {
		t.Fatalf("local rows = %v, want [hc:t1, hc:t2]", localIDs)
	}
	// Paired keeps all three distinct panes (t1, t8, t9); t1 does not collide with local t1.
	if len(remoteIDs) != 3 || !hdsAllContains(remoteIDs, "hc:t1") || !hdsAllContains(remoteIDs, "hc:t8") || !hdsAllContains(remoteIDs, "hc:t9") {
		t.Fatalf("remote rows = %v, want [hc:t1, hc:t8, hc:t9]", remoteIDs)
	}

	// Single-host mode (and hdsConvMemo) must still retain all 4 local rows untouched.
	if owners := hdsAllMeshOwners([]hdsSel{localSel}); owners != nil {
		t.Fatalf("single-host owners = %v, want nil", owners)
	}
	act := localSel.Activity.State()
	singleList := a.hdsConversations(localSel, &act, "")
	if len(singleList) != 4 {
		t.Fatalf("single-host hdsConversations mutated/shortened: len = %d, want 4", len(singleList))
	}

	// Two hosts both serving own=true with the same MachineID+TerminalID (e.g. shared test fake) must not suppress each other.
	sameOwnA := hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(remoteSnap, 2))
	sameOwnB := hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "Studio", Remote: true}, hdsAllLiveState(remoteSnap, 2))
	bothOwn := a.hdsAllCollectRows([]hdsSel{sameOwnA, sameOwnB}, now)
	if len(bothOwn[0].list) != 3 || len(bothOwn[1].list) != 3 {
		t.Fatalf("own=true rows should never suppress each other: got %d and %d", len(bothOwn[0].list), len(bothOwn[1].list))
	}
}

func TestHdsAllHostsDedupThreeHostsActiveSplitAndUnlistedShell(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "boxA", "boxB")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:boxA/ws", Label: "srv", Machine: "boxA"}},
		Tabs: []herdr.Tab{
			{ID: "hc:boxA/tb1", WorkspaceID: "hc:boxA/ws", Number: 1, Label: "BoxA Lead"},
			{ID: "hc:boxA/tb2", WorkspaceID: "hc:boxA/ws", Number: 2, Label: "BoxA Split"},
			{ID: "hc:boxA/tb3", WorkspaceID: "hc:boxA/ws", Number: 3, Label: "BoxA Shell"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:boxA/t1", WorkspaceID: "hc:boxA/ws", TabID: "hc:boxA/tb1", TerminalID: "boxA/t1", MachineID: "core-a", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:boxA/t2", WorkspaceID: "hc:boxA/ws", TabID: "hc:boxA/tb2", TerminalID: "boxA/t2", MachineID: "core-a", Agent: "codex", AgentStatus: herdr.StatusDone},
			// Non-primary plain shell on boxA, mirrored in its own tab on local.
			{ID: "hc:boxA/t3", WorkspaceID: "hc:boxA/ws", TabID: "hc:boxA/tb3", TerminalID: "boxA/t3", MachineID: "core-a", Agent: "", AgentStatus: herdr.StatusIdle},
		},
	}
	boxASnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "srv"}},
		Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "BoxA Multi"}},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-a", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t2", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t2", MachineID: "core-a", Agent: "codex", AgentStatus: herdr.StatusDone},
			// Secondary plain shell in tb1: herdr.Conversations does NOT emit a row for it.
			{ID: "hc:t3", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t3", MachineID: "core-a", Agent: "", AgentStatus: herdr.StatusIdle},
		},
	}
	// boxB has identical terminal_id/tab_id names ("t1", "t2", "hc:tb1") on a different MachineID.
	boxBSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "other"}},
		Tabs:       []herdr.Tab{{ID: "hc:tb1", WorkspaceID: "hc:ws", Number: 1, Label: "BoxB Chat"}},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t1", MachineID: "core-b", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t2", WorkspaceID: "hc:ws", TabID: "hc:tb1", TerminalID: "t2", MachineID: "core-b", Agent: "codex", AgentStatus: herdr.StatusDone},
		},
	}

	hss := []hdsSel{
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1)),
		hdsAllTestHostSel(herdr.Host{ID: "boxA", Label: "Box A", Remote: true}, hdsAllLiveState(boxASnap, 1)),
		hdsAllTestHostSel(herdr.Host{ID: "boxB", Label: "Box B", Remote: true}, hdsAllLiveState(boxBSnap, 1)),
	}

	// Open route points at boxA's lead mirror on local.
	a.cv.page = herdr.PaneRoute(herdr.LocalHostID, "hc:boxA/t1")
	rows := a.hdsAllCollectRows(hss, now)

	// Unlisted secondary shell t3 must NOT be suppressed on local; listed t1 and t2 are suppressed.
	if got := hdsAllConvPaneIDs(rows[0].list); len(got) != 1 || got[0] != "hc:boxA/t3" {
		t.Fatalf("local rows = %v, want [hc:boxA/t3]", got)
	}
	if rows[0].activeTab != "" {
		t.Fatalf("local activeTab = %q, want empty", rows[0].activeTab)
	}
	if rows[1].activeTab != "hc:tb1" {
		t.Fatalf("boxA activeTab = %q, want hc:tb1", rows[1].activeTab)
	}
	if rows[2].activeTab != "" {
		t.Fatalf("boxB activeTab = %q, want empty (must not falsely highlight third host)", rows[2].activeTab)
	}

	// Open route points at boxA's split agent mirror on local -> highlights exact split row on boxA only.
	a.cv.page = herdr.PaneRoute(herdr.LocalHostID, "hc:boxA/t2")
	rows = a.hdsAllCollectRows(hss, now)
	if rows[0].activeTab != "" || rows[1].activeTab != "hc:tb1/hc:t2" || rows[2].activeTab != "" {
		t.Fatalf("split activeTabs = (%q, %q, %q), want (\"\", \"hc:tb1/hc:t2\", \"\")",
			rows[0].activeTab, rows[1].activeTab, rows[2].activeTab)
	}

	// Open route points at unlisted shell mirror on local -> stays active on local.
	a.cv.page = herdr.PaneRoute(herdr.LocalHostID, "hc:boxA/t3")
	rows = a.hdsAllCollectRows(hss, now)
	if rows[0].activeTab != "hc:boxA/tb3" || rows[1].activeTab != "" || rows[2].activeTab != "" {
		t.Fatalf("shell activeTabs = (%q, %q, %q), want (\"hc:boxA/tb3\", \"\", \"\")",
			rows[0].activeTab, rows[1].activeTab, rows[2].activeTab)
	}
}

func TestHdsAllHostsDedupLocalOnlyPinAndLocalSnoozed(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:2.100/ws", Label: "srv", Machine: "2.100"}},
		Tabs: []herdr.Tab{
			{ID: "hc:2.100/tb-pin", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Starred Locally"},
			{ID: "hc:2.100/tb-snz", WorkspaceID: "hc:2.100/ws", Number: 2, Label: "Snoozed Locally"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:2.100/t1", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-pin", TerminalID: "2.100/t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{
				ID: "hc:2.100/t2", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-snz", TerminalID: "2.100/t2", MachineID: "core-2100",
				Agent: "codex", AgentStatus: herdr.StatusBlocked,
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: now + 60_000, Reason: "manual"},
			},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "srv"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb-pin", WorkspaceID: "hc:ws", Number: 1, Label: "Starred Locally"},
			{ID: "hc:tb-snz", WorkspaceID: "hc:ws", Number: 2, Label: "Snoozed Locally"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:ws", TabID: "hc:tb-pin", TerminalID: "t1", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t2", WorkspaceID: "hc:ws", TabID: "hc:tb-snz", TerminalID: "t2", MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusDone},
		},
	}

	// Only the local SSH copy was pinned before pairing; paired copy is unpinned and unsnoozed.
	a.hds.pinned[herdr.LocalHostID] = []string{"hc:2.100/tb-pin"}

	hss := []hdsSel{
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1)),
		hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true}, hdsAllLiveState(remoteSnap, 1)),
	}

	rows := a.hdsAllCollectRows(hss, now)
	if len(rows[0].pinned) != 0 || len(rows[0].list) != 0 {
		t.Fatalf("local should have 0 rows, got pinned=%v list=%v", hdsAllConvPaneIDs(rows[0].pinned), hdsAllConvPaneIDs(rows[0].list))
	}
	if len(rows[1].pinned) != 0 {
		t.Fatalf("paired pinned = %v, want empty", hdsAllConvPaneIDs(rows[1].pinned))
	}
	if got := hdsAllConvPaneIDs(rows[1].list); len(got) != 2 || got[0] != "hc:t1" || got[1] != "hc:t2" {
		t.Fatalf("paired list = %v, want [hc:t1, hc:t2]", got)
	}

	pal := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() {
			a.hdsAllPinned(c, pal, hss, rows, now)
			for i := range hss {
				hs, r := hss[i], rows[i]
				ui.Column(c.Key("all:" + hs.Host.ID)).Children(func() {
					a.hdsAllHost(c, pal, hs, r, now)
				})
			}
		})
	}, 280, 400)
	tt.Frame()
	if tt.HasText("Pinned") {
		t.Fatalf("phantom Pinned section rendered for suppressed local pin: %q", tt.Texts())
	}
	if got := len(tt.FindAll("Starred Locally")); got != 2 {
		t.Fatalf("Starred Locally rendered %d nodes, want 2 (1 row)", got)
	}
	if got := len(tt.FindAll("Snoozed Locally")); got != 2 {
		t.Fatalf("Snoozed Locally rendered %d nodes, want 2 (1 row)", got)
	}
}

func TestHdsAllHostsDedupMoreFoldingAndActiveBeyondCap(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "hc:mac", Label: "alma"},
			{ID: "hc:2.100/ws", Label: "srv", Machine: "2.100"},
		},
		Tabs: []herdr.Tab{
			{ID: "hc:mac-tb1", WorkspaceID: "hc:mac", Number: 1, Label: "Native One"},
			{ID: "hc:mac-tb2", WorkspaceID: "hc:mac", Number: 2, Label: "Native Two"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t1", WorkspaceID: "hc:mac", TabID: "hc:mac-tb1", TerminalID: "t1", MachineID: "core-mac", Agent: "claude", AgentStatus: herdr.StatusIdle, LastActive: now - 1000},
			{ID: "hc:t2", WorkspaceID: "hc:mac", TabID: "hc:mac-tb2", TerminalID: "t2", MachineID: "core-mac", Agent: "claude", AgentStatus: herdr.StatusIdle, LastActive: now - 2000},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "srv"}},
	}
	for i := 1; i <= 10; i++ {
		tid := fmt.Sprintf("t%d", i)
		tab := fmt.Sprintf("tb%d", i)
		lbl := fmt.Sprintf("Remote Chat %d", i)
		ts := now - int64(i)*1000
		localSnap.Tabs = append(localSnap.Tabs, herdr.Tab{ID: "hc:2.100/" + tab, WorkspaceID: "hc:2.100/ws", Number: i, Label: lbl})
		localSnap.Panes = append(localSnap.Panes, herdr.Pane{
			ID: "hc:2.100/" + tid, WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/" + tab,
			TerminalID: "2.100/" + tid, MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle, LastActive: ts,
		})
		remoteSnap.Tabs = append(remoteSnap.Tabs, herdr.Tab{ID: "hc:" + tab, WorkspaceID: "hc:ws", Number: i, Label: lbl})
		remoteSnap.Panes = append(remoteSnap.Panes, herdr.Pane{
			ID: "hc:" + tid, WorkspaceID: "hc:ws", TabID: "hc:" + tab,
			TerminalID: tid, MachineID: "core-2100", Agent: "codex", AgentStatus: herdr.StatusIdle, LastActive: ts,
		})
	}

	// Open the oldest remote chat (t10, beyond hdsAllHostsCap=8) via its suppressed local SSH mirror route.
	a.cv.page = herdr.PaneRoute(herdr.LocalHostID, "hc:2.100/t10")
	hss := []hdsSel{
		hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1)),
		hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true}, hdsAllLiveState(remoteSnap, 1)),
	}
	rows := a.hdsAllCollectRows(hss, now)
	pal := theme.Light()

	// Local Mac should show only its 2 native chats and NO "N more" button.
	ttLocal := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() { a.hdsAllHost(c, pal, hss[0], rows[0], now) })
	}, 280, 600)
	ttLocal.Frame()
	localText := strings.Join(ttLocal.Texts(), " | ")
	if strings.Contains(localText, "more") {
		t.Fatalf("local host unexpectedly folded suppressed SSH mirrors into 'N more': %q", localText)
	}
	if !ttLocal.HasText("Native One") || !ttLocal.HasText("Native Two") {
		t.Fatalf("local host missing native chats: %q", localText)
	}

	// Paired host has 10 chats: 8 shown + active t10 kept visible = 1 hidden ("1 more").
	ttRemote := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() { a.hdsAllHost(c, pal, hss[1], rows[1], now) })
	}, 280, 800)
	ttRemote.Frame()
	if !ttRemote.HasText("Remote Chat 10") {
		t.Fatalf("active chat beyond cap via suppressed mirror route was hidden: %q", ttRemote.Texts())
	}
	if !ttRemote.HasText("1 more") {
		t.Fatalf("paired host expected '1 more' (8 + active t10 shown), got: %q", ttRemote.Texts())
	}
}

func TestHdsAllHostsDedupUnreadParentDoneSnoozeAndMarkAllRead(t *testing.T) {
	const now int64 = 1_700_000_000_000
	a := hdsAllTestApp(herdr.LocalHostID, "paired-2100")

	localSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:2.100/ws", Label: "srv", Machine: "2.100"}},
		Tabs:       []herdr.Tab{{ID: "hc:2.100/tb-real", WorkspaceID: "hc:2.100/ws", Number: 1, Label: "Real Unread"}},
		Panes: []herdr.Pane{
			{ID: "hc:2.100/t-real", WorkspaceID: "hc:2.100/ws", TabID: "hc:2.100/tb-real", TerminalID: "2.100/t-real", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
		},
	}
	remoteSnap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "hc:ws", Label: "srv"}},
		Tabs: []herdr.Tab{
			{ID: "hc:tb-done-coord", WorkspaceID: "hc:ws", Number: 1, Label: "Done Coord"},
			{ID: "hc:tb-done-kid", WorkspaceID: "hc:ws", Number: 2, Label: "Done Kid"},
			{ID: "hc:tb-snz-coord", WorkspaceID: "hc:ws", Number: 3, Label: "Snoozed Coord"},
			{ID: "hc:tb-snz-kid", WorkspaceID: "hc:ws", Number: 4, Label: "Snoozed Kid"},
			{ID: "hc:tb-real", WorkspaceID: "hc:ws", Number: 5, Label: "Real Unread"},
		},
		Panes: []herdr.Pane{
			{ID: "hc:t-done-coord", WorkspaceID: "hc:ws", TabID: "hc:tb-done-coord", TerminalID: "t-done-coord", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t-done-kid", WorkspaceID: "hc:ws", TabID: "hc:tb-done-kid", TerminalID: "t-done-kid", MachineID: "core-2100", Parent: "hc:t-done-coord", Agent: "claude", AgentStatus: herdr.StatusDone},
			{
				ID: "hc:t-snz-coord", WorkspaceID: "hc:ws", TabID: "hc:tb-snz-coord", TerminalID: "t-snz-coord", MachineID: "core-2100",
				Agent: "claude", AgentStatus: herdr.StatusBlocked,
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: now + 60_000, Reason: "usage_limit"},
			},
			{ID: "hc:t-snz-kid", WorkspaceID: "hc:ws", TabID: "hc:tb-snz-kid", TerminalID: "t-snz-kid", MachineID: "core-2100", Parent: "hc:t-snz-coord", Agent: "claude", AgentStatus: herdr.StatusDone},
			{ID: "hc:t-real", WorkspaceID: "hc:ws", TabID: "hc:tb-real", TerminalID: "t-real", MachineID: "core-2100", Agent: "claude", AgentStatus: herdr.StatusDone},
		},
	}

	remoteState := hdsAllLiveState(remoteSnap, 1)
	remoteState.DoneTabs = map[string]int64{"hc:tb-done-coord": now - 100}

	localSel := hdsAllTestHostSel(herdr.Host{ID: herdr.LocalHostID, Label: "This Mac"}, hdsAllLiveState(localSnap, 1), "hc:2.100/t-real")
	remoteSel := hdsAllTestHostSel(herdr.Host{ID: "paired-2100", Label: "2.100", Remote: true}, remoteState, "hc:t-done-kid", "hc:t-snz-kid", "hc:t-real")
	hss := []hdsSel{localSel, remoteSel}

	// Only hc:t-real is visibly unread: Done-parent child, Snoozed-parent child, and suppressed local mirror must not count.
	owners := hdsAllMeshOwners(hss)
	if got := a.hdsAllUnreadIn(hss, owners, now); got != 1 {
		t.Fatalf("hdsAllUnreadIn = %d, want 1", got)
	}
	a.hds.unreadOnly = true
	rows := a.hdsAllCollectRows(hss, now)
	if got := hdsAllConvPaneIDs(rows[1].list); len(got) != 1 || got[0] != "hc:t-real" {
		t.Fatalf("unreadOnly paired list = %v, want [hc:t-real]", got)
	}
	if len(rows[1].done) != 0 || len(rows[1].later) != 0 || len(rows[1].pinned) != 0 {
		t.Fatalf("unreadOnly other paired sections should be empty, got done=%v later=%v pinned=%v",
			hdsAllConvPaneIDs(rows[1].done), hdsAllConvPaneIDs(rows[1].later), hdsAllConvPaneIDs(rows[1].pinned))
	}

	// Mark all as read clears both paired canonical AND suppressed local mirror.
	hdsAllMarkAllReadIn(hss)
	if got := a.hdsAllUnreadIn(hss, owners, now); got != 0 {
		t.Fatalf("after hdsAllMarkAllReadIn, hdsAllUnreadIn = %d, want 0", got)
	}
	// Even if paired host disconnects later, the local SSH mirror must not resurface as unread.
	remoteSel.State.Connected = false
	hssOffline := []hdsSel{localSel, remoteSel}
	if got := a.hdsAllUnreadIn(hssOffline, hdsAllMeshOwners(hssOffline), now); got != 0 {
		t.Fatalf("after disconnect, local fallback mirror resurfaced as unread: %d", got)
	}
}

type hdsAllDedupRemote struct{ hosts []herdr.RemoteHost }

func (f hdsAllDedupRemote) Info() (string, bool, []herdr.RemoteHost, error) {
	return "tok", true, f.hosts, nil
}
func (hdsAllDedupRemote) Status(string) (herdr.TunnelStatus, error) {
	return herdr.TunnelStatus{State: herdr.TunnelReady}, nil
}
func (hdsAllDedupRemote) Connect(string) error   { return nil }
func (hdsAllDedupRemote) Reconnect(string) error { return nil }

func TestHdsAllHostsDedupUx3StepFromSuppressedMirror(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")

	localSnap := map[string]any{
		"workspaces": []any{
			map[string]any{"workspace_id": "hc:mac", "label": "alma"},
			map[string]any{"workspace_id": "hc:2.100/ws", "label": "srv", "machine": "2.100"},
		},
		"tabs": []any{
			map[string]any{"tab_id": "hc:mac-tb1", "workspace_id": "hc:mac", "number": 1, "label": "Mac Native"},
			map[string]any{"tab_id": "hc:2.100/tb1", "workspace_id": "hc:2.100/ws", "number": 1, "label": "Remote One"},
			map[string]any{"tab_id": "hc:2.100/tb2", "workspace_id": "hc:2.100/ws", "number": 2, "label": "Remote Two"},
		},
		"panes": []any{
			map[string]any{"pane_id": "hc:t1", "workspace_id": "hc:mac", "tab_id": "hc:mac-tb1", "terminal_id": "t1", "machine_id": "core-mac", "agent": "claude", "agent_status": "done", "last_active": 3000},
			map[string]any{"pane_id": "hc:2.100/t1", "workspace_id": "hc:2.100/ws", "tab_id": "hc:2.100/tb1", "terminal_id": "2.100/t1", "machine_id": "core-2100", "agent": "codex", "agent_status": "done", "last_active": 2000},
			map[string]any{"pane_id": "hc:2.100/t2", "workspace_id": "hc:2.100/ws", "tab_id": "hc:2.100/tb2", "terminal_id": "2.100/t2", "machine_id": "core-2100", "agent": "codex", "agent_status": "done", "last_active": 1000},
		},
	}
	remoteSnap := map[string]any{
		"workspaces": []any{map[string]any{"workspace_id": "hc:ws", "label": "srv"}},
		"tabs": []any{
			map[string]any{"tab_id": "hc:tb1", "workspace_id": "hc:ws", "number": 1, "label": "Remote One"},
			map[string]any{"tab_id": "hc:tb2", "workspace_id": "hc:ws", "number": 2, "label": "Remote Two"},
		},
		"panes": []any{
			map[string]any{"pane_id": "hc:t1", "workspace_id": "hc:ws", "tab_id": "hc:tb1", "terminal_id": "t1", "machine_id": "core-2100", "agent": "codex", "agent_status": "done", "last_active": 2000},
			map[string]any{"pane_id": "hc:t2", "workspace_id": "hc:ws", "tab_id": "hc:tb2", "terminal_id": "t2", "machine_id": "core-2100", "agent": "codex", "agent_status": "done", "last_active": 1000},
		},
	}
	localMsg, _ := json.Marshal(map[string]any{"type": "snapshot", "snapshot": localSnap})
	remoteMsg, _ := json.Marshal(map[string]any{"type": "snapshot", "snapshot": remoteSnap})

	const remotePrefix = "/api/herdr-remote/tok/paired-2100"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isRemote := strings.HasPrefix(r.URL.Path, remotePrefix)
		p := strings.TrimPrefix(r.URL.Path, remotePrefix)
		if !strings.HasPrefix(p, "/ws/herdr") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"online":true}`))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"herdr","online":true}`))
		if isRemote {
			_ = c.Write(r.Context(), websocket.MessageText, remoteMsg)
		} else {
			_ = c.Write(r.Context(), websocket.MessageText, localMsg)
		}
		_, _, _ = c.Read(r.Context())
	}))
	t.Cleanup(srv.Close)

	a, _ := liveApp()
	defer a.Close()
	a.post = func(func()) {}
	a.settingsTree = map[string]any{}
	reg := herdr.NewRegistry(srv.URL, hdsAllDedupRemote{[]herdr.RemoteHost{{ID: "paired-2100", Label: "2.100"}}}, nil)
	defer reg.Close()
	a.hds.reg = reg
	a.hds.watched = map[string]bool{}
	a.hds.swarms = map[string]*hdsSwarmHost{herdr.LocalHostID: {off: true}, "paired-2100": {off: true}}
	a.hds.leadHosts = map[string]*hdsLeadHost{herdr.LocalHostID: {off: true}, "paired-2100": {off: true}}
	reg.Refresh()

	stLocal, _ := a.hdsWatch(herdr.LocalHostID)
	stRemote, _ := a.hdsWatch("paired-2100")
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if stLocal.State().Live && stRemote.State().Live && len(stLocal.State().Snapshot.Panes) == 3 && len(stRemote.State().Snapshot.Panes) == 2 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("stores never became live: local=%+v remote=%+v", stLocal.State(), stRemote.State())
		}
	}

	a.hdsSetAllHosts(true)
	a.sidebarShown = true
	a.navigate(herdr.PaneRoute(herdr.LocalHostID, "hc:2.100/t1"))

	pal := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		a.ux3Begin()
		sel := a.hdsSelected()
		ui.Column(c).Width(280).Height(600).Children(func() {
			a.hdsFilterButton(c, pal, sel)
			a.hdsHeader(c, pal, sel)
			a.hdsAllList(c, pal, sel)
		})
	}, 280, 600)
	// Two frames: first fills ux3.stepsNext, second rotates it into ux3.steps.
	tt.Frame()
	tt.Frame()

	wantSteps := []ux3Target{
		{Host: herdr.LocalHostID, Pane: "hc:t1"},
		{Host: "paired-2100", Pane: "hc:t1"},
		{Host: "paired-2100", Pane: "hc:t2"},
	}
	if len(a.ux3.steps) != len(wantSteps) {
		t.Fatalf("ux3.steps = %+v, want %+v", a.ux3.steps, wantSteps)
	}
	for i, w := range wantSteps {
		if a.ux3.steps[i] != w {
			t.Fatalf("ux3.steps[%d] = %+v, want %+v", i, a.ux3.steps[i], w)
		}
	}

	// Stepping forward from suppressed local mirror hc:2.100/t1 advances from paired-2100/hc:t1 to paired-2100/hc:t2.
	if !a.ux3Step(1) {
		t.Fatal("ux3Step(+1) returned false")
	}
	if got := a.cvRoute(); got != herdr.PaneRoute("paired-2100", "hc:t2") {
		t.Fatalf("ux3Step(+1) navigated to %q, want %q", got, herdr.PaneRoute("paired-2100", "hc:t2"))
	}

	// Stepping backward from suppressed local mirror hc:2.100/t1 moves from paired-2100/hc:t1 to local/hc:t1.
	a.navigate(herdr.PaneRoute(herdr.LocalHostID, "hc:2.100/t1"))
	if !a.ux3Step(-1) {
		t.Fatal("ux3Step(-1) returned false")
	}
	if got := a.cvRoute(); got != herdr.PaneRoute(herdr.LocalHostID, "hc:t1") {
		t.Fatalf("ux3Step(-1) navigated to %q, want %q", got, herdr.PaneRoute(herdr.LocalHostID, "hc:t1"))
	}

	// Verify hdsHeader unread count and hdsMoreMenu "Mark all as read" stay aligned in All computers mode:
	// 1. Only a suppressed local SSH mirror is unread -> unread count is 0, no "Mark all as read" in More menu.
	actLocal := reg.Activity(herdr.LocalHostID)
	actRemote := reg.Activity("paired-2100")
	actLocal.MarkUnread("hc:2.100/t1")
	a.hds.moreMenu = true
	tt.Frame()
	if got := a.hdsAllUnreadCount(a.hdsSelected(), time.Now().UnixMilli()); got != 0 {
		t.Fatalf("suppressed-only unread count = %d, want 0", got)
	}
	if tt.HasText(ux42MarkAllLabel()) {
		t.Fatalf("More menu offered %q when only suppressed SSH mirror was unread: %q", ux42MarkAllLabel(), tt.Texts())
	}

	// 2. Paired host has an unread chat (selected local host has 0 native unread) -> count is 1, More menu offers "Mark all as read" and clears both hosts.
	actRemote.MarkUnread("hc:t1")
	tt.Frame()
	if got := a.hdsAllUnreadCount(a.hdsSelected(), time.Now().UnixMilli()); got != 1 {
		t.Fatalf("paired unread count = %d, want 1", got)
	}
	if err := tt.Click(ux42MarkAllLabel()); err != nil {
		t.Fatalf("More menu missing %q in All computers: %v (texts=%q)", ux42MarkAllLabel(), err, tt.Texts())
	}
	tt.Frame()
	if got := a.hdsAllUnreadCount(a.hdsSelected(), time.Now().UnixMilli()); got != 0 {
		t.Fatalf("after Mark all as read, unread count = %d, want 0", got)
	}
	if ids := hdsUnreadPanes(hdsSel{Host: &herdr.Host{ID: herdr.LocalHostID}, Store: stLocal, Activity: actLocal, State: stLocal.State()}); len(ids) != 0 {
		t.Fatalf("local suppressed mirror stayed unread after Mark all as read: %v", ids)
	}
}
