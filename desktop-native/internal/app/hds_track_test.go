package app

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// The sidebar switcher's capsule track: off by default everywhere (two
// quiet tabs, after Amp), and on when
// ui.sidebarSwitcherTrack says so. With it off, the strip of the capsule
// beside the thumb is the sidebar's own colour.
func TestHdsSwitcherTrack(t *testing.T) {
	if want := false; hdsTrackDefault != want || settingsDefaults["ui.sidebarSwitcherTrack"] != want {
		t.Fatalf("default = %v / %v, want %v", hdsTrackDefault, settingsDefaults["ui.sidebarSwitcherTrack"], want)
	}
	for _, on := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
			a := New()
			a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
			a.settingsTree = map[string]any{"ui": map[string]any{"sidebarSwitcherTrack": on}}
			if a.hdsTrackOn() != on {
				t.Fatalf("hdsTrackOn = %v, want %v", !on, on)
			}
			var bg ui.Color
			tt := ui.NewTester(func(c *ui.Context) {
				pl := a.palette(c)
				bg = pl.Background
				ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
			}, 260, 60)
			tt.SetScale(2)
			tt.SetDark(dark)
			tt.Frame()
			r, ok := tt.Find("Herdr")
			if !ok {
				t.Fatalf("no Herdr segment; texts %v", tt.Texts())
			}
			img := tt.Image()
			// The column through "Herdr", above its text: only the track
			// (when on) draws there.
			d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
			x, plain := int((r.X+r.W/2)*2), true
			for y := 0; y < int(r.Y*2)-1; y++ {
				if px := img.RGBAAt(x, y); d(px.R, bg.R) > 1 || d(px.G, bg.G) > 1 || d(px.B, bg.B) > 1 {
					plain = false
				}
			}
			if plain == on {
				t.Errorf("track %v dark %v: column above Herdr plain = %v", on, dark, plain)
			}
			if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
				var buf bytes.Buffer
				_ = png.Encode(&buf, img)
				name := map[bool]string{true: "switcher-track-on", false: "switcher-track-off"}[on] + map[bool]string{true: "-dark", false: "-light"}[dark]
				_ = os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644)
			}
			a.Close()
		}
	}
}

// Without the capsule the tabs hug their words from the left, so the first
// tab's word starts 16pt in — on the line the computer's name, Boards and
// the group labels start on — its fill on the rows' own edge, and the thumb
// covers the tab shown, not an even part of the width. With the capsule they
// keep sharing the width evenly.
func TestHdsSwitcherHugsLeft(t *testing.T) {
	for _, inbox := range []bool{false, true} {
		for _, on := range []bool{false, true} {
			t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
			hdsNoOtherComputer(t)
			a := New()
			a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
			a.settingsTree = map[string]any{"ui": map[string]any{"sidebarSwitcherTrack": on}}
			names, w := []string{"Inbox", "Alma", "Herdr", "Desktop"}, 360
			if !inbox {
				a.settingsTree["general"] = map[string]any{"hiddenFeatures": []any{featInbox}}
				names, w = names[1:], 280
			}
			a.navigate(a.hdsScreenPath()) // shown, its tab stays without a second computer
			tt := ui.NewTester(func(c *ui.Context) {
				pl := a.palette(c)
				ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
			}, w, 60)
			for range 4 {
				tt.Frame()
			}
			tabs := make([]ui.Rect, len(names))
			for i, n := range names {
				var ok bool
				if tabs[i], ok = tt.Find(n); !ok {
					t.Fatalf("inbox %v track %v: no %s tab; texts %v", inbox, on, n, tt.Texts())
				}
			}
			first, last := tabs[0], tabs[len(tabs)-1]
			for i, r := range tabs[1:] {
				if d := r.W - first.W; on && (d > 1 || d < -1) {
					t.Errorf("inbox %v track on: tabs not even: %v", inbox, tabs)
				}
				if got := r.X - (tabs[i].X + tabs[i].W); !on && got != hdsSegGap {
					t.Errorf("inbox %v track off: gap %s→%s = %v, want %v", inbox, names[i], names[i+1], got, hdsSegGap)
				}
			}
			if !on {
				if first.X != 6.5 || first.X+hdsSegPad != 16 {
					t.Errorf("inbox %v track off: the first tab is at %v, want its fill at 6.5 and its word at 16", inbox, first)
				}
				if last.X+last.W > float32(w)-10+0.5 {
					t.Errorf("inbox %v track off: %s overflows: %v", inbox, names[len(names)-1], last)
				}
				if first.W >= float32(w-20)/float32(len(tabs)) {
					t.Errorf("inbox %v track off: %v is still an even part of the width", inbox, first)
				}
			}
			a.Close()
		}
	}
}

