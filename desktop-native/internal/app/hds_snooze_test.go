package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestSnoozeCountdownFormatting(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "soon"},
		{400 * time.Millisecond, "1s"},
		{32 * time.Second, "32s"},
		{45 * time.Minute, "45m"},
		{2*time.Hour + 15*time.Minute, "2h 15m"},
		{3 * time.Hour, "3h"},
		{27 * time.Hour, "1d 3h"},
		{48 * time.Hour, "2d"},
	}
	for _, c := range cases {
		if got := snoozeCountdown(now.Add(c.d), now); got != c.want {
			t.Errorf("snoozeCountdown(+%v) = %q, want %q", c.d, got, c.want)
		}
	}
	if tick := snoozeNextTick(now.Add(45*time.Second), now); tick != time.Second {
		t.Errorf("tick <2m = %v, want 1s", tick)
	}
	if tick := snoozeNextTick(now.Add(15*time.Minute), now); tick != 15*time.Second {
		t.Errorf("tick >=2m = %v, want 15s", tick)
	}
}

func TestHdsSplitSnoozedAndMergeOrder(t *testing.T) {
	now := time.Now()
	nowMs := now.UnixMilli()
	later := now.Add(2 * time.Hour).UnixMilli()
	sooner := now.Add(20 * time.Minute).UnixMilli()

	list := []herdr.Conversation{
		{
			Tab:   herdr.Tab{ID: "t-later", WorkspaceID: "w1", Label: "Later"},
			Pane:  herdr.Pane{ID: "p-later", TabID: "t-later", WorkspaceID: "w1", Agent: "codex", AgentStatus: herdr.StatusBlocked, ScheduledResume: &herdr.PaneScheduledResume{SendAt: later, Text: "Continue", Reason: "usage_limit"}},
			Title: "Later",
		},
		{
			Tab:   herdr.Tab{ID: "t-work", WorkspaceID: "w1", Label: "Working"},
			Pane:  herdr.Pane{ID: "p-work", TabID: "t-work", WorkspaceID: "w1", Agent: "claude", AgentStatus: herdr.StatusWorking},
			Title: "Working",
		},
		{
			Tab:   herdr.Tab{ID: "t-soon", WorkspaceID: "w1", Label: "Sooner"},
			Pane:  herdr.Pane{ID: "p-soon", TabID: "t-soon", WorkspaceID: "w1", Agent: "codex", AgentStatus: herdr.StatusBlocked, ScheduledResume: &herdr.PaneScheduledResume{SendAt: sooner, Text: "Continue", Auto: true, Reason: "usage_limit"}},
			Title: "Sooner",
		},
	}

	snoozed, rest := hdsSplitSnoozed(list, nowMs)
	if len(snoozed) != 2 || len(rest) != 1 {
		t.Fatalf("split got snoozed=%d rest=%d, want 2 and 1", len(snoozed), len(rest))
	}
	if snoozed[0].Tab.ID != "t-soon" || snoozed[1].Tab.ID != "t-later" {
		t.Fatalf("snoozed order = [%s, %s], want soonest first", snoozed[0].Tab.ID, snoozed[1].Tab.ID)
	}
	if rest[0].Tab.ID != "t-work" {
		t.Fatalf("rest[0] = %s, want t-work", rest[0].Tab.ID)
	}

	// In merged sidebar order, snoozed agents sort after working agents, not at rank 0.
	merged := hdsMergeOrder(list)
	if len(merged) != 3 || merged[0].Lead.Tab.ID != "t-work" {
		t.Fatalf("merged order should place working agent ahead of snoozed blocked agents: got lead %s", merged[0].Lead.Tab.ID)
	}
}

