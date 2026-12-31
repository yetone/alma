package app

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// foldFrames is a fold watched frame by frame: where a text under the
// group is.
type foldFrames struct {
	t  *testing.T
	tt *ui.Tester
}

func (f foldFrames) y(text string) float32 {
	f.t.Helper()
	r, ok := f.tt.Find(text)
	if !ok {
		return -1
	}
	return r.Y
}

// watch steps the fold frame by frame and returns the places of text.
func (f foldFrames) watch(text string, d time.Duration) []float32 {
	f.t.Helper()
	ys := []float32{f.y(text)}
	for at := time.Duration(0); at < d; at += 8 * time.Millisecond {
		f.tt.Advance(8 * time.Millisecond)
		ys = append(ys, f.y(text))
	}
	return ys
}

// smooth fails when ys turns back or jumps: no frame moves more than a
// quarter of the way, and the last place is reached by the end.
func (f foldFrames) smooth(what string, ys []float32, total float32) {
	f.t.Helper()
	way := ys[len(ys)-1] - ys[0]
	if d := way - total; d > 1 || d < -1 {
		f.t.Errorf("%s: moved %.1f in all, want %.1f\n%v", what, way, total, ys)
		return
	}
	dir := float32(1)
	if way < 0 {
		dir = -1
	}
	for i := 1; i < len(ys); i++ {
		step := (ys[i] - ys[i-1]) * dir
		if step < -0.6 {
			f.t.Errorf("%s: frame %d turns back by %.1f\n%v", what, i, step, ys)
			return
		}
		if step > way*dir/4+1 {
			f.t.Errorf("%s: frame %d jumps %.1f of %.1f\n%v", what, i, step, way*dir, ys)
			return
		}
	}
}

func foldApp(t *testing.T, mode string, perProject int) (*App, *ui.Tester) {
	t.Helper()
	a, _ := liveApp()
	a.settingsTree = map[string]any{}
	a.sidebarMode = mode
	a.sidebarShown = true
	a.sbInit()
	ptr := func(v string) *string { return &v }
	now := time.Now().UTC()
	for i, name := range []string{"Alpha", "Beta", "Gamma"} {
		id := fmt.Sprintf("p%d", i+1)
		a.sb.workspaces = append(a.sb.workspaces, api.Workspace{ID: id, Name: name, Path: "/src/" + name})
		n := perProject
		if i > 0 {
			n = 2
		}
		for k := range n {
			a.threads = append(a.threads, api.Thread{ID: fmt.Sprintf("%s-t%d", id, k), Title: fmt.Sprintf("%s chat %d", name, k),
				WorkspaceID: ptr(id), UpdatedAt: now.Add(-time.Duration(i*1000+k) * time.Minute).Format(time.RFC3339)})
		}
	}
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 760)
	tt.SetRefreshRate(120)
	tt.Frame()
	tt.Advance(2 * time.Second)
	return a, tt
}

// foldCase is a group of the sidebar: its header, and a text under it that
// moves as it folds.
type foldCase struct {
	name, mode    string
	header, under string
	row           string // one of its own rows
	set           func(a *App)
}

