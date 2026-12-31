package app

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// A tab's count stands after its word in the tab's own room: it used to hang
// off the label outside the layout, and in a sidebar of the usual width
// Herdr's "1" sat against the Desktop tab's monitor.
func TestHdsSegmentBadgeStaysInItsTab(t *testing.T) {
	for _, track := range []bool{false, true} {
		for _, sw := range []float32{240, 260, 300, 360} {
			for _, n := range []int{1, 12, 150} {
				t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
				a := New()
				a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
				segs := []hdsSegDef{
					{hdsSideAlma, "Alma", "Alma", nil, 0},
					{hdsSideHerdr, "Herdr", "Herdr", nil, n},
					{hdsSideScreen, "Desktop", "Desktop", hdsIMonitor, 0},
				}
				fit := hdsTabsFit(segs, sw-46, track)
				tt := ui.NewTester(func(c *ui.Context) {
					pl := a.palette(c)
					ui.Column(c).Fill().Background(pl.Background).Padding(8, 8.125).Children(func() {
						row := ui.Row(c).Width(sw - 46).Height(22.75)
						if !track {
							row.Gap(hdsSegGap)
						}
						row.Children(func() {
							for i, d := range segs {
								b := a.hdsSegment(c, pl, hdsSideAlma, d, fit.pad, fit.bare[i])
								if track {
									b.Grow(1)
								}
							}
						})
					})
				}, int(sw), 40)
				tt.SetScale(2)
				for range 30 { // the count's 200ms entrance
					tt.Advance(16e6)
					tt.Frame()
				}
				tab, word := hdsTestTab(tt, "Herdr")
				desk, deskWord := hdsTestTab(tt, "Desktop")
				next := deskWord.X
				if deskWord.W == 0 {
					next = desk.X + (desk.W-hdsSegGlyph)/2
				}
				count, ok := tt.Find(hdsBadgeText(n))
				if !ok || tab.W == 0 || desk.W == 0 {
					t.Fatalf("width %v: count %v tab %v desktop %v; texts %q", sw, ok, tab, desk, tt.Texts())
				}
				if count.X < word.X+word.W || count.X+count.W > next-1.5 {
					t.Errorf("width %v count %d track %v: the count %v is not between %v and what is next, at %v", sw, n, track, count, word, next)
				}
				if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
					var buf bytes.Buffer
					_ = png.Encode(&buf, tt.Image())
					_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("hds-badge-%v-%d-%v.png", sw, n, track)), buf.Bytes(), 0o644)
				}
				a.Close()
			}
		}
	}
}