func TestHdsSnoozedWorkerKeepsCoordinatorWorking(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a := New()
	t.Cleanup(a.Close)
	const host = herdr.LocalHostID
	team := hdsSwarmTeam{Lead: "p1", Panes: []string{"p2", "p3"}}
	a.hds.swarms = map[string]*hdsSwarmHost{host: {teams: []hdsSwarmTeam{team}}}
	resume := &herdr.PaneScheduledResume{SendAt: time.Now().Add(time.Hour).UnixMilli(), Auto: true, Reason: "usage_limit"}
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "w"}},
		Tabs: []herdr.Tab{
			{ID: "t1", WorkspaceID: "w", Label: "Coordinator"},
			{ID: "t2", WorkspaceID: "w", Label: "Limited worker"},
			{ID: "t3", WorkspaceID: "w", Label: "Active worker"},
		},
		Panes: []herdr.Pane{
			{ID: "p1", TabID: "t1", WorkspaceID: "w", Agent: "agy", AgentStatus: herdr.StatusWorking},
			{ID: "p2", TabID: "t2", WorkspaceID: "w", Agent: "codex", AgentStatus: herdr.StatusBlocked, BlockedKind: "usage_limit", ScheduledResume: resume},
			{ID: "p3", TabID: "t3", WorkspaceID: "w", Agent: "claude", AgentStatus: herdr.StatusWorking},
		},
	}
	sel := hdsSel{
		Host: &herdr.Host{ID: host}, Store: &herdr.Store{}, Activity: &herdr.Activity{},
		State: herdr.State{Available: herdr.AvailYes, HerdrOnline: true, Live: true, Snapshot: snap},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Size(300, 400).Children(func() { a.hdsNav(c, theme.Light(), sel) })
	}, 300, 400)
	tt.Frame()
	if got := hdsUnitIDs(a.hds.lists.sec.working); got != "t1[t3]" {
		t.Errorf("working units = %q, want coordinator and active worker", got)
	}
	if got := hdsRowIDs(a.hds.lists.split.snoozed); got != "t2" {
		t.Errorf("snoozed rows = %q, want only the limited worker", got)
	}
	for _, tab := range snap.Tabs {
		if err := tt.Click(tab.Label); err != nil {
			t.Errorf("%v; sidebar: %v", err, tt.Texts())
			continue
		}
		if got, want := a.cvRoute(), herdr.PaneRoute(host, herdr.PrimaryPane(snap, tab).ID); got != want {
			t.Errorf("clicking %q opened %q, want %q", tab.Label, got, want)
		}
	}
}

func TestHdsSnoozedWorkerRejoinsOnExpiry(t *testing.T) {
	split := hdsKid("w", "p", herdr.StatusBlocked, 0)
	split.Under = "c"
	split.Pane.ScheduledResume = &herdr.PaneScheduledResume{SendAt: 100}
	rows := []herdr.Conversation{split, hdsConv("c", herdr.StatusWorking), hdsWorker("w", "c", herdr.StatusIdle)}
	var memo hdsSplitMemo
	before := memo.of(rows, 99)
	if got := hdsUnitIDs(hdsUnits(before.snoozed)); got != "w[w/p]" {
		t.Fatalf("snoozed units = %q, want the worker with its split", got)
	}
	after := memo.of(rows, 100)
	if got := hdsUnitIDs(hdsUnits(after.rest)); got != "c[w/p w]" || len(after.snoozed) != 0 {
		t.Fatalf("after expiry: units %q, snoozed %q", got, hdsRowIDs(after.snoozed))
	}
}

func TestHdsSnoozedSectionRendersCountdown(t *testing.T) {
	a := &App{}
	p := theme.Light()
	now := time.Now()
	nowMs := now.UnixMilli()
	sendAt := now.Add(2*time.Hour + 15*time.Minute).UnixMilli()
	snoozed := []herdr.Conversation{
		{
			Tab:   herdr.Tab{ID: "t1", WorkspaceID: "w1", Label: "Refactor billing"},
			Pane:  herdr.Pane{ID: "hc:p1", TabID: "t1", WorkspaceID: "w1", Agent: "codex", AgentStatus: herdr.StatusBlocked, BlockedKind: "usage_limit", ScheduledResume: &herdr.PaneScheduledResume{SendAt: sendAt, Text: "Continue", Auto: true, Reason: "usage_limit"}},
			Title: "Refactor billing",
		},
	}
	sel := hdsSel{
		State: herdr.State{
			Snapshot: herdr.Snapshot{
				Workspaces: []herdr.Workspace{{ID: "w1", Label: "alma"}},
				Tabs:       []herdr.Tab{snoozed[0].Tab},
				Panes:      []herdr.Pane{snoozed[0].Pane},
			},
		},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(260).Children(func() {
			a.hdsSnoozedSection(c, p, sel, snoozed, true, "", nowMs)
		})
	}, 280, 200)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(joined, "Snoozed") || !strings.Contains(joined, "Refactor billing") || !strings.Contains(joined, "2h 15m") {
		t.Fatalf("snoozed section missing expected header/title/countdown: %s", joined)
	}
}