func foldCases() []foldCase {
	label := func(a *App, id, status string) {
		for i := range a.threads {
			if strings.HasPrefix(a.threads[i].ID, id+"-") {
				a.threads[i].Metadata = json.RawMessage(`{"gtdStatus":"` + status + `"}`)
			}
		}
	}
	return []foldCase{
		{name: "project", mode: "project", header: "Alpha", under: "Beta", row: "Alpha chat 0"},
		{name: "smart", mode: "smart", header: "Docs", under: "Bugs", row: "Alpha chat 0", set: func(a *App) {
			st := &a.sb.smart.state
			st.Version = 1
			st.Categories = []api.SmartCategory{{ID: "docs", Name: "Docs", Icon: "palette"}, {ID: "bugs", Name: "Bugs", Icon: "bug", Order: 1}}
			st.Assignments = map[string]api.SmartAssignment{}
			for _, t := range a.threads {
				if strings.HasPrefix(t.ID, "p1-") {
					st.Assignments[t.ID] = api.SmartAssignment{CategoryID: "docs"}
				} else {
					st.Assignments[t.ID] = api.SmartAssignment{CategoryID: "bugs"}
				}
			}
			a.sb.smart.rev++
		}},
		{name: "gtd", mode: "gtd", header: "To Do", under: "In Progress", row: "Alpha chat 0", set: func(a *App) {
			label(a, "p1", "todo")
			label(a, "p2", "in_progress")
			label(a, "p3", "inbox")
			a.sb.gtdOpen["todo"] = true
			a.sb.gtdOpen["inbox"] = false
		}},
		{name: "simple", mode: "simple", header: "Pair", under: "Beta chat 0", row: "Alpha chat 0", set: func(a *App) {
			for i := range a.threads {
				if strings.HasPrefix(a.threads[i].ID, "p1-") {
					a.threads[i].Metadata = json.RawMessage(`{"threadGroup":{"id":"g1","name":"Pair"}}`)
				}
			}
			a.sb.collapsedGroups = map[string]bool{}
		}},
		{name: "bots", mode: "project", header: "Bots", under: "Rooms", row: "Writer", set: foldBots},
		{name: "rooms", mode: "project", header: "Rooms", under: "Alpha", row: "Plans", set: foldBots},
		{name: "pinned", mode: "project", header: "Pinned", under: "Alpha", row: "Beta chat 1", set: func(a *App) {
			for i := range a.threads {
				if slot := 1; a.threads[i].ID == "p2-t1" {
					a.threads[i].SidebarPinSlot = &slot
				}
			}
		}},
		{name: "unread", mode: "project", header: "Unread replies", under: "Alpha", row: "Gamma chat 1", set: func(a *App) { a.unread["p3-t1"] = true }},
	}
}

func foldBots(a *App) {
	a.client = api.NewClient("http://127.0.0.1:1")
	a.bots.loaded = true
	dm := "dm1"
	a.bots.bots = []api.BotProfile{{ID: "b1", Name: "Writer", Slug: "writer", Enabled: true, DmThreadID: &dm},
		{ID: "b2", Name: "Reviewer", Slug: "reviewer", Enabled: true}}
	a.bots.rooms = []api.BotRoom{{ThreadID: "r1", Title: "Plans"}, {ThreadID: "r2", Title: "Reviews"}}
}

func (k foldCase) app(t *testing.T, n int) (*App, foldFrames) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a, tt := foldApp(t, k.mode, n)
	a.unread = map[string]bool{} // another test's are kept on the disk
	if k.set != nil {
		k.set(a)
		a.sbTouch()
		tt.Frame()
		tt.Advance(2 * time.Second)
	}
	f := foldFrames{t, tt}
	for _, s := range []string{k.header, k.row, k.under} {
		if f.y(s) < 0 && (s != k.under || n <= 4) { // under a long group it is out of sight
			t.Fatalf("no %q in the sidebar", s)
		}
	}
	return a, f
}

// foldCurve is the one motion: the part of the way made at a time, from
// rest (fold.go's spring, in closed form).
func foldCurve(at time.Duration, open bool) float32 {
	w := 2 * math.Pi / foldFor(open).Seconds() * max(at.Seconds(), 0)
	return float32(1 - (1+w)*math.Exp(-w))
}

// alike fails when ys is not the one motion, at most three frames after
// the click.
func (f foldFrames) alike(what string, ys []float32, open bool) {
	f.t.Helper()
	from, to := ys[0], ys[len(ys)-1]
	best := float32(9)
	at := 0
	for lag := range 4 {
		off := float32(0)
		for i, y := range ys {
			d := (y-from)/(to-from) - foldCurve(time.Duration(i-lag)*8*time.Millisecond, open)
			off = max(off, d, -d)
		}
		if off < best {
			best, at = off, lag
		}
	}
	if best > 0.08 {
		f.t.Errorf("%s is not the one fold: %.0f%% off it at best (%d frames late)\n%v", what, best*100, at, ys)
	}
}

// Every group of the sidebar folds by one motion: what is under it glides,
// never jumps, in the same time on the same curve, and comes back to where
// it was.
func TestSidebarFoldsAlike(t *testing.T) {
	for _, k := range foldCases() {
		t.Run(k.name, func(t *testing.T) {
			_, f := k.app(t, 4)
			open, rows := f.y(k.under), f.tt.FindAll(k.row)
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys := append([]float32{open}, f.watch(k.under, 700*time.Millisecond)...)
			shut := ys[len(ys)-1]
			if shut >= open-20 {
				t.Fatalf("%q did not move up: %.1f to %.1f", k.under, open, shut)
			}
			f.smooth("shut", ys, shut-open)
			f.alike("shut", ys, false)
			// A pinned or unread chat is in its project's list too.
			if left := f.tt.FindAll(k.row); len(left) >= len(rows) {
				t.Errorf("%q is in the list still with its group shut: %v, %v before\n%q", k.row, left, rows, f.tt.Texts())
			}
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys = append([]float32{shut}, f.watch(k.under, 700*time.Millisecond)...)
			f.smooth("open", ys, open-shut)
			f.alike("open", ys, true)
		})
	}
}

