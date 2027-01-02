package app

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// nestTestApp has chats under one another: child -> parent.
func nestTestApp(parent map[string]string) *App {
	a := New()
	h := a.leadHub()
	h.all = map[string]api.LeadSummary{}
	for c, p := range parent {
		s := h.all["alma:"+p]
		s.Ref = "alma:" + p
		s.Children = append(s.Children, "alma:"+c)
		h.all["alma:"+p] = s
	}
	h.allVer++
	return a
}

// The lines a row draws: "│" one that runs on past it, by depth, then its own
// ("├" or "╰"), with "'" on the first under its parent.
func TestSbNestLink(t *testing.T) {
	parent := map[string]string{"a": "l", "b": "l", "c": "l", "aa": "a", "ab": "a", "aaa": "aa", "gone1": "gone", "aaaa": "aaa", "deep": "aaaa"}
	for _, tc := range []struct{ name, rows, want string }{
		{"one under it", "l a:1 o", "l a╰' o"},
		{"several", "l a:1 b:1 c:1 o", "l a├' b├ c╰ o"},
		{"its chats folded", "l o", "l o"},
		{"three deep, the last of each", "l a:1 aa:2 aaa:3 o", "l a╰' aa ╰' aaa  ╰' o"},
		{"three deep, one more under the topmost", "l a:1 aa:2 aaa:3 b:1", "l a├' aa│╰' aaa│ ╰' b╰"},
		{"three deep, one more under each", "l a:1 aa:2 aaa:3 ab:2 b:1", "l a├' aa│├' aaa││╰' ab│╰ b╰"},
		{"as deep as it goes", "l a:1 aa:2 aaa:3 aaaa:4 deep:4", "l a╰' aa ╰' aaa  ╰' aaaa   ├' deep   ╰"},
		{"its parent is not in sight", "l gone1:1 o", "l gone1 o"},
		{"under the nearest one in sight", "l aa:2 b:1", "l aa├' b╰"},
		{"a header between", "l a:1 # b:1 o", "l a╰' # b o"},
		{"the first after a group", "l a:1 /b:1 o", "l a╰' b o"},
		{"a group of its own", "# l a:1 b:1 /o", "# l a├' b╰ o"},
		{"a member's sessions", "l a:1 ~ ~ b:1 ~", "l a├' ~│ ~│ b╰ ~"},
		{"a member's sessions, two deep", "l a:1 aa:2 ~ ab:2 b:1", "l a├' aa│├' ~││ ab│╰ b╰"},
	} {
		type row struct {
			id          string
			depth       int
			leaf, cut   bool
			head, leafy bool
			line        sbNestLine
		}
		var rows []row
		for _, f := range strings.Fields(tc.rows) {
			r := row{id: f}
			if r.cut = strings.HasPrefix(f, "/"); r.cut {
				r.id = f[1:]
			}
			if id, d, ok := strings.Cut(r.id, ":"); ok {
				r.id, r.depth = id, int(d[0]-'0')
			}
			r.head, r.leaf = f == "#", f == "~"
			r.line = sbNestLine{on: true, past: 0xff} // a kept row's old one
			rows = append(rows, r)
		}
		a := nestTestApp(parent)
		a.sbNestLink(len(rows), func(i int) (sbNestRow, bool) {
			r := &rows[i]
			if r.head {
				return sbNestRow{}, false
			}
			return sbNestRow{id: strings.Trim(r.id, "~"), depth: &r.depth, leaf: r.leaf, cut: r.cut, line: &r.line}, true
		})
		var got []string
		for _, r := range rows {
			s := r.id
			if r.head {
				got = append(got, s)
				continue
			}
			own := r.depth
			if r.leaf {
				own = leadNestMax + 1
			}
			for d := 1; d < own; d++ {
				if r.line.past&(1<<d) != 0 {
					s += "│"
				} else if r.line.on {
					s += " "
				}
			}
			if r.line.on {
				if r.line.last {
					s += "╰"
				} else {
					s += "├"
				}
				if r.line.first {
					s += "'"
				}
			}
			if r.line.past>>min(own, 7) != 0 && !r.leaf || r.line.past&1 != 0 {
				t.Errorf("%s: %s has a line where none can be: %08b", tc.name, r.id, r.line.past)
			}
			got = append(got, s)
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, g, tc.want)
		}
	}
}

