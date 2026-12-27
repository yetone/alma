//go:build e2e

package app

// All's card in the workspace cards takes an icon of its own
// (hds_wsicons.go): its menu has the icon's items and nothing else.

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func testE2EHdsAllIcon(t *testing.T, dark bool) {
	scheme := map[bool]string{false: "light", true: "dark"}[dark]
	hdcE2ESnapshot = hdsWsStyleSnapshot
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(hdsAlmaPNG)
	hdcFakeWsIcons = `{"icons":{"w3":"` + logo + `"},"custom":[]}`
	hdcFakeWsIconPut.Store("")
	t.Cleanup(func() { hdcE2ESnapshot, hdcFakeWsIcons = nil, ""; hdcFakeWsIconPut.Store("") })
	e := hdcE2ESetup(t, dark)
	tt, a := e.tt, e.a
	a.hds.wsStyle = hdsWsCards
	tt.Frame()
	e.until(t, "the logos", func() bool { return a.hdsWsIcon(a.hdsSelected(), "w3") != nil })
	if a.hdsWsIcon(a.hdsSelected(), "") != nil {
		t.Fatal("All should show its layers until an icon is chosen")
	}
	menu := func() {
		t.Helper()
		if err := tt.RightClick("All"); err != nil {
			t.Fatal(err)
		}
		e.idle(300 * time.Millisecond)
		if !tt.HasText("Change icon…") || tt.HasText("Rename workspace…") || tt.HasText("Close workspace…") {
			t.Fatalf("All's menu: %q", tt.Texts())
		}
	}
	menu()
	if tt.HasText("Reset icon") {
		t.Fatal("Reset icon with none chosen")
	}
	shot(t, tt, "hds-all-icon-none-"+scheme)
	tt.Key(0, ui.KeyEscape)
	e.idle(300 * time.Millisecond)

	for _, h := range a.hds.wsIcons {
		h.byWs[hdsAllIconID], h.custom[hdsAllIconID] = logo, true
	}
	if a.hdsWsIcon(a.hdsSelected(), "") == nil || a.hdsWsIcon(a.hdsSelected(), "w4") != nil {
		t.Fatal("the icon chosen for All should show on All alone")
	}
	menu()
	shot(t, tt, "hds-all-icon-chosen-"+scheme)
	if err := tt.Click("Reset icon"); err != nil {
		t.Fatal(err)
	}
	e.until(t, "the reset", func() bool { v, _ := hdcFakeWsIconPut.Load().(string); return v != "" })
	if v := hdcFakeWsIconPut.Load().(string); v != `{"image":null,"workspace":"all"}` {
		t.Fatalf("PUT %s", v)
	}
	e.until(t, "All's layers back", func() bool { return a.hdsWsIcon(a.hdsSelected(), "") == nil })
}

func TestE2EHdsAllIconLight(t *testing.T) { testE2EHdsAllIcon(t, false) }
func TestE2EHdsAllIconDark(t *testing.T)  { testE2EHdsAllIcon(t, true) }
