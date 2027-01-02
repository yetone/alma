package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// ibxWasRead is a row as the server keeps it once it was dealt with.
func ibxWasRead(it api.InboxItem, ago time.Duration) api.InboxItem {
	it.Back = it.Group == ibxReview
	it.Group, it.ReadAt, it.Asks, it.Later, it.Seen = ibxPast, ibxAgo(ago), nil, 0, false
	return it
}

func (g *ibxRig) click(name string) {
	g.t.Helper()
	r, ok := g.tt.Find(name)
	if !ok {
		g.t.Fatalf("no %q: %v", name, g.tt.Texts())
	}
	g.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	g.settle()
}

// at is where the list has text, -1 without it.
func (g *ibxRig) at(text string) float32 {
	for _, r := range g.tt.FindAll(text) {
		if r.X < g.a.sb.width {
			return r.Y
		}
	}
	return -1
}

// What was read by accident is found again under Read, at the list's end, and
// is put back from there.
func TestInboxPastPutBack(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	if g.at("Read") >= 0 {
		t.Fatal("Read is there with nothing in it")
	}
	g.a.ibxPick("alma:t1")
	g.read()
	g.key(ui.KeyE)
	g.until("the read", func() bool { return len(g.sent()) == 1 && len(g.a.ibx.gone) == 0 })
	g.settle()
	if g.at("Hello") >= 0 || g.at("Read") < g.at("Later") {
		t.Fatalf("Read is at %v, Later at %v: %v", g.at("Read"), g.at("Later"), g.tt.Texts())
	}
	if n := g.a.ibxBadge(); n != 3 {
		t.Fatalf("badge %d, want the 3 questions", n)
	}
	g.sel("herdr:w1:p3") // the next to read, not the one just read

	g.click("Read")
	if g.at("Hello") < g.at("Read") {
		t.Fatalf("Hello is at %v, Read at %v: %v", g.at("Hello"), g.at("Read"), g.tt.Texts())
	}
	g.click("Hello")
	g.read()
	g.sel("alma:t1")
	if !g.tt.HasText("Said in Hello") || !g.tt.HasText("Alma · Read 1m") {
		t.Fatalf("its page says %v", g.tt.Texts())
	}
	for _, off := range []string{"Done", "Later"} {
		if at := g.tt.FindAll(off); slices.ContainsFunc(at, func(r ui.Rect) bool { return r.X > g.a.sb.width }) {
			t.Errorf("%s is offered for what was read", off)
		}
	}
	// Going on from it, back to it, and the keys for the others do nothing.
	g.a.ibx.shownAt = time.Now().Add(-5 * time.Second)
	n := len(g.sent())
	g.key(ui.KeyE)
	g.key(ui.KeyH)
	if g.a.ibx.later {
		t.Error("H opens the times")
	}
	g.sel("alma:t1")
	g.a.navigate("here")
	g.settle()
	g.a.navigate(ibxRoute)
	g.settle()
	g.sel("alma:t1")
	if len(g.sent()) != n {
		t.Fatalf("sent %v", g.sent()[n:])
	}

	g.key(ui.KeyU)
	g.until("the row back", func() bool { return g.a.ibxItem("alma:t1") != nil })
	g.settle()
	g.sel("alma:t1")
	if g.a.ibx.cur.Group != ibxReview || g.at("Read") >= 0 || !g.tt.HasText("Done") {
		t.Fatalf("it is %+v: %v", g.a.ibx.cur, g.tt.Texts())
	}
	if got := g.sent()[n:]; len(got) != 1 || got[0] != "read alma:t1 unread" {
		t.Fatalf("sent %v", got)
	}
	// Put back, it is not read by merely going on.
	g.a.ibx.shownAt = time.Now().Add(-5 * time.Second)
	g.key(ui.KeyDown)
	if len(g.sent()) != n+1 {
		t.Fatalf("sent %v", g.sent()[n:])
	}
}

