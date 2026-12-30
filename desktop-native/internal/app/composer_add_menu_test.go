package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// addMenuSeed is a chat with no message yet, its model a reasoning one.
func addMenuSeed(t *testing.T, w, h int) (*App, *threadState, *ui.Tester, func(time.Duration)) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	t.Cleanup(cmpPrefsW.wg.Wait)
	a, ts := liveApp()
	a.post = func(func()) {}
	a.cmpInit()
	a.cmp.models = []api.CmpModel{{ProviderID: "c", ProviderName: "Mine", ProviderType: "custom", ID: "m", Name: "Some Model",
		Capabilities: api.CmpCaps{FunctionCalling: true, Reasoning: true}}}
	ts.data.Model = "c:m"
	a.cmpWs().at = time.Now()
	tt := ui.NewTester(a.View, w, h)
	run := func(d time.Duration) {
		for ; d > 0; d -= 8 * time.Millisecond {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
	}
	run(300 * time.Millisecond)
	return a, ts, tt, run
}

func addMenuRect(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q: %q", label, tt.Texts())
	}
	return r
}

// One + stands for the paperclip, the project's folder and the … menu
// (X: @LockUrLep): it is the first in the row, the model comes before how
// hard it thinks, and the project's card opens from its row.
func TestComposerAddMenu(t *testing.T) {
	a, ts, tt, run := addMenuSeed(t, 1200, 800)
	for _, l := range []string{"Attach files", "Select project", "More options"} {
		if permHas(tt, l) {
			t.Errorf("%q still has a button of its own", l)
		}
	}
	add, model, think := addMenuRect(t, tt, "Add files and more"), addMenuRect(t, tt, "Model: Some Model"), addMenuRect(t, tt, "Reasoning")
	if !(add.X < model.X && model.X < think.X) {
		t.Errorf("order: + %.0f, model %.0f, reasoning %.0f", add.X, model.X, think.X)
	}
	permShot(t, tt, "add-row")
	permClick(t, tt, "Add files and more")
	run(300 * time.Millisecond)
	files, proj, tools := addMenuRect(t, tt, "Attach files"), addMenuRect(t, tt, "Select project"), addMenuRect(t, tt, "Tools & Skills")
	if !(files.Y < proj.Y && proj.Y < tools.Y) {
		t.Errorf("rows: files %.0f, project %.0f, tools %.0f", files.Y, proj.Y, tools.Y)
	}
	permShot(t, tt, "add-menu")

	// The project's card takes the menu's place, from the +, and stays
	// while the pointer crosses the row.
	permClick(t, tt, "Select project")
	run(300 * time.Millisecond)
	w := a.cmpWs()
	if a.cmp.moreP.open || !w.p.open || !w.pinned {
		t.Fatalf("after the row: menu %v, card %v, pinned %v", a.cmp.moreP.open, w.p.open, w.pinned)
	}
	permShot(t, tt, "add-project")
	tt.Move(cmpCardsCenter(think))
	run(400 * time.Millisecond)
	if !w.p.open || a.cmp.effortP.open {
		t.Fatalf("the pointer on Reasoning: project card %v, reasoning card %v", w.p.open, a.cmp.effortP.open)
	}
	tt.Key(0, ui.KeyEscape)
	run(400 * time.Millisecond)
	if w.p.open || w.pinned {
		t.Fatalf("Escape left the card: open %v, pinned %v", w.p.open, w.pinned)
	}

	// A picked project has its chip, whose card opens on hover.
	cmpSeedProject(a, ts)
	tt.Invalidate()
	run(100 * time.Millisecond)
	chip := addMenuRect(t, tt, "Select project")
	if !(add.X < chip.X && chip.X < addMenuRect(t, tt, "Model: Some Model").X) {
		t.Errorf("the project's chip is at %.0f", chip.X)
	}
	permShot(t, tt, "add-chip")
	tt.Move(cmpCardsCenter(chip))
	run(400 * time.Millisecond)
	if !w.p.open || w.pinned {
		t.Fatalf("hovering the chip: open %v, pinned %v", w.p.open, w.pinned)
	}
}

// ⌘⇧X opens the project's card with no project picked, too: from the +.
func TestComposerProjectShortcutNoChip(t *testing.T) {
	a, _, tt, run := addMenuSeed(t, 1200, 800)
	a.ux17ToggleWorkspace()
	tt.Invalidate()
	run(300 * time.Millisecond)
	w := a.cmpWs()
	if !w.p.open || !w.pinned || !w.p.pres.was {
		t.Fatalf("open %v, pinned %v, shown %v", w.p.open, w.pinned, w.p.pres.was)
	}
	a.ux17ToggleWorkspace()
	tt.Invalidate()
	run(400 * time.Millisecond)
	if w.p.open || w.p.pres.was || w.pinned {
		t.Fatalf("again: open %v, shown %v, pinned %v", w.p.open, w.p.pres.was, w.pinned)
	}
}
