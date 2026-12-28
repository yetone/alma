package app

import (
	"encoding/json"
	"image"
	"math"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestGlassParse(t *testing.T) {
	if got := parseWindowAppearance(nil); got != glassDefaults {
		t.Fatalf("nil tree = %+v, want defaults %+v", got, glassDefaults)
	}
	if got := parseWindowAppearance(map[string]any{"ui": "nope"}); got != glassDefaults {
		t.Fatalf("wrong ui type = %+v, want defaults", got)
	}
	// Wrong types, NaN and infinities fall back to the defaults.
	bad := parseWindowAppearance(map[string]any{"ui": map[string]any{
		"windowMaterial": 42,
		"windowOpacity":  "half",
		"paneOpacity":    math.NaN(),
		"windowBlur":     math.Inf(1),
		"glassFrost":     []any{1},
	}})
	if bad != glassDefaults {
		t.Fatalf("bad types = %+v, want defaults %+v", bad, glassDefaults)
	}
	// Out-of-range values clamp.
	lo := parseWindowAppearance(map[string]any{"ui": map[string]any{
		"windowOpacity": -50, "paneOpacity": -1, "windowBlur": -9, "glassFrost": -3,
	}})
	if lo.Material != WindowMaterialSolid || lo.Opacity != 0 || lo.PaneOpacity != 0 || lo.Blur != 0 || lo.Frost != 0 {
		t.Fatalf("low clamp = %+v", lo)
	}
	hi := parseWindowAppearance(map[string]any{"ui": map[string]any{
		"windowMaterial": "glass", "windowOpacity": 250, "paneOpacity": 101, "windowBlur": 999, "glassFrost": 250,
	}})
	if hi.Material != WindowMaterialGlass || hi.Opacity != 1 || hi.PaneOpacity != 1 || hi.Blur != 100 || hi.Frost != 1 {
		t.Fatalf("high clamp = %+v", hi)
	}
	// Valid values, with blur rounded to a whole point.
	ok := parseWindowAppearance(map[string]any{"ui": map[string]any{
		"windowMaterial": "clear", "windowOpacity": float64(50), "paneOpacity": float64(60),
		"windowBlur": 47.6, "glassFrost": float64(25),
	}})
	if ok.Material != WindowMaterialClear || ok.Opacity != 0.5 || ok.PaneOpacity != 0.6 || ok.Blur != 48 || ok.Frost != 0.25 {
		t.Fatalf("valid = %+v", ok)
	}
	// Unknown material names stay solid.
	if got := parseWindowAppearance(map[string]any{"ui": map[string]any{"windowMaterial": "liquid"}}); got.Material != WindowMaterialSolid {
		t.Fatalf("unknown material = %q, want solid", got.Material)
	}
}

func TestGlassAlphas(t *testing.T) {
	// Panes replace the window tint (the pane model), so there are only
	// two surface alphas: the sidebar follows window opacity, the main pane
	// follows pane opacity.
	solid := WindowAppearance{Material: WindowMaterialSolid, Opacity: 0.4, PaneOpacity: 0.6}
	for _, dark := range []bool{false, true} {
		if s, p := glassSurfaceAlphas(solid, dark); s != 1 || p != 1 {
			t.Errorf("solid dark=%v alphas = %v %v, want 1 1", dark, s, p)
		}
	}
	// Dark uses the opacities as set.
	cfg := WindowAppearance{Material: WindowMaterialGlass, Opacity: 0.4, PaneOpacity: 0.6}
	if s, p := glassSurfaceAlphas(cfg, true); !nearFloat(s, 0.4) || !nearFloat(p, 0.6) {
		t.Errorf("dark alphas = %v %v, want 0.4 0.6", s, p)
	}
	// Light lifts each halfway toward opaque (perceptual lift).
	if s, p := glassSurfaceAlphas(cfg, false); !nearFloat(s, 0.7) || !nearFloat(p, 0.8) {
		t.Errorf("light alphas = %v %v, want 0.7 0.8", s, p)
	}
	// Clear follows the same math as glass.
	cfg.Material = WindowMaterialClear
	if s, p := glassSurfaceAlphas(cfg, true); !nearFloat(s, 0.4) || !nearFloat(p, 0.6) {
		t.Errorf("clear dark alphas = %v %v, want 0.4 0.6", s, p)
	}
	// Out-of-range opacities clamp to 0..1 before the lift.
	wild := WindowAppearance{Material: WindowMaterialClear, Opacity: 3, PaneOpacity: -1}
	if s, p := glassSurfaceAlphas(wild, true); !nearFloat(s, 1) || !nearFloat(p, 0) {
		t.Errorf("wild dark alphas = %v %v, want 1 0", s, p)
	}
	if s, p := glassSurfaceAlphas(wild, false); !nearFloat(s, 1) || !nearFloat(p, 0.5) {
		t.Errorf("wild light alphas = %v %v, want 1 0.5", s, p)
	}
}

func nearFloat(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-5 }

func TestGlassSettingsDefaults(t *testing.T) {
	want := map[string]any{
		glassKeyMaterial:    "solid",
		glassKeyOpacity:     float64(glassDefaultOpacity),
		glassKeyPaneOpacity: float64(glassDefaultPaneOpacity),
		glassKeyBlur:        float64(glassDefaultBlur),
		glassKeyFrost:       float64(glassDefaultFrost),
	}
	for k, v := range want {
		got, ok := settingsDefaults[k]
		if !ok || !reflect.DeepEqual(got, v) {
			t.Errorf("settingsDefaults[%q] = %v (%v), want %v", k, got, ok, v)
		}
	}
	if glassDefaults.Material != WindowMaterialSolid || glassDefaults.Opacity != 0.72 || glassDefaults.PaneOpacity != 0.80 || glassDefaults.Blur != 48 || glassDefaults.Frost != 0.5 {
		t.Errorf("glassDefaults = %+v", glassDefaults)
	}
}

func TestGlassFallbacks(t *testing.T) {
	a := New()
	if got := a.effectiveWindowMaterial(WindowMaterialGlass); got != WindowMaterialGlass {
		t.Fatalf("default effective = %q, want glass", got)
	}
	// Reduce Transparency keeps opaque surfaces.
	a.glassReduceTransparency = true
	if got := a.effectiveWindowMaterial(WindowMaterialGlass); got != WindowMaterialSolid {
		t.Errorf("reduce transparency = %q, want solid", got)
	}
	if got := a.effectiveWindowMaterial(WindowMaterialClear); got != WindowMaterialSolid {
		t.Errorf("reduce transparency clear = %q, want solid", got)
	}
	a.glassReduceTransparency = false
	// Retro themes keep opaque surfaces.
	old := w3Cur
	w3Cur.sk = &w3Skin{}
	defer func() { w3Cur = old }()
	if got := a.effectiveWindowMaterial(WindowMaterialGlass); got != WindowMaterialSolid {
		t.Errorf("retro = %q, want solid", got)
	}
}

func TestGlassPalette(t *testing.T) {
	a := New()
	raw := paletteDark
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "solid"}}
	if got := a.glassPalette(raw); got != raw {
		t.Fatal("solid material must keep the palette as is")
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "clear", "paneOpacity": float64(60), "windowOpacity": float64(50), "glassFrost": float64(25)}}
	cfg := a.windowAppearance()
	sidebarA, paneA := glassSurfaceAlphas(cfg, true)
	q := a.glassPalette(raw)
	if q == raw {
		t.Fatal("glass material must return a palette copy")
	}
	if !q.Glass || !nearFloat(q.Frost, 0.25) {
		t.Errorf("glass flags = %v, %v; want true, 0.25", q.Glass, q.Frost)
	}
	if got := glassFrostSigma(q, 8); !nearFloat(got, 6) {
		t.Errorf("glassFrostSigma(8) = %v, want 6", got)
	}
	if got := glassFrostSigma(raw, 8); got != 8 {
		t.Errorf("solid glassFrostSigma(8) = %v, want 8", got)
	}
	if math.Abs(float64(float32(q.Background.A)/255-paneA)) > 1.0/255 {
		t.Errorf("pane alpha = %d, want ~%v", q.Background.A, paneA)
	}
	if math.Abs(float64(float32(q.Sidebar.A)/255-sidebarA)) > 1.0/255 {
		t.Errorf("sidebar alpha = %d, want ~%v", q.Sidebar.A, sidebarA)
	}
	// Cards, code blocks, popovers and bubbles stay opaque so they do not
	// compound over the pane alpha.
	if q.Card != raw.Card || q.CodeBlockBg != raw.CodeBlockBg || q.Popover != raw.Popover || q.ChatUserBg != raw.ChatUserBg {
		t.Error("inner surfaces must stay opaque")
	}
	// Text, icons and code ink stay opaque.
	if q.Foreground != raw.Foreground || q.CardForeground != raw.CardForeground || q.MutedForeground != raw.MutedForeground {
		t.Error("text colors must stay untouched")
	}
	if q.Foreground.A != 255 {
		t.Errorf("foreground alpha = %d, want 255", q.Foreground.A)
	}
	// The original palette is not mutated.
	if raw.Background != paletteDark.Background {
		t.Error("original palette mutated")
	}
}

