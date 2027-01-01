//go:build e2e

package app

// The More menu's grouping, workspace style and sort in All computers.
// Both computers are the same fake, so every id is on both: what is done to
// one computer's must not show on the other's.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type hdsAllRig struct {
	a  *App
	p  *pump
	tt *ui.Tester
}

func newHdsAllRig(t *testing.T) *hdsAllRig {
	t.Helper()
	target, _ := url.Parse(hdsFakeHerdr(t))
	rp := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/herdr-remote/tok/studio")
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	a, p, tt := hdtE2E(t, 640, 1000, func(a *App, c *ui.Context, pal *theme.Palette) {
		if a.hds.reg == nil {
			return
		}
		sel := a.hdsSelected()
		ui.Column(c).Width(280).FillHeight().Background(pal.Sidebar).Children(func() {
			hdsTestHead(a, c, pal, sel)
			a.hdsNav(c, pal, sel)
		})
		a.hdsCtxMenuView(c, pal, sel)
	})
	a.post = func(fn func()) { p.post(func() { fn(); tt.Frame() }) }
	a.ctx = context.Background()
	r := &hdsAllRig{a, p, tt}
	a.navigate("/agents")
	p.post(func() {
		reg := herdr.NewRegistry(front.URL, hdsAllRemote{[]herdr.RemoteHost{{ID: "studio", Label: "Studio"}}}, hdsPrefs{})
		a.hds.reg, a.hds.watched = reg, map[string]bool{}
		reg.Subscribe(func() { a.update(func() {}) })
		reg.Refresh()
		a.hdsSetAllHosts(true)
	})
	r.until(t, "both computers' chats", func() bool { return len(r.rows("Refactor the hosts list")) == 2 })
	hdtSettle(p, tt, 1800*time.Millisecond) // the fake's second snapshot
	return r
}

func (r *hdsAllRig) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; {
		hdtSettle(r.p, r.tt, 200*time.Millisecond)
		if ok() {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("never saw %s: %q", what, r.tt.Texts())
		}
	}
}

// rows is where text stands, once a line, from the top.
func (r *hdsAllRig) rows(text string) []ui.Rect {
	var out []ui.Rect
	for _, b := range r.tt.FindAll(text) {
		if !slices.ContainsFunc(out, func(o ui.Rect) bool { return b.Y < o.Y+o.H && o.Y < b.Y+b.H }) {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b ui.Rect) int { return int(a.Y - b.Y) })
	return out
}

func (r *hdsAllRig) click(b ui.Rect) {
	r.tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	hdtSettle(r.p, r.tt, 600*time.Millisecond)
	r.tt.Move(10, 10)

	hdtSettle(r.p, r.tt, 300*time.Millisecond)
}

// more picks label in the Filter menu's Group and sort submenu.
func (r *hdsAllRig) more(t *testing.T, label string) {
	t.Helper()
	if err := r.tt.Click("Filter"); err != nil {
		t.Fatalf("no Filter button: %v: %q", err, r.tt.Texts())
	}
	hdtSettle(r.p, r.tt, 400*time.Millisecond)
	g, ok := r.tt.Find("Group and sort")
	if !ok {
		t.Fatalf("no Group and sort in the menu: %q", r.tt.Texts())
	}
	r.tt.Move(g.X+g.W/2, g.Y+g.H/2)
	hdtSettle(r.p, r.tt, 500*time.Millisecond)
	m := r.tt.FindAll(label)
	if len(m) == 0 {
		t.Fatalf("no %q in the submenu: %q", label, r.tt.Texts())
	}
	r.click(m[len(m)-1])
	r.until(t, "the menu gone", func() bool {
		return !r.a.hds.moreMenu && !r.tt.HasText("Group and sort") && !r.tt.HasText("Sort workspaces")
	})
}