// What is drawn, in every layout, light and dark: from under a parent's
// title to the middle of its last chat's the line has no gap, no stretch
// drawn twice and nothing under it, each chat has its arm, and no title is
// touched.
func TestSbNestLinesMeet(t *testing.T) {
	i18n.SetLanguage("en")
	s := func(v string) *string { return &v }
	now := time.Now().UTC()
	defer func() { w3Cur = w3State{} }()
	titles := map[string]string{"l": "Release plan", "a": "First part", "aa": "Inner one", "ab": "Inner two", "b": "Second part", "c": "Third part", "o": "Other chat"}
	for _, mode := range []string{"simple", "project", "gtd", "smart", "simple grouped", "project grouped", "simple win98", "project win98", "gtd win98", "simple winxp", "project winxp", "simple qq2006", "project qq2006"} {
		for _, dark := range []bool{false, true} {
			mode, retro := mode, ""
			if m, th, ok := strings.Cut(mode, " "); ok && th != "grouped" { // their rows have sizes of their own
				if mode, retro = m, th; dark {
					continue
				}
			}
			name := strings.ReplaceAll(mode, " ", "-") + map[bool]string{false: "-light", true: "-dark"}[dark]
			if retro != "" {
				name = mode + "-" + retro
			}
			t.Run(name, func(t *testing.T) {
				a := nestTestApp(map[string]string{"a": "l", "b": "l", "c": "l", "aa": "a", "ab": "a"})
				a.threadsReady, a.sidebarShown = true, true
				a.leadHub().allAt = time.Now()
				a.settingsTree = map[string]any{}
				if retro != "" {
					a.settingsTree["themeConfig"] = map[string]any{"lightTheme": retro, "darkTheme": retro}
				}
				var grouped bool
				a.sidebarMode, grouped = strings.CutSuffix(mode, " grouped")
				a.sbInit()
				a.sb.workspaces = []api.Workspace{{ID: "p1", Name: "Website"}}
				a.sb.collapsedGroups = map[string]bool{}
				a.sb.gtdOpen["inbox"] = true
				a.sb.projRevealed["p1"] = true // every chat, not the first few
				a.sb.smart.state = api.SmartCategoriesState{Version: 1, Categories: []api.SmartCategory{{ID: "c1", Name: "Work", Icon: "code"}}, Assignments: map[string]api.SmartAssignment{}}
				for i, id := range []string{"l", "a", "aa", "ab", "b", "c", "o"} {
					th := api.Thread{ID: id, Title: titles[id]}
					if grouped && id != "o" {
						th = makeGroupedThread(id, titles[id], &sbThreadGroup{ID: "g1", Name: "Release 1.70"})
					} else if mode == "gtd" {
						th.Metadata = json.RawMessage(`{"gtdStatus":"inbox"}`)
					}
					th.WorkspaceID, th.UpdatedAt = s("p1"), now.Add(-time.Duration(i)*time.Minute).Format(time.RFC3339)
					a.threads = append(a.threads, th)
					a.sb.smart.state.Assignments[id] = api.SmartAssignment{CategoryID: "c1"}
				}
				a.current = "b" // lit, the line beside it
				a.sb.smart.rev++
				a.sbTouch()
				tt := ui.NewTester(a.View, 1100, 760)
				tt.SetScale(2)
				tt.SetDark(dark)
				for i := 0; i < 45; i++ {
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
				}
				if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
					leadNestShot(tt, filepath.Join(dir, "nest-"+name+".png"))
				}
				at := map[string]ui.Rect{}
				for id, title := range titles {
					for _, r := range tt.FindAll(title) { // the title, not the row's label or the page's
						if old, ok := at[id]; r.X < a.sb.width && (!ok || r.X > old.X) {
							at[id] = r
						}
					}
					if _, ok := at[id]; !ok {
						t.Fatalf("no %q: %q", title, tt.Texts())
					}
				}
				if (a.retroName(dark) != "") != (retro != "") {
					t.Fatalf("drawn in %q", a.retroName(dark))
				}
				img := tt.Image()
				foot := 11 // from a title's middle to where the line under it has begun
				if retro != "" && mode == "project" {
					foot += 18 // under its second line (QQ2006's is the lowest)
				}
				nestTreeDrawn(t, img, foot, at["l"], at["a"], at["b"], at["c"])
				nestTreeDrawn(t, img, foot, at["a"], at["aa"], at["ab"])
				if at["aa"].X <= at["a"].X+8 || at["a"].X <= at["l"].X+8 || at["a"].X != at["c"].X {
					t.Errorf("the steps: %v", at)
				}
			})
		}
	}
}