func TestGlassWindowIsolation(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "glass", "glassFrost": float64(0)}}
	lightFrost := a.glassPalette(paletteDark)
	a.settingsTree["ui"].(map[string]any)["glassFrost"] = float64(100)
	heavyFrost := a.glassPalette(paletteDark)
	if glassFrostSigma(lightFrost, 8) != 4 || glassFrostSigma(heavyFrost, 8) != 12 || glassFrostSigma(paletteDark, 8) != 8 {
		t.Fatal("one window's frost changed another window's palette")
	}

	var fills [2]ui.Color
	first := ui.NewTester(func(c *ui.Context) {
		fills[0] = vbMicaFill(c, paletteDark, paletteDark.Sidebar, .35)
		ui.Box(c).Fill().Background(fills[0])
	}, 40, 40)
	second := ui.NewTester(func(c *ui.Context) {
		fills[1] = vbMicaFill(c, heavyFrost, heavyFrost.Sidebar, .35)
		ui.Box(c).Fill().Background(fills[1])
	}, 40, 40)
	first.SetVibrancy(true)
	first.Frame()
	second.SetVibrancy(false)
	second.Frame()
	first.Frame()
	if fills[0] != paletteDark.Sidebar.Alpha(.35) || fills[1] != heavyFrost.Sidebar {
		t.Fatalf("window materials leaked across frames: %v", fills)
	}
}

