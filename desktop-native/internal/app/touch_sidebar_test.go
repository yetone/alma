package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Ignore tiny differences after converting physical pixels to points.
const (
	sidebarActionMin = sbTouchButton - 0.01
	sidebarRowMin    = sbTouchRow - 0.01
)

func touchSidebarSetup(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ALMA_DATA_DIR", dir)
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	enableTouchForTest(t)
}

func touchSidebarBox(t *testing.T, tt *ui.Tester, text string) ui.Rect {
	t.Helper()
	var best ui.Rect
	for _, r := range tt.FindAll(text) {
		if r.W > best.W {
			best = r
		}
	}
	if best.W == 0 || best.H == 0 {
		t.Fatalf("missing %q in %v", text, tt.Texts())
	}
	return best
}

func touchSidebarMore(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	r := touchSidebarBox(t, tt, name)
	b := touchSidebarBox(t, tt, i18n.T("chat.messageMenu.more", "More")+" · "+name)
	if r.H < sidebarRowMin || b.W < sidebarActionMin || b.H < sidebarActionMin || b.X < r.X+44 || b.X+b.W > r.X+r.W+1 || b.Y < r.Y-1 || b.Y+b.H > r.Y+r.H+1 {
		t.Fatalf("touch targets for %q, row=%+v More=%+v", name, r, b)
	}
	return b
}

func touchSidebarTap(tt *ui.Tester, r ui.Rect) {
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.TouchBegin(x, y)
	tt.TouchEnd(x, y)
	tt.Frame()
}

func TestTouchSidebarActions(t *testing.T) {
	touchSidebarSetup(t)
	for _, kind := range []string{"simple", "project", "pinned", "gtd"} {
		t.Run(kind, func(t *testing.T) {
			a, _ := tlApp(3, 0)
			a.sidebarMode = kind
			a.current = "t0"
			th := &a.threads[1]
			th.Title = "项目 · " + strings.Repeat("Long title ", 10) + "end"
			a.sbInit()
			p := theme.Light()
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(200).Children(func() {
					switch kind {
					case "simple":
						a.threadRow(c, p, th, false)
					case "project":
						a.sbProjRow(c, p, &sbProjItem{key: "k", ago: "20m"}, th)
					case "pinned":
						a.sbPinnedRow(c, p, th)
					case "gtd":
						a.sbGtdRow(c, p, &sbGtdItem{key: "first", kind: sbGKRow, sec: "favorites"}, th)
					}
				})
			}, 500, 300)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			tt.Frame()
			b := touchSidebarMore(t, tt, sbTitle(th))
			touchSidebarTap(tt, b)
			if a.sb.menu == nil || a.sb.menu.threadID != "t1" || a.current != "t0" || a.armedDelete != "" || a.renaming != "" {
				t.Fatalf("More must only open the tapped thread's menu: menu=%+v current=%q armed=%q rename=%q", a.sb.menu, a.current, a.armedDelete, a.renaming)
			}
			if kind == "gtd" && a.sb.menu.inst != "first" {
				t.Fatalf("lost repeated GTD thread's row key: %+v", a.sb.menu)
			}
		})
	}
}

// A touch row centers its text beside the 44pt More button. Its connector
// should still point at the title when a pending request adds another line.
func TestTouchSidebarNestedRows(t *testing.T) {
	touchSidebarSetup(t)
	old := sbWaitingCounts
	t.Cleanup(func() { sbWaitingCounts = old })
	sbWaitingCounts = func(_ *App, id string) (int, int) {
		if id == "t2" {
			return 1, 0
		}
		return 0, 0
	}
	for _, mode := range []string{"simple", "project"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := tlApp(3, 0)
			t.Cleanup(a.Close)
			a.sidebarMode = mode
			a.sbInit()
			n := &a.leadHub().nest
			n.depth = map[string]int{"t1": 1, "t2": 1}
			n.line = map[string]sbNestLine{"t1": {on: true, first: true}, "t2": {on: true, last: true}}
			p := theme.Light()
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(320).Background(p.Background).Children(func() {
					for i := range a.threads {
						th := &a.threads[i]
						if mode == "simple" {
							a.threadRow(c, p, th, false)
							continue
						}
						mark := sbNestMark{depth: n.depth[th.ID], line: n.line[th.ID]}
						ui.Column(c.Key(th.ID)).FillWidth().Margin(0, 0, 1, 0).Children(func() {
							a.sbProjRow(c, p, &sbProjItem{key: th.ID, nest: mark}, th)
						})
					}
				})
			}, 360, 240)
			tt.SetScale(2)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			tt.Frame()
			var titles [3]ui.Rect
			for i, th := range a.threads {
				touchSidebarMore(t, tt, th.Title)
				for _, r := range tt.FindAll(th.Title) {
					if r.X > titles[i].X {
						titles[i] = r
					}
				}
				if titles[i].H == 0 || titles[i].H >= sbTouchRow {
					t.Fatalf("missing title for %s", th.ID)
				}
			}
			nestTreeDrawn(t, tt.Image(), sbTouchRow/2-sbNestStem+1, titles[0], titles[1:]...)
		})
	}
}

