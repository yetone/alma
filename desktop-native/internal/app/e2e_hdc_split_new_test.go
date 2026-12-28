//go:build e2e

package app

// A new chat beside the ones on screen, from a workspace's menu and from the
// pen dragged over a chat: the chats there stay, the route and the sidebar
// too, and the pane its first message makes takes the same place.

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type besideE2E struct {
	*artE2E
	h *hdNewTabHost
}

func besideSetup(t *testing.T, h *hdNewTabHost, agent string, dark bool) *besideE2E {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	h.agent = "claude"
	fake := hdNewTabFake(t, h)
	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	view := func(c *ui.Context) {
		pl := a.palette(c)
		a.w3Begin(pl, nil)
		cgDocRoot(ui.Box(c).Fill().Background(pl.Background)).Children(func() {
			a.hdE2EPage(c, pl, "beside-main")
			a.hdsSidebar(c, pl, 1)
			a.sbChrome(c, pl)
			a.hdncPicker(c, pl)
			a.toastCards(c, pl)
			a.hdsSplitGhost(c)
		})
	}
	a.sbInit()
	a.hds.wsStyle = hdsWsCards
	a.settingsTree = map[string]any{"general": map[string]any{"herdrDefaultAgent": agent}}
	a.hdsConnect(fake)
	tt := ui.NewTester(view, 1280, 820)
	tt.SetScale(2)
	tt.SetDark(dark)
	t.Cleanup(a.Close)
	e := &besideE2E{&artE2E{a: a, tt: tt, p: p}, h}
	e.wait(t, "herdr live", func() bool {
		sel := a.hdsSelected()
		return sel.Store != nil && sel.State.Live && len(sel.State.Snapshot.Panes) == 5
	})
	a.hdcSplitSet(nil)
	a.hdsOpenPane(herdr.LocalHostID, "p3")
	e.wait(t, "p3's chat", func() bool { return tt.HasText("Chat of p3.") })
	e.idle(400 * time.Millisecond)
	return e
}

// panes is the group on screen, a new chat as "new".
func (e *besideE2E) panes() []string {
	var out []string
	for _, id := range splitLeavesOf(e.a.hdcSplit().trees, hdcSplitID(herdr.LocalHostID, "p3")) {
		_, pane := hdcSplitParts(id)
		if strings.HasPrefix(pane, hdsCreatingPrefix) {
			pane = "new"
		}
		out = append(out, pane)
	}
	return out
}

func (e *besideE2E) want(t *testing.T, panes ...string) {
	t.Helper()
	if got := e.panes(); !slices.Equal(got, panes) {
		t.Fatalf("on screen %v, want %v", got, panes)
	}
	if r := e.a.cvRoute(); r != herdr.PaneRoute(herdr.LocalHostID, "p3") {
		t.Fatalf("the route moved to %q", r)
	}
	if id := e.a.hdsProject(herdr.LocalHostID); id != "" {
		t.Fatalf("the sidebar moved to workspace %q", id)
	}
}

func (e *besideE2E) made() int {
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	n := 0
	for _, m := range e.h.method {
		if m == "tab.create" {
			n++
		}
	}
	return n
}

// menu opens the menu of the workspace card named name.
func (e *besideE2E) menu(t *testing.T, name string) {
	t.Helper()
	var r ui.Rect
	for _, f := range e.tt.FindAll(name) {
		if f.X < 266 && (r.W == 0 || f.Y < r.Y) {
			r = f
		}
	}
	e.tt.RightClickAt(r.X+r.W/2, r.Y+r.H/2)
	e.idle(400 * time.Millisecond)
}

func (e *besideE2E) newRight(t *testing.T, name string) {
	t.Helper()
	e.menu(t, name)
	if err := e.tt.Click("New chat on right"); err != nil {
		t.Fatalf("%v; texts: %v", err, e.tt.Texts())
	}
	e.idle(500 * time.Millisecond)
}

func (e *besideE2E) drag(t *testing.T, tx, ty float32, name string) {
	t.Helper()
	pen, ok := e.tt.Find("New Claude Code chat (right-click for menu)")
	if !ok {
		t.Fatalf("no pen; texts: %v", e.tt.Texts())
	}
	x0, y0 := pen.X+pen.W/2, pen.Y+pen.H/2
	e.tt.Move(x0, y0)
	e.idle(50 * time.Millisecond)
	e.tt.Press(x0, y0)
	for i := 1; i <= 16; i++ {
		f := float32(i) / 16
		e.tt.Move(x0+(tx-x0)*f, y0+(ty-y0)*f)
		e.idle(16 * time.Millisecond)
	}
	e.idle(300 * time.Millisecond)
	if name != "" {
		shot(t, e.tt, name)
	}
	e.tt.Release(tx, ty)
	e.idle(500 * time.Millisecond)
}

