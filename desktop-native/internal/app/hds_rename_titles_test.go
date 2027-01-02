package app

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestHdsRenameSessionTitles: a named tab's rename dialog lists its session
// titles, and clicking one puts it in the field, to change or copy before
// Rename takes it (GitHub: #1531, alma-releases#1109). Shots go to
// $HDS_SHOTS.
func TestHdsRenameSessionTitles(t *testing.T) {
	tab := herdr.Tab{ID: "t1", WorkspaceID: "w", Number: 96, Label: "Launch notes"}
	var sel hdsSel // no Store: nothing is sent
	sel.State.Snapshot = herdr.Snapshot{Tabs: []herdr.Tab{tab}, Panes: []herdr.Pane{
		{ID: "p1", WorkspaceID: "w", TabID: "t1", Agent: "claude", Title: "✳ Rename tab offers session titles"},
		{ID: "p2", WorkspaceID: "w", TabID: "t1", Title: "zsh"},
	}}
	for _, dark := range []bool{false, true} {
		p, name := theme.Light(), "light"
		if dark {
			p, name = theme.Dark(), "dark"
		}
		a := &App{ctx: context.Background()}
		a.hdsAsk(&hdsPending{kind: "renameTab", tab: tab})
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).FillWidth().FillHeight().Background(p.Background)
			a.hdsDialogs(c, p, sel)
		}, 640, 420)
		for i := 0; i < 30; i++ {
			tt.Frame()
			tt.Advance(16 * time.Millisecond) // the dialog fades in
		}
		if dir := os.Getenv("HDS_SHOTS"); dir != "" {
			var buf bytes.Buffer
			_ = png.Encode(&buf, tt.Image())
			_ = os.WriteFile(dir+"/rename-"+name+".png", buf.Bytes(), 0o644)
		}
		if a.hds.renameText != "Launch notes" {
			t.Errorf("opens with %q", a.hds.renameText)
		}
		if err := tt.Click("Rename tab offers session titles"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.hds.renameText != "Rename tab offers session titles" || a.hds.renameBusy || a.hds.pending == nil {
			t.Errorf("name %q, busy %v, open %v", a.hds.renameText, a.hds.renameBusy, a.hds.pending != nil)
		}
		tt.Type("Notes") // the title is selected: typing replaces it
		tt.Frame()
		if a.hds.renameText != "Notes" {
			t.Errorf("after typing: %q", a.hds.renameText)
		}
	}
}

// TestHdsRenameTurnTitleSuggestion: an unnamed tab's dialog opens with the
// name its row shows, selected: here a pi tab whose terminal title only names
// the agent ("π - alma"), which goes by its latest turn. Typing replaces it,
// and it is not listed a second time below.
func TestHdsRenameTurnTitleSuggestion(t *testing.T) {
	tab := herdr.Tab{ID: "t1", WorkspaceID: "w", Number: 159}
	var sel hdsSel
	sel.State.Snapshot = herdr.Snapshot{Tabs: []herdr.Tab{tab}, Panes: []herdr.Pane{
		{ID: "p1", WorkspaceID: "w", TabID: "t1", Agent: "pi", Title: "π - alma", TurnTitle: "恢复重命名名称建议"},
	}}
	p := theme.Light()
	a := &App{ctx: context.Background()}
	a.hdsAsk(&hdsPending{kind: "renameTab", tab: tab})
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).FillWidth().FillHeight().Background(p.Background)
		a.hdsDialogs(c, p, sel)
	}, 640, 420)
	for i := 0; i < 30; i++ {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	if dir := os.Getenv("HDS_SHOTS"); dir != "" {
		var buf bytes.Buffer
		_ = png.Encode(&buf, tt.Image())
		_ = os.WriteFile(dir+"/rename-pi-turn.png", buf.Bytes(), 0o644)
	}
	if a.hds.renameText != "恢复重命名名称建议" {
		t.Errorf("opens with %q", a.hds.renameText)
	}
	if tt.HasText("Session title") {
		t.Error("the name in the field is offered again under it")
	}
	tt.Type("发布")
	tt.Frame()
	if a.hds.renameText != "发布" {
		t.Errorf("after typing: %q", a.hds.renameText)
	}
}
