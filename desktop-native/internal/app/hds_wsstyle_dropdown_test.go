package app

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdsWsStyleOK(t *testing.T) {
	for _, s := range []string{hdsWsChips, hdsWsCards, hdsWsDeck, hdsWsDropdown} {
		if !hdsWsStyleOK(s) {
			t.Errorf("hdsWsStyleOK(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "list", "grid"} {
		if hdsWsStyleOK(s) {
			t.Errorf("hdsWsStyleOK(%q) = true, want false", s)
		}
	}
}

func TestHdsFoldedSpaces(t *testing.T) {
	spaces := []*herdr.Workspace{nil}
	for i := 1; i <= 14; i++ {
		id := string(rune('a' + i - 1))
		spaces = append(spaces, &herdr.Workspace{ID: id, Label: "ws-" + id})
	}
	ids := func(list []*herdr.Workspace) []string {
		out := make([]string, len(list))
		for i, w := range list {
			out[i] = hdsWsID(w)
		}
		return out
	}

	// Below or equal to limit: no fold.
	shown, hidden := hdsFoldedSpaces(spaces[:5], "", hdsWsChipsFolded)
	if len(shown) != 5 || len(hidden) != 0 {
		t.Fatalf("small list folded: shown=%d hidden=%d", len(shown), len(hidden))
	}

	// Over limit with All selected: first limit shown, rest hidden.
	shown, hidden = hdsFoldedSpaces(spaces, "", hdsWsChipsFolded)
	if len(shown) != hdsWsChipsFolded || len(hidden) != len(spaces)-hdsWsChipsFolded {
		t.Fatalf("folded counts: shown=%d hidden=%d", len(shown), len(hidden))
	}
	if got := ids(shown); !reflect.DeepEqual(got, []string{"", "a", "b", "c", "d", "e", "f", "g", "h"}) {
		t.Fatalf("shown = %v", got)
	}
	if got := ids(hidden); !reflect.DeepEqual(got, []string{"i", "j", "k", "l", "m", "n"}) {
		t.Fatalf("hidden = %v", got)
	}

	// Over limit with a hidden workspace selected: promoted into last visible slot,
	// displaced entry moves to hidden without duplicates.
	shown, hidden = hdsFoldedSpaces(spaces, "m", hdsWsChipsFolded)
	if got := ids(shown); !reflect.DeepEqual(got, []string{"", "a", "b", "c", "d", "e", "f", "g", "m"}) {
		t.Fatalf("shown with selected hidden = %v", got)
	}
	if got := ids(hidden); !reflect.DeepEqual(got, []string{"h", "i", "j", "k", "l", "n"}) {
		t.Fatalf("hidden with selected hidden = %v", got)
	}
}

func TestHdsFilterSpaces(t *testing.T) {
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{
			{ID: "w1", Label: "alma", Folder: "/Users/dev/projects/alma"},
			{ID: "w2", Label: "magpie", Folder: "/Users/dev/projects/magpie", Machine: "win-box"},
			{ID: "w3", Label: "Café-API", Folder: "/srv/cafe-backend"},
		},
	}
	spaces := hdsWsSpaces(snap, hdsSortHerdr)
	host := &herdr.Host{ID: "local", Label: "Mac"}
	ids := func(q string) []string {
		var out []string
		for _, w := range hdsFilterSpaces(spaces, snap, host, "All", q) {
			out = append(out, hdsWsID(w))
		}
		return out
	}

	if got := ids(""); !reflect.DeepEqual(got, []string{"", "w1", "w2", "w3"}) {
		t.Fatalf("empty query = %v", got)
	}
	if got := ids("mag"); !reflect.DeepEqual(got, []string{"w2"}) {
		t.Fatalf("label match = %v", got)
	}
	if got := ids("win-box"); !reflect.DeepEqual(got, []string{"w2"}) {
		t.Fatalf("machine match = %v", got)
	}
	if got := ids("cafe backend"); !reflect.DeepEqual(got, []string{"w3"}) {
		t.Fatalf("accent-folded multi-word folder match = %v", got)
	}
	if got := ids("all"); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("all match = %v", got)
	}
	if got := ids("nonexistent"); len(got) != 0 {
		t.Fatalf("nonexistent = %v, want empty", got)
	}
}

func TestHdsDeckPipRange(t *testing.T) {
	s, e := hdsDeckPipRange(8, 3, hdsWsDeckMaxPips)
	if s != 0 || e != 8 {
		t.Fatalf("small range = (%d, %d), want (0, 8)", s, e)
	}
	s, e = hdsDeckPipRange(30, 0, hdsWsDeckMaxPips)
	if s != 0 || e != hdsWsDeckMaxPips {
		t.Fatalf("start clamp = (%d, %d), want (0, %d)", s, e, hdsWsDeckMaxPips)
	}
	s, e = hdsDeckPipRange(30, 15, hdsWsDeckMaxPips)
	if e-s != hdsWsDeckMaxPips || s > 15 || e <= 15 {
		t.Fatalf("middle window = (%d, %d)", s, e)
	}
	s, e = hdsDeckPipRange(30, 29, hdsWsDeckMaxPips)
	if s != 30-hdsWsDeckMaxPips || e != 30 {
		t.Fatalf("end clamp = (%d, %d), want (%d, 30)", s, e, 30-hdsWsDeckMaxPips)
	}
}