// hdsNoOtherComputer makes the remembered computers an empty list.
func hdsNoOtherComputer(t *testing.T) {
	s := &hoStore{path: filepath.Join(t.TempDir(), hoHostsFile), sealer: x3FakeSealer{ok: true}, now: time.Now}
	prev := hoStoreFn
	hoStoreFn = func() *hoStore { return s }
	t.Cleanup(func() { hoStoreFn = prev })
}

// Kayphoon: with only this computer, Remote Desktop would show the screen
// you are looking at, so the toggle has no Desktop tab until a second
// computer is added; Herdr off as well, Alma alone has no toggle at all.
func TestHdsDesktopTabNeedsAnotherComputer(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
	}, 280, 60)
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Herdr"); !ok {
		t.Fatalf("no Herdr tab; texts %v", tt.Texts())
	}
	if _, ok := tt.Find("Desktop"); ok {
		t.Fatal("a Desktop tab with only this computer")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"herdrEnabled": false, "hiddenFeatures": []any{featInbox}}}
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Alma"); ok {
		t.Fatalf("a toggle with Alma alone; texts %v", tt.Texts())
	}
}

// Alex: with no Desktop tab (nor the inbox's), Alma and Herdr hugging their words left the
// room the third tab had standing empty. Two tabs share the row in halves,
// each from its left edge, and the thumb covers the half shown.
func TestHdsTwoTabsShareTheRow(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{"general": map[string]any{"hiddenFeatures": []any{featInbox}}}
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
	}, 280, 60)
	for range 4 {
		tt.Frame()
	}
	alma, ok1 := tt.Find("Alma")
	herd, ok2 := tt.Find("Herdr")
	if !ok1 || !ok2 {
		t.Fatalf("missing tabs; texts %v", tt.Texts())
	}
	if alma.X+hdsSegPad != 16 {
		t.Errorf("Alma's word starts at %v, want 16 (tab %v)", alma.X+hdsSegPad, alma)
	}
	if d := herd.W - alma.W; d > 1 || d < -1 {
		t.Errorf("tabs not even halves: Alma %v, Herdr %v", alma, herd)
	}
	if end := herd.X + herd.W; end < 280-10-28-1 { // 28: the filter icon's room
		t.Errorf("Herdr ends at %v: room left empty on the right", end)
	}
	if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
		var buf bytes.Buffer
		_ = png.Encode(&buf, tt.Image())
		_ = os.WriteFile(filepath.Join(dir, "switcher-two-tabs.png"), buf.Bytes(), 0o644)
	}
}

// hdsTestToggle draws the toggle alone in a sidebar w wide.
func hdsTestToggle(t *testing.T, w int, prep func(*App)) (*App, *ui.Tester) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	t.Cleanup(a.Close)
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{}
	prep(a)
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
	}, w, 60)
	for range 4 {
		tt.Frame()
	}
	return a, tt
}

// hdsTestTab is label's tab and the word drawn in it, with no word when the
// tab stands by its glyph alone.
func hdsTestTab(tt *ui.Tester, label string) (tab, word ui.Rect) {
	for _, r := range tt.FindAll(label) {
		switch {
		case tab.W == 0:
			tab = r
		case r.W > tab.W:
			tab, word = r, tab
		default:
			word = r
		}
	}
	return tab, word
}