func TestGlassSync(t *testing.T) {
	oldSet := glassSetWindow
	defer func() { glassSetWindow = oldSet }()
	type call struct {
		vib  mygo.Vibrancy
		blur int
	}
	calls := map[*mygo.Window]call{}
	glassSetWindow = func(w *mygo.Window, vib mygo.Vibrancy, blur int) { calls[w] = call{vib, blur} }

	a := New()
	mainW, swW, kidW := &mygo.Window{}, &mygo.Window{}, &mygo.Window{}
	a.win = mainW
	a.sw.win = swW
	kid := New()
	kid.win = kidW
	a.nw.kids = map[*App]bool{kid: true}
	old := w3Cur
	w3Cur = w3State{}
	defer func() { w3Cur = old }()

	a.settingsTree = map[string]any{"ui": map[string]any{
		"windowMaterial": "glass", "windowBlur": float64(60),
	}}
	a.syncWindowAppearance()
	cfg := a.windowAppearance()
	wantBlur := windowMaterialBlur(cfg, WindowMaterialGlass)
	wantVib := windowMaterialVibrancy(WindowMaterialGlass, VbMainVibrancy())
	if got := calls[mainW]; got != (call{wantVib, wantBlur}) {
		t.Errorf("main window = %+v, want %+v", got, call{wantVib, wantBlur})
	}
	if got := calls[swW]; got != (call{windowMaterialVibrancy(WindowMaterialGlass, mygo.VibrancyNone), wantBlur}) {
		t.Errorf("settings window = %+v", got)
	}
	if got := calls[kidW]; got != (call{wantVib, wantBlur}) {
		t.Errorf("child window = %+v", got)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if wantVib != mygo.VibrancyGlass {
			t.Errorf("glass vibrancy = %q, want glass", wantVib)
		}
	}
	if runtime.GOOS == "darwin" && wantBlur != 60 {
		t.Errorf("darwin blur = %d, want 60", wantBlur)
	}
	if runtime.GOOS == "linux" && wantBlur != 0 {
		t.Errorf("linux blur = %d, want 0", wantBlur)
	}

	// Unchanged appearance is a no-op.
	clear(calls)
	a.syncWindowAppearance()
	if len(calls) != 0 {
		t.Fatalf("unchanged appearance reapplied: %v", calls)
	}

	// Clear material: no vibrancy, only the background blur.
	a.settingsTree = map[string]any{"ui": map[string]any{
		"windowMaterial": "clear", "windowBlur": float64(30),
	}}
	a.syncWindowAppearance()
	cfg = a.windowAppearance()
	wantBlur = windowMaterialBlur(cfg, WindowMaterialClear)
	if got := calls[mainW]; got != (call{windowMaterialVibrancy(WindowMaterialClear, VbMainVibrancy()), wantBlur}) {
		t.Errorf("clear main window = %+v", got)
	}
	if got := calls[swW]; got != (call{windowMaterialVibrancy(WindowMaterialClear, mygo.VibrancyNone), wantBlur}) {
		t.Errorf("clear settings window = %+v", got)
	}

	// Solid returns to the platform's base and no blur.
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "solid"}}
	a.syncWindowAppearance()
	if got := calls[mainW]; got != (call{VbMainVibrancy(), 0}) {
		t.Errorf("solid main window = %+v, want base %q and 0 blur", got, VbMainVibrancy())
	}
	if got := calls[swW]; got != (call{mygo.VibrancyNone, 0}) {
		t.Errorf("solid settings window = %+v", got)
	}

	// Reduce Transparency falls back to solid.
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "glass"}}
	a.glassReduceTransparency = true
	a.syncWindowAppearance()
	if got := calls[mainW]; got != (call{VbMainVibrancy(), 0}) {
		t.Errorf("reduce transparency main window = %+v, want solid", got)
	}
}

