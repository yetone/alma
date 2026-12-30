package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The Update badge, icon alone in a narrow footer with an update
// downloaded, shows one tooltip: "Restart to update". It showed "Update
// available" under it as well (#432). With its label showing, the tooltip
// is "Update available" alone.
func TestCvUpdateBadgeOneTooltip(t *testing.T) {
	theme.RegisterFonts()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	aboutUpd = aboutUpdate{status: "update-downloaded", version: "9.9.9"}
	t.Cleanup(func() { aboutUpd = aboutUpdate{} })
	a := New()
	defer a.Close()
	p := theme.Light()
	for _, compact := range []bool{true, false} {
		f := &sbFootFit{compact: compact}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Themed(c, p.UI()).Children(func() {
				ui.Box(c).Size(300, 120).Padding(60, 20).Children(func() {
					a.sb.footIn = f
					a.cvUpdateBadgeButton(c, p)
					a.sb.footIn = nil
				})
			})
		}, 300, 120)
		tt.Frame()
		r, ok := tt.Find("cv-update-badge")
		if !ok {
			r, ok = tt.Find("Restart to update")
		}
		if !ok {
			t.Fatalf("compact=%v: no badge", compact)
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(1500 * time.Millisecond)
		tt.Frame()
		avail := tt.HasText("Update available")
		restart := tt.HasText("Restart to update")
		if compact {
			if avail {
				t.Errorf("icon alone: \"Update available\" shows with \"Restart to update\"")
			}
			if !restart {
				t.Errorf("icon alone: no \"Restart to update\" tooltip")
			}
		} else if !avail {
			t.Errorf("with its label: no \"Update available\" tooltip")
		}
	}
}

// The Project footer's Update badge is the same badge in its rounded-full
// form: icon alone in a narrow footer with an update downloaded, its one
// tooltip is the label, "Restart to update" (#432).
func TestSbmoProjUpdateBadgeOneTooltip(t *testing.T) {
	theme.RegisterFonts()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	aboutUpd = aboutUpdate{status: "update-downloaded", version: "9.9.9"}
	t.Cleanup(func() { aboutUpd = aboutUpdate{} })
	a := New()
	defer a.Close()
	p := theme.Light()
	for _, compact := range []bool{true, false} {
		f := &sbFootFit{compact: compact}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Themed(c, p.UI()).Children(func() {
				ui.Box(c).Size(300, 120).Padding(60, 20).Children(func() {
					a.sb.footIn = f
					a.sbmoProjUpdateBadge(c, p)
					a.sb.footIn = nil
				})
			})
		}, 300, 120)
		tt.Frame()
		r, ok := tt.Find("cv-update-badge")
		if !ok {
			r, ok = tt.Find("Restart to update")
		}
		if !ok {
			t.Fatalf("compact=%v: no badge", compact)
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(1500 * time.Millisecond)
		tt.Frame()
		avail := tt.HasText("Update available")
		restart := tt.HasText("Restart to update")
		if compact {
			if avail {
				t.Errorf("icon alone: \"Update available\" shows instead of \"Restart to update\"")
			}
			if !restart {
				t.Errorf("icon alone: no \"Restart to update\" tooltip")
			}
		} else if !avail {
			t.Errorf("with its label: no \"Update available\" tooltip")
		}
	}
}