func TestTouchSidebarHerdr(t *testing.T) {
	touchSidebarSetup(t)
	l := newHdsCullList(t, 60, hdsCullMargin)
	touchSidebarShot(l.tt, "herdr")
	prefix := i18n.T("chat.messageMenu.more", "More") + " · "
	for _, s := range l.tt.Texts() {
		name, ok := strings.CutPrefix(s, prefix)
		if !ok {
			continue
		}
		r, ok := l.tt.Find(s)
		if !ok || r.Y < 180 || r.Y > 510 {
			continue
		}
		b := touchSidebarMore(t, l.tt, name)
		x, y := b.X+b.W/2, b.Y+b.H/2
		l.tt.TouchBegin(x, y)
		l.tt.TouchMove(x, y-110)
		l.tt.TouchEnd(x, y-110)
		l.settle()
		if l.a.hds.ctxMenu != nil || l.a.hds.drag != nil {
			t.Fatalf("swipe opened a menu or started a drag")
		}
		if after, ok := l.tt.Find(s); !ok || after.Y > r.Y-30 {
			t.Fatalf("list did not scroll by dragging More: before=%+v after=%+v", r, after)
		} else {
			touchSidebarTap(l.tt, after)
		}
		if m := l.a.hds.ctxMenu; m == nil || m.pick.pane == "" || l.a.hds.drag != nil {
			t.Fatalf("expected pane menu; got %+v", m)
		}
		return
	}
	t.Fatalf("no visible Herdr row actions in %v", l.tt.Texts())
}

func TestTouchSidebarMenuScroll(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := liveApp()
	a.sidebarMode = "gtd"
	const wh = 300
	tt := ui.NewTester(a.View, 900, wh)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	a.sbOpenMenu("t1", 80, 220)
	for range 5 {
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
	}
	touchSidebarShot(tt, "menu-top")
	r := touchSidebarBox(t, tt, "Select Mode")
	if r.H < sidebarActionMin || r.Y < mrCtxPad-1 {
		t.Fatalf("top item=%+v", r)
	}
	if r, ok := tt.Find("Delete"); ok && r.H > 0 {
		t.Fatalf("Delete should be clipped before scrolling: %+v", r)
	}
	for range 10 {
		x := r.X + r.W/2
		tt.TouchBegin(x, 225)
		tt.TouchMove(x, 75)
		tt.TouchEnd(x, 75)
		tt.Frame()
	}
	touchSidebarShot(tt, "menu-bottom")
	del := touchSidebarBox(t, tt, "Delete")
	if del.H < sidebarActionMin || del.Y+del.H > wh-mrCtxPad+1 || a.sb.menu == nil || a.armedDelete != "" {
		t.Fatalf("scrolling should reveal Delete without selecting it: rect=%+v", del)
	}
}

func touchSidebarShot(tt *ui.Tester, name string) {
	if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
		leadNestShot(tt, filepath.Join(dir, "touch-sidebar-"+name+".png"))
	}
}

