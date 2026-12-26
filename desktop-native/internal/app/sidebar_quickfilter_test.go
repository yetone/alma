package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdsSideOfTeam(t *testing.T) {
	if got := hdsSideOf("/team"); got != hdsSideTeam {
		t.Fatalf("hdsSideOf(/team) = %d, want %d", got, hdsSideTeam)
	}
}

func TestSidebarQuickFilterAndActiveToggle(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := New()
	a.threads = []api.Thread{
		{ID: "t1", Title: "Auth Refactor"},
		{ID: "t2", Title: "Billing Fix"},
		{ID: "t3", Title: "Team Canvas Spec"},
	}
	a.generating = map[string]bool{"t2": true}

	if vis := a.sbVisible(); len(vis) != 3 {
		t.Fatalf("unfiltered visible = %d, want 3", len(vis))
	}

	// Text query filters case-insensitively.
	a.sb.qf = "canvas"
	vis := a.sbVisible()
	if len(vis) != 1 || a.threads[vis[0]].ID != "t3" {
		t.Fatalf("query filter got %v, want [t3]", vis)
	}
	a.sb.qf = ""

	// Active pill filters to generating/unread threads.
	tt := ui.NewTester(func(c *ui.Context) {
		a.sbQuickFilterBar(c, theme.Light())
	}, 260, 80)
	tt.Frame()
	if !tt.HasText("Active") {
		t.Fatalf("expected Active pill; texts=%v", tt.Texts())
	}
	if err := tt.Click("Active"); err != nil {
		t.Fatalf("click Active: %v", err)
	}
	tt.Frame()
	if !a.sb.qfActive {
		t.Fatalf("qfActive = false after clicking Active")
	}
	vis = a.sbVisible()
	if len(vis) != 1 || a.threads[vis[0]].ID != "t2" {
		t.Fatalf("active filter got %v, want [t2]", vis)
	}

	// Clicking Active again clears the filter.
	if err := tt.Click("Active"); err != nil {
		t.Fatalf("second click Active: %v", err)
	}
	tt.Frame()
	if a.sb.qfActive || len(a.sbVisible()) != 3 {
		t.Fatalf("expected all 3 threads restored, qfActive=%v vis=%d", a.sb.qfActive, len(a.sbVisible()))
	}
}
