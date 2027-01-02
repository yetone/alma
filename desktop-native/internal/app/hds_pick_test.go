package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsPickIn(t *testing.T) {
	cv := func(tab, pane string, st herdr.AgentStatus) herdr.Conversation {
		return herdr.Conversation{Tab: herdr.Tab{ID: tab}, Pane: herdr.Pane{ID: pane, TabID: tab, Agent: "claude", AgentStatus: st}, Key: tab}
	}
	list := []herdr.Conversation{cv("t1", "p1", herdr.StatusDone), cv("t2", "p2", herdr.StatusWorking), cv("t3", "p3", herdr.StatusBlocked)}
	if _, keep := hdsPickIn(list, "p1", ""); !keep {
		t.Fatal("the open one is in the project: keep it")
	}
	if p, _ := hdsPickIn(list, "other", "p1"); p != "p3" {
		t.Fatalf("waiting on you first, got %q", p)
	}
	list[2].Pane.AgentStatus = herdr.StatusDone
	if p, _ := hdsPickIn(list, "other", "p1"); p != "p2" {
		t.Fatalf("then at work, got %q", p)
	}
	list[1].Pane.AgentStatus = herdr.StatusIdle
	if p, _ := hdsPickIn(list, "other", "p3"); p != "p3" {
		t.Fatalf("then the last open there, got %q", p)
	}
	if p, _ := hdsPickIn(list, "other", "gone"); p != "p1" {
		t.Fatalf("then its first when times are unset, got %q", p)
	}
	if p, keep := hdsPickIn(nil, "other", ""); p != "" || keep {
		t.Fatalf("none: empty page, got %q %v", p, keep)
	}
}

// Switching to a workspace without a prior open pane selects its most recent
// conversation by Time (matching the sidebar's newest-first order), skips
// snoozed blocked and sleeping working panes, and prefers the most recent
// among multiple blocked/working panes (X: @DesperateGuts).
func TestHdsPickInAtMostRecentAndSnooze(t *testing.T) {
	const nowMs int64 = 10_000
	mk := func(tab, pane string, st herdr.AgentStatus, tm int64) herdr.Conversation {
		return herdr.Conversation{
			Tab:  herdr.Tab{ID: tab},
			Pane: herdr.Pane{ID: pane, TabID: tab, Agent: "claude", AgentStatus: st},
			Key:  tab,
			Time: tm,
		}
	}

	// Settled chats: newest Time wins over tab order (us[0]).
	settled := []herdr.Conversation{
		mk("t1", "p1", herdr.StatusDone, 1000),
		mk("t2", "p2", herdr.StatusIdle, 5000),
		mk("t3", "p3", herdr.StatusDone, 3000),
	}
	if p, keep := hdsPickInAt(settled, "other", "", nowMs, hdsNoneAway); keep || p != "p2" {
		t.Fatalf("settled newest: got (%q, %v), want (p2, false)", p, keep)
	}

	// Child's newer Time elevates its lead unit.
	withChild := []herdr.Conversation{
		mk("t1", "p1", herdr.StatusDone, 1000),
		{Tab: herdr.Tab{ID: "t1"}, Pane: herdr.Pane{ID: "p1-kid", TabID: "t1", Agent: "claude", AgentStatus: herdr.StatusDone}, Key: "t1/p1-kid", Time: 8000},
		mk("t2", "p2", herdr.StatusDone, 5000),
	}
	if p, _ := hdsPickInAt(withChild, "other", "", nowMs, hdsNoneAway); p != "p1" {
		t.Fatalf("child elevates lead unit: got %q, want p1", p)
	}

	// Multiple blocked panes: pick most recent; ignore snoozed blocked panes.
	blocked := []herdr.Conversation{
		mk("t1", "p1", herdr.StatusBlocked, 2000),
		mk("t2", "p2", herdr.StatusBlocked, 6000),
		{
			Tab:  herdr.Tab{ID: "t3"},
			Pane: herdr.Pane{ID: "p3", TabID: "t3", Agent: "claude", AgentStatus: herdr.StatusBlocked, ScheduledResume: &herdr.PaneScheduledResume{SendAt: nowMs + 60_000}},
			Key:  "t3",
			Time: 9000,
		},
	}
	if p, _ := hdsPickInAt(blocked, "other", "", nowMs, hdsNoneAway); p != "p2" {
		t.Fatalf("newest non-snoozed blocked: got %q, want p2", p)
	}

	// Sleeping working pane is ignored; newer active working pane wins.
	working := []herdr.Conversation{
		{Tab: herdr.Tab{ID: "t1"}, Pane: herdr.Pane{ID: "p1", TabID: "t1", Agent: "claude", AgentStatus: herdr.StatusWorking, Sleeping: true}, Key: "t1", Time: 9000},
		mk("t2", "p2", herdr.StatusWorking, 2000),
		mk("t3", "p3", herdr.StatusWorking, 4000),
	}
	if p, _ := hdsPickInAt(working, "other", "", nowMs, hdsNoneAway); p != "p3" {
		t.Fatalf("newest active working: got %q, want p3", p)
	}

	// Non-snoozed settled unit preferred over newer snoozed unit; falls back to snoozed if all snoozed.
	snoozedMix := []herdr.Conversation{
		{
			Tab:  herdr.Tab{ID: "t1"},
			Pane: herdr.Pane{ID: "p1", TabID: "t1", Agent: "claude", AgentStatus: herdr.StatusIdle, ScheduledResume: &herdr.PaneScheduledResume{SendAt: nowMs + 60_000}},
			Key:  "t1",
			Time: 9000,
		},
		mk("t2", "p2", herdr.StatusIdle, 2000),
	}
	if p, _ := hdsPickInAt(snoozedMix, "other", "", nowMs, hdsNoneAway); p != "p2" {
		t.Fatalf("non-snoozed settled over snoozed: got %q, want p2", p)
	}
	if p, _ := hdsPickInAt(snoozedMix[:1], "other", "", nowMs, hdsNoneAway); p != "p1" {
		t.Fatalf("all snoozed fallback: got %q, want p1", p)
	}
}

