package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Every header button whose action has a shortcut names it in its tip,
// as New Chat did alone (Discord: humorce): the sidebar toggle, Search,
// Back and Forward; a cleared binding drops the keys.
func TestTipsNameTheirKeys(t *testing.T) {
	a, _ := liveApp()
	a.sidebarShown = true
	tt := ui.NewTester(a.View, 1200, 760)
	for range 3 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	hover := func(label, keys string) {
		t.Helper()
		b, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q button", label)
		}
		tt.Move(b.X+b.W/2, b.Y+b.H/2)
		for range 6 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
		if !tt.HasText(keys) {
			t.Fatalf("%q's tip has no %q; texts %q", label, keys, tt.Texts())
		}
		tt.Move(600, 500)
		for range 4 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
	}
	primaryLabel := func(key ui.Key) string {
		return kbLabel(kbSFormat(ui.Cmd, key))
	}
	hover("Collapse Sidebar", primaryLabel(ui.KeyB))
	hover("Search", primaryLabel(ui.KeyK))

	for id, key := range map[string]ui.Key{
		"goBack":         ui.KeyBracketLeft,
		"goForward":      ui.KeyBracketRight,
		"toggleTerminal": ui.KeyJ,
		"toggleDiff":     ui.KeyD,
		"toggleCommit":   ui.KeyG,
	} {
		if got, want := a.kbTipKeys(id), primaryLabel(key); got != want {
			t.Fatalf("%s's tip keys %q, want %q", id, got, want)
		}
	}
	a.settingsTree = map[string]any{"keybindings": map[string]any{"toggleSidebar": ""}}
	if k := a.kbTipKeys("toggleSidebar"); k != "" {
		t.Fatalf("a cleared binding's tip still names %q", k)
	}
}
