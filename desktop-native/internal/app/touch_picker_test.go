package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func pickerTestApp(t *testing.T) *App {
	t.Helper()
	enableTouchForTest(t)
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	t.Cleanup(cmpPrefsW.wg.Wait)
	a := New()
	t.Cleanup(a.Close)
	a.cmpInit()
	return a
}

// The label is also a text node. Test the hit area, not the glyphs.
func pickerTarget(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	for _, r := range tt.FindAll(label) {
		if r.H >= 48 && r.W >= 48 {
			return r
		}
	}
	t.Fatalf("missing 48pt target %q: %v (labels %q)", label, tt.FindAll(label), tt.Texts())
	return ui.Rect{}
}

func pickerTap(tt *ui.Tester, x, y float32) {
	tt.TouchBegin(x, y)
	tt.Advance(40 * time.Millisecond)
	tt.TouchEnd(x, y)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// An @ mention and a file in the chat's folder can have the same name.
// Both rows need their own hit target, even after a cancelled gesture.
func TestTouchPickerMentionAndFile(t *testing.T) {
	a := pickerTestApp(t)
	var d hdcDraft
	matches := []herdr.SlashCommand{{Name: "review", Source: "command"}, {Name: "review", Source: herdr.SourceFile}}
	var picks []string
	tt := ui.NewTester(func(c *ui.Context) {
		anchor := ui.Box(c.Key("input")).Absolute().Left(20).Top(340).Size(320, 48)
		a.hdcSlashPicker(c, theme.Light(), &d, anchor, matches, true, "@", func(cmd herdr.SlashCommand) {
			picks = append(picks, cmd.Source)
		})
	}, 400, 420)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.SetRendering(false)
	tt.Frame()
	tt.Frame()
	var rows []ui.Rect
	for _, r := range tt.FindAll("@review") {
		if r.H >= touchTarget && r.W >= touchTarget {
			rows = append(rows, r)
		}
	}
	if len(rows) != 2 || rows[0].Y+rows[0].H > rows[1].Y {
		t.Fatalf("expected two separate touch targets, got %+v", rows)
	}
	x, y := cmpCardsCenter(rows[0])
	tt.TouchBegin(x, y)
	tt.TouchCancel()
	tt.Frame()
	for i, row := range rows {
		pickerTap(tt, row.X+row.W-8, row.Y+row.H/2)
		if len(picks) != i+1 || picks[i] != matches[i].Source {
			t.Fatalf("tap on %s picked %v", matches[i].Source, picks)
		}
	}
}

func TestTouchPickerHerdr(t *testing.T) {
	a := pickerTestApp(t)
	var s hdsPicker
	var chosen, effort string
	var compact int
	v := hdsPickerView{
		agent: "pi", model: "p/a", checked: "p/a", effort: "low",
		levels: []string{"low", "medium", "high"},
		opts: herdr.AgentLaunch{Models: []herdr.AgentModelOption{
			{ID: "p/a", Label: "Astra"}, {ID: "p/b", Label: "Terra"}, {ID: "p/c", Label: "Sol"},
		}},
		setModel:  func(id string) { chosen = id },
		setEffort: func(l string) { effort = l },
		actions:   []hdsPickerAction{{key: "compact", label: "Compact", icon: hdciLayers, do: func() { compact++ }}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(270).Children(func() { a.hdsPickers(c, theme.Light(), &s, v) })
	}, 280, 460)
	tt.SetRendering(false)
	tt.Frame()
	m := pickerTarget(t, tt, "Astra")
	e := pickerTarget(t, tt, hdsEffortName("low"))
	if e.X < m.X+m.W+6 || e.X+e.W > 280 {
		t.Fatalf("overlapping or clipped chips: %+v %+v", m, e)
	}
	pickerTap(tt, m.X+3, m.Y+3)
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("tapping a model chip should not bring up the software keyboard")
	}
	row := pickerTarget(t, tt, "Terra")
	if row.W < 230 || row.X < 0 || row.X+row.W > 280 {
		t.Fatalf("model choice not full width in a 280pt window: %+v", row)
	}
	pickerTarget(t, tt, "Compact")
	pickerTap(tt, row.X+row.W-4, row.Y+row.H/2)
	if chosen != "p/b" || compact != 0 || s.mpop.open {
		t.Fatalf("model=%q, compactions=%d, menu=%v", chosen, compact, s.mpop.open)
	}
	pickerTap(tt, e.X+e.W/2, e.Y+e.H/2)
	row = pickerTarget(t, tt, hdsEffortName("high"))
	pickerTap(tt, row.X+4, row.Y+row.H/2)
	if effort != "high" || compact != 0 || s.epop.open {
		t.Fatalf("effort=%q, compactions=%d, menu=%v", effort, compact, s.epop.open)
	}
	// The session may start working between a press and its release.
	pickerTap(tt, m.X+10, m.Y+10)
	row = pickerTarget(t, tt, "Compact")
	tt.TouchBegin(row.X+12, row.Y+12)
	v.busy = true
	tt.Frame()
	tt.TouchEnd(row.X+12, row.Y+12)
	if s.mpop.open || compact != 0 {
		t.Fatal("a fading model menu compacted a busy chat")
	}
}