func TestHdsSnoozedRowContextMenuHasHandoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"agents":[],"computers":[]}`))
	}))
	defer srv.Close()

	now := time.Now()
	nowMs := now.UnixMilli()
	sendAt := now.Add(2 * time.Hour).UnixMilli()

	cases := []struct {
		name    string
		host    herdr.Host
		pane    herdr.Pane
		wantRef string
	}{
		{
			name: "live agent pane",
			host: herdr.Host{ID: "local"},
			pane: herdr.Pane{
				ID: "hc:p1", TabID: "t1", WorkspaceID: "w1",
				Agent: "claude", AgentStatus: herdr.StatusBlocked, BlockedKind: "usage_limit",
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: sendAt, Text: "Continue", Auto: true, Reason: "usage_limit"},
			},
			wantRef: "herdr:hc:p1",
		},
		{
			name: "session-only snoozed pane",
			host: herdr.Host{ID: "local"},
			pane: herdr.Pane{
				ID: "hc:p2", TabID: "t1", WorkspaceID: "w1",
				SessionAgent: "claude", SessionKind: "id", SessionID: "s-1",
				AgentStatus: herdr.StatusBlocked, BlockedKind: "usage_limit",
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: sendAt, Text: "Continue", Auto: true, Reason: "usage_limit"},
			},
			wantRef: "herdr:hc:p2",
		},
		{
			name: "remote snoozed pane",
			host: herdr.Host{ID: "mac-studio", Remote: true},
			pane: herdr.Pane{
				ID: "hc:p3", TabID: "t1", WorkspaceID: "w1",
				Agent: "codex", AgentStatus: herdr.StatusBlocked, BlockedKind: "usage_limit",
				ScheduledResume: &herdr.PaneScheduledResume{SendAt: sendAt, Text: "Continue", Auto: true, Reason: "usage_limit"},
			},
			wantRef: "herdr:mac-studio/hc:p3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := &App{ctx: ctx, client: api.NewClient(srv.URL)}
			a.post = func(fn func()) {}
			p := theme.Light()
			snoozed := []herdr.Conversation{{
				Tab:   herdr.Tab{ID: "t1", WorkspaceID: "w1", Label: "Magpie"},
				Pane:  tc.pane,
				Title: "Magpie",
			}}
			host := tc.host
			sel := hdsSel{
				Host:  &host,
				Store: &herdr.Store{},
				State: herdr.State{
					Snapshot: herdr.Snapshot{
						Workspaces: []herdr.Workspace{{ID: "w1", Label: "alma"}},
						Tabs:       []herdr.Tab{snoozed[0].Tab},
						Panes:      []herdr.Pane{tc.pane},
					},
				},
			}
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(260).Children(func() {
					a.hdsSnoozedSection(c, p, sel, snoozed, true, "", nowMs)
				})
				a.hdsCtxMenuView(c, p, sel)
			}, 480, 420)
			tt.Frame()

			row, ok := tt.Find("Magpie")
			if !ok {
				t.Fatalf("snoozed row not found; texts=%v", tt.Texts())
			}
			tt.RightClickAt(row.X+row.W/2, row.Y+row.H/2)
			tt.Frame()
			tt.Frame()

			if !tt.HasText("Hand off…") {
				t.Fatalf("snoozed row context menu missing Hand off…; texts=%v", tt.Texts())
			}
			if !tt.HasText("Resume now") || !tt.HasText("Cancel snooze") {
				t.Fatalf("snoozed row context menu missing snooze actions; texts=%v", tt.Texts())
			}
			if err := tt.Click("Hand off…"); err != nil {
				t.Fatalf("clicking Hand off… failed: %v", err)
			}
			tt.Frame()
			h := &a.leadHub().handoff
			if !h.open || h.from != tc.wantRef {
				t.Fatalf("handoff modal state = (open=%v, from=%q), want (true, %q)", h.open, h.from, tc.wantRef)
			}
		})
	}
}
