package app

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestMenusAlmaSettings(t *testing.T) {
	a := &App{settingsTree: map[string]any{}}
	items := a.menusAlmaMenu().Submenu
	if len(items) < 5 || items[0].Role != mygo.RoleAbout || items[4].Role != mygo.RoleServices {
		t.Fatal("expected Settings between About and Services")
	}
	item := items[2]
	if item.Label != "Settings…" || item.Click == nil || item.Accelerator != kbConfig(t, "openSettings").def() {
		t.Fatalf("unexpected Settings item: %q %q", item.Label, item.Accelerator)
	}
	a.settingsTree["keybindings"] = map[string]any{"openSettings": ""}
	a.menusSyncSettingsKey()
	item.Click(item, nil)
	if item.Accelerator != "" || !a.settingsOpen {
		t.Fatal("clearing the shortcut should leave Settings clickable")
	}
}