func TestTouchPickerScrollDoesNotChoose(t *testing.T) {
	a := pickerTestApp(t)
	var s hdsPicker
	var chosen string
	v := hdsPickerView{agent: "pi", model: "m0", checked: "m0", setModel: func(id string) { chosen = id }}
	for i := range 40 {
		v.opts.Models = append(v.opts.Models, herdr.AgentModelOption{ID: fmt.Sprint("m", i), Label: fmt.Sprint("Model ", i)})
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(304).Children(func() { a.hdsPickers(c, theme.Light(), &s, v) })
	}, 320, 380)
	tt.SetRendering(false)
	tt.Frame()
	model := pickerTarget(t, tt, "Model 0")
	pickerTap(tt, model.X+10, model.Y+10)
	before := pickerTarget(t, tt, "Model 3")
	x, y := before.X+90, before.Y+30
	tt.TouchBegin(x, y)
	for range 5 {
		tt.Advance(20 * time.Millisecond)
		y -= 20
		tt.TouchMove(x, y)
	}
	tt.TouchEnd(x, y)
	tt.Frame()
	after := pickerTarget(t, tt, "Model 3")
	if after.Y >= before.Y-30 || chosen != "" || !s.mpop.open {
		t.Fatalf("dragging a model row: before=%v after=%v choice=%q open=%v", before, after, chosen, s.mpop.open)
	}
}

func TestTouchPickerFavoriteIsIndependent(t *testing.T) {
	a := pickerTestApp(t)
	model := api.CmpModel{ID: "a", Name: "Astra", ProviderID: "p", ProviderName: "Provider"}
	a.cmp.models = []api.CmpModel{model}
	a.cmp.modelOpen = true
	tt := ui.NewTester(func(c *ui.Context) {
		b := ui.ButtonBase(c).Size(48, 48).Label("Models")
		a.cmpModelMenu(c, theme.Light(), b, "", "")
	}, 320, 480)
	tt.SetRendering(false)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	pickerTarget(t, tt, "Provider")
	pick := pickerTarget(t, tt, "Astra")
	star := pickerTarget(t, tt, i18n.T("chat.modelPicker.favorite", "Add to favorites"))
	if pick.X+pick.W > star.X || star.X+star.W > 320 {
		t.Fatalf("overlap or offscreen: model=%v star=%v", pick, star)
	}
	pickerTap(tt, star.X+3, star.Y+3)
	if !a.cmpIsFavorite(model.Key()) || !a.cmp.modelOpen {
		t.Fatal("the star must change only the favorite, without picking the model")
	}
}

