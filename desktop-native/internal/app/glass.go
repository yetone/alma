package app

import (
	"encoding/json"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Window glass: a configurable translucent window material
// (solid, clear or Liquid Glass), with its own opacity, pane opacity,
// backdrop blur radius and glass frost. Solid is the default, so the
// existing opaque look is unchanged until the user picks clear or glass.

// WindowMaterial is how the window shows what is behind it.
type WindowMaterial string

const (
	WindowMaterialSolid WindowMaterial = "solid"
	WindowMaterialClear WindowMaterial = "clear"
	WindowMaterialGlass WindowMaterial = "glass"
)

// WindowAppearance is the window's material settings, parsed from
// ui.windowMaterial, ui.windowOpacity, ui.paneOpacity, ui.windowBlur and
// ui.glassFrost.
type WindowAppearance struct {
	Material    WindowMaterial // "solid" (default), "clear", "glass"
	Opacity     float32        // 0..1, from 0..100% (ui.windowOpacity, default 72)
	PaneOpacity float32        // 0..1, from 0..100% (ui.paneOpacity, default 80)
	Blur        int            // 0..100 pt (ui.windowBlur, default 48)
	Frost       float32        // 0..1, from 0..100% (ui.glassFrost, default 50)
}

// The settings keys and defaults of the window material (settings_ui.go
// registers the same values in settingsDefaults).
const (
	glassKeyMaterial    = "ui.windowMaterial"
	glassKeyOpacity     = "ui.windowOpacity"
	glassKeyPaneOpacity = "ui.paneOpacity"
	glassKeyBlur        = "ui.windowBlur"
	glassKeyFrost       = "ui.glassFrost"

	glassDefaultOpacity     = 72
	glassDefaultPaneOpacity = 80 // pane model: panes replace the window tint, so the default sits at 0.80 rather than stacking past it
	glassDefaultBlur        = 48
	glassDefaultFrost       = 50
)

// glassDefaults is the appearance when settings leave a field out: solid,
// so a fresh profile looks exactly as before.
var glassDefaults = WindowAppearance{
	Material:    WindowMaterialSolid,
	Opacity:     float32(glassDefaultOpacity) / 100,
	PaneOpacity: float32(glassDefaultPaneOpacity) / 100,
	Blur:        glassDefaultBlur,
	Frost:       float32(glassDefaultFrost) / 100,
}

// glassNum reads a settings number, refusing wrong types, NaN and
// infinities.
func glassNum(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// parseWindowAppearance reads the window appearance from a settings tree
// at the boundary: missing keys, wrong types, NaN, infinities and
// out-of-range values all fall back or clamp safely.
func parseWindowAppearance(tree map[string]any) WindowAppearance {
	cfg := glassDefaults
	if tree == nil {
		return cfg
	}
	uiTree, _ := tree["ui"].(map[string]any)
	if uiTree == nil {
		return cfg
	}
	if s, ok := uiTree["windowMaterial"].(string); ok {
		switch WindowMaterial(s) {
		case WindowMaterialSolid, WindowMaterialClear, WindowMaterialGlass:
			cfg.Material = WindowMaterial(s)
		}
	}
	if v, ok := glassNum(uiTree["windowOpacity"]); ok {
		cfg.Opacity = float32(min(max(v, 0), 100) / 100)
	}
	if v, ok := glassNum(uiTree["paneOpacity"]); ok {
		cfg.PaneOpacity = float32(min(max(v, 0), 100) / 100)
	}
	if v, ok := glassNum(uiTree["windowBlur"]); ok {
		cfg.Blur = int(math.Round(min(max(v, 0), 100)))
	}
	if v, ok := glassNum(uiTree["glassFrost"]); ok {
		cfg.Frost = float32(min(max(v, 0), 100) / 100)
	}
	return cfg
}

// glassSurfaceAlphas resolves the surface opacities for cfg: the sidebar
// (window opacity) and the main pane (pane opacity). In the pane model
// panes replace the window tint instead of stacking over it, so the root
// is painted transparent under them and each surface carries its own
// alpha. Solid is fully opaque. Dark mode uses the opacities as set;
// light mode lifts each halfway toward opaque so dark text on white paper
// stays legible over pale glass.
func glassSurfaceAlphas(cfg WindowAppearance, dark bool) (sidebarA, paneA float32) {
	if cfg.Material == WindowMaterialSolid || cfg.Material == "" {
		return 1, 1
	}
	op := min(max(float64(cfg.Opacity), 0), 1)
	pn := min(max(float64(cfg.PaneOpacity), 0), 1)
	lift := func(a float64) float32 {
		if dark {
			return float32(a)
		}
		return float32(a + (1-a)*0.5)
	}
	sidebarA = lift(op)
	paneA = lift(pn)
	return
}

// effectiveWindowMaterial is m after the fallbacks: retro themes and the
// system's Reduce Transparency keep opaque surfaces, so nothing becomes
// unreadable. The checks work before the first frame too (launch
// prefetch), so a glass setting does not flash at launch.
func (a *App) effectiveWindowMaterial(m WindowMaterial) WindowMaterial {
	if m != WindowMaterialClear && m != WindowMaterialGlass {
		return WindowMaterialSolid
	}
	if a.retroTheme() || a.glassReduceTransparency || a.glassRT() {
		return WindowMaterialSolid
	}
	return m
}

// glassControlsFor reports whether the window material controls are shown
// on goos: Linux and the browser have no window material to apply, so the
// Settings section hides them rather than showing no-op controls.
func glassControlsFor(goos string) bool { return goos != "linux" && goos != "js" }

// glassControlsAvailable is glassControlsFor the running platform.
func glassControlsAvailable() bool { return glassControlsFor(runtime.GOOS) }

// glassSystemReduceTransparency reads the desktop's Reduce Transparency
// preference from the running app; false where there is none (tests,
// before the app runs).
func glassSystemReduceTransparency() (rt bool) {
	if !mygo.App.IsReady() {
		return false
	}
	defer func() { _ = recover() }()
	return mygo.Theme.Preferences().ReduceTransparency
}

// glassSystemDark reads the desktop's dark appearance from the running
// app; false where there is none.
func glassSystemDark() (dark bool) {
	if !mygo.App.IsReady() {
		return false
	}
	defer func() { _ = recover() }()
	return mygo.Theme.IsDark()
}

// glassRT is the desktop's Reduce Transparency, read once before the
// first frame (or from the frame's context afterwards).
func (a *App) glassRT() bool {
	if !a.glassSystemKnown {
		a.glassSystemKnown = true
		a.glassSystemRT = glassSystemReduceTransparency()
	}
	return a.glassSystemRT
}

// launchDark is the appearance before the first frame has read the
// palette: the forced theme, else the system's.
func (a *App) launchDark() bool {
	if d, forced := themeForced(a.themeSetting); forced {
		return d
	}
	return glassSystemDark()
}

// launchRetro reports whether the launch theme wears retro chrome, before
// w3Begin has run: from the saved settings, or the prefetched launch row.
func (a *App) launchRetro() bool {
	dark := a.launchDark()
	key := "lightTheme"
	if dark {
		key = "darkTheme"
	}
	name := a.tcSchemeName(dark)
	if a.settingsTree == nil && a.launchTC != nil {
		if s, _ := a.launchTC[key].(string); s != "" {
			name = s
		}
	}
	if palRetroThemes[name] {
		return true
	}
	if a.settingsTree == nil && a.launchTC != nil {
		if m, ok := a.launchTC["styles"].(map[string]any); ok {
			if st, ok := m[name].(map[string]any); ok {
				if c, _ := st["chrome"].(string); palRetroThemes[c] {
					return true
				}
			}
		}
		return false
	}
	return a.tcStyleOf(name).chrome != ""
}

// retroTheme reports whether the current theme draws retro chrome (w3On
// during a frame, or active before the first frame and in launch
// option helpers).
func (a *App) retroTheme() bool {
	if w3On() {
		return true
	}
	return a.launchRetro()
}

// windowMaterialVibrancy maps a material to the window's MyGo vibrancy,
// falling back to base for solid.
func windowMaterialVibrancy(mat WindowMaterial, base mygo.Vibrancy) mygo.Vibrancy {
	switch mat {
	case WindowMaterialGlass:
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			return mygo.VibrancyGlass
		}
		return mygo.VibrancyNone
	case WindowMaterialClear:
		return mygo.VibrancyNone
	}
	return base
}

// windowMaterialBlur maps a material to the window's background blur
// radius. Only macOS and Windows blur behind the window; Linux and the
// browser stay clear.
func windowMaterialBlur(cfg WindowAppearance, mat WindowMaterial) int {
	if mat == WindowMaterialSolid || runtime.GOOS == "linux" || runtime.GOOS == "js" {
		return 0
	}
	return cfg.Blur
}

// appearanceTree is the settings tree the window appearance reads: the
// Settings window's unsaved edits while it is open, else the saved
// settings or the prefetched launch row.
func (a *App) appearanceTree() map[string]any {
	if s := &a.sw; s.local != nil {
		return s.local
	}
	if t := a.localTree(); t != nil {
		return t
	}
	return a.launchTree
}

// windowAppearance is the current window material settings.
func (a *App) windowAppearance() WindowAppearance {
	return parseWindowAppearance(a.appearanceTree())
}

// MainWindowVibrancy is the material the main window opens with: the
// user's window material over the platform's base (Mica on Windows).
func (a *App) MainWindowVibrancy() mygo.Vibrancy {
	cfg := a.windowAppearance()
	return windowMaterialVibrancy(a.effectiveWindowMaterial(cfg.Material), VbMainVibrancy())
}

// MainWindowBlur is the background blur radius the main window opens with.
func (a *App) MainWindowBlur() int {
	cfg := a.windowAppearance()
	return windowMaterialBlur(cfg, a.effectiveWindowMaterial(cfg.Material))
}

// SettingsWindowVibrancy is the material the Settings window opens with.
func (a *App) SettingsWindowVibrancy() mygo.Vibrancy {
	cfg := a.windowAppearance()
	return windowMaterialVibrancy(a.effectiveWindowMaterial(cfg.Material), mygo.VibrancyNone)
}

// settingsWindowBackground is the Settings window's background before its
// view paints: the existing light/dark color, or clear under a translucent
// material so the blur shows from the first frame.
func (a *App) settingsWindowBackground() string {
	if a.effectiveWindowMaterial(a.windowAppearance().Material) != WindowMaterialSolid {
		return "#00000000"
	}
	return "light-dark(#ffffff, #282c34)"
}

// glassOn reports whether the window behind c shows the translucent
// material: a non-solid material the platform can blur, not a retro
// theme and not Reduce Transparency.
func (a *App) glassOn(c *ui.Context) bool {
	cfg := a.windowAppearance()
	if a.effectiveWindowMaterial(cfg.Material) == WindowMaterialSolid {
		return false
	}
	if c.Preferences().ReduceTransparency {
		return false
	}
	return c.Vibrancy()
}

// glassPalette returns p with its background surface alphas modulated
// for the active window material, keeping text, icons and code at full
// contrast. Only the pane and sidebar fills change: cards, code blocks,
// popovers and bubbles stay opaque so nothing compounds over the pane
// alpha. The returned palette is a copy; solid returns p unchanged.
func (a *App) glassPalette(p *theme.Palette) *theme.Palette {
	cfg := a.windowAppearance()
	mat := a.effectiveWindowMaterial(cfg.Material)
	if mat == WindowMaterialSolid {
		return p
	}
	sidebarA, paneA := glassSurfaceAlphas(cfg, p.Dark)
	q := *p
	q.Background = p.Background.Alpha(paneA)
	q.Sidebar = p.Sidebar.Alpha(sidebarA)
	q.Glass, q.Frost = true, cfg.Frost
	return &q
}

// glassFrostSigma scales a backdrop blur sigma by ui.glassFrost: 1x at
// the default 50%, lighter frost blurs less and heavier frost more. It
// only applies while a translucent window material is active (p.Glass).
func glassFrostSigma(p *theme.Palette, sigma float32) float32 {
	if p == nil || !p.Glass {
		return sigma
	}
	return sigma * (0.5 + p.Frost)
}

// syncWindowAppearance applies the window material to every Alma window
// (the main window, Settings and the extra windows). It is a no-op when
// nothing changed, so it can run every frame.
func (a *App) syncWindowAppearance() {
	root := a.nwRoot()
	cfg := root.windowAppearance()
	if s := &a.sw; s.local != nil {
		cfg = parseWindowAppearance(s.local) // live edits of this window's Settings
	}
	if root.glassSyncInit && root.glassApplied == cfg {
		return
	}
	root.glassApplied, root.glassSyncInit = cfg, true
	apply := func(k *App) {
		if k == nil {
			return
		}
		if k != root {
			k.glassApplied, k.glassSyncInit = cfg, true
		}
		k.applyWindowMaterial(cfg)
	}
	apply(root)
	for k := range root.nw.kids {
		apply(k)
	}
}

// glassSetWindow applies a window's material and blur; tests replace it
// to observe the calls without a real window.
var glassSetWindow = func(w *mygo.Window, vib mygo.Vibrancy, blur int) {
	w.SetVibrancy(vib)
	w.SetBackgroundBlur(blur)
	w.Invalidate()
}

// applyWindowMaterial sets a window's vibrancy and background blur from
// cfg.
func (a *App) applyWindowMaterial(cfg WindowAppearance) {
	mat := a.effectiveWindowMaterial(cfg.Material)
	blur := windowMaterialBlur(cfg, mat)
	if w := a.win; w != nil && !w.IsDestroyed() {
		glassSetWindow(w, windowMaterialVibrancy(mat, VbMainVibrancy()), blur)
	}
	if w := a.sw.win; w != nil && !w.IsDestroyed() {
		glassSetWindow(w, windowMaterialVibrancy(mat, mygo.VibrancyNone), blur)
	}
}