func TestGlassRender(t *testing.T) {
	build := func(material string, opacity, paneOpacity float64, vib bool, dark bool) *ui.Tester {
		a, _ := liveApp()
		a.settingsTree = map[string]any{"ui": map[string]any{
			"windowMaterial": material, "windowOpacity": opacity, "paneOpacity": paneOpacity,
			"windowBlur": float64(48), "glassFrost": float64(50),
		}}
		a.handleEvent(ev("message_added", mustMsg("u1", "user", "hello glass", 0)))
		a.handleEvent(ev("message_added", mustMsg("a1", "assistant", "answer", 1)))
		tt := ui.NewTester(a.View, 1200, 800)
		tt.SetDark(dark)
		tt.SetVibrancy(vib)
		// Let entry animations settle so text is drawn at full opacity.
		for range 4 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
		return tt
	}

	// Solid: the root and panes keep opaque fills.
	solid := build("solid", 50, 60, false, false)
	img := solid.Image()
	if img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
		t.Fatal("solid frame empty")
	}
	for y := 0; y < img.Bounds().Dy(); y += 7 {
		for x := 0; x < img.Bounds().Dx(); x += 7 {
			if a := img.Pix[img.PixOffset(x, y)+3]; a != 255 {
				t.Fatalf("solid pixel (%d,%d) alpha = %d, want opaque", x, y, a)
			}
		}
	}

	// Clear with vibrancy: the root is transparent and the pane/sidebar
	// show translucent, while text stays opaque.
	glass := build("clear", 50, 60, true, true)
	if !glass.HasText("hello glass") {
		t.Fatalf("user text not rendered: %v", glass.Texts())
	}
	if n := glass.SceneBackdropEffects(); n != 0 {
		t.Errorf("glass view emitted %d backdrop effects, want none over the message list", n)
	}
	gimg := glass.Image()
	translucent := 0
	for y := 0; y < gimg.Bounds().Dy(); y += 7 {
		for x := 0; x < gimg.Bounds().Dx(); x += 7 {
			a := gimg.Pix[gimg.PixOffset(x, y)+3]
			if a > 0 && a < 250 {
				translucent++
			}
		}
	}
	if translucent == 0 {
		t.Fatal("glass frame has no translucent pixels: root stayed opaque")
	}
	// The user text's glyphs keep full contrast.
	r, ok := glass.Find("hello glass")
	if !ok {
		t.Fatal("text rect not found")
	}
	maxA := uint8(0)
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if x < 0 || y < 0 || x >= gimg.Bounds().Dx() || y >= gimg.Bounds().Dy() {
				continue
			}
			if a := gimg.Pix[gimg.PixOffset(x, y)+3]; a > maxA {
				maxA = a
			}
		}
	}
	if maxA != 255 {
		t.Errorf("text max alpha = %d, want opaque 255", maxA)
	}

	// Glass material (the Liquid Glass path) is translucent too.
	liquid := build("glass", 50, 60, true, false)
	if !liquid.HasText("hello glass") {
		t.Fatalf("glass material text not rendered: %v", liquid.Texts())
	}
	limg := liquid.Image()
	ltrans := 0
	for y := 0; y < limg.Bounds().Dy(); y += 7 {
		for x := 0; x < limg.Bounds().Dx(); x += 7 {
			if a := limg.Pix[limg.PixOffset(x, y)+3]; a > 0 && a < 250 {
				ltrans++
			}
		}
	}
	if ltrans == 0 {
		t.Fatal("liquid glass frame has no translucent pixels: root stayed opaque")
	}

	// Default dark (opacity 72, pane opacity 80): panes replace the window
	// tint, so the main pane lands near 0.80 alpha, not the compounded
	// ~0.95. The sidebar carries the window opacity (~0.72).
	defDark := build("clear", glassDefaultOpacity, glassDefaultPaneOpacity, true, true)
	dimg := defDark.Image()
	paneA := modeAlpha(dimg, 1000, 150, 1180, 600)
	sideA := modeAlpha(dimg, 5, 450, 200, 750)
	if paneA < 195 || paneA > 210 { // 0.80 = 204
		t.Errorf("default dark main pane alpha = %d, want ~204 (0.80), not compounded", paneA)
	}
	if sideA < 175 || sideA > 192 { // 0.72 = 184
		t.Errorf("default dark sidebar alpha = %d, want ~184 (0.72)", sideA)
	}

	// Default light lifts each halfway toward opaque: pane 0.90 (230),
	// sidebar 0.86 (219), not ~252.
	defLight := build("clear", glassDefaultOpacity, glassDefaultPaneOpacity, true, false)
	limg2 := defLight.Image()
	paneL := modeAlpha(limg2, 1000, 150, 1180, 600)
	sideL := modeAlpha(limg2, 5, 450, 200, 750)
	if paneL < 220 || paneL > 238 {
		t.Errorf("default light main pane alpha = %d, want ~230 (0.90)", paneL)
	}
	if sideL < 210 || sideL > 228 {
		t.Errorf("default light sidebar alpha = %d, want ~219 (0.86)", sideL)
	}

	// Pane opacity sets the main pane's visible alpha directly.
	low := build("clear", 70, 40, true, true)
	if got := modeAlpha(low.Image(), 1000, 150, 1180, 600); got < 95 || got > 110 { // 0.40 = 102
		t.Errorf("pane opacity 40 main pane alpha = %d, want ~102", got)
	}
}