func TestTouchPickerOpensAtCurrentModel(t *testing.T) {
	a := pickerTestApp(t)
	for i := range 20 {
		a.cmp.models = append(a.cmp.models, cmpTestModels("p", "Provider", fmt.Sprintf("model-%02d", i))...)
		if i < 16 {
			// The current model is first in its section, after all favorites.
			a.favoriteModel = append(a.favoriteModel, a.cmp.models[i].Key())
		}
	}
	a.draftModel = "p:model-16"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() { a.cmpModelChip(c, theme.Light(), "", a.draftModel, true) })
	}, 320, 360)
	tt.SetRendering(false)
	tt.Frame()
	anchor := pickerTarget(t, tt, "Model: model-16")
	pickerTap(tt, anchor.X+8, anchor.Y+8)
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("browsing models must not open the software keyboard")
	}
	current := pickerTarget(t, tt, "model-16")
	if current.Y <= anchor.Y+anchor.H || current.Y+current.H > 360 {
		t.Fatalf("selected model is not fully visible: chip=%v row=%v", anchor, current)
	}
	prev := pickerTarget(t, tt, "model-15")
	pickerTap(tt, prev.X+5, prev.Y+prev.H/2)
	if a.draftModel != "p:model-15" || a.cmp.modelOpen {
		t.Fatalf("picked %q with menu open %v", a.draftModel, a.cmp.modelOpen)
	}
}

func TestTouchPickerSearchKeyboardAndClear(t *testing.T) {
	a := pickerTestApp(t)
	a.cmp.models = cmpTestModels("p", "Provider", "astra", "terra")
	a.cmp.modelOpen = true // the keyboard shortcut, with no pointer activation
	tt := ui.NewTester(func(c *ui.Context) {
		b := ui.ButtonBase(c).Size(48, 48).Label("Models")
		a.cmpModelMenu(c, theme.Light(), b, "", "")
	}, 320, 420)
	tt.SetRendering(false)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Type("terr")
	tt.Frame()
	if a.cmp.modelQ != "terr" || tt.HasText("astra") {
		t.Fatalf("keyboard did not filter models: query=%q labels=%q", a.cmp.modelQ, tt.Texts())
	}
	clear := pickerTarget(t, tt, i18n.T("common.clear", "Clear"))
	pickerTap(tt, clear.X+12, clear.Y+10)
	if a.cmp.modelQ != "" || !a.cmp.modelOpen || !tt.HasText("astra") {
		t.Fatalf("clear did not restore the list: query=%q labels=%q", a.cmp.modelQ, tt.Texts())
	}
	tt.Type("astr")
	if a.cmp.modelQ != "astr" {
		t.Fatal("clearing search lost keyboard focus")
	}
}

func TestTouchPickerNoHoverSubmenus(t *testing.T) {
	a := pickerTestApp(t)
	for i := range 6 {
		id := fmt.Sprint("provider-", i)
		a.cmp.models = append(a.cmp.models, api.CmpModel{ProviderID: id, ProviderName: id, ID: "model"})
	}
	found := 0
	for _, it := range a.cmpModelItems("") {
		if it.group != "" {
			t.Fatalf("a provider requires a second, sideways popup: %s", it.group)
		}
		if it.m != nil {
			found++
		}
	}
	if found != len(a.cmp.models) {
		t.Fatalf("%d of %d models are reachable", found, len(a.cmp.models))
	}
}