func TestE2EHdsAllGrouping(t *testing.T) {
	r := newHdsAllRig(t)
	shot(t, r.tt, "hds-all-status")

	r.more(t, "Group by workspace")
	shot(t, r.tt, "hds-all-byws")
	// Under each computer its workspaces, each over its own chats.
	mac, studio := r.rows("This Mac"), r.rows("Studio")
	old, flaky := r.rows("Refactor the hosts list"), r.rows("Look into flaky tests")
	if len(old) != 2 || len(flaky) != 2 {
		t.Fatalf("rows: %v, %v in %q", old, flaky, r.tt.Texts())
	}
	heads := r.rows("herdr") // one on each computer
	if len(heads) != 2 {
		t.Fatalf("herdr stands %d times, want a head on each computer: %q", len(heads), r.tt.Texts())
	}
	m, s := mac[len(mac)-1].Y, studio[len(studio)-1].Y
	ys := []float32{m, old[0].Y, heads[0].Y, flaky[0].Y, s, old[1].Y, heads[1].Y, flaky[1].Y}
	if !slices.IsSorted(ys) {
		t.Fatalf("out of order: %v", ys)
	}

	r.more(t, "Tree")
	shot(t, r.tt, "hds-all-tree")
	if len(r.rows("Look into flaky tests")) != 2 || r.tt.HasText("Workspaces") {
		t.Fatalf("tree: %q", r.tt.Texts())
	}
	n := len(r.rows("alma"))
	if n != 2 {
		t.Fatalf("alma's folder stands %d times, want one on each computer: %q", n, r.tt.Texts())
	}
	// A folder closed on one computer stays open on the other.
	r.click(r.rows("alma")[1])
	if got := len(r.rows("Refactor the hosts list")); got != 1 {
		t.Fatalf("one folder closed, %d of the chats in it left: %q", got, r.tt.Texts())
	}
	r.click(r.rows("alma")[1])

	r.more(t, "Chips")
	r.more(t, "Smart categories")
	shot(t, r.tt, "hds-all-smart")
	if got := len(r.rows("Reclassify")); got != 2 {
		t.Fatalf("smart categories on %d computers: %q", got, r.tt.Texts())
	}
}

func TestE2EHdsAllFilter(t *testing.T) {
	r := newHdsAllRig(t)
	const old, flaky = "Refactor the hosts list", "Look into flaky tests"
	pick := func(style string, open func(host string)) {
		t.Run(style, func(t *testing.T) {
			r.more(t, style)
			shot(t, r.tt, "hds-all-"+strings.ToLower(style))
			open("studio")
			shot(t, r.tt, "hds-all-"+strings.ToLower(style)+"-picked")
			r.until(t, "the filter on Studio's herdr", func() bool { return r.a.hdsProject(hdsAllHostID) == hdsAllID("studio", "w2") })
			hdtSettle(r.p, r.tt, 500*time.Millisecond)
			// Only Studio's herdr workspace, and its chat on the right.
			if len(r.rows(flaky)) != 1 || len(r.rows(old)) != 0 {
				t.Fatalf("picked: %q", r.tt.Texts())
			}
			if h, pane, _ := hdsRouteOf(r.a.cvRoute()); h != "studio" || pane != "p4" && pane != "p5" {
				t.Fatalf("picking opened %q", r.a.cvRoute())
			}
			if !r.a.hdsAllHostsOn(r.a.hdsSelected()) {
				t.Fatal("picking left All computers")
			}
			if r.a.hdsProject("studio") != "" {
				t.Errorf("Studio's own filter moved to %q", r.a.hdsProject("studio"))
			}
			r.a.post(func() { r.a.hdsPickProject(r.a.hdsAllSel(r.a.hdsSelected()), "") })
			r.until(t, "every chat again", func() bool { return len(r.rows(old)) == 2 })
		})
	}
	// Each look lists This Mac's alma and herdr, then Studio's.
	second := func(string) {
		h := r.tt.FindAll("herdr · Studio")
		if len(h) == 0 {
			t.Fatalf("no herdr on Studio: %q", r.tt.Texts())
		}
		r.click(h[0])
	}
	pick("Chips", second)
	pick("Cards", second)
	pick("Dropdown", func(h string) {
		b := r.tt.FindAll("All workspaces")
		if len(b) == 0 {
			t.Fatalf("no dropdown: %q", r.tt.Texts())
		}
		r.click(b[0])
		second(h)
	})
	pick("Deck", func(string) {
		b := r.tt.FindAll("All workspaces")
		if len(b) == 0 {
			t.Fatalf("no deck: %q", r.tt.Texts())
		}
		card := b[0] // the deck's face, not one of the pips below it
		for _, q := range b[1:] {
			if q.W*q.H > card.W*card.H {
				card = q
			}
		}
		for range 4 { // from All: alma, herdr, alma, herdr
			was := r.a.hdsProject(hdsAllHostID)
			r.click(card)
			r.until(t, "the next card", func() bool { return r.a.hdsProject(hdsAllHostID) != was })
		}
	})
}

