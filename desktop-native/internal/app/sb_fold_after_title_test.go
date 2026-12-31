package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// The arrow that folds a chat's rows stands after its title, so a chat with
// rows under it starts on the same line as the chats around it (user
// feedback: 「折叠图标放在左边，总感觉有点乱，因为总觉得文字没有靠左对齐」).

const (
	sfaShort = "Tidy the docs"
	sfaLong  = "Find out why the nightly backup of the photo library stops halfway through"
	sfaPlain = "Plan the picnic"
	sfaKid   = "Read the old docs"
	sfaKid2  = "Look at the disk"
)

// sfaApp is the sidebar of shgApp with two chats that have a fork under
// them, one of them with a title too long for the row, and one without.
func sfaApp(t *testing.T, mode string) *App {
	t.Helper()
	i18n.SetLanguage("en")
	a := shgApp(t, mode)
	ws, now := "p1", time.Now().UTC()
	var add []api.Thread
	for i, r := range [][3]string{{"s1", sfaShort, ""}, {"k1", sfaKid, "s1"}, {"n1", sfaPlain, ""}, {"s2", sfaLong, ""}, {"k2", sfaKid2, "s2"}} {
		meta, _ := json.Marshal(map[string]any{"gtdStatus": "inbox", "branchOf": r[2]})
		add = append(add, api.Thread{ID: r[0], Title: r[1], WorkspaceID: &ws, Metadata: meta,
			UpdatedAt: now.Add(time.Duration(9-i) * time.Minute).Format(time.RFC3339)})
	}
	for i := range a.threads { // a project lists five chats: these five
		if w := a.threads[i].WorkspaceID; w != nil {
			*w = "p2"
		}
	}
	a.threads = append(add, a.threads...)
	a.sb.proj.rev++
	a.sbTouch()
	return a
}

// sfaTitle is a chat's title in the sidebar: the words, not the row.
func sfaTitle(t *testing.T, a *App, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	var in ui.Rect
	ok := false
	for _, r := range tt.FindAll(s) {
		if r.X < a.sb.width && (!ok || r.X > in.X || r.X == in.X && r.W < in.W) {
			in, ok = r, true
		}
	}
	if !ok {
		t.Fatalf("%q is not in the sidebar: %q", s, tt.Texts())
	}
	return in
}

// sfaOn is what is called s on the line of row.
func sfaOn(tt *ui.Tester, s string, row ui.Rect) (ui.Rect, bool) {
	mid := row.Y + row.H/2
	for _, r := range tt.FindAll(s) {
		if r.Y <= mid && mid <= r.Y+r.H && r.H < 40 {
			return r, true
		}
	}
	return ui.Rect{}, false
}

func sfaMid(r ui.Rect) (x, y float32) { return r.X + r.W/2, r.Y + r.H/2 }

