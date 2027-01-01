package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TestQwNtWindowClear: a card's window is as tall as a full stack, and
// clear everywhere but the card, in both appearances. The theme's
// background once filled all of it behind the card.
func TestQwNtWindowClear(t *testing.T) {
	chime, speak, use, bottom := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false } // the card window, not Linux's system daemon
	qwNtAtBottom = false                        // the top-right stack's tall window
	qwNt = qwNtManager{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom = chime, speak, use, bottom
		qwNt = qwNtManager{}
	})
	a := New()
	a.qwNtNotify(qwNtNotification{Title: "Inbox", Message: "2 new emails", CTA: "View"})
	it := qwNtTop()
	w, h := qwNtWindowSize(mygo.Rectangle{}) // no work area: the full stack
	tt := ui.NewTester(func(c *ui.Context) { a.qwNtItemView(c, it) }, w, h)
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		tt.Frame()
		tt.Advance(time.Second)
		img := tt.Image()
		b := img.Bounds()
		if _, ok := tt.Find("Inbox"); !ok {
			t.Fatalf("dark=%v: no card: %v", dark, tt.Texts())
		}
		for _, pt := range [][2]int{{b.Dx() / 2, b.Dy() * 3 / 4}, {4, b.Dy() - 4}, {b.Dx() / 2, b.Dy() / 2}} {
			if _, _, _, al := img.At(pt[0], pt[1]).RGBA(); al != 0 {
				t.Errorf("dark=%v: window not clear at %v below the card (alpha %d)", dark, pt, al>>8)
			}
		}
	}
}

// TestQwNtBottomCard: where notifications show at the bottom right
// (Windows), the window is one card tall and the card's bottom sits
// qwNtPadTop above the window's, whatever the card's height.
func TestQwNtBottomCard(t *testing.T) {
	chime, speak, use, bottom := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNtAtBottom = true
	qwNt = qwNtManager{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom = chime, speak, use, bottom
		qwNt = qwNtManager{}
	})
	a := New()
	a.qwNtNotify(qwNtNotification{Title: "Inbox", Message: "2 new emails"})
	it := qwNtTop()
	w, h := qwNtWindowSize(mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040})
	if want := int(qwNtPadTop*2 + qwNtCardMaxH); h != want {
		t.Fatalf("window height %d, want %d", h, want)
	}
	tt := ui.NewTester(func(c *ui.Context) { a.qwNtItemView(c, it) }, w, h)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	img := tt.Image()
	// The lowest opaque row in the card's column.
	x, low := w/2, -1
	for y := 0; y < h; y++ {
		if _, _, _, al := img.At(x, y).RGBA(); al > 0x8000 {
			low = y
		}
	}
	if low < 0 {
		t.Fatal("no card drawn")
	}
	if gap := h - 1 - low; gap < int(qwNtPadTop)-4 || gap > int(qwNtPadTop)+4 {
		t.Errorf("card bottom %dpx above the window's, want about %v (card height %v)", gap, qwNtPadTop, it.cardH)
	}
}

// TestQwNtWindowReuse: a card's window is hidden when the card leaves and
// shown again for the next card, not closed and made anew. Each window
// cost a GPU device, swap chain and shaders on the UI thread, which on
// Windows froze the app as a notification came in. Cards on screen
// together (the macOS stack) still get a window each.
func TestQwNtWindowReuse(t *testing.T) {
	hdnTestGOOS(t, "darwin") // exercise the card path independently of the host OS
	chime, speak, use, bottom, maxV := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom, qwNtMaxVisible
	newWin, wins, onMain, area := qwNtNewWindow, qwNtWindows, qwNtOnMain, qwNtWorkArea
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNtAtBottom, qwNtMaxVisible = false, 5
	made := 0
	qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { made++; return nil }
	qwNtWindows = func(*App) bool { return true }
	qwNtOnMain = func(_ *App, fn func()) { fn() }
	qwNtWorkArea = func() mygo.Rectangle { return mygo.Rectangle{Width: 1920, Height: 1040} }
	qwNt = qwNtManager{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom, qwNtMaxVisible = chime, speak, use, bottom, maxV
		qwNtNewWindow, qwNtWindows, qwNtOnMain, qwNtWorkArea = newWin, wins, onMain, area
		qwNt = qwNtManager{}
	})
	a := New()
	leave := func(it *qwNtItem) {
		t.Helper()
		a.qwNtDismiss(it, 0)
		a.qwNtFinish(it)
		if it.card != nil || it.win != nil {
			t.Fatal("a card that left keeps its window")
		}
	}

	a.qwNtNotify(qwNtNotification{Title: "First", Message: "one"})
	first := qwNtTop()
	cw := first.card
	if made != 1 || cw == nil || cw.it != first {
		t.Fatalf("first card: %d windows made, card %+v", made, cw)
	}
	pw, ph := qwNtWindowSize(qwNtWorkArea())
	tt := ui.NewTester(func(c *ui.Context) { a.qwNtCardView(c, cw) }, pw, ph)
	tt.Frame()
	tt.Advance(time.Second)
	if _, ok := tt.Find("First"); !ok {
		t.Fatalf("first card not drawn: %v", tt.Texts())
	}
	leave(first)
	if len(qwNt.idle) != 1 || qwNt.idle[0] != cw || cw.it != nil {
		t.Fatalf("the window is not waiting for the next card: idle %v", qwNt.idle)
	}
	tt.Frame()
	if _, ok := tt.Find("First"); ok {
		t.Fatal("the idle window still draws the old card")
	}

	a.qwNtNotify(qwNtNotification{Title: "Second", Message: "two"})
	second := qwNtTop()
	if made != 1 {
		t.Fatalf("second card made a window of its own: %d made", made)
	}
	if second.card != cw || cw.it != second || len(qwNt.idle) != 0 {
		t.Fatal("second card is not in the first card's window")
	}
	tt.Frame()
	tt.Advance(time.Second)
	if _, ok := tt.Find("Second"); !ok {
		t.Fatalf("the reused window does not draw the second card: %v", tt.Texts())
	}

	// Two on screen at once need two windows; both are kept after.
	a.qwNtNotify(qwNtNotification{Title: "Third", Message: "three"})
	if made != 2 {
		t.Fatalf("a second card on screen: %d windows made, want 2", made)
	}
	third := qwNt.visible[1]
	leave(second)
	leave(third)
	if len(qwNt.idle) != 2 {
		t.Fatalf("idle windows %d, want 2", len(qwNt.idle))
	}
	a.qwNtNotify(qwNtNotification{Title: "Fourth", Message: "four"})
	a.qwNtNotify(qwNtNotification{Title: "Fifth", Message: "five"})
	if made != 2 {
		t.Fatalf("cards after a pause made %d windows, want 2 reused", made)
	}
}