// A click while a group folds turns it around from where it is.
func TestSidebarFoldTurnsAround(t *testing.T) {
	for _, k := range foldCases() {
		t.Run(k.name, func(t *testing.T) {
			_, f := k.app(t, 4)
			open := f.y(k.under)
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys := f.watch(k.under, 48*time.Millisecond)
			mid := ys[len(ys)-1]
			if mid > open-4 {
				t.Fatalf("not on its way: %.1f of %.1f", mid, open)
			}
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys = f.watch(k.under, 700*time.Millisecond)
			for i, y := range append([]float32{mid}, ys...)[:len(ys)] {
				if d := ys[i] - y; d > (open-mid)/3 || d < (mid-open)/3 {
					t.Errorf("frame %d jumps from %.1f to %.1f", i, y, ys[i])
				}
			}
			if end := ys[len(ys)-1]; end < open-1 || end > open+1 {
				t.Errorf("came back to %.1f, not %.1f\n%v", end, open, ys)
			}
			// It has a speed to lose first: it goes on a little, not far.
			low, at := mid, 0
			for i, y := range ys {
				if y < low {
					low, at = y, i
				}
			}
			if at > 8 || low < mid-(open-mid) {
				t.Errorf("went on shutting for %d frames, to %.1f, after the click at %.1f\n%v", at, low, mid, ys)
			}
		})
	}
}

// With less motion asked for, a group opens and shuts at once.
func TestSidebarFoldReducedMotion(t *testing.T) {
	for _, k := range foldCases() {
		t.Run(k.name, func(t *testing.T) {
			_, f := k.app(t, 4)
			f.tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			f.tt.Frame()
			open := f.y(k.under)
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys := f.watch(k.under, 700*time.Millisecond)
			shut := ys[len(ys)-1]
			if shut >= open-20 {
				t.Fatalf("did not shut: %.1f to %.1f", open, shut)
			}
			for _, y := range ys {
				if d1, d2 := y-open, y-shut; (d1 > 1 || d1 < -1) && (d2 > 1 || d2 < -1) {
					t.Fatalf("moved, at %.1f between %.1f and %.1f\n%v", y, open, shut, ys)
				}
			}
		})
	}
}

// One chat or four hundred, a project folds alike.
func TestSidebarFoldProject(t *testing.T) {
	for _, n := range []int{1, 4, 40} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			a, f := foldCases()[0].app(t, n)
			open := f.y("Beta")
			if err := f.tt.Click("Alpha"); err != nil {
				t.Fatal(err)
			}
			ys := append([]float32{open}, f.watch("Beta", 700*time.Millisecond)...)
			shut := ys[len(ys)-1]
			f.smooth("shut", ys, shut-open)
			if a.sb.mo.folds.proj.moving() {
				t.Error("still folding")
			}
			if err := f.tt.Click("Alpha"); err != nil {
				t.Fatal(err)
			}
			f.smooth("open", append([]float32{shut}, f.watch("Beta", 700*time.Millisecond)...), open-shut)
		})
	}
}

// The open chat stays in sight under its shut project, and the rows on
// both sides of it fold.
func TestSidebarFoldKeepsOpenChat(t *testing.T) {
	a, f := foldCases()[0].app(t, 4)
	a.current = "p1-t2"
	a.sbTouch()
	f.tt.Advance(time.Second)
	open, chat := f.y("Beta"), f.y("Alpha chat 2")
	if err := f.tt.Click("Alpha"); err != nil {
		t.Fatal(err)
	}
	ys, cs := []float32{open}, []float32{chat}
	for range 88 {
		f.tt.Advance(8 * time.Millisecond)
		ys, cs = append(ys, f.y("Beta")), append(cs, f.y("Alpha chat 2"))
	}
	f.smooth("what is under", ys, ys[len(ys)-1]-open)
	f.smooth("the open chat", cs, cs[len(cs)-1]-chat)
	if cs[len(cs)-1] >= chat || ys[len(ys)-1] >= open {
		t.Errorf("chat %.1f to %.1f, Beta %.1f to %.1f", chat, cs[len(cs)-1], open, ys[len(ys)-1])
	}
}

