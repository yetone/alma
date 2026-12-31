//go:build e2e

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The app icon picked in Settings → General → App Icon is the portrait
// an Alma chat's row and a new chat's hero draw, as Electron's
// useAppIconSrc did. Before, both kept the default (Discord: Alex).
func TestE2EAppIconFollowsSetting(t *testing.T) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	c := api.NewClient(base)
	set := func(icon string) {
		if err := c.UpdateSettings(context.Background(), map[string]any{
			"onboarding": map[string]any{"dismissed": true, "permissionsDismissed": true},
			"general":    map[string]any{"appIcon": icon},
		}); err != nil {
			t.Fatal(err)
		}
	}
	set("alt1")
	t.Cleanup(func() { set("default"); theme.SetAppIcon("default") })
	fake := hdIntFake(t)

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetScale(2)
	a.hdsConnect(fake)
	a.Connect(base)
	t.Cleanup(a.Close)
	e := &artE2E{a: a, tt: tt, p: p, base: base}
	e.settle(t, "connect", func() bool { return a.connected && a.threadsReady && a.hds.reg != nil })
	e.wait(t, "alt1 picked", func() bool { return theme.AppIconKey() == "alt1" })
	tt.Move(900, 780)
	e.idle(600 * time.Millisecond)
	shot(t, tt, "appicon-alt1")

	alt := theme.AppIcon("alt1")
	if alt == nil {
		t.Fatal("no alt1 icon")
	}
	if hdsAlmaIcon() != alt {
		t.Error("an Alma chat's row does not draw the picked icon")
	}
	if theme.AlmaIcon() != alt {
		t.Error("the new chat's hero does not draw the picked icon")
	}

	// Picked back in Settings: both follow without a restart.
	set("default")
	go a.loadSettings(a.client)
	e.wait(t, "default picked", func() bool { return theme.AppIconKey() == "default" })
	e.idle(300 * time.Millisecond)
	shot(t, tt, "appicon-default")
	if hdsAlmaIcon() == alt || theme.AlmaIcon() == alt {
		t.Error("the alt1 portrait stays after picking the default")
	}
}
