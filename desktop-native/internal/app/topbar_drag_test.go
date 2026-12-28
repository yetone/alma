package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// TestTopBarWindowDrags checks that blank space in the left sidebar's top
// strip and host row and the right dock's Outputs tab bar starts a window
// drag. Buttons still handle clicks and the bodies below do not drag
// (GitHub: alma-releases#1049).
func TestTopBarWindowDrags(t *testing.T) {
	settle := func(tt *ui.Tester) {
		for range 5 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
	}
	assertDrags := func(t *testing.T, tt *ui.Tester, desc string, x, y float32, want bool) {
		t.Helper()
		before := tt.WindowDrags()
		tt.Press(x, y)
		tt.Release(x, y)
		settle(tt)
		got := tt.WindowDrags() > before
		if got != want {
			t.Errorf("%s at (%.2f, %.2f): drags=%v (count %d->%d), want %v", desc, x, y, got, before, tt.WindowDrags(), want)
		}
	}

	for _, mode := range []string{"simple", "gtd", "project"} {
		t.Run("sidebar_"+mode, func(t *testing.T) {
			a, _ := liveApp()
			a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
			a.sidebarMode = mode
			a.sidebarShown = true
			a.sbTouch()
			tt := ui.NewTester(a.View, 1400, 800)
			settle(tt)

			host, ok := tt.Find(hdsHostName(nil))
			if !ok {
				t.Fatalf("no host picker; texts %q", tt.Texts())
			}
			tog, ok := tt.Find("Collapse Sidebar")
			if !ok {
				t.Fatalf("no Collapse Sidebar button")
			}
			back, ok := tt.Find(a.cvNavLabel(true))
			if !ok {
				t.Fatalf("no Back button")
			}

			assertDrags(t, tt, "top edge padding", 120, 3, true)
			assertDrags(t, tt, "left gutter beside strip", 4, 24, true)
			assertDrags(t, tt, "cluster gap", (tog.X+tog.W+back.X)/2, tog.Y+tog.H/2, true)
			if mode == "project" {
				assertDrags(t, tt, "project strip-to-host gap", 120, (sidebarMargin+sbProjStrip+host.Y)/2, true)
			}
			assertDrags(t, tt, "blank space right of host picker", host.X+host.W+24, host.Y+host.H/2, true)
			assertDrags(t, tt, "host row left margin", 4, host.Y+host.H/2, true)
			assertDrags(t, tt, "sidebar body", 120, 360, false)

			// Clicking buttons inside the drag area must not start a window drag.
			assertDrags(t, tt, "host picker button", host.X+host.W/2, host.Y+host.H/2, false)
			if !a.rc.menu {
				t.Fatalf("clicking host picker did not open its menu")
			}
			a.rc.menu = false
			settle(tt)

			assertDrags(t, tt, "collapse sidebar button", tog.X+tog.W/2, tog.Y+tog.H/2, false)
			if a.sidebarShown {
				t.Fatalf("clicking Collapse Sidebar did not collapse the sidebar")
			}

			// With the sidebar closed, gaps between cluster buttons pass through to topBar.
			ex, ok := tt.Find("Expand Sidebar")
			if !ok {
				t.Fatalf("no Expand Sidebar button")
			}
			back, ok = tt.Find(a.cvNavLabel(true))
			if !ok {
				t.Fatalf("no Back button when collapsed")
			}
			assertDrags(t, tt, "collapsed cluster gap", (ex.X+ex.W+back.X)/2, ex.Y+ex.H/2, true)
		})
	}

	t.Run("sidebar_herdr", func(t *testing.T) {
		a, _ := liveApp()
		a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
		a.sidebarShown = true
		a.navigate("/agents")
		tt := ui.NewTester(a.View, 1400, 800)
		settle(tt)

		host, ok := tt.Find(hdsHostName(nil))
		if !ok {
			t.Fatalf("no host picker on herdr side; texts %q", tt.Texts())
		}
		more, ok := tt.Find("More")
		if !ok {
			t.Fatalf("no More button on herdr side")
		}
		assertDrags(t, tt, "herdr top edge padding", 120, 3, true)
		assertDrags(t, tt, "herdr header blank space", (host.X+host.W+more.X)/2, host.Y+host.H/2, true)
		assertDrags(t, tt, "herdr More button", more.X+more.W/2, more.Y+more.H/2, false)
		if !a.hds.moreMenu {
			t.Fatalf("clicking More did not open its menu")
		}
		a.hds.moreMenu = false

		// Remote Desktop keeps hds-head-room where the header sits.
		a.navigate("/agents/screen")
		settle(tt)
		assertDrags(t, tt, "herdr screen head room", 120, host.Y+host.H/2, true)
	})

	t.Run("right_dock_outputs", func(t *testing.T) {
		a, _ := liveApp()
		a.sidebarShown = true
		s := a.artS()
		s.lastCurrent = "t1"
		s.wsID, s.threadID = "ws1", "t1"
		s.width = 640
		s.tab = artTabOutputs
		tt := ui.NewTester(a.View, 1400, 800)
		settle(tt)

		a.artOpen(artTabOutputs)
		settle(tt)

		outTab, ok := tt.Find(i18n.T("outputs.files", "Outputs"))
		if !ok {
			t.Fatalf("no Outputs tab; texts %q", tt.Texts())
		}
		pin, ok := tt.Find(i18n.T("artifactsUi.dockPin", "Keep open in this chat"))
		if !ok {
			t.Fatalf("no dock pin button; texts %q", tt.Texts())
		}
		closeBtn, ok := tt.Find(i18n.T("common.close", "Close"))
		if !ok {
			t.Fatalf("no dock close button; texts %q", tt.Texts())
		}

		// Right edge of the tab strip before pin, checking top padding too.
		tabMidY := outTab.Y + outTab.H/2
		assertDrags(t, tt, "dock tab bar top padding", outTab.X+outTab.W/2, 3, true)
		assertDrags(t, tt, "dock tab bar blank space before pin", pin.X-12, tabMidY, true)
		assertDrags(t, tt, "dock body", pin.X-40, 360, false)

		// Buttons in the dock tab bar still handle clicks without dragging.
		assertDrags(t, tt, "dock Outputs tab", outTab.X+outTab.W/2, tabMidY, false)
		// Filled mode (dock spans the content area) keeps the tab bar draggable.
		a.artSetFill(true)
		settle(tt)
		if pinFill, ok := tt.Find(i18n.T("artifactsUi.dockPin", "Keep open in this chat")); !ok {
			t.Fatalf("no dock pin button when filled")
		} else {
			assertDrags(t, tt, "filled dock tab bar blank space before pin", pinFill.X-12, pinFill.Y+pinFill.H/2, true)
		}
		a.artSetFill(false)
		settle(tt)

		assertDrags(t, tt, "dock close button", closeBtn.X+closeBtn.W/2, closeBtn.Y+closeBtn.H/2, false)
		if s.open {
			t.Fatalf("clicking Close did not close the dock")
		}
	})
}