// A chat of another workspace opened moves the filter there, and a drag or a
// menu goes to the row's own computer.
func TestE2EHdsAllFilterFollows(t *testing.T) {
	r := newHdsAllRig(t)
	r.a.post(func() {
		all := r.a.hdsAllSel(r.a.hdsSelected())
		r.a.hdsPickProject(all, hdsAllID("studio", "w2"))
	})
	r.until(t, "Studio's herdr alone", func() bool { return len(r.rows("Refactor the hosts list")) == 0 })
	r.a.post(func() { r.a.hdsOpenPane(herdr.LocalHostID, "p3") })
	r.until(t, "the filter on This Mac's alma", func() bool {
		return r.a.hdsProject(hdsAllHostID) == hdsAllID(herdr.LocalHostID, "w1") && len(r.rows("Refactor the hosts list")) == 1
	})
	r.a.post(func() { r.a.hdsPickProject(r.a.hdsAllSel(r.a.hdsSelected()), "") })
	r.until(t, "every chat", func() bool { return len(r.rows("Refactor the hosts list")) == 2 })
	r.more(t, "Chips")

	b := r.tt.FindAll("herdr · Studio")
	if len(b) == 0 {
		t.Fatalf("no chip: %q", r.tt.Texts())
	}
	r.tt.RightClickAt(b[0].X+b[0].W/2, b[0].Y+b[0].H/2)
	hdtSettle(r.p, r.tt, 400*time.Millisecond)
	if m := r.a.hds.ctxMenu; m == nil || m.host != "studio" || m.ws == nil || m.ws.ID != "w2" {
		t.Fatalf("the chip's menu is on %+v", m)
	}
	r.a.post(func() { r.a.hds.ctxMenu = nil })
	hdtSettle(r.p, r.tt, 600*time.Millisecond)

	// Two rows of the same id, one on each computer: only one is dragged.
	r.more(t, "Group by workspace")
	row := r.rows("Refactor the hosts list")[0]
	x, y := row.X+row.W/2, row.Y+row.H/2
	r.tt.Move(x, y)
	r.tt.Press(x, y)
	for i := range 8 {
		r.tt.Move(x, y-float32(i*4))
		r.tt.Frame()
	}
	d := r.a.hds.drag
	shot(t, r.tt, "hds-all-drag")
	if d == nil || d.host != herdr.LocalHostID || !d.moved {
		t.Fatalf("dragging %+v (by workspace: %v): %q", d, r.a.hds.byWorkspace, r.tt.Texts())
	}
	r.tt.Release(x, y-28)
	hdtSettle(r.p, r.tt, 300*time.Millisecond)
	if r.a.hds.drag != nil {
		t.Fatal("still dragged after the release")
	}
}

// Once the workspace bar scrolled away the Filter menu switches it, over
// every computer's workspaces too.
func TestE2EHdsAllHeaderSwitcher(t *testing.T) {
	r := newHdsAllRig(t)
	r.more(t, "Chips") // the look with a bar to scroll away
	r.tt.SetSize(280, 300)
	hdtSettle(r.p, r.tt, 300*time.Millisecond)
	r.tt.Scroll(140, 200, 0, 400)
	r.until(t, "the bar scrolled away", func() bool { return r.a.hds.barGone })
	shot(t, r.tt, "hds-all-header")
	if err := r.tt.Click("Filter"); err != nil {
		t.Fatalf("no Filter button: %v: %q", err, r.tt.Texts())
	}
	hdtSettle(r.p, r.tt, 400*time.Millisecond)
	if m := r.tt.FindAll("herdr · Studio"); len(m) == 0 {
		t.Fatalf("Studio's workspaces are not in the menu: %q", r.tt.Texts())
	} else {
		r.click(m[len(m)-1])
	}
	if got := r.a.hdsProject(hdsAllHostID); got != hdsAllID("studio", "w2") {
		t.Fatalf("the filter is on %q: %q", got, r.tt.Texts())
	}
	shot(t, r.tt, "hds-all-header-picked")
}