func TestTouchSidebarChatGestures(t *testing.T) {
	touchSidebarSetup(t)
	a, snaps := tlApp(36, 0)
	a.sidebarShown = true
	a.sidebarMode = "simple"
	a.settingsTree = map[string]any{}
	tlOpen(a, snaps, "t0")
	a.sbTouch()
	tt := ui.NewTester(a.View, 1024, 720)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	touchSidebarShot(tt, "simple")
	th := &a.threads[4]
	r := touchSidebarBox(t, tt, sbTitle(th))
	x, y := r.X+25, r.Y+r.H/2
	tt.TouchBegin(x, y)
	tt.TouchCancel()
	tt.TouchBegin(x, y)
	tt.TouchMove(x, y-100)
	tt.TouchEnd(x, y-100)
	tt.Advance(time.Second)
	tt.Frame()
	after := touchSidebarBox(t, tt, sbTitle(th))
	if after.Y > r.Y-40 || a.current != "t0" || a.sb.menu != nil || a.renaming != "" || a.armedDelete != "" {
		t.Fatalf("swiping a title: before=%+v after=%+v current=%q menu=%+v", r, after, a.current, a.sb.menu)
	}
	y = after.Y + after.H/2
	tt.TouchBegin(x, y)
	tt.Advance(650 * time.Millisecond)
	tt.TouchEnd(x, y)
	tt.Frame()
	if m := a.sb.menu; m == nil || m.threadID != th.ID || a.current != "t0" {
		t.Fatalf("long press: menu=%+v current=%q", m, a.current)
	}
	tt.Advance(time.Second)
	tt.Frame()
	// A touch outside the popup dismisses it without also opening the
	// conversation under the finger. Only a second tap switches threads.
	tt.TouchBegin(after.X+8, y)
	tt.TouchEnd(after.X+8, y)
	tt.Frame()
	if a.sb.menu != nil || a.current != "t0" {
		t.Fatalf("outside tap leaked through: menu=%+v current=%q", a.sb.menu, a.current)
	}
	tt.Advance(time.Second)
	tt.Frame()
	tt.TouchBegin(x, y)
	tt.TouchMove(x+1, y+1)
	tt.TouchEnd(x+1, y+1)
	tt.Frame()
	if a.current != th.ID || a.sb.menu != nil || a.renaming != "" {
		t.Fatalf("small motion should still tap row: menu=%+v current=%q rename=%q", a.sb.menu, a.current, a.renaming)
	}
}

func TestTouchSidebarProjectHeader(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(10, 0)
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.sidebarMode = "project"
	a.settingsTree = map[string]any{}
	a.sidebarShown = true
	a.sbTouch()
	a.sbProjBuild()
	tt := ui.NewTester(a.View, 1024, 720)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	touchSidebarShot(tt, "project")
	tab := touchSidebarBox(t, tt, "Herdr")
	if tab.H < sidebarActionMin || tab.W < sidebarActionMin || tab.Y < topBarH-1 {
		t.Fatalf("Herdr tab=%+v", tab)
	}
	name := a.sb.workspaces[0].Name
	more := touchSidebarBox(t, tt, i18n.T("chat.messageMenu.more", "More")+" · "+name)
	if more.W < sidebarActionMin || more.H < sidebarActionMin || more.X+more.W > a.sb.width+sidebarMargin {
		t.Fatalf("project menu clipped: %+v", more)
	}
	touchSidebarTap(tt, more)
	if m := a.sb.wsMenu; m == nil || m.wsID != "w0" || a.sb.projCollapsed["w0"] {
		t.Fatalf("project options should not fold the project: %+v", m)
	}
	touchSidebarShot(tt, "project-menu")
}

func TestTouchSidebarFooter(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(4, 0)
	a.sidebarShown = true
	a.sidebarMode = "simple"
	a.settingsTree = map[string]any{}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(p.Card).Children(func() {
			ui.Spacer(c)
			ui.Row(c).Padding(6).Children(func() {
				anchor := a.palMoreButton(c, p)
				a.palMoreMenu(c, p, anchor)
			})
		})
	}, 460, 340)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	b := touchSidebarBox(t, tt, "More")
	if b.W < sidebarActionMin || b.H < sidebarActionMin {
		t.Fatalf("footer button=%+v", b)
	}
	tt.Move(b.X+10, b.Y+10)
	tt.Frame()
	if a.menus.open {
		t.Fatalf("hover must not capture the touch footer")
	}
	touchSidebarTap(tt, b)
	tt.Advance(time.Second)
	tt.Frame()
	touchSidebarShot(tt, "footer")
	if !a.menus.open {
		t.Fatalf("menu prematurely closed")
	}
	first := touchSidebarBox(t, tt, i18n.T("settings.ui.sidebarSimple", "Simple"))
	if first.W < sidebarActionMin || first.H < sidebarActionMin || first.Y < 0 {
		t.Fatalf("mode button=%+v", first)
	}
	for range 8 {
		x := first.X + first.W/2
		tt.TouchBegin(x, 215)
		tt.TouchMove(x, 55)
		tt.TouchEnd(x, 55)
	}
	tt.Frame()
	last := touchSidebarBox(t, tt, i18n.T("settings.title", "Settings"))
	if last.H < sidebarActionMin || last.Y+last.H > b.Y {
		t.Fatalf("bottom item=%+v button=%+v", last, b)
	}
	touchSidebarTap(tt, b)
	if a.menus.open {
		t.Fatal("second tap must dismiss More")
	}
}

