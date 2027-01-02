package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestTouchContextConfirmation(t *testing.T) {
	enableTouchForTest(t)
	var q touchCompactConfirm
	calls := 0
	can := true
	tt := ui.NewTester(func(c *ui.Context) {
		var run func()
		if can {
			run = func() { calls++ }
		}
		open := q.guard(c, theme.Light(), run)
		ui.Column(c).Width(500).Height(540).Padding(12).Children(func() {
			if b := ui.ButtonBase(c.Key("context")).Label("Meter").Size(48, 48); b.Clicked() && open != nil {
				open()
			}
		})
	}, 500, 540)
	tt.SetRendering(os.Getenv("ALMA_SHOTS") != "")
	expandSettle(tt)
	trigger := touchTestButton(t, tt, "Meter")
	touchTestTap(tt, trigger)
	if calls != 0 || !q.open {
		t.Fatalf("single tap calls=%d open=%t", calls, q.open)
	}
	expandShot(t, tt, "touch-confirm")
	touchTestTap(tt, touchTestButton(t, tt, "Cancel"))
	if calls != 0 || q.open {
		t.Fatal("cancel failed")
	}
	touchTestTap(tt, trigger)
	can = false
	expandSettle(tt)
	can = true
	if calls != 0 || q.open {
		t.Fatal("stale callback on busy agent")
	}
	touchTestTap(tt, trigger)
	var r ui.Rect
	for _, x := range tt.FindAll("Compact context") {
		if x.H > 42 {
			r = x
		}
	}
	touchTestTap(tt, r)
	if calls != 1 || q.open {
		t.Fatalf("valid confirmation failed: rect %+v, calls=%d", r, calls)
	}
}

func TestTouchOverflow(t *testing.T) {
	enableTouchForTest(t)
	for _, w := range []int{280, 360, 500, 760} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			taps := 0
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Width(float32(w)).Height(56).Gap(10).AlignItems(ui.Center).Children(func() {
					touchToolStrip(c, func() {
						for i := range 15 {
							if ui.ButtonBase(c.Key(i)).Size(48, 48).Shrink(0).Label(fmt.Sprint(i)).Clicked() {
								taps++
							}
						}
					})
					if ui.ButtonBase(c.Key("fixed")).Label("Send").Size(48, 48).Shrink(0).Clicked() {
						taps++
					}
				})
			}, w, 160)
			tt.SetRendering(false)
			expandSettle(tt)
			send := touchTestButton(t, tt, "Send")
			first := touchTestButton(t, tt, "0")
			if send.X < float32(w-50) || first.X > 10 {
				t.Fatalf("initial layout %+v %+v", send, first)
			}
			x, y := float32(w-100), float32(26)
			// One gentle swipe need not traverse all fifteen buttons.
			for swipe := 0; swipe < 6; swipe++ {
				if r, ok := tt.Find("14"); ok && r.W > 43 {
					break
				}
				tt.TouchBegin(x, y)
				for i := 1; i <= 7; i++ {
					tt.Advance(21 * time.Millisecond)
					tt.TouchMove(x-float32(i*20), y+2)
					tt.Frame()
				}
				tt.TouchEnd(x-140, y+2)
				expandSettle(tt)
				if taps != 0 || touchTestButton(t, tt, "Send") != send {
					t.Fatalf("swipe triggered button or moved Send: %d", taps)
				}
				for range 6 {
					expandSettle(tt)
				}
			}
			last := touchTestButton(t, tt, "14")
			if last.X >= float32(14*54)-30 {
				t.Fatalf("tool strip failed to scroll: %+v", last)
			}
		})
	}
}

func TestTouchMessages(t *testing.T) {
	enableTouchForTest(t)
	for _, w := range []int{500, 768, 1200} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			t.Setenv("ALMA_DATA_DIR", t.TempDir())
			a, tt := expandApp(t, w, 740, "Existing draft")
			tt.SetRendering(os.Getenv("ALMA_SHOTS") != "")
			a.handleEvent(ev("message_added", mustMsg("u1", "user", "请帮我安排一次短途旅行。", 0)))
			a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "周六坐早班车出发。抵达后先去河边散步，午后再逛市集。", 1)))
			expandSettle(tt)
			expandShot(t, tt, fmt.Sprintf("touch-messages-%d", w))
			for _, label := range []string{"More", "Copy", "Edit"} {
				rows := tt.FindAll(label)
				if len(rows) == 0 {
					t.Fatalf("no %s", label)
				}
				for _, r := range rows {
					if r.W > 0 && (r.W < 43.8 || r.H < 43.8 || r.X < 0 || r.X+r.W > float32(w)+.1) {
						t.Errorf("clipped or small %s %+v", label, r)
					}
				}
			}
			touchTestTap(tt, touchTestButton(t, tt, "Edit"))
			if a.touchCheck.run == nil || a.draft["t1"] != "Existing draft" {
				t.Fatalf("lost original draft %q", a.draft["t1"])
			}
			touchTestTap(tt, touchTestButton(t, tt, "Cancel"))
			if a.touchCheck.run != nil || a.draft["t1"] != "Existing draft" {
				t.Fatal("cancel failed")
			}
			more := tt.FindAll("More")
			touchTestTap(tt, more[len(more)-1])
			expandShot(t, tt, fmt.Sprintf("touch-message-menu-%d", w))
			del := touchTestButton(t, tt, "Delete Message")
			touchTestTap(tt, del)
			if a.touchCheck.run == nil || len(a.states["t1"].data.Messages) != 2 {
				t.Fatal("delete not guarded")
			}
			tt.Key(0, ui.KeyEscape)
			expandSettle(tt)
			if a.touchCheck.run != nil || len(a.states["t1"].data.Messages) != 2 {
				t.Fatal("escape did not dismiss")
			}
			a.draft["t1"] = ""
			a.msgQuickSend("t1", "Quick prompt")
			if expandSent(a) || a.draft["t1"] != "Quick prompt" {
				t.Fatal("selection sent instead of drafting")
			}
		})
	}
}

