//go:build e2e

package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestE2EHdtRemoteOut: the page's buttons move the picture to a window of
// its own, which takes the keys, and to picture-in-picture, which only
// shows it; the page says where it went meanwhile, and takes it back.
func TestE2EHdtRemoteOut(t *testing.T) {
	gwmOld := gwmGOOS
	t.Cleanup(func() { gwmGOOS = gwmOld })
	f := hdtLoadFixtures(t)
	srv, sent := hdtFullFakeHost(t, f)
	pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL}, Disconnect: func() {}}
	a, p, page := hdtE2E(t, 1014, 784, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtRemoteScreen(c, pal, pane, func() {}) })
	})
	t.Cleanup(func() {
		if st := a.hdt().remotes[pane.HostID]; st != nil {
			st.live.Close()
		}
		hdtMu.Lock()
		delete(hdtStates, a)
		hdtMu.Unlock()
	})
	a.cv.page = herdr.ScreenRoute(pane.HostID)
	// The window's tester, as hdtOutOpen's window would show it.
	window := func(w, h int) *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			if o := a.hdtOutOf(pane.HostID); o != nil {
				a.hdtOutView(c, o)
			}
		}, w, h)
		tt.SetScale(2)
		return tt
	}
	say := func(k, en string) string { return i18n.T("herdr.remoteScreen."+k, en) }
	pip, win, back := say("pip", "Picture in Picture"), say("newWindow", "Open in New Window"), say("bringBack", "Bring Back")

	for _, scheme := range []string{"light", "dark"} {
		dark := scheme == "dark"
		a.themeSetting = scheme
		page.SetDark(dark)
		p.until(t, "the remote picture", 15*time.Second, page, func() bool {
			st := a.hdt().remotes[pane.HostID]
			return st != nil && st.img != nil && st.live.State().Phase == herdr.ScreenLivePhase
		})
		st := a.hdt().remotes[pane.HostID]
		hdtSettle(p, page, 400*time.Millisecond)
		shot(t, page, "hdt-out-page-"+scheme)

		// Its own window.
		if err := page.Click(win); err != nil {
			t.Fatalf("%v (%q)", err, page.Texts())
		}
		hdtSettle(p, page, 200*time.Millisecond)
		if !page.HasText(say("inWindow", "Showing in its own window")) || !page.HasText(back) {
			t.Fatalf("the page doesn't say where it went: %q", page.Texts())
		}
		if r, _ := hdtFullSurface(page); r.H > 100 {
			t.Errorf("the page still shows the picture, %+v", r)
		}
		shot(t, page, "hdt-out-note-window-"+scheme)
		const W = 900
		H := int(math.Round(float64(W*st.imgH/st.imgW))) + hdtOwnBarH
		for _, goos := range []string{"darwin", "windows"} {
			gwmGOOS = goos
			a.hdtOutOf(pane.HostID).focus = true // each a window just opened
			tt := window(W, H)
			tt.SetDark(dark)
			hdtSettle(p, tt, 400*time.Millisecond)
			if r, ok := hdtFullSurface(tt); !ok || r.X != 0 || r.Y != hdtOwnBarH || r.W != W || r.Y+r.H != float32(H) {
				t.Errorf("the picture is %+v, want all below the bar of %d×%d", r, W, H)
			}
			if !st.focused {
				t.Errorf("%s: a click away: the window hasn't the keys", goos)
			}
			was := len(sent())
			tt.Type("x")
			p.until(t, "a key there", 5*time.Second, tt, func() bool {
				return strings.Contains(strings.Join(sent()[was:], "|"), "text x")
			})
			shot(t, tt, "hdt-out-window-"+goos+"-"+scheme)
			small := window(hdtOwnMinW, hdtOwnMinH+60)
			small.SetDark(dark)
			hdtSettle(p, small, 200*time.Millisecond)
			shot(t, small, "hdt-out-window-"+goos+"-min-"+scheme)
			for _, name := range []string{pip, back} {
				if r, ok := small.Find(name); !ok || r.X+r.W > hdtOwnMinW {
					t.Errorf("%s: %q is %+v in the smallest window", goos, name, r)
				}
			}
			if goos == "darwin" {
				continue
			}
			if err := tt.Click(pip); err != nil {
				t.Fatal(err)
			}
		}
		gwmGOOS = gwmOld

		// Picture-in-picture.
		page.Frame() // redrawAll, where there are windows
		hdtSettle(p, page, 200*time.Millisecond)
		if o := a.hdtOutOf(pane.HostID); o == nil || o.kind != hdtOutPip {
			t.Fatalf("not in picture-in-picture: %+v", o)
		}
		if !page.HasText(say("inPip", "Showing in Picture in Picture")) {
			t.Fatalf("the page says %q", page.Texts())
		}
		shot(t, page, "hdt-out-note-pip-"+scheme)
		pw, ph := 400, int(math.Round(float64(400*st.imgH/st.imgW)))
		tt := window(pw, ph)
		tt.SetDark(dark)
		hdtSettle(p, tt, 400*time.Millisecond)
		if r, ok := hdtFullSurface(tt); !ok || r.X != 0 || r.Y != 0 || r.W != float32(pw) || r.H != float32(ph) {
			t.Errorf("the picture is %+v of %d×%d", r, pw, ph)
		}
		if st.asked.MaxShort != 720 || st.asked.FPS > 30 {
			t.Errorf("picture-in-picture asks for %+v", st.asked)
		}
		shot(t, tt, "hdt-out-pip-"+scheme)
		was := len(sent())
		tt.ClickAt(60, 120)
		tt.Type("y")
		tt.Move(200, 120)
		hdtSettle(p, tt, 400*time.Millisecond)
		for _, m := range sent()[was:] {
			if strings.HasPrefix(m, "key") || strings.HasPrefix(m, "text") || strings.Contains(m, "pointer") || strings.Contains(m, "mouse") {
				t.Errorf("picture-in-picture sent %q", m)
			}
		}
		shot(t, tt, "hdt-out-pip-hover-"+scheme)
		tiny := window(hdtPipMinW, 105)
		tiny.SetDark(dark)
		tiny.Move(80, 80)
		hdtSettle(p, tiny, 400*time.Millisecond)
		shot(t, tiny, "hdt-out-pip-min-"+scheme)

		// Back in the page, with the same stream, whole again.
		if err := tt.Click(back); err != nil {
			t.Fatal(err)
		}
		page.Frame()
		hdtSettle(p, page, 400*time.Millisecond)
		if a.hdtOutOf(pane.HostID) != nil || a.hdt().remotes[pane.HostID] != st {
			t.Fatal("not back in the page with its stream")
		}
		if r, _ := hdtFullSurface(page); r.H < 300 {
			t.Errorf("the page's picture is %+v", r)
		}
		if st.asked != a.hdtRemoteWant(pane.HostID, st.quality) || st.asked.MaxShort == 720 {
			t.Errorf("back in the page it asks for %+v", st.asked)
		}
	}
}
