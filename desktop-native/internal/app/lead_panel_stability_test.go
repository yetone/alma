package app

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/i18n"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Regression test for Lead sidebar icon & status dot flicker (Discord: chumyin):
// with several threads in flight, pi / Claude Code glyphs and status dots must
// remain stably rendered across sustained breathing ticks and repeated live
// refreshes, while still reflecting state transitions cleanly.
func TestLeadPanelIconsAndDotsStableAcrossRefreshes(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	// Pin chronological order here so fixed screen-rect pixel probes below stay
	// aligned with each card across live state transitions.
	a.leadHub().setThreadSort(leadSortOldest)
	now := time.Now().UnixMilli()
	reply := "Working through tests"
	kids := []api.LeadChild{
		{Ref: "herdr:p1", N: 1, Agent: "pi", Kind: "herdr", Title: "Lead Thread Alpha", State: "working", LastReply: &reply, UpdatedAt: now},
		{Ref: "herdr:p2", N: 2, Agent: "claude", Kind: "herdr", Title: "Lead Thread Beta", State: "working", LastReply: &reply, UpdatedAt: now},
		{Ref: "herdr:p3", N: 3, Agent: "pi", Kind: "herdr", Title: "Lead Thread Gamma", State: "starting", UpdatedAt: now},
		{Ref: "herdr:p4", N: 4, Agent: "claude", Kind: "herdr", Title: "Lead Thread Delta", State: "working", UpdatedAt: now},
		{Ref: "herdr:p5", N: 5, Agent: "pi", Kind: "herdr", Title: "Lead Thread Epsilon", State: "needs_you", UpdatedAt: now},
		{Ref: "herdr:p6", N: 6, Agent: "claude", Kind: "herdr", Title: "Lead Thread Zeta", State: "done", UpdatedAt: now},
		{Ref: "herdr:p7", N: 7, Agent: "alma", Kind: "alma", Title: "Lead Thread Eta", State: "error", UpdatedAt: now},
		{Ref: "herdr:p8", N: 8, Agent: "pi", Kind: "herdr", Title: "Lead Thread Theta", State: "working", UpdatedAt: now},
	}

	r := &leadRef{
		ref: "alma:lead-1",
		links: &api.LeadLinks{
			Ref:      "alma:lead-1",
			Lead:     &api.LeadInfo{Ref: "alma:lead-1", Title: "Main Lead", Goal: "Verify stability", Active: true},
			Children: kids,
		},
	}
	p := canvasPalette(theme.Dark())

	const W, H = 960, 720
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(p.Background).Children(func() {
			ui.Row(c).Fill().Children(func() {
				ui.Column(c).Grow(1).FillHeight().Justify(ui.End).Padding(12).Children(func() {
					a.leadStripBody(c, p, r)
				})
				ui.Column(c).Width(leadPanelW).FillHeight().Shrink(0).Children(func() {
					a.leadPanelBody(c, p, r)
				})
			})
		})
	}, W, H)
	tt.SetScale(2)
	tt.SetRefreshRate(120)
	tt.SetDark(true)
	tt.SetFocused(true)
	tt.Frame()

	type probe struct {
		title string
		icon  image.Rectangle
		dot   image.Rectangle
	}
	var probes []probe
	for _, k := range kids {
		matches := tt.FindAll(k.Title)
		if len(matches) == 0 {
			t.Fatalf("missing card %q", k.Title)
		}
		// FindAll returns both the ButtonBase (labeled with the title, full
		// card width) and the inner Text node (sitting right of the 14px agent
		// icon + 6.5px gap). Pick the narrowest match as the Text box and the
		// widest as the card box.
		cardBox, textBox := matches[0], matches[0]
		for _, m := range matches[1:] {
			if m.W > cardBox.W {
				cardBox = m
			}
			if m.W < textBox.W {
				textBox = m
			}
		}
		// The lead's number (#2) sits between the icon and the title; the
		// icon is left of whichever comes first.
		first := textBox
		if nb, ok := tt.Find(leadNumber(k.N)); ok && nb.X < first.X {
			first = nb
		}
		probes = append(probes, probe{
			title: k.Title,
			icon:  image.Rect(int((first.X-21)*2), int((textBox.Y-1)*2), int((first.X-4)*2), int((textBox.Y+textBox.H+1)*2)),
			dot:   image.Rect(int((cardBox.X+cardBox.W-26)*2), int((textBox.Y-2)*2), int((cardBox.X+cardBox.W-6)*2), int((textBox.Y+textBox.H+2)*2)),
		})
	}

	base := tt.Image()
	bg := base.RGBAAt((W-6)*2, 100*2)
	inkCount := func(img *image.RGBA, rc image.Rectangle) int {
		n := 0
		for y := rc.Min.Y; y < rc.Max.Y; y++ {
			for x := rc.Min.X; x < rc.Max.X; x++ {
				px := img.RGBAAt(x, y)
				dr := int(px.R) - int(bg.R)
				dg := int(px.G) - int(bg.G)
				db := int(px.B) - int(bg.B)
				if dr*dr+dg*dg+db*db > 36 {
					n++
				}
			}
		}
		return n
	}
	regionDiff := func(a, b *image.RGBA, rc image.Rectangle) int {
		diff := 0
		for y := rc.Min.Y; y < rc.Max.Y; y++ {
			for x := rc.Min.X; x < rc.Max.X; x++ {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					diff++
				}
			}
		}
		return diff
	}

	// Verify baseline icons and dots are all visibly painted.
	for _, pr := range probes {
		if ic := inkCount(base, pr.icon); ic < 35 {
			t.Fatalf("baseline %s icon ink=%d, want >= 35", pr.title, ic)
		}
		if dt := inkCount(base, pr.dot); dt < 25 {
			t.Fatalf("baseline %s dot ink=%d, want >= 25", pr.title, dt)
		}
	}

	// Drive 120 breathing frames (~4 seconds) plus periodic poll refreshes.
	for f := 0; f < 120; f++ {
		if f%30 == 15 {
			// Simulate a poll refresh replacing r.links with updated replies.
			nextKids := append([]api.LeadChild(nil), r.links.Children...)
			msg := fmt.Sprintf("Progress tick %d", f)
			nextKids[0].LastReply = &msg
			nextKids[1].LastReply = &msg
			next := *r.links
			next.Children = nextKids
			r.links = &next
			tt.Frame()
		}
		tt.Advance(33 * time.Millisecond)
		img := tt.Image()
		for _, pr := range probes {
			if ic := inkCount(img, pr.icon); ic < 35 {
				t.Fatalf("frame %d %s icon vanished (ink=%d)", f, pr.title, ic)
			}
			if d := regionDiff(base, img, pr.icon); d != 0 {
				t.Fatalf("frame %d %s icon pixels drifted (%d pixels changed)", f, pr.title, d)
			}
			if dt := inkCount(img, pr.dot); dt < 25 {
				t.Fatalf("frame %d %s dot vanished (ink=%d)", f, pr.title, dt)
			}
		}
	}

	// Verify live state transitions update dots cleanly (working -> needs_you -> done -> error).
	beforeDot := tt.Image()
	nextKids := append([]api.LeadChild(nil), r.links.Children...)
	nextKids[0].State = "needs_you"
	nextKids[1].State = "done"
	nextKids[2].State = "error"
	next := *r.links
	next.Children = nextKids
	r.links = &next
	tt.Frame()
	afterDot := tt.Image()

	for i := 0; i < 3; i++ {
		if d := regionDiff(beforeDot, afterDot, probes[i].dot); d == 0 {
			t.Errorf("card %d (%s) dot did not visually update after state transition to %q", i, probes[i].title, nextKids[i].State)
		}
		if dt := inkCount(afterDot, probes[i].dot); dt < 25 {
			t.Errorf("card %d (%s) dot blank after state transition to %q (ink=%d)", i, probes[i].title, nextKids[i].State, dt)
		}
	}
	for _, pr := range probes {
		if d := regionDiff(base, afterDot, pr.icon); d != 0 {
			t.Errorf("%s icon changed during state transition (%d pixels)", pr.title, d)
		}
	}
}