// nestTreeDrawn checks the line from a parent's title to its chats' (2 px to
// a point).
func nestTreeDrawn(t *testing.T, img image.Image, foot int, parent ui.Rect, kids ...ui.Rect) {
	t.Helper()
	ink := func(x, y int) int { // how far a pixel is from what is left of the line
		r, g, b, _ := img.At(x, y).RGBA()
		R, G, B, _ := img.At(x-7, y).RGBA()
		d := 0
		for _, v := range [3][2]uint32{{r, R}, {g, G}, {b, B}} {
			d += max(int(v[0]>>8)-int(v[1]>>8), int(v[1]>>8)-int(v[0]>>8))
		}
		return d
	}
	mid := func(r ui.Rect) int { return int((r.Y + r.H/2) * 2) }
	last := kids[len(kids)-1]
	// The column: inked halfway between the first two rows' middles.
	from, probe := mid(parent)+2*foot, mid(kids[0])-16
	col := -1
	for x := int(kids[0].X*2) - 2; x > int(kids[0].X*2)-60; x-- {
		if ink(x, probe) > 12 && ink(x, mid(last)-16) > 12 && ink(x+7, probe) > 12 { // not what is right of it
			col = x
			break
		}
	}
	if col < 0 {
		t.Errorf("no line left of the chats at x %.1f", kids[0].X)
		return
	}
	lo, hi := 1<<30, 0
	for y := from; y < mid(last)-12; y++ {
		v := ink(col, y)
		lo, hi = min(lo, v), max(hi, v)
		if v <= 12 {
			t.Errorf("a gap in the line at y %.1f", float32(y)/2)
			return
		}
	}
	if hi > lo*3/2 {
		t.Errorf("the line is not even: from %d to %d", lo, hi)
	}
	if v := ink(col, mid(last)+10); v > 12 {
		t.Errorf("the line runs on under the last chat (%d)", v)
	}
	for _, k := range kids {
		arm := 0
		for y := mid(k) - 4; y <= mid(k)+4; y++ {
			r, g, b, _ := img.At(col+10, y).RGBA()
			R, G, B, _ := img.At(col+10, y-8).RGBA()
			if d := max(int(r>>8)-int(R>>8), int(R>>8)-int(r>>8)) + max(int(g>>8)-int(G>>8), int(G>>8)-int(g>>8)) + max(int(b>>8)-int(B>>8), int(B>>8)-int(b>>8)); d > 12 {
				arm++
			}
		}
		if arm == 0 {
			t.Errorf("no arm to the chat at y %.1f", k.Y)
		}
		if air := k.X - float32(col)/2; air < 9 {
			t.Errorf("the title at x %.1f is %.1f from the line", k.X, air)
		}
	}
}