func TestHdsWorkspaceUnread(t *testing.T) {
	a := &App{}
	store := herdr.NewStore(&herdr.Backend{HostID: herdr.LocalHostID})
	sel := hdsSel{Store: store, Activity: herdr.NewActivity(store, nil)}
	snap := &sel.State.Snapshot
	snap.Workspaces = []herdr.Workspace{
		{ID: "main", Label: "main"},
		{ID: "dev", Label: "dev", Also: []string{"old-dev"}},
	}
	snap.Tabs = []herdr.Tab{{ID: "t1", WorkspaceID: "old-dev"}, {ID: "t2", WorkspaceID: "dev"}}
	snap.Panes = []herdr.Pane{
		{ID: "p1", TabID: "t1", WorkspaceID: "old-dev", Agent: "codex", AgentStatus: herdr.StatusDone},
		{ID: "p2", TabID: "t2", WorkspaceID: "dev", Agent: "claude", AgentStatus: herdr.StatusWorking},
	}
	p := theme.Light()
	selected := "main"
	tt := ui.NewTester(func(c *ui.Context) {
		a.hdsWorkspaces(c, p, sel, selected)
	}, 280, 150)
	check := func(green, orange bool) {
		t.Helper()
		tt.Frame()
		img := tt.Image()
		g, o := findMarkPixels(img, hdsEmerald500), findMarkPixels(img, hdsOrange500)
		if (g > 0) != green || (o > 0) != orange {
			t.Fatalf("workspace dots: want green=%v orange=%v, got %d green and %d orange pixels", green, orange, g, o)
		}
	}
	sel.Activity.MarkUnread("p1")
	check(true, false)
	artThumbShot(t, tt, "hds-workspace-unread")
	snap.Panes[1].AgentStatus = herdr.StatusBlocked
	check(false, true)
	snap.Panes[1].AgentStatus = herdr.StatusDone
	sel.Activity.MarkUnread("p2")
	sel.Activity.MarkSeen("p1")
	check(true, false)
	sel.Activity.MarkSeen("p2")
	check(false, false)

	sel.Activity.MarkUnread("p1")
	for _, style := range []string{hdsWsCards, hdsWsDeck, hdsWsDropdown} {
		a.hds.wsStyle = style
		if style == hdsWsDropdown {
			selected = "dev"
		}
		check(true, false)
		artThumbShot(t, tt, "hds-workspace-unread-"+style)
	}
}

func TestHdsWorkspaceHiddenDot(t *testing.T) {
	const now = 1_700_000_000_000
	a := &App{}
	sel := hdsSel{Activity: herdr.NewActivity(herdr.NewStore(&herdr.Backend{}), nil)}
	snap := &sel.State.Snapshot
	snap.Workspaces = []herdr.Workspace{{ID: "dev"}, {ID: "fix"}}
	snap.Panes = []herdr.Pane{
		{ID: "p1", TabID: "t1", WorkspaceID: "dev", Agent: "codex", AgentStatus: herdr.StatusDone},
		{ID: "p2", TabID: "t2", WorkspaceID: "fix", Agent: "claude", AgentStatus: herdr.StatusBlocked},
	}
	sel.Activity.MarkUnread("p1")
	hidden := []*herdr.Workspace{&snap.Workspaces[0], &snap.Workspaces[1]}
	check := func(want herdr.AgentStatus) {
		t.Helper()
		stats := a.hdsWsStats(sel, now)
		if got := hdsWsHiddenDot(hidden, stats); got != want || stats[""].dot != "" {
			t.Fatalf("overflow dot = %q, want %q, All dot = %q", got, want, stats[""].dot)
		}
	}
	check(herdr.StatusBlocked)
	sel.State.Later = map[string]int64{"t2": now + 1}
	check(herdr.StatusDone)
	sel.State.DoneTabs = map[string]int64{"t1": now}
	check("")
	sel.State.DoneTabs = nil
	snap.Panes[0].ScheduledResume = &herdr.PaneScheduledResume{SendAt: now + 1}
	check("")
}

func TestHdsWsStatsAtSnoozed(t *testing.T) {
	const now int64 = 1_700_000_000_000
	snap := herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "w1", Label: "one"}, {ID: "w2", Label: "two"}},
		Tabs: []herdr.Tab{
			{ID: "t1", WorkspaceID: "w1"},
			{ID: "t2", WorkspaceID: "w2"},
		},
		Panes: []herdr.Pane{
			{ID: "p1", WorkspaceID: "w1", TabID: "t1", Agent: "claude", AgentStatus: herdr.StatusBlocked, ScheduledResume: &herdr.PaneScheduledResume{SendAt: now + 60_000}},
			{ID: "p2", WorkspaceID: "w2", TabID: "t2", Agent: "claude", AgentStatus: herdr.StatusBlocked},
		},
	}
	a := &App{}
	st := a.hdsWsStats(hdsSel{State: herdr.State{Snapshot: snap}}, now)
	if st["w1"].dot != "" {
		t.Fatal("snoozed blocked pane should not mark workspace as waiting")
	}
	if st["w2"].dot != herdr.StatusBlocked {
		t.Fatal("active blocked pane should mark workspace as waiting")
	}
	if st[""].tabs != 2 {
		t.Fatalf("all tabs = %d, want 2", st[""].tabs)
	}
}