// Under ReduceMotion, breathing Lead dots draw their solid dot cleanly and
// do not keep requesting animation frames.
func TestLeadDotReduceMotionStopsBreathing(t *testing.T) {
	p := canvasPalette(theme.Dark())
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Background(p.Background).Padding(16).Gap(8).Children(func() {
			leadDotView(c.Key("d1"), p, "working", 6, 0)
			leadDotView(c.Key("d2"), p, "starting", 6, 0.17)
			hdcSwarmDot(c.Key("s1"), p, "working", 6, 0.34)
		})
	}, 160, 60)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("breathing dots kept requesting frames under ReduceMotion")
	}
}

// Regression test for Lead sidebar visual distinguishability between running
// ("working") and finished ("done") threads (Discord: zkydoit): running cards
// carry a subtle left hairline rail and a framed status badge with distinct
// desaturated slate-blue ink, while finished cards recede with no rail and a
// desaturated sage checkmark, without changing card height across transitions.
func TestLeadPanelRunningVsDoneVisualDistinction(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	prevLang := i18n.Language()
	i18n.SetLanguage("zh")
	defer i18n.SetLanguage(prevLang)

	now := time.Now().UnixMilli()
	r1 := "正在独立审查 index.html 与动效性能"
	r2 := "已定位根因并彻底修复树顶星星的方形光晕问题"
	r3 := "已完成 index.html 的节日氛围全面升级"
	r4 := "设计方案已写入 /tmp/xmas-design/design-agy.md"
	kids := []api.LeadChild{
		{Ref: "alma:t1", N: 1, Agent: "alma", Kind: "alma", Title: "代码审查官", State: "working", LastReply: &r1, UpdatedAt: now},
		{Ref: "herdr:p2", N: 2, Agent: "agy", Kind: "herdr", Title: "3d.html 点云场景节日增强", State: "working", LastReply: &r2, UpdatedAt: now - 60_000},
		{Ref: "alma:t3", N: 3, Agent: "alma", Kind: "alma", Title: "代码专家", State: "needs_you", LastReply: &r3, UpdatedAt: now},
		{Ref: "herdr:p4", N: 4, Agent: "agy", Kind: "herdr", Title: "圣诞树节日氛围设计方案", State: "done", LastReply: &r4, UpdatedAt: now - 24*60_000},
	}

	for _, tc := range []struct {
		name string
		pal  *theme.Palette
		dark bool
	}{
		{"light", canvasPalette(theme.Light()), false},
		{"dark", canvasPalette(theme.Dark()), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New()
			defer a.Close()
			a.leadHub().setThreadSort(leadSortOldest)
			ref := &leadRef{
				ref: "alma:lead-1",
				links: &api.LeadLinks{
					Ref:      "alma:lead-1",
					Lead:     &api.LeadInfo{Ref: "alma:lead-1", Title: "圣诞树页面升级", Goal: "圣诞树页面节日氛围升级：#1 agy 出设计方案；#2 @coder 落地实现；最后独立审查", Active: true},
					Children: kids,
				},
			}
			const W, H = 360, 560
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Box(c).Fill().Background(tc.pal.Background).Children(func() {
					ui.Column(c).Width(leadPanelW).FillHeight().Shrink(0).Children(func() {
						a.leadPanelBody(c, tc.pal, ref)
					})
				})
			}, W, H)
			tt.SetScale(2)
			tt.SetDark(tc.dark)
			tt.SetFocused(true)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			img := tt.Image()

			if dir := os.Getenv("ALMA_LEAD_SHOT_DIR"); dir != "" {
				if f, err := os.Create(filepath.Join(dir, "lead-panel-"+tc.name+".png")); err == nil {
					_ = png.Encode(f, img)
					_ = f.Close()
				}
			}

			// Verify working card has left rail ink while done card has none.
			findCard := func(title string) ui.Rect {
				ms := tt.FindAll(title)
				if len(ms) == 0 {
					t.Fatalf("missing card %q", title)
				}
				best := ms[0]
				for _, m := range ms[1:] {
					if m.W > best.W {
						best = m
					}
				}
				return best
			}
			workCard := findCard("代码审查官")
			doneCard := findCard("圣诞树节日氛围设计方案")
			bg := img.RGBAAt((W-4)*2, 100*2)
			railInk := func(card ui.Rect) int {
				n := 0
				x0, x1 := int((card.X+1)*2), int((card.X+5)*2)
				y0, y1 := int((card.Y+12)*2), int((card.Y+card.H-12)*2)
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						px := img.RGBAAt(x, y)
						dr, dg, db := int(px.R)-int(bg.R), int(px.G)-int(bg.G), int(px.B)-int(bg.B)
						if dr*dr+dg*dg+db*db > 36 {
							n++
						}
					}
				}
				return n
			}
			if wInk := railInk(workCard); wInk < 40 {
				t.Fatalf("%s working card missing left rail ink (got %d)", tc.name, wInk)
			}
			if dInk := railInk(doneCard); dInk != 0 {
				t.Fatalf("%s done card should have no left rail ink (got %d)", tc.name, dInk)
			}

			// Verify ReduceMotion stops animation even with working state badges present.
			if tt.FramePending() {
				t.Fatalf("%s: working cards kept requesting frames under ReduceMotion", tc.name)
			}
		})
	}
}