func TestE2EHdcSplitNewMenu(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(mode, func(t *testing.T) {
			const msg = "Fix the flaky upload test"
			e := besideSetup(t, &hdNewTabHost{delay: 1500 * time.Millisecond, starts: 700 * time.Millisecond}, "claude", dark)
			a, tt := e.a, e.tt
			a.hdcOpenSplit(herdr.LocalHostID, "p4", "right")
			e.idle(500 * time.Millisecond)
			e.menu(t, "alma")
			shot(t, tt, "split-new-menu-"+mode)
			if err := tt.Click("New chat on right"); err != nil {
				t.Fatalf("%v; texts: %v", err, tt.Texts())
			}
			e.idle(500 * time.Millisecond)
			e.want(t, "p3", "p4", "new")
			if e.made() != 0 {
				t.Fatal("a tab was made before the first message")
			}
			if raw, _ := cvLocalGet(hdcSplitTreesKey); strings.Contains(raw, hdsCreatingPrefix) {
				t.Fatalf("kept across launches: %s", raw)
			}
			tt.Type(msg) // the caret is in its box
			e.idle(200 * time.Millisecond)
			shot(t, tt, "split-new-typed-"+mode)
			tt.Key(0, ui.KeyEnter)
			e.idle(300 * time.Millisecond)
			tt.Type("then run it")
			e.idle(200 * time.Millisecond)
			shot(t, tt, "split-new-sending-"+mode)
			e.wait(t, "the pane in its place", func() bool { return slices.Contains(e.panes(), "p9") })
			e.want(t, "p3", "p4", "p9")
			for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end); { // through the snapshot that lists it
				e.idle(50 * time.Millisecond)
				e.want(t, "p3", "p4", "p9")
			}
			shot(t, tt, "split-new-sent-"+mode)
			if len(a.hds.beside) != 0 || e.made() != 1 {
				t.Fatalf("left %d, made %d", len(a.hds.beside), e.made())
			}
			if got := a.hdcSt().draft(herdr.LocalHostID + ":p9").text; got != "then run it" {
				t.Errorf("typed on after sending, the box has %q", got)
			}
			tt.Type(" twice")
			e.idle(100 * time.Millisecond)
			if got := a.hdcSt().draft(herdr.LocalHostID + ":p9").text; got != "then run it twice" {
				t.Errorf("the box lost the typing: %q", got)
			}
			if !tt.HasText("Chat of p3.") || !tt.HasText("Chat of p4.") {
				t.Error("a chat that was there is gone")
			}
			if raw, _ := cvLocalGet(hdcSplitTreesKey); !strings.Contains(raw, "p9") {
				t.Errorf("the pane is not kept across launches: %s", raw)
			}
		})
	}
}

func TestE2EHdcSplitNewClosed(t *testing.T) {
	e := besideSetup(t, &hdNewTabHost{}, "claude", false)
	e.newRight(t, "herdr")
	e.want(t, "p3", "new")
	if !e.tt.HasText("herdr / New chat") {
		t.Errorf("its row should say where it starts: %v", e.tt.Texts())
	}
	if err := e.tt.Click("Close split"); err != nil {
		t.Fatal(err)
	}
	e.idle(500 * time.Millisecond)
	e.want(t)
	if len(e.a.hds.beside) != 0 || e.made() != 0 {
		t.Fatalf("left %d, made %d", len(e.a.hds.beside), e.made())
	}
	if !e.tt.HasText("Chat of p3.") {
		t.Fatal("the chat beside it went too")
	}
}