func TestTouchPickerOutsideTapOnlyDismisses(t *testing.T) {
	for _, kind := range []string{"chat", "agent"} {
		t.Run(kind, func(t *testing.T) {
			a := pickerTestApp(t)
			a.cmp.models = cmpTestModels("p", "Provider", "Astra", "Terra")
			var s hdsPicker
			v := hdsPickerView{agent: "pi", model: "Astra", checked: "Astra",
				opts: herdr.AgentLaunch{Models: []herdr.AgentModelOption{{ID: "Astra"}, {ID: "Terra"}}}}
			count := 0
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Gap(12).Children(func() {
					if kind == "chat" {
						a.cmpModelChip(c, theme.Light(), "", "p:Astra", true)
					} else {
						a.hdsPickers(c, theme.Light(), &s, v)
					}
					if ui.ButtonBase(c.Key("send")).Size(60, 48).Label("Send").Clicked() {
						count++
					}
				})
			}, 360, 480)
			tt.SetRendering(false)
			tt.Frame()
			pickerTap(tt, 12, 12)
			pickerTarget(t, tt, "Terra")
			send := pickerTarget(t, tt, "Send")
			pickerTap(tt, send.X+24, send.Y+24)
			if count != 0 || s.mpop.open || a.cmp.modelOpen {
				t.Fatalf("outside tap: sent=%d agent=%v chat=%v", count, s.mpop.open, a.cmp.modelOpen)
			}
			pickerTap(tt, send.X+24, send.Y+24)
			if count != 1 {
				t.Fatalf("Send is still blocked after dismissal: sent=%d", count)
			}
		})
	}
}

func TestTouchPickerReasoning(t *testing.T) {
	a := pickerTestApp(t)
	m := api.CmpModel{ProviderType: "acp", Capabilities: api.CmpCaps{
		Reasoning: true, ReasoningLevels: []string{"low", "high"}, AcpFastMode: true, AcpUltrafast: true,
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() { a.cmpReasoning(c, theme.Light(), "", &m, false) })
	}, 330, 720)
	tt.SetRendering(false)
	tt.Frame()
	r := pickerTarget(t, tt, i18n.T("reasoning.button", "Reasoning"))
	pickerTap(tt, r.X+5, r.Y+5)
	r = pickerTarget(t, tt, hdsEffortName("high"))
	pickerTap(tt, r.X+5, r.Y+r.H/2)
	if got := a.cmpEffort("", &m); got != "high" {
		t.Fatalf("reasoning is %q after picking High", got)
	}
	r = pickerTarget(t, tt, i18n.T("reasoning.ultrafast", "Ultrafast"))
	pickerTap(tt, r.X+5, r.Y+r.H/2)
	if !a.cmpUltra("", &m) {
		t.Fatal("touching the speed row didn't select Ultrafast")
	}
}

func TestTouchPickerAssistantEffort(t *testing.T) {
	a := pickerTestApp(t)
	ed := &qwPaEditor{effort: "persistent"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() { a.szPaEffort(c, theme.Dark(), ed) })
	}, 320, 370)
	tt.SetRendering(false)
	tt.Frame()
	anchor := pickerTarget(t, tt, i18n.T("reasoning.button", "Reasoning"))
	pickerTap(tt, anchor.X+12, anchor.Y+12)
	current := pickerTarget(t, tt, hdsEffortName("persistent"))
	if current.Y < anchor.Y+anchor.H || current.Y+current.H > 370 {
		t.Fatalf("assistant's current effort not visible: %v", current)
	}
	r := pickerTarget(t, tt, hdsEffortName("ultra"))
	pickerTap(tt, r.X+5, r.Y+r.H/2)
	if ed.effort != "ultra" {
		t.Fatalf("assistant effort: %q", ed.effort)
	}
}

func TestTouchPickerImageAspect(t *testing.T) {
	a := pickerTestApp(t)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() { a.cmpImageAspect(c, theme.Light(), "draft", nil, false) })
	}, 290, 440)
	tt.SetRendering(false)
	tt.Frame()
	r := pickerTarget(t, tt, i18n.T("chat.imageAspect.title", "Aspect ratio"))
	pickerTap(tt, r.X+12, r.Y+12)
	r = pickerTarget(t, tt, "16:9")
	pickerTap(tt, r.X+r.W-12, r.Y+r.H/2)
	if got := a.cmpAspect(); got != "16:9" {
		t.Fatalf("image aspect after tapping trailing space: %s", got)
	}
}
