package app

import (
	"reflect"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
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
	st := hdsWsStatsOf(snap, now, hdsNoneAway)
	if st["w1"].waiting {
		t.Fatal("snoozed blocked pane should not mark workspace as waiting")
	}
	if !st["w2"].waiting {
		t.Fatal("active blocked pane should mark workspace as waiting")
	}
	if st[""].tabs != 2 {
		t.Fatalf("all tabs = %d, want 2", st[""].tabs)
	}
}
