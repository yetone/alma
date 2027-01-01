package app

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The tabs stand still when the side is switched, whatever the theme and
// whatever way Alma's chats are listed: under the retro themes the project
// list's were 9pt lower than Herdr's. Its first row is as far under them as
// Simple's.
func TestSidebarTabsStandStill(t *testing.T) {
	t.Cleanup(func() { w3Cur = w3State{} })
	for _, th := range []struct {
		name string
		dark bool
	}{{"", false}, {"", true}, {"win98", false}, {"winxp", false}, {"longhorn", false}, {"longhorn-dark", true}, {"qq2006", false}} {
		t.Run(fmt.Sprintf("%s-%v", th.name, th.dark), func(t *testing.T) {
			var want, bots ui.Rect
			from := ""
			for _, mode := range []string{"simple", "project", "gtd", "smart"} {
				w3Cur = w3State{}
				_, tt, frames := newFootCase(t, footCase{mode: mode, width: 300, theme: th.name, dark: th.dark})
				if on := w3On(); on != (th.name != "") {
					t.Fatalf("retro chrome on = %v", on)
				}
				for _, side := range []string{"Alma", "Inbox", "Herdr", "Desktop"} {
					if side != "Alma" {
						at, _ := tt.Find("Herdr")
						i := slices.IndexFunc(tt.FindAll(side), func(r ui.Rect) bool { return r.Y == at.Y }) // QQ 2006 has an Inbox button too
						if i < 0 {
							t.Fatalf("%s: no %s tab: %q", mode, side, tt.Texts())
						}
						r := tt.FindAll(side)[i]
						tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
						frames(40)
					}
					if os.Getenv("ALMA_SHOTS") != "" {
						footShot(t, tt, fmt.Sprintf("tabs-%s-%v-%s-%s", th.name, th.dark, mode, side))
					}
					got, ok := tt.Find("Herdr")
					if !ok {
						t.Fatalf("%s, %s: no tabs: %q", mode, side, tt.Texts())
					}
					if from == "" {
						want, from = got, mode+", "+side
					} else if got != want {
						t.Errorf("%s, %s: the tabs are at %+v, with %s at %+v", mode, side, got, from, want)
					}
					if side != "Alma" || mode != "simple" && mode != "project" {
						continue
					}
					b, ok := tt.Find("Bots")
					if !ok {
						t.Fatalf("%s: no Bots: %q", mode, tt.Texts())
					}
					if mode == "simple" {
						bots = b
					} else if b.X != bots.X || b.Y != bots.Y {
						t.Errorf("project: the first row is at %+v, Simple's at %+v", b, bots)
					}
				}
			}
		})
	}
}
