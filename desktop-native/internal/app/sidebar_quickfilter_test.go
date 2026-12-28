package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdsSideOfHidesTeamTab(t *testing.T) {
	if got := hdsSideOf("/team"); got != hdsSideAlma {
		t.Fatalf("hdsSideOf(/team) = %d, want hdsSideAlma (%d) while Team is hidden from switcher", got, hdsSideAlma)
	}
	if got := hdsSideOf("/chat/abc"); got != hdsSideAlma {
		t.Fatalf("hdsSideOf(/chat/abc) = %d, want hdsSideAlma", got)
	}
	if got := hdsSideOf("/agents/local/pane"); got != hdsSideHerdr {
		t.Fatalf("hdsSideOf(/agents/local/pane) = %d, want hdsSideHerdr", got)
	}
}

func TestSidebarQuickFilterMatch(t *testing.T) {
	a := &App{
		threads: []api.Thread{
			{ID: "t1", Title: "Fix auth redirect"},
			{ID: "t2", Title: "Build team canvas"},
			{ID: "t3", Title: "Subagent inspector"},
		},
		generating: map[string]bool{"t2": true},
		unread:     map[string]bool{"t3": true},
	}

	if got := a.sbActiveCount(); got != 2 {
		t.Fatalf("sbActiveCount() = %d, want 2", got)
	}

	a.sb.qf = "canvas"
	if a.sbQuickFilterMatch(&a.threads[0]) {
		t.Fatalf("expected t1 not to match 'canvas'")
	}
	if !a.sbQuickFilterMatch(&a.threads[1]) {
		t.Fatalf("expected t2 to match 'canvas'")
	}

	a.sb.qf = ""
	a.sb.qfActive = true
	if a.sbQuickFilterMatch(&a.threads[0]) {
		t.Fatalf("expected idle t1 not to match Active filter")
	}
	if !a.sbQuickFilterMatch(&a.threads[1]) || !a.sbQuickFilterMatch(&a.threads[2]) {
		t.Fatalf("expected generating/unread threads to match Active filter")
	}
}

func TestSidebarGroupColorsAndHighlights(t *testing.T) {
	a := &App{
		sb: sbState{
			groupColors:      map[string]string{},
			threadHighlights: map[string]string{},
		},
	}
	p := &theme.Palette{Dark: true, Primary: ui.Hex("#3B82F6")}

	a.sbSetGroupColor("grp-1", "emerald")
	id, _, ok := a.sbGroupColor("grp-1")
	if !ok || id != "emerald" {
		t.Fatalf("sbGroupColor(grp-1) = (%q, %v), want emerald", id, ok)
	}

	a.sbSetThreadHighlight([]string{"t1"}, "amber")
	hid, _, hok := a.sbThreadHighlight("t1")
	if !hok || hid != "amber" {
		t.Fatalf("sbThreadHighlight(t1) = (%q, %v), want amber", hid, hok)
	}

	th := &api.Thread{ID: "t1", Title: "Important"}
	_, _, hasBar, hasBg := a.sbRowAccent(p, th, false, false, false)
	if !hasBar || !hasBg {
		t.Fatalf("expected manual highlight to produce both bar and bg")
	}

	// Waiting thread gets amber accent even without manual highlight.
	th2 := &api.Thread{ID: "t2", Title: "Needs approval"}
	_, _, hasBar2, hasBg2 := a.sbRowAccent(p, th2, true, false, false)
	if !hasBar2 || !hasBg2 {
		t.Fatalf("expected waiting thread to produce bar and bg")
	}

	a.sbSetThreadHighlight([]string{"t1"}, "")
	if _, _, still := a.sbThreadHighlight("t1"); still {
		t.Fatalf("expected highlight to clear")
	}
}
