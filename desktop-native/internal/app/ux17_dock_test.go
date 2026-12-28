package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// ⌘J / ⌘D / ⌘⇧J open the dock on their tab and close it from there;
// ⌘⌥B opens and closes it as it was.
func TestUx17DockKeys(t *testing.T) {
	a, _ := liveApp()
	tt := ui.NewTester(a.View, 1300, 800)
	frames := func() {
		for i := 0; i < 3; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	s := a.artS()
	step := func(mods ui.Modifiers, k ui.Key, open bool, tab, what string) {
		t.Helper()
		tt.Key(mods, k)
		frames()
		if s.open != open || (open && s.tab != tab) {
			t.Fatalf("%s: open %v tab %q", what, s.open, s.tab)
		}
	}
	step(ui.Cmd, ui.KeyJ, true, artTabTerminal, "⌘J")
	step(ui.Cmd, ui.KeyD, true, artTabDiff, "⌘D from Terminal")
	step(ui.Cmd, ui.KeyD, false, "", "⌘D on Changes")
	step(ui.Cmd|ui.Shift, ui.KeyJ, true, artTabPreview, "⌘⇧J")
	step(ui.Cmd|ui.Alt, ui.KeyB, false, "", "⌘⌥B")
	step(ui.Cmd|ui.Alt, ui.KeyB, true, artTabPreview, "⌘⌥B again")

	a.navigate("")
	frames()
	tt.Key(ui.Cmd, ui.KeyJ)
	frames()
	if s.open {
		t.Fatal("⌘J opened the dock on a new chat")
	}
}

// ⌘P opens Files with the filter up and focused; again closes it. Enter
// in the filter picks the shallowest file named like the query.
func TestUx17FilePicker(t *testing.T) {
	a, _ := liveApp()
	tt := ui.NewTester(a.View, 1300, 800)
	frames := func() {
		for i := 0; i < 3; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	s := a.artS()
	s.wsID, s.threadID = "w1", a.current // a bound workspace
	tt.Key(ui.Cmd, ui.KeyP)
	for i := 0; i < 3; i++ { // the dock still sliding in
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	frames()
	if !s.open || s.tab != artTabFiles || !s.files.filterOpen {
		t.Fatalf("⌘P: open %v tab %q filter %v", s.open, s.tab, s.files.filterOpen)
	}
	tt.Type("app")
	frames()
	if s.files.query != "app" {
		t.Fatalf("the filter has %q: not focused", s.files.query)
	}
	tt.Key(ui.Cmd, ui.KeyP)
	frames()
	if s.open || s.files.filterOpen || s.files.query != "" {
		t.Fatal("⌘P again did not close it")
	}

	tree := []*api.ArtFileNode{
		{Name: "src", Path: "src", Type: "directory", Children: []*api.ArtFileNode{
			{Name: "deep", Path: "src/deep", Type: "directory", Children: []*api.ArtFileNode{{Name: "app_test.go", Path: "src/deep/app_test.go", Type: "file"}}},
			{Name: "app.go", Path: "src/app.go", Type: "file"},
		}},
		{Name: "README.md", Path: "README.md", Type: "file"},
	}
	for q, want := range map[string]string{"app": "src/app.go", "src/app": "src/app.go", "zzz": "README.md", "": "README.md"} {
		if got := ux17FirstFile(tree, q); got != want {
			t.Errorf("ux17FirstFile(%q) = %q, want %q", q, got, want)
		}
	}
}

// ⌘W takes the search, then the palette, then the right panel, and only
// then the window.
func TestMenusCloseInWindow(t *testing.T) {
	a, _ := liveApp()
	a.artOpen(artTabFiles)
	a.openPalette()
	a.ps.open = true
	for i, want := range []string{"search", "palette", "panel"} {
		if !a.menusCloseInWindow() {
			t.Fatalf("step %d (%s): nothing closed", i, want)
		}
	}
	if a.ps.open || a.pal.open || a.artS().open {
		t.Fatalf("left open: search %v palette %v panel %v", a.ps.open, a.pal.open, a.artS().open)
	}
	if a.menusCloseInWindow() {
		t.Fatal("closed something with nothing open")
	}
}

// ⌘⇧G opens the Commit tab with the branch picker up; again closes it.
func TestUx17BranchPicker(t *testing.T) {
	a, _ := liveApp()
	w := a.cmpWs()
	w.list = []api.CmpWorkspace{{ID: "w1", Name: "proj", Path: t.TempDir()}}
	w.at = time.Now()
	wid := "w1"
	for i := range a.threads {
		if a.threads[i].ID == a.current {
			a.threads[i].WorkspaceID = &wid
		}
	}
	tt := ui.NewTester(a.View, 1300, 800)
	for i := 0; i < 3; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	s := a.artS()
	s.wsID, s.threadID = "w1", a.current // a bound workspace
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	for i := 0; i < 3; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if !s.open || s.tab != artTabCommit || !s.gitp.branchOpen || s.gitp.ws != s.wsID || s.wsID == "" {
		t.Fatalf("⌘⇧G: open %v tab %q picker %v ws %q/%q", s.open, s.tab, s.gitp.branchOpen, s.gitp.ws, s.wsID)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	tt.Frame()
	if s.gitp.branchOpen || !s.open {
		t.Fatalf("⌘⇧G again: picker %v panel %v", s.gitp.branchOpen, s.open)
	}
}

// ⌘G opens the workspace panel on the Commit tab, and pressing it again closes it.
func TestUx17ToggleCommit(t *testing.T) {
	a, _ := liveApp()
	w := a.cmpWs()
	w.list = []api.CmpWorkspace{{ID: "w1", Name: "proj", Path: t.TempDir()}}
	w.at = time.Now()
	wid := "w1"
	for i := range a.threads {
		if a.threads[i].ID == a.current {
			a.threads[i].WorkspaceID = &wid
		}
	}
	tt := ui.NewTester(a.View, 1300, 800)
	for i := 0; i < 3; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	s := a.artS()
	s.wsID, s.threadID = "w1", a.current
	tt.Key(ui.Cmd, ui.KeyG)
	for i := 0; i < 3; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if !s.open || s.tab != artTabCommit {
		t.Fatalf("⌘G open: open=%v tab=%q, want open=true tab=%q", s.open, s.tab, artTabCommit)
	}
	tt.Key(ui.Cmd, ui.KeyG)
	tt.Frame()
	if s.open {
		t.Fatalf("⌘G close: open=%v, want false", s.open)
	}
	if artTabBinding[artTabCommit] != "toggleCommit" {
		t.Fatalf("artTabBinding[artTabCommit] = %q, want toggleCommit", artTabBinding[artTabCommit])
	}
	if got := a.kbTipKeys("toggleCommit"); got == "" {
		t.Fatalf("kbTipKeys(toggleCommit) is empty")
	}
}

func TestUx17ToggleCommitRebindAndClear(t *testing.T) {
	a, _ := liveApp()
	custom := ui.Cmd | ui.Alt
	binding := kbSFormat(custom, ui.KeyG)
	kb := map[string]any{"toggleCommit": binding}
	a.settingsTree = map[string]any{"keybindings": kb}
	tt := ui.NewTester(a.View, 1300, 800)
	tt.Frame()
	tt.Frame()
	s := a.artS()
	press := func(mods ui.Modifiers, key ui.Key, want string) {
		t.Helper()
		tt.Key(mods, key)
		tt.Frame()
		if !s.open || s.tab != want {
			t.Fatalf("%s: open=%v tab=%q, want open on %q", kbSFormat(mods, key), s.open, s.tab, want)
		}
	}

	if got := a.kbTipKeys("toggleCommit"); got != kbLabel(binding) {
		t.Fatalf("rebound Commit tip = %q, want %q", got, kbLabel(binding))
	}
	press(ui.Cmd, ui.KeyD, artTabDiff)
	press(ui.Cmd, ui.KeyG, artTabDiff)
	press(custom, ui.KeyG, artTabCommit)

	kb["toggleCommit"] = ""
	tt.Frame() // Refresh the window's shortcut registrations.
	if got := a.kbTipKeys("toggleCommit"); got != "" {
		t.Fatalf("cleared Commit tip still shows %q", got)
	}
	press(custom, ui.KeyG, artTabCommit)
	press(ui.Cmd, ui.KeyG, artTabCommit)
}