func TestTouchSidebarSelect(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(4, 0)
	a.selectMode = true
	a.selected = map[string]bool{"t1": true}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(200).Children(func() { a.selectBar(c, p, nil) })
	}, 200, 120)
	tt.Frame()
	var last float32
	for _, s := range []string{sbSelFavLabel(false), i18n.T("common.delete", "Delete"), i18n.T("common.cancel", "Cancel")} {
		r := touchSidebarBox(t, tt, s)
		if r.W < sidebarActionMin || r.H < sidebarActionMin || r.X < last || r.X+r.W > 200 {
			t.Fatalf("%q overlaps or is clipped: %+v", s, r)
		}
		last = r.X + r.W
	}
}

func TestTouchSidebarStatusSections(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(6, 0)
	a.sidebarMode = "project"
	a.current = "t0"
	a.sbInit()
	a.generating = map[string]bool{"t1": true, "t2": true}
	a.unread = map[string]bool{"t4": true}
	a.msgPend = &msgPendState{approvals: []api.ApprovalRequest{{RequestID: "r3", ThreadID: "t3"}}}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() { a.sbStatusSection(c, p) })
	}, 280, 480)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	touchSidebarShot(tt, "status")
	top := touchSidebarBox(t, tt, i18n.T("sidebar.status.needsYou", "Needs you"))
	last := touchSidebarBox(t, tt, sbTitle(&a.threads[4]))
	if d := last.Y + last.H - top.Y + sbStPadBot - a.sb.proj.statusH; d < -1 || d > 1 {
		t.Fatalf("status section clipped or mismeasured: top=%+v last=%+v height=%v", top, last, a.sb.proj.statusH)
	}
	b := touchSidebarMore(t, tt, sbTitle(&a.threads[4]))
	touchSidebarTap(tt, b)
	if m := a.sb.menu; m == nil || m.threadID != "t4" || a.current != "t0" {
		t.Fatalf("status actions: menu=%+v current=%q", m, a.current)
	}
}

func TestTouchSidebarNarrowFooter(t *testing.T) {
	touchSidebarSetup(t)
	p := theme.Light()
	clicked := ""
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(240).AlignItems(ui.Center).Children(func() {
			footIcon(c, p, "more", luEllipsis, "More", false, nil)
			sbFooterActions(c, 0, func() {
				for _, name := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
					if footIcon(c, p, name, luLayers, name, false, nil).Clicked() {
						clicked = name
					}
				}
			})
			footIcon(c, p, "host", hdsIMonitor, "Computer", false, nil)
		})
	}, 240, 80)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Frame()
	host := touchSidebarBox(t, tt, "Computer")
	if host.W < sidebarActionMin || host.X+host.W > 240 {
		t.Fatalf("host hidden by overflow: %+v", host)
	}
	for range 4 {
		tt.TouchBegin(151, 24)
		tt.TouchMove(56, 24)
		tt.TouchEnd(56, 24)
	}
	tt.Frame()
	last := touchSidebarBox(t, tt, "8")
	if last.W < sidebarActionMin || last.X+last.W > host.X+1 || clicked != "" {
		t.Fatalf("scroll into view: last=%+v host=%+v clicked=%q", last, host, clicked)
	}
	touchSidebarTap(tt, last)
	if clicked != "8" {
		t.Fatalf("expected last icon; got %q", clicked)
	}
}