func TestHdsPickProjectAutoSelectsNewestAndBoards(t *testing.T) {
	a, _ := liveApp()
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "w1", Label: "alpha"},
			{ID: "w2", Label: "beta"},
			{ID: "w3", Label: "empty"},
		},
		Tabs: []herdr.Tab{
			{ID: "t1", WorkspaceID: "w1"},
			{ID: "t2", WorkspaceID: "w2"},
			{ID: "t3", WorkspaceID: "w2"},
		},
		Panes: []herdr.Pane{
			{ID: "p1", TabID: "t1", WorkspaceID: "w1", Agent: "claude", AgentStatus: herdr.StatusIdle, LastActive: 1000},
			{ID: "p2-old", TabID: "t2", WorkspaceID: "w2", Agent: "claude", AgentStatus: herdr.StatusIdle, LastActive: 2000},
			{ID: "p2-new", TabID: "t3", WorkspaceID: "w2", Agent: "claude", AgentStatus: herdr.StatusIdle, LastActive: 8000},
		},
	}
	sel := hdsSel{
		Host:     &herdr.Host{ID: herdr.LocalHostID},
		Store:    &herdr.Store{},
		Activity: &herdr.Activity{},
		State:    herdr.State{Live: true, HerdrOnline: true, Snapshot: snap},
	}

	// Start on w1's p1, switch to w2 -> automatically opens newest pane p2-new.
	a.navigate(herdr.PaneRoute(herdr.LocalHostID, "p1"))
	a.hds.shownPane = "p1"
	a.hdsNoteShown(herdr.LocalHostID, snap, &snap.Panes[0])
	a.hdsPickProject(sel, "w2")
	if got, want := a.cvRoute(), herdr.PaneRoute(herdr.LocalHostID, "p2-new"); got != want {
		t.Fatalf("switch to w2 route = %q, want %q", got, want)
	}

	// Switch back to w1 -> restores last open pane p1.
	a.hds.shownPane = "p2-new"
	a.hdsPickProject(sel, "w1")
	if got, want := a.cvRoute(), herdr.PaneRoute(herdr.LocalHostID, "p1"); got != want {
		t.Fatalf("switch back to w1 route = %q, want %q", got, want)
	}

	// Switch to empty workspace w3 -> navigates to /agents (never leaves w1's chat open).
	a.hds.shownPane = "p1"
	a.hdsPickProject(sel, "w3")
	if got := a.cvRoute(); got != "/agents" {
		t.Fatalf("switch to empty w3 route = %q, want /agents", got)
	}

	// From Boards (/agents/boards), picking w2 switches to w2's newest pane.
	a.navigate(bdRoute)
	a.hds.shownPane = ""
	a.hdsPickProject(sel, "w2")
	if got, want := a.cvRoute(), herdr.PaneRoute(herdr.LocalHostID, "p2-new"); got != want {
		t.Fatalf("switch from boards to w2 route = %q, want %q", got, want)
	}

	// From Legion (/agents/legion), picking w2 switches to w2's newest pane.
	a.navigate(lgRoute)
	a.hds.shownPane = ""
	a.hdsPickProject(sel, "w2")
	if got, want := a.cvRoute(), herdr.PaneRoute(herdr.LocalHostID, "p2-new"); got != want {
		t.Fatalf("switch from legion to w2 route = %q, want %q", got, want)
	}
}