func TestTouchActionBinding(t *testing.T) {
	enableTouchForTest(t)
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, tt := expandApp(t, 700, 640, "draft")
	tt.SetRendering(false)
	calls := 0
	a.touchVerify("Proceed", "First message", true, func() { calls++ })
	expandSettle(tt)
	a.current = ""
	expandSettle(tt)
	if a.touchCheck.run != nil || calls != 0 {
		t.Fatal("confirmation followed user to another conversation")
	}
	a.touchVerify("Proceed", "Second", false, func() { calls++ })
	expandSettle(tt)
	for _, r := range tt.FindAll("Proceed") {
		if r.H >= 44 {
			touchTestTap(tt, r)
			break
		}
	}
	if a.touchCheck.run != nil || calls != 1 {
		t.Fatalf("confirmation fired %d times", calls)
	}
}

func TestTouchKeyboardAndSuggestions(t *testing.T) {
	enableTouchForTest(t)
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, tt := expandApp(t, 500, 566, "半句")
	tt.SetRendering(false)
	toggle := touchTestButton(t, tt, "Hide keyboard")
	expand := touchTestButton(t, tt, expandTip)
	if toggle.X+toggle.W+3 > expand.X {
		t.Fatal("keyboard overlaps Expand")
	}
	touchTestTap(tt, toggle)
	// A physical keyboard intentionally redirects typing to the composer
	// (ux13_typefocus.go). Test the IME state the software keyboard sees.
	if active, _ := tt.TextInputActive(); active || tt.Focused(alField) {
		t.Fatalf("keyboard still active after dismiss: active=%v, focused=%v", active, tt.Focused(alField))
	}
	if a.draft["t1"] != "半句" || expandSent(a) {
		t.Fatalf("lost draft on dismiss: %q", a.draft["t1"])
	}
	touchTestTap(tt, touchTestButton(t, tt, "Show keyboard"))
	if active, off := tt.TextInputActive(); !active || off {
		t.Fatal("no IME after focusing the editor")
	}
	tt.Compose("hua", 3)
	tt.Frame()
	if r, ok := tt.TextCaret(); !ok || r.H <= 0 {
		t.Fatalf("IME lost caret: %+v", r)
	}
	tt.Type("话")
	expandSettle(tt)
	if a.draft["t1"] != "半句话" {
		t.Fatalf("restore did not preserve caret/draft: %q", a.draft["t1"])
	}
	a.touchDraft("t1", "接着写")
	expandSettle(tt)
	if a.draft["t1"] != "半句话\n接着写" || expandSent(a) {
		t.Fatalf("drafted suggestion: %q", a.draft["t1"])
	}
	a.a1SubmitSuggestion("新话题")
	if a.draft[""] != "新话题" || expandSent(a) {
		t.Fatal("homepage suggestion submitted")
	}
	d := &hdcDraft{}
	t2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(360).Height(120).Padding(8).Children(func() {
			a.hdcSuggestion(c, theme.Light(), nil, d, "Draft prompt", true, func(string) { t.Fatal("agent suggestion sent") })
		})
	}, 360, 120)
	t2.SetRendering(false)
	expandSettle(t2)
	touchTestTap(t2, touchTestButton(t, t2, "Draft prompt"))
	if d.text != "Draft prompt" || d.sending || !d.focus {
		t.Fatal("agent draft missing")
	}
}

func TestTouchDismissAwayFromSend(t *testing.T) {
	enableTouchForTest(t)
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, tt := expandApp(t, 720, 700, "Do not send this")
	tt.SetRendering(false)
	send := touchTestButton(t, tt, "Send message")
	button := touchTestButton(t, tt, "Add files and more")
	touchTestTap(tt, button)
	if !a.cmp.moreP.open {
		t.Fatal("menu did not open")
	}
	touchTestTap(tt, send)
	if expandSent(a) || a.cmp.moreP.open {
		t.Fatalf("dismissed on Send: sent=%v open=%v", expandSent(a), a.cmp.moreP.open)
	}
	touchTestTap(tt, send)
	if !expandSent(a) {
		t.Fatal("next intentional send tap swallowed")
	}
}

func TestTouchEditCancel(t *testing.T) {
	enableTouchForTest(t)
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, tt := expandApp(t, 650, 680, "")
	t.Cleanup(a.Close)
	tt.SetRendering(false)
	m := mustMsg("u1", "user", "One line", 0)
	a.handleEvent(ev("message_added", m))
	expandSettle(tt)
	a.msgStartEdit("t1", &m)
	expandSettle(tt)
	a.draft["t1"] = "An unsent edit"
	expandSettle(tt)
	touchTestTap(tt, touchTestButton(t, tt, "Cancel"))
	if a.touchCheck.run == nil || a.draft["t1"] != "An unsent edit" {
		t.Fatal("one tap lost the edit")
	}
	tt.Key(0, ui.KeyEscape)
	expandSettle(tt)
	if a.touchCheck.run != nil || a.msgEditing("t1") != "u1" || a.draft["t1"] != "An unsent edit" {
		t.Fatal("did not preserve edit")
	}
	touchTestTap(tt, touchTestButton(t, tt, "Cancel"))
	for _, r := range tt.FindAll("Discard draft") {
		if r.H >= 44 {
			touchTestTap(tt, r)
			break
		}
	}
	if a.msgEditing("t1") != "" || a.draft["t1"] != "" {
		t.Fatal("explicit discard failed")
	}
}