// One whose chat went on is only to be looked at.
func TestInboxPastOnlyRead(t *testing.T) {
	g := newIbxRig(t)
	it := ibxWasRead(g.items[1], time.Hour)
	g.mu.Lock()
	g.items, g.past = g.items[2:], []api.InboxItem{it}
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("the read row", func() bool { return len(g.a.ibx.data.Read) == 1 })
	g.open()
	g.click("Read")
	g.click(it.Title)
	g.read()
	g.sel(it.Key)
	if g.tt.HasText("Put back") || !g.tt.HasText("Herdr · ") || g.tt.HasText("SQLite|") {
		t.Fatalf("its page says %v", g.tt.Texts())
	}
	g.key(ui.KeyU)
	g.key(ui.Key1)
	g.key(ui.KeyEnter)
	g.said()
}

// With all of it dealt with, that is what the list says, and Read stands over
// it until it is unfolded. Nothing that was read is opened by itself.
func TestInboxPastNothingWaits(t *testing.T) {
	g := newIbxRig(t)
	g.mu.Lock()
	for i := range g.items {
		g.past = append(g.past, ibxWasRead(g.items[i], time.Duration(i+1)*time.Hour))
	}
	g.items = nil
	g.rev++
	g.mu.Unlock()
	g.a.ibxFetch()
	g.until("no rows", func() bool { return len(g.a.ibx.data.Items) == 0 })
	g.a.navigate(ibxRoute)
	g.settle()
	g.sel("")
	const none = "Congrats, you're all done"
	if g.at(none) < g.at("Read") || g.at("Read") < 0 || !g.tt.HasText("Nothing waits for you") || g.a.ibxBadge() != 0 {
		t.Fatalf("with nothing waiting: %v", g.tt.Texts())
	}
	g.click("Read")
	g.sel("")
	if g.at("Hello") < 0 {
		t.Fatalf("Read is not unfolded: %v", g.tt.Texts())
	}
	g.key(ui.KeyDown)
	g.read()
	g.sel(g.past[0].Key)
	g.key(ui.KeyDown)
	g.sel(g.past[1].Key)
}

// A row read somewhere else stays open with a word about it, and is opened
// again from where it went.
func TestInboxPastFromElsewhere(t *testing.T) {
	g := newIbxRig(t)
	g.open()
	g.a.ibx.open[ibxSecPast] = 1
	g.a.ibxPick("alma:t1")
	g.read()
	g.drop("alma:t1")
	g.settle()
	g.sel("alma:t1")
	if !g.a.ibx.elsewhere || !g.tt.HasText("No longer in the inbox") {
		t.Fatalf("it went without a word: %v", g.tt.Texts())
	}
	g.click("Hello")
	g.read()
	g.sel("alma:t1")
	if g.a.ibx.elsewhere || !g.tt.HasText("Put back in Inbox") {
		t.Fatalf("it is not opened again: %v", g.tt.Texts())
	}
}

func TestInboxPastShots(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		for _, dark := range []bool{false, true} {
			i18n.SetLanguage(lang)
			t.Cleanup(func() { i18n.SetLanguage("en") })
			g := newIbxRig(t)
			g.tt.SetScale(2)
			g.tt.SetDark(dark)
			shot := func(s string) { botIMShot(t, g.tt, fmt.Sprintf("inbox-past-%s-%s-dark=%v.png", s, lang, dark)) }
			g.mu.Lock()
			for i, it := range g.items[3:] {
				g.past = append(g.past, ibxWasRead(it, time.Duration(i*i*5+2)*time.Hour))
			}
			g.items = g.items[1:3]
			g.rev++
			g.mu.Unlock()
			g.a.ibxFetch()
			g.until("the read rows", func() bool { return len(g.a.ibx.data.Read) == 5 })
			g.open()
			shot("shut")
			g.a.ibx.open[ibxSecPast] = 1
			g.a.ibxPick("herdr:w1:p3")
			g.read()
			shot("open")
			r, _ := g.tt.Find("Weekly digest")
			g.tt.RightClickAt(r.X+20, r.Y+8)
			g.settle()
			shot("menu")
			g.a.ibx.ctx = nil
			g.mu.Lock()
			g.items = nil
			g.rev++
			g.mu.Unlock()
			g.a.ibxFetch()
			g.until("no rows", func() bool { return len(g.a.ibx.data.Items) == 0 })
			g.a.ibxClear()
			g.settle()
			shot("none-open")
			g.a.ibx.open[ibxSecPast] = 0
			g.a.redrawAll()
			g.settle()
			shot("none")
		}
	}
}
