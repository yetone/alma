package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// rcAllRemote is hq, over the local network, and a studio that can't be
// reached.
type rcAllRemote struct{}

func (rcAllRemote) Info() (string, bool, []herdr.RemoteHost, error) {
	return "t", true, []herdr.RemoteHost{{ID: "pc", Label: "hq"}, {ID: "st", Label: "studio"}}, nil
}
func (rcAllRemote) Status(id string) (herdr.TunnelStatus, error) {
	if id == "st" {
		return herdr.TunnelStatus{State: herdr.TunnelError}, nil
	}
	return herdr.TunnelStatus{State: herdr.TunnelReady, Route: "direct"}, nil
}
func (rcAllRemote) Connect(string) error   { return nil }
func (rcAllRemote) Reconnect(string) error { return nil }

// rcAllWindow is a window with three computers: this one with two chats
// (the first one open), hq with many, and the studio out of reach.
func rcAllWindow(t *testing.T, width float32) (r, k *App, tt *ui.Tester, frames func(int)) {
	t.Helper()
	dir, _ := os.MkdirTemp("", "rcall")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	for _, key := range []string{w8UnreadKey, w8UnreadKey + ":pc", w8UnreadKey + ":st"} { // one store for the package's tests
		was, ok := cvLocalGet(key)
		t.Cleanup(func() {
			if ok {
				cvLocalSet(key, was)
			} else {
				cvLocalDel(key)
			}
		})
	}
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{}`)) }))
	t.Cleanup(srv.Close)

	ch := make(chan func(), 1024)
	post := func(fn func()) { ch <- fn }
	at := func(min int) string {
		return time.Now().UTC().Add(-time.Duration(min) * time.Minute).Format(time.RFC3339)
	}
	fill := func(a *App, threads ...api.Thread) {
		a.post, a.connected, a.threads = post, true, threads
		a.current = threads[0].ID
		for _, th := range threads {
			a.state(th.ID).data = &api.ThreadWithMessages{Thread: th}
		}
	}
	r, _ = liveApp()
	fill(r, api.Thread{ID: "t1", Title: "Draft the launch note", UpdatedAt: at(1)},
		api.Thread{ID: "t2", Title: "Pick a mechanical keyboard", UpdatedAt: at(40)})
	r.hds.reg = herdr.NewRegistry(srv.URL, rcAllRemote{}, hdsPrefs{})
	r.hds.watched = map[string]bool{}
	t.Cleanup(r.hds.reg.Close)
	r.hds.reg.Refresh()
	r.rc.loaded, r.rc.aligned = true, true

	k, _ = liveApp()
	k.rc.parent, k.rc.host = r, "pc"
	threads := []api.Thread{{ID: "k1", Title: "Plan the spring trip", UpdatedAt: at(2)}, {ID: "k2", Title: "Notes on the garden", UpdatedAt: at(3)}}
	for i := 3; i <= 12; i++ {
		threads = append(threads, api.Thread{ID: fmt.Sprint("k", i), Title: fmt.Sprint("Weekly report ", i), UpdatedAt: at(i * 10)})
	}
	fill(k, threads...)
	st := New()
	st.post = post
	st.rc.parent, st.rc.host = r, "st"
	r.rc.kids = map[string]*App{"pc": k, "st": st}
	for _, x := range []*App{r, k, st} {
		x.sbInit()
		x.sb.width = width
	}

	tt = ui.NewTester(r.View, 1180, 760)
	tt.SetScale(2)
	frames = func(n int) {
		for range n {
			for drained := false; !drained; {
				select {
				case fn := <-ch:
					fn()
				default:
					drained = true
				}
			}
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	frames(40)
	return r, k, tt, frames
}

// rcAllPick opens the sidebar foot's computer menu and picks row.
func rcAllPick(t *testing.T, tt *ui.Tester, frames func(int), from, row string) {
	t.Helper()
	fs := tt.FindAll(from)
	if len(fs) == 0 {
		t.Fatalf("no %q at the sidebar's foot: %q", from, tt.Texts())
	}
	low := slices.MaxFunc(fs, func(a, b ui.Rect) int { return int(a.Y - b.Y) })
	tt.ClickAt(low.X+low.W/2, low.Y+low.H/2)
	frames(30)
	if row == "" {
		return
	}
	if row != "All computers" { // its name heads a section too: the menu's is the lowest
		fs = tt.FindAll(row)
		if len(fs) == 0 {
			t.Fatalf("no %q in the menu: %q", row, tt.Texts())
		}
		low = slices.MaxFunc(fs, func(a, b ui.Rect) int { return int(a.Y - b.Y) })
		tt.ClickAt(low.X+low.W/2, low.Y+low.H/2)
	} else if err := tt.Click(row); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	frames(40)
}

// The user (12-31): "这里应该能够切换到 All Computers。现在好像只能 herdr 才能够
// 切换，alma 不能切换。"
func TestRcAllComputers(t *testing.T) {
	r, k, tt, frames := rcAllWindow(t, 280)
	has := func(when string, want bool, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if tt.HasText(s) != want {
				t.Fatalf("%s: %q shown %v, want %v\n%q", when, s, !want, want, tt.Texts())
			}
		}
	}
	this := hdsHostName(r.rcHost(herdr.LocalHostID))
	has("one computer", true, "Draft the launch note")
	has("one computer", false, "Notes on the garden")
	rcAllPick(t, tt, frames, this, "")
	has("the menu", true, "All computers", "hq", "studio")
	rcSideShot(t, tt, "rc-all-1-menu")
	if err := tt.Click("All computers"); err != nil {
		t.Fatal(err)
	}
	frames(40)
	has("all", true, this, "hq", "studio", "Draft the launch note", "Pick a mechanical keyboard",
		"Plan the spring trip", "Notes on the garden", "Local network", "Can't reach studio", "4 more")
	has("all", false, "Weekly report 12")
	if r.rcFront() != r || r.current != "t1" {
		t.Fatalf("the open chat changed: %q", r.current)
	}
	rcSideShot(t, tt, "rc-all-2-list")

	front := func(when string, a *App, id string) {
		t.Helper()
		frames(40)
		if r.rcFront() != a || a.current != id {
			t.Fatalf("%s: this computer in front %v, chat %q, want %q", when, r.rcFront() == r, r.rcFront().current, id)
		}
		if r.rc.side.held || k.rc.side.held || r.rc.all.drawing != nil || r.rc.all.side != nil {
			t.Fatalf("%s: left held", when)
		}
		has(when, true, "Pick a mechanical keyboard", "Notes on the garden", "Can't reach studio")
	}
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatalf("%v: %q", err, tt.Texts())
		}
	}
	place, _ := tt.Find("Notes on the garden")
	click("Notes on the garden")
	front("hq's chat", k, "k2")
	if at, _ := tt.Find("Notes on the garden"); at != place {
		t.Errorf("the row moved from %+v to %+v", place, at)
	}
	rcSideShot(t, tt, "rc-all-3-hq")
	click("Pick a mechanical keyboard")
	front("back on this one", r, "t2")
	click("Notes on the garden") // the chat hq had open
	front("hq's open chat", k, "k2")

	// ⌘1–9 and Ctrl+Tab go through the list as it is drawn.
	tt.Key(ui.Cmd, ui.Key1)
	front("⌘1", r, "t1")
	tt.Key(ui.Cmd, ui.Key3)
	front("⌘3", k, "k1")
	r.sbNavigateRelative(-1)
	front("the chat before", r, "t2")
	r.sbNavigateRelative(1)
	front("the chat after", k, "k1")

	// Work and what waits on you come first, whatever the cap.
	k.generating["k12"] = true
	k.sbTouch()
	frames(60)
	busy, ok := tt.Find("Weekly report 12")
	first, _ := tt.Find("Plan the spring trip")
	if !ok || busy.Y > first.Y {
		t.Errorf("a working chat is at %+v (%v), the first settled one at %+v", busy, ok, first)
	}
	delete(k.generating, "k12")
	k.sbTouch()

	// N more, and a pick of one computer, leave the list for that one.
	frames(40)
	click("4 more")
	frames(60)
	has("hq alone", true, "Weekly report 12", "Notes on the garden")
	has("hq alone", false, "Pick a mechanical keyboard", "Can't reach studio")
	rcAllPick(t, tt, frames, "hq", "All computers")
	has("all again", true, "Pick a mechanical keyboard", "Notes on the garden")
	rcAllPick(t, tt, frames, "All computers", this)
	has("this one alone", true, "Pick a mechanical keyboard")
	has("this one alone", false, "Notes on the garden")
	if r.rcFront() != r {
		t.Error("this computer was picked, another is in front")
	}
}

// The list as drawn in the dark, and in a narrow sidebar: each section's
// name and state stay inside it, apart from each other.
func TestRcAllNarrowAndDark(t *testing.T) {
	for _, x := range []struct {
		name  string
		width float32
		dark  bool
	}{{"dark", 280, true}, {"narrow", 200, false}} {
		r, _, tt, frames := rcAllWindow(t, x.width)
		tt.SetDark(x.dark)
		r.rcSetAll(true)
		frames(60)
		rcSideShot(t, tt, "rc-all-7-"+x.name)
		at := func(s string) ui.Rect {
			fs := tt.FindAll(s)
			if len(fs) == 0 {
				t.Fatalf("%s: no %q in %q", x.name, s, tt.Texts())
			}
			return slices.MinFunc(fs, func(a, b ui.Rect) int { return int(a.X - b.X) })
		}
		for _, h := range [][2]string{{"hq", "Local network"}, {"studio", "Offline"}} {
			l, e := at(h[0]), at(h[1])
			if l.X+l.W > e.X || e.X+e.W > x.width || l.X < 0 {
				t.Errorf("%s: %q at %+v, %q at %+v, the sidebar is %v wide", x.name, h[0], l, h[1], e, x.width)
			}
		}
	}
}

// A row's menu acts on its own computer, and its overlays are drawn though
// another computer is in front.
func TestRcAllRowMenu(t *testing.T) {
	r, k, tt, frames := rcAllWindow(t, 280)
	r.rcSetAll(true)
	frames(40)
	if err := tt.RightClick("Notes on the garden"); err != nil {
		t.Fatal(err)
	}
	frames(30)
	if k.sb.menu == nil || r.sb.menu != nil {
		t.Fatalf("hq's menu %v, this computer's %v", k.sb.menu != nil, r.sb.menu != nil)
	}
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "Rename") }) {
		t.Fatalf("the menu is not drawn: %q", tt.Texts())
	}
	rcSideShot(t, tt, "rc-all-4-row-menu")
	if r.rcFront() != r || r.current != "t1" {
		t.Fatal("the menu opened the chat")
	}
	// A chat its server makes for it comes to the front later.
	k.sb.menu = nil
	frames(2)
	k.navigate("k3")
	frames(20)
	if r.rcFront() != k || k.current != "k3" {
		t.Fatalf("hq's answer is not in front: %q", r.rcFront().current)
	}

	// Selecting chats is one computer's.
	r.rcSetAll(true)
	frames(20)
	k.sbEnterSelect("k2", "k2")
	if r.rcAllOn() || !k.selectMode || r.rcFront() != k {
		t.Fatalf("all %v, selecting %v", r.rcAllOn(), k.selectMode)
	}
	r.rcSetAll(true)
	frames(20)
	if k.selectMode {
		t.Error("still selecting in All computers")
	}
	// So is a layout by projects.
	r.rcFront().setSidebarMode("project")
	frames(20)
	if r.rcAllOn() || r.sidebarMode != "project" {
		t.Fatalf("all %v, layout %q", r.rcAllOn(), r.sidebarMode)
	}
	r.rcSetAll(true)
	frames(40)
	if !tt.HasText("Pick a mechanical keyboard") || !tt.HasText("Notes on the garden") {
		t.Fatalf("All computers with Projects set: %q", tt.Texts())
	}
}

// The chat in front is scrolled to when it changes, and only then.
func TestRcAllReveals(t *testing.T) {
	r, k, tt, frames := rcAllWindow(t, 280)
	st := r.rc.kids["st"]
	st.threadsReady = true
	for i := range 12 {
		id := fmt.Sprint("s", i)
		st.threads = append(st.threads, api.Thread{ID: id, Title: fmt.Sprint("Studio note ", i), UpdatedAt: time.Now().UTC().Add(-time.Duration(i) * time.Minute).Format(time.RFC3339)})
		st.state(id).data = &api.ThreadWithMessages{Thread: st.threads[i]}
	}
	st.sbTouch()
	r.rcSetAll(true)
	frames(40)
	s := &r.rc.all.scroll
	if s.Y != 0 || s.MaxY <= 0 {
		t.Fatalf("at the start: %v of %v", s.Y, s.MaxY)
	}
	in := func(when, title string) {
		t.Helper()
		frames(40)
		tabs, _ := tt.Find("Herdr")
		foot, _ := tt.Find("All computers")
		at := ui.Rect{}
		if fs := tt.FindAll(title); len(fs) > 0 {
			at = slices.MinFunc(fs, func(a, b ui.Rect) int { return int(a.X - b.X) })
		}
		if tabs.H == 0 || foot.H == 0 || at.H == 0 || at.Y < tabs.Y+tabs.H || at.Y+at.H > foot.Y {
			t.Errorf("%s: %q is at %+v, the tabs at %+v, the foot at %+v", when, title, at, tabs, foot)
		}
	}
	r.rcAllOpen(ux3Target{Thread: "s7", Chat: "st"})
	in("opened by key", "Studio note 7")
	if s.Y == 0 {
		t.Error("the list did not follow")
	}
	rcSideShot(t, tt, "rc-all-5-reveal")
	s.Y = 0
	frames(40)
	if s.Y != 0 {
		t.Error("the list went back to the open chat by itself")
	}
	k.rcAllOpen(ux3Target{Thread: "s11", Chat: "st"}) // past the cap
	in("past the cap", "Studio note 11")
	r.rcAllOpen(ux3Target{Thread: "t1", Chat: herdr.LocalHostID})
	in("this computer's", "Draft the launch note")
}

// An agent opened from the list has the list beside it, and any
// computer's chat opens from there.
func TestRcAllBesideAnAgent(t *testing.T) {
	r, k, tt, frames := rcSideWindow(t)
	r.rcSetAll(true)
	frames(40)
	has := func(when string, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if !tt.HasText(s) {
				t.Fatalf("%s: no %q in %q", when, s, tt.Texts())
			}
		}
	}
	rows := []string{rcSideAgent, "On this computer", "Plan the spring trip", "Notes on the garden"}
	has("at rest", rows...)
	for _, x := range []struct {
		title string
		app   *App
		id    string
	}{{"On this computer", r, "t1"}, {"Notes on the garden", k, "k2"}, {"Plan the spring trip", k, "k1"}, {"On this computer", r, "t1"}} {
		if !tt.HasText(rcSideAgent) {
			// herdr's agents are the picked computer's, and this one has none
			r.rcFront().ux3Open(ux3Target{Host: "pc", Pane: "p1", Merged: true})
		} else if err := tt.Click(rcSideAgent); err != nil {
			t.Fatal(err)
		}
		frames(40)
		if !r.hdsOn() {
			t.Fatal("the agent did not open")
		}
		has("beside the agent", rows[1:]...)
		rcSideShot(t, tt, "rc-all-6-agent")
		if err := tt.Click(x.title); err != nil {
			t.Fatal(err)
		}
		frames(40)
		if r.hdsOn() || r.rcFront() != x.app || x.app.current != x.id {
			t.Fatalf("%s: agent still shown %v, chat %q", x.title, r.hdsOn(), r.rcFront().current)
		}
		has("back", rows[1:]...)
	}
}

// The pick is remembered, and does nothing with one computer.
func TestRcAllRemembered(t *testing.T) {
	r, _, _, _ := rcAllWindow(t, 280)
	r.rcSetAll(true)
	b := New()
	if b.rcAllOn() {
		t.Error("one computer, listed as all")
	}
	b.hds.reg = r.hds.reg
	if !b.rcAllOn() {
		t.Error("the pick is forgotten")
	}
	r.rcShowHost("pc")
	b = New()
	b.hds.reg = r.hds.reg
	if b.rcAllOn() {
		t.Error("the pick stayed after one computer was picked")
	}
}

// Each computer's unread marks are kept apart: saved side by side under
// one key, the last to save dropped the others'.
func TestRcAllUnreadKeptApart(t *testing.T) {
	r, k, _, frames := rcAllWindow(t, 280)
	r.rcSetAll(true)
	frames(4)
	r.unread["t2"] = true
	frames(2)
	k.unread["k2"] = true
	frames(2)
	r.unread["t1"] = true
	frames(2)
	for _, x := range []struct {
		a    *App
		want []string
	}{{r, []string{"t1", "t2"}}, {k, []string{"k2"}}} {
		raw, _ := cvLocalGet(x.a.w8UnreadStore())
		for _, id := range x.want {
			if !strings.Contains(raw, `"`+id+`"`) {
				t.Errorf("%s: %q is not kept: %s", x.a.w8UnreadStore(), id, raw)
			}
		}
	}
}

func TestRcAllCap(t *testing.T) {
	row := func(i, depth int) lgFlatRow { return lgFlatRow{kind: lgFlatThread, rowIdx: i, depth: depth} }
	flat := []lgFlatRow{row(0, 0), row(1, 0), row(2, 1), row(3, 2), row(4, 0)}
	for i := 5; i < 16; i++ {
		flat = append(flat, row(i, 0))
	}
	units, hidden := rcAllCap(flat, func(fr *lgFlatRow) rcAllMark {
		switch fr.rowIdx {
		case 3: // under row 1, which it brings along
			return rcAllMark{rank: 0}
		case 14:
			return rcAllMark{rank: 1}
		case 15:
			return rcAllMark{rank: 2, keep: true}
		}
		return rcAllMark{rank: 2}
	})
	var got []int
	for _, u := range units {
		for _, fr := range u {
			got = append(got, fr.rowIdx)
		}
	}
	if want := []int{1, 2, 3, 14, 0, 4, 5, 6, 7, 8, 15}; !slices.Equal(got, want) || hidden != 5 {
		t.Errorf("rows %v and %d more, want %v and 5", got, hidden, want)
	}
}
