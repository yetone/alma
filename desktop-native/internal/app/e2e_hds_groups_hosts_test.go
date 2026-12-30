//go:build e2e

package app

// One group over two computers (GitHub: alma-releases#1164).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestE2EHdsGroupAcrossHosts(t *testing.T) {
	target, _ := url.Parse(hdsFakeHerdr(t))
	rp := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/herdr-remote/tok/studio")
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	a, p, tt := hdtE2E(t, 280, 900, func(a *App, c *ui.Context, pal *theme.Palette) {
		if a.hds.reg == nil {
			return
		}
		sel := a.hdsSelected()
		ui.Column(c).Width(280).FillHeight().Background(pal.Sidebar).Children(func() {
			a.hdsHeader(c, pal, sel)
			a.hdsNav(c, pal, sel)
		})
		a.hdsCtxMenuView(c, pal, sel)
	})
	a.post = func(fn func()) { p.post(func() { fn(); tt.Frame() }) }
	a.ctx = context.Background()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); {
			hdtSettle(p, tt, 150*time.Millisecond)
			if time.Now().After(end) {
				t.Fatalf("never saw %s: %q", what, tt.Texts())
			}
		}
		hdtSettle(p, tt, 500*time.Millisecond)
	}
	const local, studio, row = herdr.LocalHostID, "studio", "Look into flaky tests"
	p.post(func() {
		reg := herdr.NewRegistry(front.URL, hdsAllRemote{[]herdr.RemoteHost{{ID: studio, Label: "Studio"}}}, hdsPrefs{})
		a.hds.reg = reg
		a.hds.watched = map[string]bool{}
		reg.Subscribe(func() { a.update(func() {}) })
		reg.Refresh()
		a.hdsSetAllHosts(true)
	})
	wait("both computers' rows", func() bool { return len(tt.FindAll(row)) >= 4 })
	p.post(func() { a.hdsSetTabGroup(local, "t5", &herdr.ThreadGroup{ID: "grp_x", Name: "Project X"}) })

	// Studio's chat is offered the group this computer has.
	click := func(text string, last bool) {
		t.Helper()
		all := tt.FindAll(text)
		if len(all) == 0 {
			t.Fatalf("no %q: %q", text, tt.Texts())
		}
		r := all[0]
		if last {
			r = all[len(all)-1]
		}
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		hdtSettle(p, tt, 400*time.Millisecond)
	}
	var tab herdr.Tab
	p.post(func() { tab = *a.hds.reg.Store(studio).State().Snapshot.FindTab("t5") })
	hdtSettle(p, tt, 200*time.Millisecond)
	p.post(func() { a.hdsOpenCtx(&hdsCtxMenu{tab: &tab, host: studio, x: 20, y: 200}); a.hds.ctxSubOpen = "group" })
	hdtSettle(p, tt, 600*time.Millisecond)
	shot(t, tt, "hds-group-hosts-menu")
	click("Project X", true)
	if g, ok := a.hdsGroupOf(studio, "t5"); !ok || g.ID != "grp_x" || g.Name != "Project X" {
		t.Fatalf("Studio's chat is in %+v", g)
	}

	// Pinned on both, it is one group, with a caption for each computer.
	p.post(func() { a.hdsSetPinned(local, "t5", true); a.hdsSetPinned(studio, "t5", true) })
	wait("Pinned", func() bool { return tt.HasText("Pinned") })
	tt.Move(270, 890)
	hdtSettle(p, tt, 500*time.Millisecond)
	shot(t, tt, "hds-group-hosts")
	ys := map[float32]bool{}
	for _, r := range tt.FindAll("Project X") {
		ys[r.Y+r.H/2] = true
	}
	if len(ys) != 1 {
		t.Fatalf("the group shows at %v, want once: %q", ys, tt.Texts())
	}
	head := tt.FindAll("Project X")[0]
	mac, stu, rows := tt.FindAll("This computer"), tt.FindAll("Studio"), tt.FindAll(row)
	if len(mac) == 0 { // macOS
		mac = tt.FindAll("This Mac")
	}
	first, last := rows[0], rows[len(rows)-1]
	if !(head.Y < mac[0].Y && mac[0].Y < first.Y && first.Y < stu[0].Y && stu[0].Y < last.Y) {
		t.Fatalf("out of order: head %v, local %v, row %v, Studio %v, row %v", head.Y, mac[0].Y, first.Y, stu[0].Y, last.Y)
	}

	// Its header folds the chats of both.
	click("Project X", false)
	wait("the fold", func() bool { return len(tt.FindAll(row)) == 0 })
	click("Project X", false)
	wait("the chats again", func() bool { return len(tt.FindAll(row)) >= 4 })

	// Unpin and ungroup act on both computers.
	menu := func(item string) {
		t.Helper()
		h := tt.FindAll("Project X")[0]
		tt.RightClickAt(h.X+h.W/2, h.Y+h.H/2)
		hdtSettle(p, tt, 500*time.Millisecond)
		click(item, true)
	}
	menu("Unpin group")
	if a.hdsIsPinned(local, "t5") || a.hdsIsPinned(studio, "t5") {
		t.Fatal("a chat stayed pinned")
	}
	p.post(func() { a.hdsSetPinned(local, "t5", true); a.hdsSetPinned(studio, "t5", true) })
	wait("Pinned again", func() bool { return tt.HasText("Pinned") })
	menu("Rename group…")
	if pd := a.hds.pending; pd == nil || len(pd.groupOn) != 2 {
		t.Fatalf("rename asks for %+v", pd)
	}
	p.post(func() { a.hds.pending = nil })
	hdtSettle(p, tt, 300*time.Millisecond)
	menu("Ungroup all")
	for _, h := range []string{local, studio} {
		if g, ok := a.hdsGroupOf(h, "t5"); ok {
			t.Fatalf("%s kept %+v", h, g)
		}
	}
}