// glassControlsFor hides the window material controls on platforms that
// cannot apply a material (Linux and the browser) and shows them elsewhere.
func TestGlassControlsPlatforms(t *testing.T) {
	for goos, want := range map[string]bool{
		"darwin": true, "windows": true, "linux": false, "js": false,
	} {
		if got := glassControlsFor(goos); got != want {
			t.Errorf("glassControlsFor(%q) = %v, want %v", goos, got, want)
		}
	}
}

// The launch options already know Reduce Transparency and retro themes,
// so a glass setting does not flash on the first frame.
func TestGlassLaunchFallbacks(t *testing.T) {
	// Glass launch tree: the window opens with the material and clear
	// background.
	a := New()
	a.themeSetting = "dark"
	var launch map[string]any
	if err := json.Unmarshal([]byte(`{"ui":{"windowMaterial":"glass","windowBlur":60}}`), &launch); err == nil {
		a.gd1TakeTree(launch)
	}
	wantVib := mygo.VibrancyGlass
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		wantVib = VbMainVibrancy()
	}
	if got := a.MainWindowVibrancy(); got != wantVib {
		t.Errorf("glass launch vibrancy = %q, want %q", got, wantVib)
	}
	if got := a.WindowBackground(); got != "#00000000" {
		t.Errorf("glass launch background = %q, want clear", got)
	}
	if runtime.GOOS == "darwin" {
		if got := a.MainWindowBlur(); got != 60 {
			t.Errorf("glass launch blur = %d, want 60", got)
		}
	}

	// Retro theme in the prefetched row before any frame: solid launch.
	r := New()
	r.themeSetting = "light"
	var retro map[string]any
	if err := json.Unmarshal([]byte(`{"themeConfig":{"lightTheme":"win98"},"ui":{"windowMaterial":"glass","windowBlur":60}}`), &retro); err == nil {
		r.gd1TakeTree(retro)
	}
	if !r.launchRetro() {
		t.Fatal("prefetched win98 theme not detected as retro")
	}
	if got := r.MainWindowVibrancy(); got != VbMainVibrancy() {
		t.Errorf("retro launch vibrancy = %q, want base %q", got, VbMainVibrancy())
	}
	if got := r.MainWindowBlur(); got != 0 {
		t.Errorf("retro launch blur = %d, want 0", got)
	}
	if got := r.WindowBackground(); got == "#00000000" {
		t.Error("retro launch window background must stay opaque")
	}
	if opts := r.settingsWindowOptions("Settings", false); opts.Vibrancy != mygo.VibrancyNone || opts.BackgroundBlur != 0 || opts.BackgroundColor == "#00000000" {
		t.Errorf("retro settings window opts = %+v", opts)
	}

	// System Reduce Transparency read before the first frame: solid too.
	rt := New()
	rt.glassSystemRT, rt.glassSystemKnown = true, true
	rt.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "glass", "windowBlur": float64(60)}}
	if got := rt.MainWindowVibrancy(); got != VbMainVibrancy() {
		t.Errorf("reduce-transparency launch vibrancy = %q, want base %q", got, VbMainVibrancy())
	}
	if got := rt.MainWindowBlur(); got != 0 {
		t.Errorf("reduce-transparency launch blur = %d, want 0", got)
	}
	if got := rt.WindowBackground(); got == "#00000000" {
		t.Error("reduce-transparency launch window background must stay opaque")
	}
}

