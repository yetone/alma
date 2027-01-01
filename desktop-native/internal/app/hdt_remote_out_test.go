package app

import (
	"math"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func hdtOverlap(a, b mygo.Rectangle) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

func hdtWithin(r, wa mygo.Rectangle) bool {
	return r.X >= wa.X && r.Y >= wa.Y && r.X+r.Width <= wa.X+wa.Width && r.Y+r.Height <= wa.Y+wa.Height
}

// The windows a remote screen opens in have the picture's shape, sit inside
// the display, and come back where they were left.
func TestHdtOutPlace(t *testing.T) {
	displays := map[string]mygo.Rectangle{
		"laptop":  {X: 0, Y: 33, Width: 1512, Height: 870},
		"second":  {X: -2560, Y: -400, Width: 2560, Height: 1415},
		"upright": {X: 1512, Y: 0, Width: 1080, Height: 1895},
		"small":   {X: 0, Y: 0, Width: 1024, Height: 728},
	}
	ratios := map[string]float64{"16:10": 1.6, "16:9": 16.0 / 9, "ultrawide": 32.0 / 9, "portrait": 10.0 / 16}
	shape := func(t *testing.T, r mygo.Rectangle, ratio float64, extra int) {
		t.Helper()
		if got := float64(r.Width) / float64(r.Height-extra); math.Abs(got-ratio)/ratio > .02 {
			t.Errorf("%+v is %.3f wide for its height, the picture %.3f", r, got, ratio)
		}
	}
	for dn, wa := range displays {
		for rn, ratio := range ratios {
			t.Run(dn+" "+rn, func(t *testing.T) {
				own := hdtOwnPlace(mygo.Rectangle{}, ratio, wa, 0)
				if !hdtWithin(own, wa) {
					t.Errorf("the window %+v is out of %+v", own, wa)
				}
				if own.Width > hdtOwnMinW && own.Height > hdtOwnMinH {
					shape(t, own, ratio, hdtOwnBarH)
				}
				if again := hdtOwnPlace(own, ratio, wa, 0); again != own {
					t.Errorf("left at %+v, opens at %+v", own, again)
				}
				if second := hdtOwnPlace(mygo.Rectangle{}, ratio, wa, 1); second.X == own.X && second.Y == own.Y {
					t.Errorf("the second window covers the first")
				}

				pip := hdtPipPlace(mygo.Rectangle{}, ratio, wa, nil)
				if !hdtWithin(pip, wa) || pip.X+pip.Width != wa.X+wa.Width-hdtPipMargin || pip.Y+pip.Height != wa.Y+wa.Height-hdtPipMargin {
					t.Errorf("picture-in-picture %+v is not at the bottom right of %+v", pip, wa)
				}
				shape(t, pip, ratio, 0)
				if again := hdtPipPlace(pip, ratio, wa, nil); again != pip {
					t.Errorf("left at %+v, opens at %+v", pip, again)
				}
				others := []mygo.Rectangle{pip}
				for range 2 {
					next := hdtPipPlace(mygo.Rectangle{}, ratio, wa, others)
					for _, o := range others {
						if hdtOverlap(next, o) {
							t.Errorf("%+v covers %+v", next, o)
						}
					}
					if !hdtWithin(next, wa) {
						t.Errorf("%+v is out of %+v", next, wa)
					}
					others = append(others, next)
				}
			})
		}
	}
	wa := displays["laptop"]
	// Left on a display that is gone: back inside this one.
	if r := hdtPipPlace(mygo.Rectangle{X: 4000, Y: 2000, Width: 400, Height: 250}, 1.6, wa, nil); !hdtWithin(r, wa) {
		t.Errorf("off the display: %+v", r)
	}
	// Another shape: the corner it sits in stays.
	was := hdtPipPlace(mygo.Rectangle{}, 1.6, wa, nil)
	r := hdtPipPlace(was, 10.0/16, wa, nil)
	if r.X+r.Width != was.X+was.Width || r.Y+r.Height != was.Y+was.Height {
		t.Errorf("turned upright, %+v left the corner of %+v", r, was)
	}
}

// A picture-in-picture asks for no more than it shows, and never for more
// than the quality chosen.
func TestHdtPipQuality(t *testing.T) {
	for _, q := range hdtRemoteQualities {
		for _, short := range []int{0, 300, 720, 900} {
			side := 720
			if short > 720 {
				side = 1080
			}
			got := hdtPipQuality(q.q, short)
			if got.MaxShort == 0 || got.MaxShort > side || got.Kbps > q.q.Kbps || got.FPS > 30 || got.FPS > q.q.FPS || got.Hold {
				t.Errorf("%s at %d pixels asks for %+v of %+v", q.id, short, got, q.q)
			}
			if q.q.MaxShort > 0 && got.MaxShort > q.q.MaxShort {
				t.Errorf("%s at %d pixels asks for %+v, more than chosen", q.id, short, got)
			}
		}
	}
}

// A screen out of its page lives on while the page isn't built, one that
// isn't out closes, and each way back or off leaves one stream or none.
func TestHdtOutLife(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/prefs.json")
	setup := func(t *testing.T) (*App, *hdtState, *hdtPane, *hdtRemoteState) {
		a := New()
		t.Cleanup(func() {
			for _, st := range a.hdt().remotes {
				st.live.Close()
			}
			a.Close()
			hdtMu.Lock()
			delete(hdtStates, a)
			hdtMu.Unlock()
		})
		a.post = func(fn func()) { fn() }
		a.hdt().sweep = true // by hand here
		pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: "http://127.0.0.1:1"}}
		a.current, a.cv.page = "", herdr.ScreenRoute("mini")
		return a, a.hdt(), pane, a.hdtRemoteFor(pane)
	}
	sweeps := func(a *App) {
		for range 3 {
			a.hdtSweep(false)
		}
	}

	t.Run("out it stays, in the page it goes", func(t *testing.T) {
		a, s, pane, st := setup(t)
		st.imgW, st.imgH = 320, 200
		a.hdtTakeOut(pane, hdtOutPip)
		if o := s.outs["mini"]; o == nil || o.kind != hdtOutPip || math.Abs(o.ratio-1.6) > .001 {
			t.Fatalf("not out: %+v", o)
		}
		sweeps(a)
		if s.remotes["mini"] != st {
			t.Fatal("the sweep closed a screen that shows in picture-in-picture")
		}
		a.hdtTakeOut(pane, hdtOutWindow)
		if o := s.outs["mini"]; o == nil || o.kind != hdtOutWindow || !o.focus {
			t.Fatalf("not in a window: %+v", o)
		}
		if s.remotes["mini"] != st {
			t.Fatal("another stream for the window")
		}
		a.hdtBringBack("mini")
		if s.outs["mini"] != nil || s.remotes["mini"] != st || !st.focusReq {
			t.Fatal("not back in the page with its stream")
		}
		sweeps(a) // the page isn't built in this test
		if s.remotes["mini"] != nil {
			t.Fatal("a screen nothing shows goes on")
		}
	})

	t.Run("quality follows", func(t *testing.T) {
		a, _, pane, st := setup(t)
		full := a.hdtRemoteWant("mini", st.quality)
		if st.asked != full {
			t.Fatalf("the page asks for %+v, want %+v", st.asked, full)
		}
		a.hdtTakeOut(pane, hdtOutPip)
		if q := a.hdtRemoteWant("mini", st.quality); q.MaxShort != 720 || q.FPS > 30 {
			t.Fatalf("picture-in-picture asks for %+v", q)
		}
		a.hdtTakeOut(pane, hdtOutWindow)
		if q := a.hdtRemoteWant("mini", st.quality); q != full {
			t.Fatalf("its window asks for %+v, want %+v", q, full)
		}
	})

	t.Run("closing the window ends it", func(t *testing.T) {
		a, s, pane, _ := setup(t)
		a.hdtTakeOut(pane, hdtOutWindow)
		first := s.outs["mini"]
		a.hdtTakeOut(pane, hdtOutPip)
		a.hdtOutEnd(first) // the window closes after the move to the other kind
		if s.outs["mini"] == nil || s.remotes["mini"] == nil {
			t.Fatal("the window left behind ended the picture-in-picture")
		}
		a.hdtOutEnd(s.outs["mini"])
		if s.outs["mini"] != nil || s.remotes["mini"] != nil || a.hds.screenOff != "mini" {
			t.Fatalf("closed, yet out %v, stream %v, page %q", s.outs["mini"], s.remotes["mini"], a.hds.screenOff)
		}
		a.cv.page = "/agents"
		a.hds.screenOff = ""
		a.hdtRemoteFor(pane)
		a.hdtTakeOut(pane, hdtOutPip)
		a.hdtOutEnd(s.outs["mini"])
		if a.hds.screenOff != "" {
			t.Fatal("a page that isn't there was told to offer Connect")
		}
	})

	t.Run("disconnect closes the window", func(t *testing.T) {
		a, s, pane, _ := setup(t)
		a.hdtTakeOut(pane, hdtOutWindow)
		a.hdtCloseRemote("mini")
		if s.outs["mini"] != nil || s.remotes["mini"] != nil {
			t.Fatal("disconnected, yet there")
		}
	})

	t.Run("not full screen meanwhile", func(t *testing.T) {
		w := &hdtFakeFullWin{}
		hdtUseFullWin(t, w)
		a, s, pane, _ := setup(t)
		a.hdtSetFull("mini", true)
		a.hdtTakeOut(pane, hdtOutPip)
		if s.full != "" || w.full {
			t.Fatalf("still full screen: %q, window %v", s.full, w.full)
		}
		if got := a.hdtFullCandidate(); got != "" {
			t.Fatalf("the window's full screen would take %q, whose picture is elsewhere", got)
		}
	})
}

// A picture is fitted to the room there is now, not to the one there was
// before the window changed its size: pictures coming in only have it
// painted again, so nothing else would have put it right.
func TestHdtRoomFollowsTheWindow(t *testing.T) {
	a := &App{}
	var asked int
	a.post = func(fn func()) { asked++; fn() }
	var room ui.Rect
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Box(c).Height(36).FillWidth()
			room = a.hdtRoom(ui.Box(c).Grow(1).FillWidth().MinHeight(0))
		})
	}, 900, 598)
	for _, s := range [][2]int{{900, 598}, {1920, 1080}, {250, 400}, {250, 410}, {900, 598}} {
		tt.SetSize(s[0], s[1])
		for asked > 0 {
			asked = 0
			tt.Frame()
		}
		if want := (ui.Rect{Y: 36, W: float32(s[0]), H: float32(s[1] - 36)}); room != want {
			t.Errorf("in a window of %v the picture has %+v, want %+v", s, room, want)
		}
		tt.Frame()
		if asked > 0 {
			t.Errorf("in a window of %v, nothing new, the view is built again", s)
		}
	}
}
