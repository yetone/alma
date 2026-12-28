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
	hover("Collapse Sidebar", kbLabel("Cmd+B"))
	hover("Search", kbLabel("Cmd+K"))

	for id, want := range map[string]string{"goBack": "Cmd+[", "goForward": "Cmd+]", "toggleTerminal": "Cmd+J", "toggleDiff": "Cmd+D", "toggleCommit": "Cmd+G"} {
		if got := a.kbTipKeys(id); got != kbLabel(want) {
			t.Fatalf("%s's tip keys %q, want %q", id, got, kbLabel(want))
		}
	}
	a.settingsTree = map[string]any{"keybindings": map[string]any{"toggleSidebar": ""}}
	if k := a.kbTipKeys("toggleSidebar"); k != "" {
		t.Fatalf("a cleared binding's tip still names %q", k)
	}
}