func TestE2EHdcSplitNewNoRoom(t *testing.T) {
	e := besideSetup(t, &hdNewTabHost{}, "claude", false)
	for range 3 {
		e.newRight(t, "alma")
	}
	e.want(t, "p3", "new", "new", "new")
	n := 0
	for _, cr := range e.a.hds.beside {
		if cr.typing {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d boxes have the typing", n)
	}
	e.menu(t, "alma")
	shot(t, e.tt, "split-new-no-room")
	if !e.tt.HasText("The window is too narrow for another chat") {
		t.Fatalf("no reason given: %v", e.tt.Texts())
	}
	_ = e.tt.Click("New chat on right")
	e.idle(300 * time.Millisecond)
	e.want(t, "p3", "new", "new", "new")
}

func TestE2EHdcSplitNewDrag(t *testing.T) {
	e := besideSetup(t, &hdNewTabHost{}, "claude", false)
	e.a.hdcOpenSplit(herdr.LocalHostID, "p4", "right")
	e.idle(500 * time.Millisecond)
	// The right side of p3, the left half of the page.
	e.drag(t, 266+470, 430, "split-new-drag")
	e.want(t, "p3", "new", "p4")
	e.tt.Type("hello")
	e.idle(200 * time.Millisecond)
	shot(t, e.tt, "split-new-dropped")
	for _, cr := range e.a.hds.beside {
		if cr.draft.text != "hello" {
			t.Errorf("its box has %q", cr.draft.text)
		}
	}
	// Let go over the sidebar, or back on the pen, it starts nothing.
	e.drag(t, 120, 600, "")
	e.want(t, "p3", "new", "p4")
	pen, _ := e.tt.Find("New Claude Code chat (right-click for menu)")
	x, y := pen.X+pen.W/2, pen.Y+pen.H/2
	e.tt.Press(x, y)
	e.tt.Move(x+300, y+200)
	e.idle(100 * time.Millisecond)
	e.tt.Move(x, y)
	e.idle(100 * time.Millisecond)
	e.tt.Release(x, y)
	e.idle(200 * time.Millisecond)
	e.want(t, "p3", "new", "p4")
	// A click is the page of its own, as ever.
	time.Sleep(320 * time.Millisecond) // a drop's click is not one
	if err := e.tt.Click("New Claude Code chat (right-click for menu)"); err != nil {
		t.Fatal(err)
	}
	e.idle(300 * time.Millisecond)
	if e.a.hds.creating == nil || e.a.cvRoute() != herdr.PaneRoute(herdr.LocalHostID, e.a.hds.creating.id) {
		t.Fatalf("route %q", e.a.cvRoute())
	}
	e.menu(t, "alma")
	if !e.tt.HasText("Send the new chat's first message first") {
		t.Errorf("no reason given: %v", e.tt.Texts())
	}
	// The split is as it was on the way back, the unsent text too.
	e.tt.Key(0, ui.KeyEscape)
	e.a.hdsOpenPane(herdr.LocalHostID, "p3")
	e.idle(500 * time.Millisecond)
	e.want(t, "p3", "new", "p4")
	if !e.tt.HasText("Chat of p4.") {
		t.Error("the split did not come back")
	}
}

// Asked every time, the picker's choice opens in the split; a terminal, and
// an agent in a worktree of its own, take the place too.
func TestE2EHdcSplitNewTerminal(t *testing.T) {
	for _, wt := range []bool{false, true} {
		h := &hdNewTabHost{delay: 800 * time.Millisecond, git: wt, wtDelay: 600 * time.Millisecond}
		h.wt.On = wt
		e := besideSetup(t, h, "", false)
		h.mu.Lock()
		h.agent = ""
		h.mu.Unlock()
		e.newRight(t, "alma")
		if !e.a.hds.nc.open {
			t.Fatal("no picker")
		}
		at := e.tt.FindAll("Terminal") // the header has one too
		r := at[len(at)-1]
		e.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		if wt {
			e.wait(t, "the worktree's steps", func() bool { return e.tt.HasText("Creating worktree…") })
			e.want(t, "p3", "new")
		}
		e.wait(t, "the terminal", func() bool { return slices.Contains(e.panes(), "p9") })
		e.idle(1500 * time.Millisecond)
		e.want(t, "p3", "p9")
	}
}

// A chat that can't start says so where it is, with its message and a way to
// try again.
func TestE2EHdcSplitNewFails(t *testing.T) {
	h := &hdNewTabHost{delay: 300 * time.Millisecond, git: true, wtDelay: 300 * time.Millisecond, wtFail: "disk full"}
	h.wt.On = true
	e := besideSetup(t, h, "claude", false)
	e.newRight(t, "alma")
	e.tt.Type("try me")
	e.tt.Key(0, ui.KeyEnter)
	e.wait(t, "the failure", func() bool { return e.tt.HasText("Try again") })
	e.want(t, "p3", "new")
	e.idle(700 * time.Millisecond) // it has come in
	shot(t, e.tt, "split-new-failed")
	if err := e.tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	e.wait(t, "the second try", func() bool { return slices.Contains(e.panes(), "p9") })
	e.idle(800 * time.Millisecond)
	e.want(t, "p3", "p9")
}

// Sent, then left for another chat: it still takes its place.
func TestE2EHdcSplitNewSentAndLeft(t *testing.T) {
	e := besideSetup(t, &hdNewTabHost{delay: 300 * time.Millisecond, starts: 800 * time.Millisecond}, "claude", false)
	e.newRight(t, "alma")
	e.tt.Type("go")
	e.tt.Key(0, ui.KeyEnter)
	e.idle(200 * time.Millisecond)
	e.a.hdsOpenPane(herdr.LocalHostID, "p5")
	e.wait(t, "the pane in its place", func() bool { return slices.Contains(e.panes(), "p9") })
	if r := e.a.cvRoute(); r != herdr.PaneRoute(herdr.LocalHostID, "p5") {
		t.Fatalf("it took the page: %q", r)
	}
	e.idle(500 * time.Millisecond)
	e.a.hdsOpenPane(herdr.LocalHostID, "p3")
	e.idle(500 * time.Millisecond)
	e.want(t, "p3", "p9")
}
