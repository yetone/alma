package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func touchTestButton(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok || r.W < 43.9 || r.H < 43.9 {
		t.Fatalf("missing or undersized %q: %+v, %v", label, r, ok)
	}
	return r
}

func touchTestTap(tt *ui.Tester, r ui.Rect) {
	x, y := cmpCardsCenter(r)
	tt.TouchBegin(x, y)
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	tt.TouchEnd(x, y)
	expandSettle(tt)
}

func TestTouchComposerInput(t *testing.T) {
	enableTouchForTest(t)
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, tt := expandApp(t, 1200, 800, "hello")
	tt.Key(0, ui.KeyEnter)
	tt.Type("你好")
	tt.Frame()
	if got := a.draft["t1"]; got != "hello\n你好" || expandSent(a) {
		t.Fatalf("draft after plain Return: %q, sent %v", got, expandSent(a))
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if !expandSent(a) {
		t.Fatal("explicit send shortcut lost")
	}
	_, d, h := hdcExpandRig(t, theme.Light(), "working", 760, 650)
	h.Type("one")
	h.Key(0, ui.KeyEnter)
	h.Type("二")
	expandSettle(h)
	if d.sending || d.text != "one\n二" {
		t.Fatalf("agent Return: %q, sending %v", d.text, d.sending)
	}
	expandShot(t, h, "touch-agent")
	_, cr, l := lazyExpandRig(t, theme.Dark(), 500, 580)
	l.Type("one")
	l.Key(0, ui.KeyEnter)
	l.Type("二")
	expandSettle(l)
	if cr.busy || cr.draft.text != "one\n二" {
		t.Fatalf("new session Return: %q, busy %v", cr.draft.text, cr.busy)
	}
	expandShot(t, l, "touch-new-agent")
}

func TestTouchSendGesture(t *testing.T) {
	enableTouchForTest(t)
	for _, w := range []int{500, 768, 1200} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			t.Setenv("ALMA_DATA_DIR", t.TempDir())
			a, tt := expandApp(t, w, 710, "ready")
			tt.SetRendering(os.Getenv("ALMA_SHOTS") != "")
			expandShot(t, tt, fmt.Sprintf("touch-chat-%d", w))
			send := touchTestButton(t, tt, "Send message")
			touchTestButton(t, tt, expandTip)
			if send.X < 0 || send.X+send.W > float32(w) || send.Y+send.H > 710 {
				t.Fatalf("send clipped %+v", send)
			}
			x, y := cmpCardsCenter(send)
			tt.TouchBegin(x, y)
			tt.Frame()
			if expandSent(a) {
				t.Fatal("down sent message")
			}
			tt.Advance(30 * time.Millisecond)
			tt.TouchMove(x-15, y)
			tt.Frame()
			tt.Advance(30 * time.Millisecond)
			tt.TouchEnd(x, y)
			expandSettle(tt)
			if expandSent(a) {
				t.Fatal("round trip swipe sent message")
			}
			tt.TouchBegin(x, y)
			tt.Frame()
			tt.TouchCancel()
			expandSettle(tt)
			if expandSent(a) {
				t.Fatal("cancel sent message")
			}
			touchTestTap(tt, send)
			if !expandSent(a) {
				t.Fatalf("tap failed, send %+v, draft %q", send, a.draft["t1"])
			}
		})
	}
}

func TestTouchToolbarCards(t *testing.T) {
	enableTouchForTest(t)
	a, tt, trigs, run := cmpCardsSeed(t)
	tt.SetRendering(os.Getenv("ALMA_SHOTS") != "")
	expandShot(t, tt, "touch-toolbar")
	r := trigs["Reasoning"]
	tt.Move(cmpCardsCenter(r))
	run(500 * time.Millisecond)
	if len(cmpCardsBuilt(a)) > 0 {
		t.Fatal("hover opened a touch popover")
	}
	touchTestTap(tt, r)
	tt.Move(8, 8)
	run(time.Second)
	if got := cmpCardsBuilt(a); len(got) != 1 || got[0] != "reasoning" {
		t.Fatalf("tap or retention failed: %v, trigger %+v", got, r)
	}
	expandShot(t, tt, "touch-effort")
	touchTestTap(tt, r)
	if len(cmpCardsBuilt(a)) != 0 {
		t.Fatal("second tap did not close the popover")
	}
}
