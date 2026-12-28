package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// sbInkLeft is where the first drawn pixel of a row is, from its left
// edge: the icon in it, whatever the row's own box is.
func sbInkLeft(img image.Image, r ui.Rect, sc float32) float32 {
	bx := int(r.X * sc)
	y0, y1 := int((r.Y+2)*sc), int((r.Y+r.H-2)*sc)
	rr, rg, rb, _ := img.At(bx+1, (y0+y1)/2).RGBA()
	d := func(a, b uint32) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for x := bx + 2; x < int((r.X+60)*sc); x++ {
		for y := y0; y < y1; y++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if d(cr, rr)+d(cg, rg)+d(cb, rb) > 3*0x3000 {
				return float32(x) / sc
			}
		}
	}
	return -1
}

// Discord (WuSix): the project list's folders and Add Project start
// where the computer picker's and the Alma/Herdr toggle's icons do, as
// GTD's rows do — they sat a few points to the right of them.
func TestSbProjectListAligned(t *testing.T) {
	for _, mode := range []string{"project", "gtd"} {
		a, _ := liveApp()
		a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
		a.settingsTree = map[string]any{}
		a.sidebarMode = mode
		ws := "p1"
		a.sb.workspaces = []api.Workspace{{ID: "p1", Name: "Website"}, {ID: "p2", Name: "Backend"}}
		a.threads = []api.Thread{{ID: "c1", Title: "Chat one", WorkspaceID: &ws, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}}
		a.sidebarShown = true
		a.sbTouch()
		tt := ui.NewTester(a.View, 1100, 760)
		tt.SetScale(2)
		tt.SetDark(true)
		for range 20 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		img := tt.Image()
		row := func(label string) float32 {
			t.Helper()
			all := tt.FindAll(label)
			if len(all) == 0 {
				t.Fatalf("%s: no %q; texts %q", mode, label, tt.Texts())
			}
			best := all[0]
			for _, r := range all[1:] {
				if r.W > best.W && r.X < 400 {
					best = r
				}
			}
			return sbInkLeft(img, best, 2)
		}
		host := row(hdsHostName(nil))
		if seg := row("Alma"); seg-host > 0.6 || host-seg > 0.6 {
			t.Fatalf("%s: the toggle's icon at %v, the computer's at %v", mode, seg, host)
		}
		rows := []string{"Inbox"}
		if mode == "project" {
			rows = []string{"Website", "Backend", "Add project"}
		}
		for _, l := range rows {
			if x := row(l); x-host > 0.6 || host-x > 0.6 {
				t.Errorf("%s: %q's icon at x %v, the computer's at %v", mode, l, x, host)
			}
		}
	}
}