func TestSbFoldAfterTitle(t *testing.T) {
	const hide, show = "Hide its threads", "Show its threads"
	for _, mode := range []string{"simple", "project", "gtd"} { // smart categories fold no chats
		t.Run(mode, func(t *testing.T) {
			a := sfaApp(t, mode)
			tt := shgTester(a, true)
			shgShot(t, tt.Image(), "fold-"+mode)

			plain := sfaTitle(t, a, tt, sfaPlain)
			for _, s := range []string{sfaShort, sfaLong} {
				r := sfaTitle(t, a, tt, s)
				if d := r.X - plain.X; d < -.6 || d > .6 {
					t.Errorf("%q starts at x %.1f, a chat without rows under it at %.1f", s, r.X, plain.X)
				}
				fold, ok := sfaOn(tt, hide, r)
				if !ok {
					t.Fatalf("no arrow on %q", s)
				}
				if gap := fold.X - (r.X + r.W); gap < -2 || gap > 6 {
					t.Errorf("the arrow of %q is %.1f from its last letter", s, gap)
				}
				if fold.X+fold.W > a.sb.width {
					t.Errorf("the arrow of %q ends at %.1f, past the sidebar (%.1f)", s, fold.X+fold.W, a.sb.width)
				}
			}
			for s, kid := range map[string]string{sfaShort: sfaKid, sfaLong: sfaKid2} {
				if d := sfaTitle(t, a, tt, kid).X - sfaTitle(t, a, tt, s).X; d < 12 || d > 22 {
					t.Errorf("%q starts %.1f past the chat it is under, want one step", kid, d)
				}
			}

			// Straight onto the arrow of a long title: nothing comes out at
			// the row's end to push it from under the pointer.
			long := sfaTitle(t, a, tt, sfaLong)
			at, _ := sfaOn(tt, hide, long)
			tt.Move(sfaMid(at))
			shgSettle(tt)
			if now, ok := sfaOn(tt, hide, long); !ok || now != at {
				t.Errorf("the arrow went from %v to %v under the pointer", at, now)
			}
			if r, ok := sfaOn(tt, "Archive", long); ok {
				t.Errorf("Archive came out at %v with the pointer on the arrow", r)
			}
			shgShot(t, tt.Image(), "fold-"+mode+"-on-arrow")

			// On the title the buttons come as ever, and stay out when the
			// pointer goes on to the arrow.
			tt.Move(long.X+20, long.Y+long.H/2)
			shgSettle(tt)
			if _, ok := sfaOn(tt, "Archive", long); !ok {
				t.Errorf("no Archive with the pointer on the title: %q", tt.Texts())
			}
			at, _ = sfaOn(tt, hide, long)
			tt.Move(sfaMid(at))
			shgSettle(tt)
			if now, ok := sfaOn(tt, hide, long); !ok || now != at {
				t.Errorf("coming from the title, the arrow went from %v to %v", at, now)
			}
			if _, ok := sfaOn(tt, "Archive", long); !ok {
				t.Error("Archive went as the pointer came to the arrow from the title")
			}

			tt.ClickAt(sfaMid(at))
			tt.Move(800, 600)
			shgSettle(tt)
			if a.current != "t1" {
				t.Errorf("the arrow opened %q", a.current)
			}
			if r := tt.FindAll(sfaKid2); len(r) > 0 {
				t.Errorf("%q still shows at %v with its source folded", sfaKid2, r)
			}
			if _, ok := sfaOn(tt, show, sfaTitle(t, a, tt, sfaLong)); !ok {
				t.Error("the folded chat has no arrow to open it")
			}
			row, kids := sfaTitle(t, a, tt, sfaLong), 0
			for _, n := range tt.FindAll("1") { // other rows and headers count too
				if mid := n.Y + n.H/2; mid > row.Y && mid < row.Y+row.H && n.X > row.X {
					kids++
				}
			}
			if kids != 1 {
				t.Errorf("the folded chat says how many are under it %d times, want once: %v", kids, tt.FindAll("1"))
			}
			shgShot(t, tt.Image(), "fold-"+mode+"-folded")
		})
	}
}

// The same in the status group over the projects, where the state's icon
// comes first.
func TestSbFoldAfterTitleStatus(t *testing.T) {
	a := sfaApp(t, "project")
	h := a.leadHub() // the group nests a lead's running chats, not forks
	h.allAt = time.Now()
	h.all = map[string]api.LeadSummary{"alma:s1": {Ref: "alma:s1", Active: true, Counts: api.LeadCounts{Total: 1}, Children: []string{"alma:k1"}}}
	h.allVer++
	a.generating = map[string]bool{"s1": true, "k1": true, "n1": true}
	a.sbTouch()
	tt := shgTester(a, false)
	shgShot(t, tt.Image(), "fold-status")
	first := func(s string) ui.Rect { // the group is over the projects
		var top ui.Rect
		for _, r := range tt.FindAll(s) {
			if r.X < a.sb.width && r.X > 40 && (top.W == 0 || r.Y < top.Y) {
				top = r
			}
		}
		return top
	}
	head, ok := tt.Find("Running")
	short, plain := first(sfaShort), first(sfaPlain)
	if !ok || short.W == 0 || plain.W == 0 || short.Y < head.Y {
		t.Fatalf("no Running group with both chats: %v %v %v %q", head, short, plain, tt.Texts())
	}
	if d := short.X - plain.X; d < -.6 || d > .6 {
		t.Errorf("a chat with rows under it starts at x %.1f, one without at %.1f", short.X, plain.X)
	}
	if fold, ok := sfaOn(tt, "Hide its threads", short); !ok || fold.X < short.X+short.W-2 {
		t.Errorf("the arrow (%v, found %v) is not after the title %v", fold, ok, short)
	}
}

// The retro themes' rows are two lines high; the arrow is on the title's.
func TestSbFoldAfterTitleRetro(t *testing.T) {
	a := sfaApp(t, "project")
	shgSet(a, "themeConfig", map[string]any{"lightTheme": "win98", "darkTheme": "win98"})
	tt := shgTester(a, false)
	shgShot(t, tt.Image(), "fold-retro")
	short, plain := sfaTitle(t, a, tt, sfaShort), sfaTitle(t, a, tt, sfaPlain)
	if d := short.X - plain.X; d < -.6 || d > .6 {
		t.Errorf("a chat with rows under it starts at x %.1f, one without at %.1f", short.X, plain.X)
	}
	if fold, ok := sfaOn(tt, "Hide its threads", short); !ok || fold.X < short.X+short.W-2 {
		t.Errorf("the arrow (%v, found %v) is not after the title %v", fold, ok, short)
	}
}