// The Settings window asks Windows to open without a redirection bitmap
// (BackdropReady) so switching to glass while it is open takes effect
// without reopening it.
func TestGlassSettingsWindowOptions(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "glass", "windowBlur": float64(60)}}
	opts := a.settingsWindowOptions("Settings", true)
	if !opts.BackdropReady {
		t.Error("Settings window must be created BackdropReady for live glass switching on Windows")
	}
	if opts.BackgroundColor != "#00000000" {
		t.Errorf("glass settings background = %q, want clear", opts.BackgroundColor)
	}
	wantVib := mygo.VibrancyGlass
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		wantVib = mygo.VibrancyNone
	}
	if opts.Vibrancy != wantVib {
		t.Errorf("glass settings vibrancy = %q, want %q", opts.Vibrancy, wantVib)
	}
	if runtime.GOOS == "darwin" && opts.BackgroundBlur != 60 {
		t.Errorf("glass settings blur = %d, want 60", opts.BackgroundBlur)
	}
	// Solid keeps the existing settings background and no material.
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "solid"}}
	solid := a.settingsWindowOptions("Settings", true)
	if solid.Vibrancy != mygo.VibrancyNone || solid.BackgroundBlur != 0 {
		t.Errorf("solid settings material = %q blur %d, want none/0", solid.Vibrancy, solid.BackgroundBlur)
	}
	if solid.BackgroundColor != "light-dark(#ffffff, #282c34)" {
		t.Errorf("solid settings background = %q", solid.BackgroundColor)
	}
	if !solid.BackdropReady {
		t.Error("solid Settings window must still be BackdropReady for the live switch")
	}
}

// Settings uses the same non-stacking pane model: its page and sidebar
// alpha match the main window's defaults (no compounding).
func TestGlassSettingsRender(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{"ui": map[string]any{"windowMaterial": "clear"}}
	a.sw.tab, a.settingsTab = "ui", "ui"
	tt := ui.NewTester(a.SettingsView, 980, 740)
	tt.SetDark(true)
	tt.SetVibrancy(true)
	for range 4 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	img := tt.Image()
	page := modeAlpha(img, 900, 120, 976, 700) // page background right of the content
	side := modeAlpha(img, 4, 300, 180, 700)   // sidebar background
	if page < 195 || page > 210 {              // 0.80 = 204
		t.Errorf("Settings dark page alpha = %d, want ~204 (0.80)", page)
	}
	if side < 175 || side > 192 { // 0.72 = 184
		t.Errorf("Settings dark sidebar alpha = %d, want ~184 (0.72)", side)
	}
}

// modeAlpha is the most common pixel alpha in a region of a frame.
func modeAlpha(img *image.RGBA, x0, y0, x1, y1 int) uint8 {
	counts := map[uint8]int{}
	b := img.Bounds()
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x < b.Min.X || y < b.Min.Y || x >= b.Max.X || y >= b.Max.Y {
				continue
			}
			counts[img.Pix[img.PixOffset(x, y)+3]]++
		}
	}
	best, n := uint8(0), 0
	for a, c := range counts {
		if c > n || c == n && a > best {
			best, n = a, c
		}
	}
	return best
}
