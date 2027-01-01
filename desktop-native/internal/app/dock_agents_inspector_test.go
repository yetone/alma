package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestDockAgentsTabbedInspector(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := &App{
		current: "t1",
		threads: []api.Thread{{ID: "t1", Title: "Main chat"}},
		states: map[string]*threadState{
			"t1": {
				id: "t1",
				data: &api.ThreadWithMessages{
					Thread: api.Thread{ID: "t1", Title: "Main chat"},
					Messages: []api.Message{
						testSubagentMsg("m1", "c1", "Inspect auth", "Explore", "output-available", "Auth tokens look healthy."),
						testSubagentMsg("m2", "c2", "Write tests", "general-purpose", "input-available", ""),
					},
				},
			},
		},
	}
	a.cvs.loaded = true
	testDockAgentsCleanup(t, a)
	s := a.artSFor(false)

	tt := ui.NewTester(func(c *ui.Context) {
		a.artAgentsTab(c, theme.Light(), s)
	}, 380, 520)
	tt.Frame()

	// Both tasks and the Working / Done filter pills appear.
	for _, want := range []string{"Inspect auth", "Write tests", "Working", "Done"} {
		if !tt.HasText(want) {
			t.Fatalf("list view missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Filter to Working only.
	tt.Click("Working")
	tt.Frame()
	if !tt.HasText("Write tests") || tt.HasText("Inspect auth") {
		t.Fatalf("Working filter failed; texts=%v", tt.Texts())
	}

	// Clicking Working again clears the filter.
	tt.Click("Working")
	tt.Frame()
	if !tt.HasText("Inspect auth") || !tt.HasText("Write tests") {
		t.Fatalf("clearing Working filter failed; texts=%v", tt.Texts())
	}

	// Clicking a subagent opens it inline in the tabbed inspector.
	tt.Click("Inspect auth")
	tt.Frame()
	if s.agents.insp == nil || s.agents.insp.active != "c1" || len(s.agents.insp.tabs) != 1 {
		t.Fatalf("expected active tab c1, got insp=%+v", s.agents.insp)
	}
	for _, want := range []string{"Inspect auth", "run Inspect auth", "Auth tokens look healthy.", "Pop out"} {
		if !tt.HasText(want) {
			t.Errorf("inspector missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Return to list keeps the open tab in the tab strip.
	a.artAgentsBackToList(s)
	tt.Frame()
	if s.agents.insp.active != "" || len(s.agents.insp.tabs) != 1 {
		t.Fatalf("back to list failed: active=%q tabs=%d", s.agents.insp.active, len(s.agents.insp.tabs))
	}

	// Open second subagent so two tabs coexist.
	tt.Click("Write tests")
	tt.Frame()
	if s.agents.insp.active != "c2" || len(s.agents.insp.tabs) != 2 {
		t.Fatalf("expected 2 tabs with active c2, got active=%q tabs=%d", s.agents.insp.active, len(s.agents.insp.tabs))
	}

	// Closing c2 falls back to c1.
	a.artAgentsCloseTab(s, "c2")
	tt.Frame()
	if s.agents.insp.active != "c1" || len(s.agents.insp.tabs) != 1 {
		t.Fatalf("closing c2 did not fall back to c1: active=%q tabs=%d", s.agents.insp.active, len(s.agents.insp.tabs))
	}
}