// Shut from the header pinned over a scrolled list: that header stays put,
// and what is under the group comes up to it.
func TestSidebarFoldFromPinnedHeader(t *testing.T) {
	for _, k := range foldCases() {
		if k.name != "project" && k.name != "gtd" {
			continue
		}
		t.Run(k.name, func(t *testing.T) {
			a, f := k.app(t, 60)
			if k.name == "project" {
				a.sbProjToggleAll("p1", 0) // all of its chats
				f.tt.Advance(time.Second)
			} else {
				// Enough under it that the list can stay scrolled.
				p2 := "p2"
				for i := range 60 {
					a.threads = append(a.threads, api.Thread{ID: fmt.Sprintf("p2-more%d", i), Title: fmt.Sprintf("More %d", i),
						WorkspaceID: &p2, Metadata: json.RawMessage(`{"gtdStatus":"in_progress"}`)})
				}
				a.sb.gtdOpen["in_progress"] = true
				a.sb.gtdMore["status-todo"], a.sb.gtdMore["status-in_progress"] = true, true
				a.sbTouch()
				f.tt.Advance(time.Second)
			}
			f.tt.Scroll(60, 400, 0, 100)
			f.tt.Advance(time.Second)
			pin := f.y(k.header)
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			hs := f.watch(k.header, 700*time.Millisecond)
			for i, y := range hs {
				if d := y - pin; d > 1 || d < -1 {
					t.Fatalf("frame %d: the header moved from %.1f to %.1f\n%v", i, pin, y, hs)
				}
			}
			if y := f.y(k.under); y < pin || y > pin+80 {
				t.Errorf("%q ended at %.1f, header at %.1f", k.under, y, pin)
			}
		})
	}
}

// Shut from the header pinned over a list that is then too short to stay
// scrolled, the header comes down to its place by the same motion, not at
// once as the list's end comes into sight.
func TestSidebarFoldFromPinnedHeaderShortList(t *testing.T) {
	for _, k := range foldCases() {
		switch k.name {
		case "gtd":
		case "project":
			k.set = foldBots // something over the projects to come back to
		default:
			continue
		}
		t.Run(k.name, func(t *testing.T) {
			a, f := k.app(t, 60)
			rest := f.y(k.header)
			if k.name == "gtd" {
				a.sb.gtdMore["status-todo"] = true
				a.sbTouch()
			} else {
				a.sbProjToggleAll("p1", 0)
			}
			f.tt.Advance(time.Second)
			for range 4 {
				f.tt.Scroll(60, 400, 0, 200)
				f.tt.Advance(time.Second)
			}
			pin := f.y(k.header)
			if pin >= rest-20 {
				t.Fatalf("not scrolled: the header is at %.1f, %.1f at rest", pin, rest)
			}
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			ys := append([]float32{pin}, f.watch(k.header, 700*time.Millisecond)...)
			f.smooth("the header", ys, rest-pin)
			f.alike("the header", ys, false)
			if err := f.tt.Click(k.header); err != nil {
				t.Fatal(err)
			}
			for i, y := range f.watch(k.header, 700*time.Millisecond) {
				if y < rest-1 || y > rest+1 {
					t.Fatalf("opened again, frame %d has the header at %.1f, not %.1f", i, y, rest)
				}
			}
		})
	}
}

// A group shut near the end of a scrolled list: the list comes back with
// it, on the same curve.
func TestSidebarFoldAtTheEnd(t *testing.T) {
	k := foldCases()[0]
	k.set = foldBots
	a, f := k.app(t, 24)
	a.sbProjToggleAll("p1", 0)
	f.tt.Advance(time.Second)
	for range 8 {
		f.tt.Scroll(60, 400, 0, 200)
		f.tt.Advance(time.Second)
	}
	from := f.y("Gamma")
	if err := f.tt.Click("Alpha"); err != nil {
		t.Fatal(err)
	}
	ys := append([]float32{from}, f.watch("Gamma", 700*time.Millisecond)...)
	f.smooth("what is under", ys, ys[len(ys)-1]-from)
	f.alike("what is under", ys, false)
}
