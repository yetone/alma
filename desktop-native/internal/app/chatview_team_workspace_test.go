package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestTeamWorkspaceTabsCanvasWhiteboardBoard(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := New()
	st := a.cvTeam()
	st.entered = true
	st.status = &api.TeamStatus{Mode: "host"}
	st.channels = []api.CVTeamChannel{{ThreadID: "ch-1", Name: "product", Kind: "channel"}}
	st.selected = "ch-1"
	st.shown = "ch-1"
	st.rows = []cvTeamRow{
		{id: "m1", name: "xmegz", text: "Let's ship Dual Canvas and Kanban Board in Team."},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.cvTeamPage(c, theme.Light())
	}, 1100, 700)
	tt.Frame()

	// All 4 workspace tabs appear in the Team channel header.
	for _, want := range []string{"Messages", "Canvas", "Whiteboard", "Board"} {
		if !tt.HasText(want) {
			t.Fatalf("Team header missing tab %q; texts=%v", want, tt.Texts())
		}
	}

	// Switch to Doc Canvas and pull recent channel messages.
	if err := tt.Click("Canvas"); err != nil {
		t.Fatalf("click Canvas: %v", err)
	}
	tt.Frame()
	if st.wsTab() != cvTeamTabCanvas {
		t.Fatalf("wsTab = %q, want %q", st.wsTab(), cvTeamTabCanvas)
	}
	if err := tt.Click("Pull recent messages"); err != nil {
		t.Fatalf("click Pull recent messages: %v", err)
	}
	tt.Frame()
	if !strings.Contains(st.ws.data.DocBody, "Dual Canvas and Kanban Board") {
		t.Fatalf("DocBody missing pulled message: %q", st.ws.data.DocBody)
	}

	// Switch to Whiteboard and add a sticky note.
	if err := tt.Click("Whiteboard"); err != nil {
		t.Fatalf("click Whiteboard: %v", err)
	}
	tt.Frame()
	beforeNodes := len(st.ws.data.Nodes)
	if err := tt.Click("+ Note"); err != nil {
		t.Fatalf("click + Note: %v", err)
	}
	tt.Frame()
	if len(st.ws.data.Nodes) != beforeNodes+1 {
		t.Fatalf("Nodes count = %d, want %d", len(st.ws.data.Nodes), beforeNodes+1)
	}

	// Switch to Board, add a card, and move it right to In Progress.
	if err := tt.Click("Board"); err != nil {
		t.Fatalf("click Board: %v", err)
	}
	tt.Frame()
	st.wsAddBoardCard("Ship Team PR", "todo", "high", "@alma")
	tt.Frame()
	if !tt.HasText("Ship Team PR") {
		t.Fatalf("Board missing new card; texts=%v", tt.Texts())
	}
	if err := tt.Click("Move right Ship Team PR"); err != nil {
		t.Fatalf("click Move right: %v", err)
	}
	tt.Frame()
	last := st.ws.data.Cards[len(st.ws.data.Cards)-1]
	if last.Status != "in_progress" {
		t.Fatalf("card status = %q, want in_progress", last.Status)
	}
}
