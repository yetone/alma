package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Where an Autopilot run stops by itself is set in its policy (X:
// @Guyuan100z): the rows are folded away, an empty field sends nothing (the
// server's own limit holds) and 0 for the cost is no limit at all.
func TestBdAutopilotLimits(t *testing.T) {
	for _, x := range []struct {
		typed string
		want  float64
	}{{"", 0}, {"5", 5}, {" $7.50 ", 7.5}, {"0", -1}, {"-3", 0}, {"lots", 0}, {"NaN", 0}, {"Inf", 0}} {
		f := bdForm{autopilotOn: true, maxCostUSD: x.typed}
		if got := bdFormAutopilotPolicy(&f).MaxCostUSD; got != x.want {
			t.Errorf("%q sends a limit of %v, want %v", x.typed, got, x.want)
		}
	}
	for limit, want := range map[float64]string{0: "", 7.5: "7.5", -1: "0"} {
		var f bdForm
		bdFillVerifyForm(&f, nil, &bdAutopilotPolicy{Enabled: true, MaxCostUSD: limit}, "", "")
		if f.maxCostUSD != want {
			t.Errorf("a limit of %v opens as %q, want %q", limit, f.maxCostUSD, want)
		}
	}

	for _, lang := range []string{"en", "zh"} {
		t.Run(lang, func(t *testing.T) {
			fxWithLang(t, lang)
			a := New()
			t.Cleanup(a.Close)
			a.post = func(func()) {} // no models to ask for here
			word := func(en, zh string) string { return map[string]string{"en": en, "zh": zh}[lang] }
			var f bdForm
			p := theme.For(lang == "zh")
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).FillWidth().FillHeight().Padding(24).Gap(16).Background(p.Background).Children(func() {
					a.bdVerifyAutopilotGroups(c, p, a.bdSt(), &f, "bd-board", "", "b1")
				})
			}, 700, 900)
			frames := func() {
				for range 40 {
					tt.Frame()
					tt.Advance(16 * time.Millisecond)
				}
			}
			frames()
			fold, cost := word("Limits", "上限"), word("Cost (USD)", "花费（美元）")
			if tt.HasText(fold) {
				t.Fatal("limits for a run that is off")
			}
			f.autopilotOn = true
			tt.Invalidate()
			frames()
			if tt.HasText(cost) {
				t.Fatal("the limits are open before anybody asks for them")
			}
			if err := tt.Click(fold); err != nil {
				t.Fatal(err)
			}
			frames()
			r, ok := tt.Find(cost)
			if !ok {
				t.Fatalf("no %q in %q", cost, tt.Texts())
			}
			bdShot(t, tt, "board-limits-empty-"+lang)
			for x := float32(690); x > r.X+r.W && f.maxCostUSD == ""; x -= 12 {
				tt.ClickAt(x, r.Y+r.H/2)
				tt.Frame()
				tt.Type("0")
				tt.Frame()
			}
			if f.maxCostUSD != "0" || f.maxAttempts != "" || f.maxWallMin != "" {
				t.Fatalf("typed into the cost field: cost %q, attempts %q, minutes %q", f.maxCostUSD, f.maxAttempts, f.maxWallMin)
			}
			frames()
			bdShot(t, tt, "board-limits-off-"+lang)
			sAdvOpen["bd-board-limits"] = false
		})
	}
}

// A run whose landed work no longer verifies looks like one that needs the
// user, not like a finished one (X: @ssunhoseun36923).
func TestBdRunLookAfterLanding(t *testing.T) {
	for _, c := range [][3]string{{"completed", "failed", "needs_you"}, {"completed", "passed", "completed"}, {"completed", "running", "completed"}, {"running", "", "running"}} {
		if got := bdRunLook(c[0], c[1]); got != c[2] {
			t.Errorf("%s with the check %q looks %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