func TestTouchSidebarShelfActions(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(3, 0)
	a.current = "t0"
	a.sbInit()
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(280).Children(func() { a.ux38Row(c, p, &a.threads[1], false) })
	}, 280, 100)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Frame()
	back := touchSidebarBox(t, tt, i18n.T("sidebar.archive.unarchive", "Unarchive"))
	del := touchSidebarBox(t, tt, i18n.T("common.delete", "Delete"))
	if back.H < sidebarActionMin || del.W < sidebarActionMin || del.X < back.X+back.W || del.X+del.W > 280 {
		t.Fatalf("shelf controls: unarchive=%+v delete=%+v", back, del)
	}
	touchSidebarTap(tt, del)
	if a.armedDelete != "t1" || len(a.threads) != 3 || a.current != "t0" {
		t.Fatalf("first tap must only arm deletion: armed=%q current=%q", a.armedDelete, a.current)
	}
	tt.Advance(4 * time.Second)
	tt.Frame()
	if a.armedDelete != "" || len(a.threads) != 3 {
		t.Fatal("shelf delete failed to disarm")
	}
}

func TestTouchSidebarFilter(t *testing.T) {
	touchSidebarSetup(t)
	scope, loaded, prev := ux39Scope, ux39Loaded, ux42
	t.Cleanup(func() { ux39Scope, ux39Loaded, ux42 = scope, loaded, prev })
	ux39Scope, ux39Loaded, ux42 = "", true, ux42State{}
	a, _ := tlApp(60, 0)
	a.current = "t0"
	a.sidebarShown = true
	a.sidebarMode = "simple"
	a.settingsTree = map[string]any{}
	a.sbTouch()
	tt := ui.NewTester(a.View, 900, 500)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	trigger := touchSidebarBox(t, tt, i18n.T("sidebar.contextMenu.spaceTitle", "Workspaces and projects"))
	touchSidebarTap(tt, trigger)
	tt.Advance(time.Second)
	tt.Frame()
	touchSidebarShot(tt, "filter")
	if !ux42.open || tt.Focused(i18n.T("workspace.searchProjects", "Search projects…")) {
		t.Fatal("filter should open without summoning the keyboard")
	}
	add := touchSidebarBox(t, tt, i18n.T("sidebar.contextMenu.filterAdd", "Add {{name}} to the filter", "name", "proj0"))
	more := touchSidebarBox(t, tt, i18n.T("chat.messageMenu.more", "More")+" · proj0")
	if add.W < sidebarActionMin || add.H < sidebarActionMin || more.W < sidebarActionMin || more.H < sidebarActionMin || more.X+more.W > add.X+1 || add.Y+add.H > trigger.Y {
		t.Fatalf("project actions clipped or overlapping: add=%+v more=%+v trigger=%+v", add, more, trigger)
	}
	touchSidebarTap(tt, add)
	if !ux42.open || !a.ux39In("w0") || a.ux39In("w1") || ux42.menu != "" {
		t.Fatalf("checkbox should change only the filter: open=%v scope=%q menu=%q", ux42.open, ux39Scope, ux42.menu)
	}
	more = touchSidebarBox(t, tt, i18n.T("chat.messageMenu.more", "More")+" · proj0")
	touchSidebarTap(tt, more)
	if !ux42.open || ux42.menu != "w0" || !a.ux39In("w0") {
		t.Fatalf("More should open only the project actions: open=%v scope=%q menu=%q", ux42.open, ux39Scope, ux42.menu)
	}
}

func TestTouchSidebarGtdBatch(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(3, 0)
	a.selectMode = true
	a.sidebarMode = "gtd"
	a.selected = map[string]bool{"t1": true}
	a.sbInit()
	a.sb.gtdFlat = []int{0, 1, 2}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(240).Children(func() {
			a.sbGtdSelectHeader(c, p)
			a.sbGtdBatchBar(c, p)
		})
	}, 260, 180)
	tt.Frame()
	all := touchSidebarBox(t, tt, i18n.T("sidebar.gtd.selectAll", "Select All"))
	cancel := touchSidebarBox(t, tt, i18n.T("common.cancel", "Cancel"))
	batch := touchSidebarBox(t, tt, i18n.T("sidebar.gtd.batchActions", "Batch Actions"))
	if all.H < sidebarActionMin || cancel.H < sidebarActionMin || cancel.X+cancel.W > 240 || all.X+all.W > cancel.X || batch.H < sidebarActionMin {
		t.Fatalf("GTD selection: all=%+v cancel=%+v batch=%+v", all, cancel, batch)
	}
	touchSidebarTap(tt, batch)
	if m := a.sb.menu; m == nil || !m.footer || m.threadID != "t1" {
		t.Fatalf("tap Batch Actions: %+v", m)
	}
}