// A tab is a word, with as much room before it as after; short of room for
// all four, Desktop stands by its monitor alone, then the inbox by its tray,
// and the first tab still starts on the rows' line. A count never moves a
// word, nor touches the next one, and the side shown has none.
func TestHdsTabsAreWords(t *testing.T) {
	for _, v := range []struct {
		w    int
		bare []string // these have no word
	}{
		{320, nil},
		{254, nil},
		{240, []string{"Desktop"}},
		{208, []string{"Desktop", "Inbox"}},
	} {
		at := map[string]float32{}
		for _, n := range []int{0, 3, 120} {
			_, tt := hdsTestToggle(t, v.w, func(a *App) {
				a.navigate(a.hdsScreenPath())
				if n > 0 {
					a.ibx.data = &api.Inbox{}
					for i := range n {
						a.ibx.data.Items = append(a.ibx.data.Items, api.InboxItem{Key: "alma:" + itoa(i), Group: "decide", At: 1})
					}
				}
			})
			for range 20 {
				tt.Advance(16e6)
				tt.Frame()
			}
			clear := float32(4)
			if n > 99 {
				clear = 1.5 // three signs take nearly all there is
			}
			end := float32(0)
			for i, label := range []string{"Inbox", "Alma", "Herdr", "Desktop"} {
				tab, word := hdsTestTab(tt, label)
				if bare := word.W == 0; bare != slices.Contains(v.bare, label) && n < 100 {
					t.Errorf("%dpt, %d waiting: %s bare %v; texts %q", v.w, n, label, bare, tt.Texts())
				} else if !bare {
					left, right := word.X-tab.X, tab.X+tab.W-word.X-word.W
					if left < 5 || absf(left-right) > 1 && !(i == 0 && n > 99) {
						t.Errorf("%dpt, %d waiting: %s has %.1f before it and %.1f after", v.w, n, label, left, right)
					}
					if i == 0 && absf(word.X-16) > .5 {
						t.Errorf("%dpt, %d waiting: the first word starts at %.1f, want 16", v.w, n, word.X)
					}
					if i > 0 && word.X-end < clear {
						t.Errorf("%dpt, %d waiting: %s starts %.1f after what is before it", v.w, n, label, word.X-end)
					}
				}
				if n == 0 {
					at[label] = tab.X
				} else if n == 3 && tab.X != at[label] {
					t.Errorf("%dpt: %s moved from %.1f to %.1f for the inbox's 3", v.w, label, at[label], tab.X)
				}
				end = max(word.X+word.W, tab.X+min(tab.W, hdsSegGlyph))
				if i == 0 && n > 0 {
					num, ok := tt.Find(hdsBadgeText(n))
					if !ok && n > 99 && v.w < 240 { // its dot stands there instead
						end += hdsBadgeIn + hdsDotW
						continue
					}
					if !ok {
						t.Fatalf("%dpt: no %d on the inbox's tab; texts %q", v.w, n, tt.Texts())
					}
					end = num.X + num.W
				}
			}
			if tab, _ := hdsTestTab(tt, "Desktop"); tab.X+tab.W > float32(v.w)-10+0.5 {
				t.Errorf("%dpt, %d waiting: Desktop's tab ends at %.1f", v.w, n, tab.X+tab.W)
			}
			if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
				tt.SetScale(3)
				tt.Frame()
				botIMShot(t, tt, fmt.Sprintf("tabs-%d-%d.png", v.w, n))
			}
		}
	}
	_, tt := hdsTestToggle(t, 320, func(a *App) {
		a.ibx.data = &api.Inbox{Items: []api.InboxItem{{Key: "alma:1", Group: "decide", At: 1}}}
		a.navigate(ibxRoute)
	})
	if tt.HasText("1") {
		t.Errorf("a count on the inbox while it is shown; texts %q", tt.Texts())
	}
}

// With the capsule, a third too narrow for a tab's words (Alma with a
// count, 远程桌面) used to drop them although the row had room for every
// tab's words: the tabs then take the room each needs, and keep thirds
// only while every label fits its third (Discord: Alex).
func TestHdsSwitcherTrackKeepsWords(t *testing.T) {
	three := []hdsSegDef{
		{hdsSideAlma, "Alma", "Alma", nil, 2},
		{hdsSideHerdr, "Herdr", "Herdr", nil, 0},
		{hdsSideScreen, "Desktop", "远程桌面", hdsIMonitor, 0},
	}
	four := append([]hdsSegDef{{hdsSideInbox, "收件箱", "收件箱", sbIInbox, 3}}, three...)
	for _, v := range []struct {
		segs  []hdsSegDef
		w     float32
		words int
	}{
		{three, 260, 3},
		{three, 232, 3}, // Alex's
		{four, 260, 4},
		{four, 232, 3}, // all but Desktop's
		{four, 190, 2}, // Alma and Herdr
	} {
		avail := v.w - 16 - 30 - 4 // less the edges, the filter icon and the group's
		f := hdsTabsFit(v.segs, avail, true)
		sum, n := float32(0), 0
		for i, d := range v.segs {
			w := float32(hdsSegGlyph)
			if !f.bare[i] {
				w = d.wordW()
				n++
			}
			sum += w + 2*f.pad
		}
		if n != v.words || sum > avail+.1 {
			t.Errorf("a %vpt sidebar shows %d words of %d in %v of %v, want %d", v.w, n, len(v.segs), sum, avail, v.words)
		}
	}
	for _, w := range []int{240, 300} {
		_, tt := hdsTestToggle(t, w, func(a *App) {
			a.settingsTree = map[string]any{"ui": map[string]any{"sidebarSwitcherTrack": true},
				"general": map[string]any{"hiddenFeatures": []any{featInbox}}}
			a.navigate(a.hdsScreenPath())
		})
		for _, s := range []string{"Alma", "Herdr", "Desktop"} {
			if _, word := hdsTestTab(tt, s); word.W == 0 {
				t.Errorf("width %d: %s lost its label; texts %q", w, s, tt.Texts())
			}
		}
		if os.Getenv("ALMA_E2E_SHOTS") != "" {
			tt.SetScale(3)
			botIMShot(t, tt, fmt.Sprintf("switcher-track-words-%d.png", w))
		}
	}
}