// With the system's animations off no spring draws a card's second frame,
// and Bounds is only known from that one on: a card that stays until it is
// answered was never measured, its window kept letting clicks through, and
// Allow and Deny could not be pressed (postmortem 825). The box has to be
// where the card is now, on the bottom edge (Windows) as at the top, for a
// new window and for one used again.
func TestQwNtButtonsAnswerWithoutMotion(t *testing.T) {
	for _, bottom := range []bool{false, true} {
		t.Run(map[bool]string{false: "top", true: "bottom"}[bottom], func(t *testing.T) {
			chime, speak, use, atBottom, maxV := qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom, qwNtMaxVisible
			newWin, wins, onMain, area := qwNtNewWindow, qwNtWindows, qwNtOnMain, qwNtWorkArea
			qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
			hdnUseSystem = func() bool { return false }
			qwNtAtBottom, qwNtMaxVisible = bottom, 1
			qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { return nil }
			qwNtWindows = func(*App) bool { return true }
			qwNtOnMain = func(_ *App, fn func()) { fn() }
			qwNtWorkArea = func() mygo.Rectangle { return mygo.Rectangle{Width: 1920, Height: 1040} }
			qwNt = qwNtManager{}
			t.Cleanup(func() {
				qwNtChime, qwNtSpeak, hdnUseSystem, qwNtAtBottom, qwNtMaxVisible = chime, speak, use, atBottom, maxV
				qwNtNewWindow, qwNtWindows, qwNtOnMain, qwNtWorkArea = newWin, wins, onMain, area
				qwNt = qwNtManager{}
			})
			a := New()
			var got []string
			ask := func(title, message string) {
				a.qwNtNotify(qwNtNotification{Title: title, Message: message, Sticky: true,
					Actions:  []qwNtAction{{ID: "allow", Label: "Allow"}, {ID: "deny", Label: "Deny"}},
					OnAction: func(id string) { got = append(got, title+" "+id) }})
			}
			var cw *qwNtCard
			pw, ph := qwNtWindowSize(qwNtWorkArea())
			tt := ui.NewTester(func(c *ui.Context) {
				if cw != nil {
					a.qwNtCardView(c, cw)
				}
			}, pw, ph)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			ask("One", "Run a command")
			ask("Two", "Run a longer command, long enough that the message takes a second line in the card")
			for i, label := range []string{"Allow", "Deny"} {
				it := qwNtTop()
				if it == nil || it.card == nil {
					t.Fatalf("no card %d", i+1)
				}
				cw = it.card
				it.hitMu.Lock()
				it.through = true // as qwNtEnsureWindow opens it
				it.hitMu.Unlock()
				tt.Frame()
				if tt.FramePending() {
					t.Fatalf("%s: a card at rest keeps drawing", it.n.Title)
				}
				b, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%s: no %s: %v", it.n.Title, label, tt.Texts())
				}
				x, y := b.X+b.W/2, b.Y+b.H/2
				if in, change := it.pollAt(x, y); !in || !change {
					t.Fatalf("%s: the pointer on %s at %v,%v is not on the card %+v", it.n.Title, label, x, y, it.hit)
				}
				// Next to the card the window is clear: clicks go to what is below.
				if in, _ := it.pollAt(2, y); in {
					t.Fatalf("%s: the clear part of the window takes clicks, card %+v", it.n.Title, it.hit)
				}
				tt.ClickAt(x, y)
				tt.Advance(time.Second)
			}
			if strings.Join(got, ", ") != "One allow, Two deny" {
				t.Fatalf("answers = %v", got)
			}
		})
	}
}