func TestTouchSidebarSnoozedHerdr(t *testing.T) {
	touchSidebarSetup(t)
	now := time.Now()
	cv := herdr.Conversation{Tab: herdr.Tab{ID: "t1", WorkspaceID: "w1"}, Pane: herdr.Pane{ID: "hc:p1", TabID: "t1", WorkspaceID: "w1", Agent: "codex", ScheduledResume: &herdr.PaneScheduledResume{SendAt: now.Add(time.Hour).UnixMilli(), Text: "Continue", Auto: true, Reason: "usage_limit"}}, Title: "Snoozed chat"}
	p := theme.Light()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(220).Children(func() {
			a.hdsSnoozedRow(c, p, hdsSel{}, hdsUnit{Lead: cv}, "", false, "", now)
		})
	}, 240, 150)
	tt.Frame()
	more := touchSidebarBox(t, tt, i18n.T("chat.messageMenu.more", "More")+" · "+cv.Title)
	if more.H < sidebarActionMin || more.X+more.W > 220 {
		t.Fatalf("snooze menu clipped: %+v", more)
	}
	touchSidebarTap(tt, more)
	if m := a.hds.ctxMenu; m == nil || m.snoozedPane == nil || m.snoozedPane.ID != cv.Pane.ID || m.laterTabID != "" {
		t.Fatalf("expected actions on snoozed pane: %+v", m)
	}
}

func TestTouchSidebarUndo(t *testing.T) {
	touchSidebarSetup(t)
	a, _ := tlApp(2, 0)
	p := theme.Light()
	undone := 0
	a.sb.undo = &sbUndoEntry{label: "Archived", expires: time.Now().Add(time.Minute), undo: func() { undone++ }}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(200).Children(func() { a.sbFooterUndoCue(c, p, false) })
	}, 200, 80)
	tt.Frame()
	b := touchSidebarBox(t, tt, i18n.T("common.undo", "Undo")+" · Archived")
	if b.W < 72 || b.H < sidebarActionMin || b.X+b.W > 200 {
		t.Fatalf("undo clipped: %+v", b)
	}
	touchSidebarTap(tt, b)
	if undone != 1 || a.sbActiveUndo() != nil {
		t.Fatalf("undo count=%v", undone)
	}
}

// The workspace styles use different layouts for the same selection.
// Test them within a narrow sidebar and a short window, with more
// workspaces than can fit at once.
func TestTouchSidebarHerdrWorkspaces(t *testing.T) {
	touchSidebarSetup(t)
	sel := hdsSel{}
	for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf", "Hotel", "India", "Juliet"} {
		sel.State.Snapshot.Workspaces = append(sel.State.Snapshot.Workspaces, herdr.Workspace{ID: name, Label: name})
	}
	p := theme.Light()
	for _, style := range []string{hdsWsChips, hdsWsDropdown, hdsWsCards, hdsWsDeck} {
		t.Run(style, func(t *testing.T) {
			a := &App{}
			a.hds.wsStyle = style
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(216).Children(func() {
					a.hdsWorkspaces(c, p, sel, "Juliet")
				})
			}, 460, 400)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			label := "Juliet"
			switch style {
			case hdsWsChips:
				label = i18n.T("herdr.sidebar.wsMore", "{{count}} more", "count", "9")
			case hdsWsCards:
				label = i18n.T("herdr.sidebar.wsMore", "{{count}} more", "count", "5")
			case hdsWsDeck:
				label = "India"
			}
			b := touchSidebarBox(t, tt, label)
			if b.H < sidebarActionMin || b.W < sidebarActionMin || b.X < 0 || b.X+b.W > 216.1 {
				t.Fatalf("workspace action clipped: %+v", b)
			}
			if style != hdsWsDropdown && style != hdsWsChips {
				return
			}
			touchSidebarTap(tt, b)
			tt.Advance(time.Second)
			tt.Frame()
			search := i18n.T("herdr.sidebar.filterWorkspaces", "Filter workspaces…")
			if !a.hds.wsDropMenu || tt.Focused(search) {
				t.Fatal("workspace search should wait for a tap")
			}
			if r := touchSidebarBox(t, tt, search); r.H < sidebarActionMin {
				t.Fatalf("workspace search: %+v", r)
			}
			touchSidebarShot(tt, "workspaces-"+style)
		})
	}
}
