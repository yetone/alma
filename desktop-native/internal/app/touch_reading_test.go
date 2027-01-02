package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func touchReadingShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if os.Getenv("ALMA_SHOTS") == "" {
		return
	}
	tt.SetRendering(true)
	tt.Frame()
	expandShot(t, tt, name)
	tt.SetRendering(false)
}

func TestTouchTranscriptScroll(t *testing.T) {
	enableTouchForTest(t)
	for _, size := range [][2]int{{500, 540}, {1050, 1484}, {1484, 1050}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			t.Setenv("ALMA_DATA_DIR", t.TempDir())
			t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
			a, ts := liveApp()
			t.Cleanup(a.Close)
			a.defaultModel = "p:m"
			a.draft["t1"] = "Keep this draft"
			for i := 0; i < 40; i++ {
				ts.data.Messages = append(ts.data.Messages, mustMsg(fmt.Sprint("u", i), "user", fmt.Sprintf("第 %d 天的徒步路线有什么建议？", i+1), 2*i), mustMsg(fmt.Sprint("a", i), "assistant", "从湖边出发，沿木栈道向北走到松林。\n\n午后在河边休息，再走西侧的小路返回。", 2*i+1))
			}
			tt := ui.NewTester(a.View, w, h)
			tt.SetRendering(false)
			tt.SetDark(w == 1050)
			expandSettle(tt)
			ts.list.ScrollToEnd()
			expandSettle(tt)
			if !ts.list.AtEnd() {
				t.Fatal("could not open at end")
			}
			before, _ := ts.list.Visible()
			x, y := float32(w)*.65, float32(h)*.22
			tt.TouchBegin(x, y)
			tt.Frame()
			for i := 1; i <= 8; i++ {
				tt.Advance(16 * time.Millisecond)
				tt.TouchMove(x+2, y+float32(i*24))
				tt.Frame()
			}
			tt.TouchEnd(x+2, y+192)
			for range 4 {
				tt.Advance(24 * time.Millisecond)
				tt.Frame()
			}
			if ts.list.AtEnd() {
				t.Fatal("swiping the message text did not move the transcript")
			}
			after, _ := ts.list.Visible()
			if after >= before {
				t.Errorf("did not reach earlier messages: %d -> %d", before, after)
			}
			jump := touchTestButton(t, tt, "Follow bottom")
			touchTestTap(tt, jump)
			if ts.list.AtEnd() {
				t.Fatal("tap to stop inertia jumped to the bottom")
			}
			if a.touchCheck.run != nil || a.draft["t1"] != "Keep this draft" || expandSent(a) {
				t.Fatal("a swipe activated a message or sent text")
			}
			from, _ := ts.list.Visible()
			expandSettle(tt)
			if at, _ := ts.list.Visible(); from != at {
				t.Fatalf("motion continued after braking: %d -> %d", from, at)
			}
			a.handleEvent(ev("message_added", mustMsg("extra", "assistant", "补充说明", 80)))
			expandSettle(tt)
			if ts.list.AtEnd() {
				t.Fatal("a new answer interrupted reading")
			}
			if at, _ := ts.list.Visible(); from != at {
				t.Fatalf("new reply moved the viewport: %d -> %d", from, at)
			}
			label := "Follow bottom"
			if ts.unseenBelow > 0 {
				label = fmt.Sprintf("Jump to %d new", ts.unseenBelow)
			}
			touchReadingShot(t, tt, fmt.Sprintf("touch-reading-%d", w))
			touchTestTap(tt, touchTestButton(t, tt, label))
			for range 4 {
				expandSettle(tt)
			}
			if !ts.list.AtEnd() || ts.unseenBelow != 0 {
				t.Fatalf("follow did not reach the end; unseen=%d", ts.unseenBelow)
			}
		})
	}
}

func TestTouchReminder(t *testing.T) {
	a := pickerTestApp(t)
	calls := 0
	it := a.c2PushKeyedMainToast("action", toastSuccess, "Added as a reference", "Keep a draft and return later.")
	it.c2Close = true
	it.action = "Insert"
	it.onAction = func() { calls++ }
	notice := false
	tt := ui.NewTester(func(c *ui.Context) {
		if !notice {
			a.toaster(c, theme.Light())
			return
		}
		if !a.toolModelDismissed {
			a.toolModelReminder(c, theme.Light())
		}
	}, 500, 540)
	tt.SetRendering(false)
	expandSettle(tt)
	closeBtn := touchTestButton(t, tt, "Close toast")
	insert := touchTestButton(t, tt, "Insert")
	if insert.X+insert.W+4 > closeBtn.X {
		t.Fatalf("close overlaps action: %+v %+v", closeBtn, insert)
	}
	x, y := cmpCardsCenter(insert)
	tt.TouchBegin(x, y)
	tt.Advance(20 * time.Millisecond)
	tt.TouchMove(x+15, y)
	tt.TouchEnd(x, y)
	expandSettle(tt)
	if calls != 0 || !it.removed.IsZero() {
		t.Fatal("drag activated or dismissed an action")
	}
	touchTestTap(tt, closeBtn)
	if calls != 0 || it.removed.IsZero() {
		t.Fatal("close missed or triggered the adjacent action")
	}
	notice = true
	expandSettle(tt)
	touchTestButton(t, tt, "Configure")
	dismiss := touchTestButton(t, tt, "Dismiss")
	touchReadingShot(t, tt, "touch-reminder")
	touchTestTap(tt, dismiss)
	if !a.toolModelDismissed {
		t.Fatal("dismiss failed")
	}
}

func TestTouchHerdrFollow(t *testing.T) {
	a := pickerTestApp(t)
	for _, n := range []int{0, 3} {
		ps := &hdcPaneSt{unseenBelow: n, wheelLeft: true}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Size(348, 310).Children(func() { a.hdcToBottom(c, theme.Dark(), ps, false) })
		}, 348, 310)
		tt.SetRendering(false)
		expandSettle(tt)
		label := "Scroll to bottom"
		if n > 0 {
			label = "Jump to 3 new"
		}
		jump := touchTestButton(t, tt, label)
		x, y := cmpCardsCenter(jump)
		tt.TouchBegin(x, y)
		tt.TouchMove(x+4, y-18)
		tt.TouchEnd(x, y)
		expandSettle(tt)
		if ps.following || !ps.wheelLeft || ps.unseenBelow != n {
			t.Fatal("a drag followed the live reply")
		}
		touchTestTap(tt, jump)
		if !ps.following || ps.wheelLeft || ps.unseenBelow != 0 {
			t.Fatal("tap did not resume following")
		}
	}
}
