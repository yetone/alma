package app

// term_bg: Windows Terminal-compatible background image settings for Alma's
// built-in terminals (the dock shell terminal in artifacts_term.go and the
// embedded Herdr screen in hdt_screen.go). Images are copied into Alma's data
// folder by content hash, matching tc_bg.go, so moving or deleting the source
// keeps the terminal background intact. On Windows, a one-click importer reads
// Windows Terminal's JSONC settings.json and merges profiles.defaults with the
// active defaultProfile.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/sidecar"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	termBgImagePath   = "terminal.backgroundImage"
	termBgOpacityPath = "terminal.backgroundImageOpacity"
	termBgStretchPath = "terminal.backgroundImageStretchMode"
	termBgAlignPath   = "terminal.backgroundImageAlignment"

	chatBgImagePath   = "ui.chatBackgroundImage"
	chatBgOpacityPath = "ui.chatBackgroundImageOpacity"
	chatBgStretchPath = "ui.chatBackgroundImageStretchMode"
	chatBgAlignPath   = "ui.chatBackgroundImageAlignment"

	bgCoverSidebarPath = "ui.backgroundCoverSidebar"

	termBgOpacityDefault = 0.25
	termBgStretchDefault = "uniformToFill"
	termBgAlignDefault   = "center"
)

var (
	errTermBgWeb              = errors.New("terminal background images are unavailable in the web build")
	errWtDesktopWallpaper     = errors.New("Windows Terminal desktopWallpaper background is not supported; pick an image file instead")
	errWtUnsupportedImageURI  = errors.New("Windows Terminal URI background images (ms-appx://, http://, etc.) are not supported; pick a local image file instead")
	errWtSettingsNotFound     = errors.New("Windows Terminal settings.json was not found")
	errWtBackgroundImageUnset = errors.New("no background image configured in Windows Terminal's default profile")
)

// termBgLayer is the resolved background image configuration for one paint pass.
type termBgLayer struct {
	bm      *ui.Bitmap
	opacity float32
	stretch string
	align   string
}

func (l termBgLayer) active() bool {
	return l.bm != nil && l.opacity > 0
}

func termBgDir() string {
	dir := sidecar.DataDir()
	if dir == "" {
		d, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(d, "alma")
	}
	return filepath.Join(dir, "terminal-backgrounds")
}

// termBgImport copies src into Alma's terminal-backgrounds folder, named by its
// content hash so picking the same picture twice stores one copy.
func termBgImport(src string) (string, error) {
	if webBuild {
		return "", errTermBgWeb
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(src), "."))
	ok := false
	for _, e := range tcBgExtensions {
		ok = ok || e == ext
	}
	if !ok {
		return "", errors.New("not a JPEG, PNG or WebP image")
	}
	st, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	if st.Size() > tcBgMaxBytes {
		return "", errTcBgTooLarge
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if _, err := ui.DecodeBitmap(data); err != nil {
		return "", err
	}
	dir := termBgDir()
	if dir == "" {
		return "", errors.New("no data folder")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
				fb := filepath.Join(local, "alma", "terminal-backgrounds")
				if fbErr := os.MkdirAll(fb, 0o755); fbErr == nil {
					dir = fb
					err = nil
				} else {
					return "", fbErr
				}
			}
		}
		if err != nil {
			return "", err
		}
	}
	sum := sha256.Sum256(data)
	dst := filepath.Join(dir, hex.EncodeToString(sum[:8])+"."+ext)
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	tmp, err := os.CreateTemp(dir, ".term-bg-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return dst, nil
}

// termBgNormalizeStretch returns the canonical Windows Terminal stretchMode.
func termBgNormalizeStretch(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "uniform":
		return "uniform"
	case "fill":
		return "fill"
	case "none":
		return "none"
	default:
		return termBgStretchDefault
	}
}

// termBgNormalizeAlign returns the canonical Windows Terminal alignment.
func termBgNormalizeAlign(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "left":
		return "left"
	case "top":
		return "top"
	case "right":
		return "right"
	case "bottom":
		return "bottom"
	case "topleft":
		return "topLeft"
	case "topright":
		return "topRight"
	case "bottomleft":
		return "bottomLeft"
	case "bottomright":
		return "bottomRight"
	default:
		return termBgAlignDefault
	}
}

// termBgAlignFrac maps a Windows Terminal alignment to horizontal and vertical
// anchor fractions in [0, 1].
func termBgAlignFrac(align string) (ax, ay float32) {
	switch termBgNormalizeAlign(align) {
	case "left":
		return 0, 0.5
	case "top":
		return 0.5, 0
	case "right":
		return 1, 0.5
	case "bottom":
		return 0.5, 1
	case "topLeft":
		return 0, 0
	case "topRight":
		return 1, 0
	case "bottomLeft":
		return 0, 1
	case "bottomRight":
		return 1, 1
	default:
		return 0.5, 0.5
	}
}

// termBgClampOpacity clamps an opacity value to [0, 1].
func termBgClampOpacity(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return termBgOpacityDefault
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// termBgRects computes the source pixel rectangle and destination DIP rectangle
// to draw an image of size imgW x imgH inside dst under a Windows Terminal
// stretchMode and alignment.
func termBgRects(imgW, imgH float32, dst ui.Rect, stretch, align string) (src, draw ui.Rect, ok bool) {
	if imgW <= 0 || imgH <= 0 || dst.W <= 0 || dst.H <= 0 {
		return ui.Rect{}, ui.Rect{}, false
	}
	ax, ay := termBgAlignFrac(align)
	switch termBgNormalizeStretch(stretch) {
	case "fill":
		return ui.Rect{W: imgW, H: imgH}, dst, true
	case "uniform":
		scale := min(dst.W/imgW, dst.H/imgH)
		dw, dh := imgW*scale, imgH*scale
		return ui.Rect{W: imgW, H: imgH}, ui.Rect{
			X: dst.X + (dst.W-dw)*ax,
			Y: dst.Y + (dst.H-dh)*ay,
			W: dw,
			H: dh,
		}, true
	case "none":
		// Position the unscaled image inside dst by align, then clip both
		// rects to the intersection so nothing paints outside dst.
		ox := dst.X + (dst.W-imgW)*ax
		oy := dst.Y + (dst.H-imgH)*ay
		x0 := max(dst.X, ox)
		y0 := max(dst.Y, oy)
		x1 := min(dst.X+dst.W, ox+imgW)
		y1 := min(dst.Y+dst.H, oy+imgH)
		if x1 <= x0 || y1 <= y0 {
			return ui.Rect{}, ui.Rect{}, false
		}
		return ui.Rect{
			X: x0 - ox,
			Y: y0 - oy,
			W: x1 - x0,
			H: y1 - y0,
		}, ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
	default: // uniformToFill (cover)
		scale := max(dst.W/imgW, dst.H/imgH)
		sw, sh := dst.W/scale, dst.H/scale
		return ui.Rect{
			X: (imgW - sw) * ax,
			Y: (imgH - sh) * ay,
			W: sw,
			H: sh,
		}, dst, true
	}
}

// termBgPaint draws bg inside r at its configured opacity, stretchMode, and
// alignment. It is a no-op when bg is inactive.
func termBgPaint(pt *ui.Painter, r ui.Rect, bg termBgLayer) {
	if !bg.active() || r.W <= 0 || r.H <= 0 {
		return
	}
	w, h := bg.bm.Size()
	src, dst, ok := termBgRects(float32(w), float32(h), r, bg.stretch, bg.align)
	if !ok {
		return
	}
	pt.Alpha(bg.opacity, func() {
		pt.ImageRegion(bg.bm, src, dst, ui.ImageOptions{})
	})
}

// paneBgLayerFrom resolves a background layer using get(key).
func (a *App) paneBgLayerFrom(pathVal, opacityVal, stretchVal, alignVal any) termBgLayer {
	if webBuild {
		return termBgLayer{}
	}
	path, _ := pathVal.(string)
	path = strings.TrimSpace(path)
	if path == "" {
		return termBgLayer{}
	}
	opacity := termBgOpacityDefault
	if v, ok := settingsNum(opacityVal); ok {
		opacity = termBgClampOpacity(v)
	}
	if opacity <= 0 {
		return termBgLayer{}
	}
	stretch, _ := stretchVal.(string)
	align, _ := alignVal.(string)
	bm := tcBgBitmap(path, func() { a.update(func() {}) })
	if bm == nil {
		return termBgLayer{}
	}
	return termBgLayer{
		bm:      bm,
		opacity: float32(opacity),
		stretch: termBgNormalizeStretch(stretch),
		align:   termBgNormalizeAlign(align),
	}
}

// termBgResolved reads the active terminal background settings from
// a.settingsTree and returns the ready-to-paint layer (bm is nil while loading
// or in webBuild).
func (a *App) termBgResolved() termBgLayer {
	return a.paneBgLayerFrom(
		a.artTermSetting("backgroundImage"),
		a.artTermSetting("backgroundImageOpacity"),
		a.artTermSetting("backgroundImageStretchMode"),
		a.artTermSetting("backgroundImageAlignment"),
	)
}

// chatBgResolved reads the active conversation/chat background settings from
// a.settingsTree and returns the ready-to-paint layer (bm is nil while loading
// or in webBuild).
func (a *App) chatBgResolved() termBgLayer {
	return a.paneBgLayerFrom(
		a.settingAt(chatBgImagePath),
		a.settingAt(chatBgOpacityPath),
		a.settingAt(chatBgStretchPath),
		a.settingAt(chatBgAlignPath),
	)
}

// bgCoverSidebarOn reports whether the active main background should span
// continuously behind the sidebar as well.
func (a *App) bgCoverSidebarOn() bool {
	return !w3On() && truthy(a.settingAt(bgCoverSidebarPath))
}

// hdcPeekPane reads the cached pane state for sel without allocating hdcStates.
func (a *App) hdcPeekPane(sel *hdcSel) *hdcPaneSt {
	if sel == nil {
		return nil
	}
	hdcStatesMu.Lock()
	s := hdcStates[a]
	hdcStatesMu.Unlock()
	if s == nil {
		return nil
	}
	return s.panes[sel.HostID+":"+sel.Pane.ID]
}

// mainShowingHerdrTerminal reports whether the main pane is currently showing
// a Herdr terminal screen rather than a chat view, without side effects.
func (a *App) mainShowingHerdrTerminal() bool {
	if a.bpFocusActive() || a.backendErr != "" || a.bkStuck() || a.current != "" {
		return false
	}
	r := a.cvRoute()
	if r == bdRoute || r == lgRoute || !a.hdsOn() {
		return false
	}
	sel := a.hdcSelection()
	if sel == nil || sel.Backend == nil {
		return false
	}
	ps := a.hdcPeekPane(sel)
	chatCapable := sel.Pane.OpensAsChat() || a.hdcRestartOf(sel).Running()
	cur := hdcPaneEffectiveMode(sel, ps, chatCapable)
	shown := cur
	if ps != nil && ps.shown != "" {
		shown = ps.shown
	}
	return shown != "chat"
}

// activeMainBgLayer resolves the single background layer for the main area.
// Herdr terminals never inherit chatBg when terminal background is unset.
func (a *App) activeMainBgLayer(cp *theme.Palette) (bg termBgLayer, useTc bool, active bool) {
	if a.mainShowingHerdrTerminal() {
		bg := a.termBgResolved()
		return bg, false, bg.active()
	}
	if bg := a.chatBgResolved(); bg.active() {
		return bg, false, true
	}
	if a.tcBackground(cp) != nil {
		return termBgLayer{}, true, true
	}
	return termBgLayer{}, false, false
}

// chatBgPaint draws the configured conversation background image onto pane, or
// falls back to tcBgPaint so custom theme backgrounds remain untouched.
func (a *App) chatBgPaint(pane ui.Element, p *theme.Palette) {
	if bg := a.chatBgResolved(); bg.active() {
		pane.Draw(func(pt *ui.Painter, r ui.Rect) {
			termBgPaint(pt, r, bg)
		})
		return
	}
	a.tcBgPaint(pane, p)
}

// ---- Terminal background importer slot registry ----

// termBgImported is the background-only configuration parsed from an external
// terminal config file. Importers must never read or overwrite font settings.
type termBgImported struct {
	ImagePath      string
	Opacity        float64
	HasOpacity     bool
	StretchMode    string
	HasStretchMode bool
	Alignment      string
	HasAlignment   bool
}

// termBgImporterSlot describes one external terminal background importer.
// Future terminals are registered with Supported: false as reserved slots so
// adding an implementation later requires no UI refactoring.
type termBgImporterSlot struct {
	ID         string
	Name       string
	Supported  bool
	DetectPath func() string
	ExpandPath func(raw string) string
	Parse      func(data []byte) (termBgImported, error)
}

// termBgImporterSlots lists all known terminal background importer slots.
var termBgImporterSlots = []termBgImporterSlot{
	{
		ID:         "windows-terminal",
		Name:       "Windows Terminal",
		Supported:  true,
		DetectPath: termBgDetectedWtPath,
		ExpandPath: func(raw string) string { return wtExpandEnv(raw, os.Getenv, runtime.GOOS) },
		Parse:      wtParseBgSettings,
	},
	// Reserved slot: WezTerm (Lua config: window_background_image / background).
	{ID: "wezterm", Name: "WezTerm", Supported: false},
	// Reserved slot: kitty (kitty.conf: background_image / background_image_layout / background_tint).
	{ID: "kitty", Name: "kitty", Supported: false},
	// Reserved slot: iTerm2 (com.googlecode.iterm2.plist: Background Image Location / Blend / Background Image Mode).
	{ID: "iterm2", Name: "iTerm2", Supported: false},
	// Reserved slot: Alacritty (alacritty.toml: reserved for future upstream background image keys).
	{ID: "alacritty", Name: "Alacritty", Supported: false},
}

// ---- Windows Terminal settings.json (JSONC) parser ----

// wtStripJSONC removes UTF-8 BOM, // line comments, /* */ block comments, and
// trailing commas before '}' or ']' while preserving string literals intact.
func wtStripJSONC(src string) []byte {
	src = strings.TrimPrefix(src, "\xef\xbb\xbf")
	n := len(src)
	out := make([]byte, 0, n)
	inStr := false
	escaped := false
	for i := 0; i < n; i++ {
		ch := src[i]
		if inStr {
			out = append(out, ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			out = append(out, ch)
			continue
		}
		if ch == '/' && i+1 < n {
			next := src[i+1]
			if next == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				if i < n {
					out = append(out, '\n')
				}
				continue
			}
			if next == '*' {
				i += 2
				for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++ // skip '/'
				continue
			}
		}
		if ch == ',' {
			// Look ahead past whitespace and comments for '}' or ']'.
			j := i + 1
			for j < n {
				c := src[j]
				if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
					j++
					continue
				}
				if c == '/' && j+1 < n && src[j+1] == '/' {
					j += 2
					for j < n && src[j] != '\n' {
						j++
					}
					continue
				}
				if c == '/' && j+1 < n && src[j+1] == '*' {
					j += 2
					for j+1 < n && !(src[j] == '*' && src[j+1] == '/') {
						j++
					}
					j += 2
					continue
				}
				break
			}
			if j < n && (src[j] == '}' || src[j] == ']') {
				continue
			}
		}
		out = append(out, ch)
	}
	return bytes.TrimSpace(out)
}

// wtExpandEnv expands %VAR%, ${VAR}, $VAR, and a leading ~ against getenv.
func wtExpandEnv(s string, getenv func(string) string, goos string) string {
	s = strings.TrimSpace(s)
	if s == "" || getenv == nil {
		return s
	}
	lookup := func(name string) (string, bool) {
		if v := getenv(name); v != "" {
			return v, true
		}
		if goos == "windows" {
			// Windows env vars are case-insensitive; try common casings.
			for _, cand := range []string{strings.ToUpper(name), strings.ToLower(name)} {
				if v := getenv(cand); v != "" {
					return v, true
				}
			}
		}
		return "", false
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "~\\") {
		home := getenv("USERPROFILE")
		if home == "" || goos != "windows" {
			if h := getenv("HOME"); h != "" {
				home = h
			}
		}
		if home != "" {
			s = home + s[1:]
		}
	}
	// Expand Windows %VAR% references.
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '%' {
			if end := strings.IndexByte(s[i+1:], '%'); end > 0 {
				name := s[i+1 : i+1+end]
				if val, ok := lookup(name); ok {
					b.WriteString(val)
					i += end + 2
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// wtSettingsPaths returns the standard Windows Terminal settings.json paths in
// priority order: Stable Store, Preview Store, then unpackaged/portable.
func wtSettingsPaths(getenv func(string) string) []string {
	if getenv == nil {
		return nil
	}
	local := strings.TrimSpace(getenv("LOCALAPPDATA"))
	if local == "" {
		return nil
	}
	sep := `\`
	if strings.Contains(local, "/") && !strings.Contains(local, `\`) {
		sep = "/"
	}
	join := func(parts ...string) string { return strings.Join(parts, sep) }
	return []string{
		join(local, "Packages", "Microsoft.WindowsTerminal_8wekyb3d8bbwe", "LocalState", "settings.json"),
		join(local, "Packages", "Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe", "LocalState", "settings.json"),
		join(local, "Microsoft", "Windows Terminal", "settings.json"),
	}
}

func wtFindSettingsFile(paths []string, exists func(string) bool) string {
	for _, p := range paths {
		if p != "" && exists(p) {
			return p
		}
	}
	return ""
}

func wtFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

type wtRawProfile struct {
	GUID                       string   `json:"guid"`
	Name                       string   `json:"name"`
	BackgroundImage            *string  `json:"backgroundImage"`
	BackgroundImageOpacity     *float64 `json:"backgroundImageOpacity"`
	BackgroundImageStretchMode *string  `json:"backgroundImageStretchMode"`
	BackgroundImageAlignment   *string  `json:"backgroundImageAlignment"`
}

type wtRawSettings struct {
	DefaultProfile string `json:"defaultProfile"`
	Profiles       struct {
		Defaults       wtRawProfile   `json:"defaults"`
		DefaultProfile string         `json:"defaultProfile"`
		List           []wtRawProfile `json:"list"`
	} `json:"profiles"`
}

func wtApplyRawProfile(dst *termBgImported, p *wtRawProfile) {
	if p == nil {
		return
	}
	if p.BackgroundImage != nil {
		dst.ImagePath = strings.TrimSpace(*p.BackgroundImage)
	}
	if p.BackgroundImageOpacity != nil {
		dst.Opacity = termBgClampOpacity(*p.BackgroundImageOpacity)
		dst.HasOpacity = true
	}
	if p.BackgroundImageStretchMode != nil && strings.TrimSpace(*p.BackgroundImageStretchMode) != "" {
		dst.StretchMode = termBgNormalizeStretch(*p.BackgroundImageStretchMode)
		dst.HasStretchMode = true
	}
	if p.BackgroundImageAlignment != nil && strings.TrimSpace(*p.BackgroundImageAlignment) != "" {
		dst.Alignment = termBgNormalizeAlign(*p.BackgroundImageAlignment)
		dst.HasAlignment = true
	}
}

func wtValidateBackgroundImage(img string) error {
	if img == "" {
		return nil
	}
	low := strings.ToLower(strings.TrimSpace(img))
	if low == "desktopwallpaper" {
		return errWtDesktopWallpaper
	}
	for _, prefix := range []string{"ms-appx://", "ms-appdata://", "http://", "https://", "file://"} {
		if strings.HasPrefix(low, prefix) {
			return errWtUnsupportedImageURI
		}
	}
	return nil
}

// wtParseBgSettings parses Windows Terminal's JSONC settings.json and resolves
// the effective background settings by merging profiles.defaults with the
// matching entry in profiles.list. Font settings are intentionally ignored.
func wtParseBgSettings(data []byte) (termBgImported, error) {
	clean := wtStripJSONC(string(data))
	var raw wtRawSettings
	if err := json.Unmarshal(clean, &raw); err != nil {
		return termBgImported{}, fmt.Errorf("invalid Windows Terminal settings.json: %w", err)
	}
	out := termBgImported{
		StretchMode: termBgStretchDefault,
		Alignment:   termBgAlignDefault,
	}
	wtApplyRawProfile(&out, &raw.Profiles.Defaults)
	defID := strings.TrimSpace(raw.DefaultProfile)
	if defID == "" {
		defID = strings.TrimSpace(raw.Profiles.DefaultProfile)
	}
	if defID != "" {
		var matched *wtRawProfile
		for i := range raw.Profiles.List {
			if strings.EqualFold(strings.TrimSpace(raw.Profiles.List[i].GUID), defID) {
				matched = &raw.Profiles.List[i]
				break
			}
		}
		if matched == nil {
			for i := range raw.Profiles.List {
				if strings.EqualFold(strings.TrimSpace(raw.Profiles.List[i].Name), defID) {
					matched = &raw.Profiles.List[i]
					break
				}
			}
		}
		wtApplyRawProfile(&out, matched)
	}
	if err := wtValidateBackgroundImage(out.ImagePath); err != nil {
		return termBgImported{}, err
	}
	return out, nil
}

// ---- Settings UI row & collapsible sub-settings ----

// Test hooks keep UI tests deterministic without opening native dialogs or
// requiring a Windows installation.
var (
	termBgWtPathOverride        func() string
	termBgWtShowOverride        *bool
	termBgImporterSlotsOverride []termBgImporterSlot
)

var termBgWtProbe struct {
	checked bool
	path    string
}

func termBgDetectedWtPath() string {
	if termBgWtPathOverride != nil {
		return termBgWtPathOverride()
	}
	if !termBgWtProbe.checked {
		termBgWtProbe.checked = true
		termBgWtProbe.path = wtFindSettingsFile(wtSettingsPaths(os.Getenv), wtFileExists)
	}
	return termBgWtProbe.path
}

// termBgAllImporterSlots returns all registered importer slots, honoring
// termBgImporterSlotsOverride in tests.
func termBgAllImporterSlots() []termBgImporterSlot {
	if termBgImporterSlotsOverride != nil {
		return slices.Clone(termBgImporterSlotsOverride)
	}
	return slices.Clone(termBgImporterSlots)
}

func (a *App) termBgActiveImporters() []termBgImporterSlot {
	if webBuild {
		return nil
	}
	slots := termBgAllImporterSlots()
	overridden := termBgImporterSlotsOverride != nil
	var active []termBgImporterSlot
	for _, slot := range slots {
		if !slot.Supported || slot.DetectPath == nil || slot.Parse == nil {
			continue
		}
		if !overridden && slot.ID == "windows-terminal" {
			if termBgWtShowOverride != nil {
				if !*termBgWtShowOverride {
					continue
				}
			} else if runtime.GOOS != "windows" || !a.ux59Local() {
				continue
			}
		}
		if slot.DetectPath() != "" {
			active = append(active, slot)
		}
	}
	return active
}

func termBgLookupImporter(slotID string) (termBgImporterSlot, bool) {
	for _, slot := range termBgAllImporterSlots() {
		if slot.ID == slotID {
			return slot, true
		}
	}
	return termBgImporterSlot{}, false
}

func termBgLoadFromSlot(slot termBgImporterSlot, cfgPath string) (termBgImported, string, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return termBgImported{}, "", err
	}
	imp, err := slot.Parse(data)
	if err != nil {
		return termBgImported{}, "", err
	}
	if strings.TrimSpace(imp.ImagePath) == "" {
		if slot.ID == "windows-terminal" {
			return termBgImported{}, "", errWtBackgroundImageUnset
		}
		return termBgImported{}, "", fmt.Errorf("no background image configured in %s", slot.Name)
	}
	src := imp.ImagePath
	if slot.ExpandPath != nil {
		src = slot.ExpandPath(src)
	}
	dst, err := termBgImport(src)
	if err != nil {
		return termBgImported{}, "", err
	}
	return imp, dst, nil
}

func (a *App) paneBgApplyImported(spec paneBgSpec, slot termBgImporterSlot, imp termBgImported, importedPath string) {
	a.sw.set(spec.imagePath, importedPath)
	if imp.HasOpacity {
		a.sw.set(spec.opacityPath, math.Round(imp.Opacity*100)/100)
	} else {
		a.sw.set(spec.opacityPath, 1.0)
	}
	a.sw.set(spec.stretchPath, termBgNormalizeStretch(imp.StretchMode))
	a.sw.set(spec.alignPath, termBgNormalizeAlign(imp.Alignment))
	a.showSuccess(i18n.T("settings.ui.terminalBgImportedFrom", "Imported background from {{name}}", "name", slot.Name), "")
}

func (a *App) termBgApplyImported(slot termBgImporterSlot, imp termBgImported, importedPath string) {
	a.paneBgApplyImported(termBgSpec(), slot, imp, importedPath)
}

func (a *App) paneBgImportFromNow(spec paneBgSpec, slotID string) error {
	if webBuild {
		return errTermBgWeb
	}
	slot, ok := termBgLookupImporter(slotID)
	if !ok || !slot.Supported || slot.DetectPath == nil || slot.Parse == nil {
		return fmt.Errorf("unsupported terminal background importer: %s", slotID)
	}
	cfgPath := slot.DetectPath()
	if cfgPath == "" {
		if slot.ID == "windows-terminal" {
			return errWtSettingsNotFound
		}
		return fmt.Errorf("%s configuration file was not found", slot.Name)
	}
	imp, dst, err := termBgLoadFromSlot(slot, cfgPath)
	if err != nil {
		return err
	}
	a.paneBgApplyImported(spec, slot, imp, dst)
	return nil
}

func (a *App) termBgImportFromNow(slotID string) error {
	return a.paneBgImportFromNow(termBgSpec(), slotID)
}

func (a *App) paneBgImportFrom(spec paneBgSpec, slotID string) {
	if webBuild {
		return
	}
	slot, ok := termBgLookupImporter(slotID)
	if !ok || !slot.Supported || slot.DetectPath == nil || slot.Parse == nil {
		a.showError(fmt.Sprintf("unsupported terminal background importer: %s", slotID))
		return
	}
	cfgPath := slot.DetectPath()
	if cfgPath == "" {
		if slot.ID == "windows-terminal" {
			a.showError(errWtSettingsNotFound.Error())
		} else {
			a.showError(fmt.Sprintf("%s configuration file was not found", slot.Name))
		}
		return
	}
	go func() {
		imp, dst, err := termBgLoadFromSlot(slot, cfgPath)
		a.update(func() {
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.paneBgApplyImported(spec, slot, imp, dst)
		})
	}()
}

func (a *App) termBgImportFrom(slotID string) {
	a.paneBgImportFrom(termBgSpec(), slotID)
}

const (
	termBgFoldKey = "terminal-bg"
	chatBgFoldKey = "chat-bg"
)

var termBgAnchors = map[string]bool{
	"settings-ui-terminal-bg":               true,
	"settings-ui-terminal-bg-image":         true,
	"settings-ui-terminal-bg-opacity":       true,
	"settings-ui-terminal-bg-fit":           true,
	"settings-ui-terminal-bg-align":         true,
	"settings-ui-terminal-bg-cover-sidebar": true,
}

var chatBgAnchors = map[string]bool{
	"settings-ui-chat-bg":               true,
	"settings-ui-chat-bg-image":         true,
	"settings-ui-chat-bg-opacity":       true,
	"settings-ui-chat-bg-fit":           true,
	"settings-ui-chat-bg-align":         true,
	"settings-ui-chat-bg-cover-sidebar": true,
}

type paneBgSpec struct {
	keyPrefix     string
	foldKey       string
	title         string
	imagePath     string
	opacityPath   string
	stretchPath   string
	alignPath     string
	anchorPrefix  string
	anchors       map[string]bool
	peerImagePath string
	peerOpacity   string
	peerStretch   string
	peerAlign     string
	syncKey       string
	syncLabel     string
	syncToast     string
}

func chatBgSpec() paneBgSpec {
	return paneBgSpec{
		keyPrefix:     "chat-bg",
		foldKey:       chatBgFoldKey,
		title:         i18n.T("settings.ui.chatBg", "Chat Background"),
		imagePath:     chatBgImagePath,
		opacityPath:   chatBgOpacityPath,
		stretchPath:   chatBgStretchPath,
		alignPath:     chatBgAlignPath,
		anchorPrefix:  "settings-ui-chat-bg",
		anchors:       chatBgAnchors,
		peerImagePath: termBgImagePath,
		peerOpacity:   termBgOpacityPath,
		peerStretch:   termBgStretchPath,
		peerAlign:     termBgAlignPath,
		syncKey:       "sync-to-terminal",
		syncLabel:     i18n.T("settings.ui.chatBgSyncToTerminal", "Apply to Terminal"),
		syncToast:     i18n.T("settings.ui.chatBgSyncedToTerminal", "Applied background to terminal"),
	}
}

func termBgSpec() paneBgSpec {
	return paneBgSpec{
		keyPrefix:     "term-bg",
		foldKey:       termBgFoldKey,
		title:         i18n.T("settings.ui.terminalBg", "Background"),
		imagePath:     termBgImagePath,
		opacityPath:   termBgOpacityPath,
		stretchPath:   termBgStretchPath,
		alignPath:     termBgAlignPath,
		anchorPrefix:  "settings-ui-terminal-bg",
		anchors:       termBgAnchors,
		peerImagePath: chatBgImagePath,
		peerOpacity:   chatBgOpacityPath,
		peerStretch:   chatBgStretchPath,
		peerAlign:     chatBgAlignPath,
		syncKey:       "sync-to-chat",
		syncLabel:     i18n.T("settings.ui.terminalBgSyncToChat", "Apply to Chat"),
		syncToast:     i18n.T("settings.ui.terminalBgSyncedToChat", "Applied background to chat"),
	}
}

func termBgFitOptions() []selOpt {
	return []selOpt{
		{"uniformToFill", i18n.T("settings.ui.terminalBgFitCover", "Cover")},
		{"uniform", i18n.T("settings.ui.terminalBgFitContain", "Contain")},
		{"fill", i18n.T("settings.ui.terminalBgFitFill", "Fill")},
		{"none", i18n.T("settings.ui.terminalBgFitNone", "None")},
	}
}

func termBgAlignOptions() []selOpt {
	return []selOpt{
		{"center", i18n.T("settings.ui.terminalBgAlignCenter", "Center")},
		{"top", i18n.T("settings.ui.terminalBgAlignTop", "Top")},
		{"bottom", i18n.T("settings.ui.terminalBgAlignBottom", "Bottom")},
		{"left", i18n.T("settings.ui.terminalBgAlignLeft", "Left")},
		{"right", i18n.T("settings.ui.terminalBgAlignRight", "Right")},
		{"topLeft", i18n.T("settings.ui.terminalBgAlignTopLeft", "Top Left")},
		{"topRight", i18n.T("settings.ui.terminalBgAlignTopRight", "Top Right")},
		{"bottomLeft", i18n.T("settings.ui.terminalBgAlignBottomLeft", "Bottom Left")},
		{"bottomRight", i18n.T("settings.ui.terminalBgAlignBottomRight", "Bottom Right")},
	}
}

func termBgOptLabel(opts []selOpt, value string) string {
	for _, o := range opts {
		if o.value == value {
			return o.label
		}
	}
	return value
}

func termBgSummary(img string, opacity float64, stretch, align string) string {
	if img == "" {
		return i18n.T("settings.ui.terminalBgNone", "None")
	}
	parts := []string{
		fmt.Sprintf("%d%%", int(math.Round(opacity*100))),
		termBgOptLabel(termBgFitOptions(), stretch),
	}
	if stretch != "fill" && align != "center" {
		parts = append(parts, termBgOptLabel(termBgAlignOptions(), align))
	}
	return strings.Join(parts, " · ")
}

func (a *App) paneBgParentReset(spec paneBgSpec, img string) func() {
	s := &a.sw
	if img == "" &&
		s.resetFor(spec.imagePath) == nil &&
		s.resetFor(spec.opacityPath) == nil &&
		s.resetFor(spec.stretchPath) == nil &&
		s.resetFor(spec.alignPath) == nil {
		return nil
	}
	return func() {
		for _, path := range []string{spec.imagePath, spec.opacityPath, spec.stretchPath, spec.alignPath} {
			if !s.atDefault(path) {
				s.resetPath(path)
			}
		}
	}
}

func (a *App) termBgParentReset(img string) func() {
	return a.paneBgParentReset(termBgSpec(), img)
}

func (a *App) paneBgImporterControl(c *ui.Context, p *theme.Palette, spec paneBgSpec) {
	active := a.termBgActiveImporters()
	if len(active) == 0 {
		return
	}
	triggerLabel := i18n.T("settings.ui.terminalBgImportMenu", "Import from Other Terminal")
	opts := make([]selOpt, 0, len(active))
	for _, slot := range active {
		opts = append(opts, selOpt{value: slot.ID, label: slot.Name})
	}
	var picked string
	var ok bool
	ui.Column(c).MinWidth(152).AlignItems(ui.Stretch).Children(func() {
		picked, ok = a.sw.sSelect(c, p, spec.keyPrefix+"-import", triggerLabel, opts)
	})
	if ok && picked != "" {
		a.paneBgImportFrom(spec, picked)
	}
}

func termBgSubRow(c *ui.Context, p *theme.Palette, key, label string, first bool, reset func(), control func()) ui.Element {
	if !first {
		sgRuleLine(c, p)
	}
	return ui.Row(c.Key(key)).Padding(sgStep8, sgStep12).MinHeight(36).
		Gap(sgRowGapX).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Shrink(0)
		ui.Row(c).Shrink(1).MinWidth(0).Gap(sgIconX).AlignItems(ui.Center).Justify(ui.End).Wrap().Children(func() {
			if reset != nil && sResetButton(c.Key(key+"-reset"), p).Clicked() {
				reset()
			}
			if control != nil {
				control()
			}
		})
	})
}

// chatBgRow renders a collapsible Chat Background row inside Settings → User
// Interface → Appearance.
func (a *App) chatBgRow(c *ui.Context, p *theme.Palette) {
	a.paneBgRow(c, p, chatBgSpec())
}

// termBgRow renders a single collapsible Background parent row inside Settings
// → User Interface → Terminal, modeled after featuresRow (features_shown.go).
// It starts collapsed and unfolds into a recessed sub-level panel holding
// Image, Opacity, Fit, and Alignment without polluting the outer Terminal card.
func (a *App) termBgRow(c *ui.Context, p *theme.Palette) {
	a.paneBgRow(c, p, termBgSpec())
}

func (a *App) paneBgRow(c *ui.Context, p *theme.Palette, bgSpec paneBgSpec) {
	s := &a.sw
	T := i18n.T
	img := strings.TrimSpace(s.str(bgSpec.imagePath))
	opacity := termBgClampOpacity(s.num(bgSpec.opacityPath))
	stretch := termBgNormalizeStretch(s.str(bgSpec.stretchPath))
	align := termBgNormalizeAlign(s.str(bgSpec.alignPath))

	peerImg := strings.TrimSpace(s.str(bgSpec.peerImagePath))
	peerOp := termBgClampOpacity(s.num(bgSpec.peerOpacity))
	peerStretch := termBgNormalizeStretch(s.str(bgSpec.peerStretch))
	peerAlign := termBgNormalizeAlign(s.str(bgSpec.peerAlign))
	peerDiffers := peerImg != img || math.Abs(peerOp-opacity) > 0.005 || peerStretch != stretch || peerAlign != align

	var bm *ui.Bitmap
	if img != "" && !webBuild {
		bm = tcBgBitmap(img, func() { a.update(func() {}) })
	}

	imageControl := func() {
		if img != "" && bm != nil {
			preview := termBgLayer{bm: bm, opacity: float32(opacity), stretch: stretch, align: align}
			box := ui.Box(c.Key(bgSpec.keyPrefix+"-thumb")).Size(44, 28).Radius(radiusSm).Border(sgRule, p.Border).Background(p.Background).Clip()
			box.Draw(func(pt *ui.Painter, r ui.Rect) {
				termBgPaint(pt, r, preview)
			})
		}
		if !webBuild {
			label := T("settings.themeEditor.backgroundChoose", "Choose Image…")
			if img != "" {
				label = T("settings.themeEditor.backgroundChange", "Change…")
			}
			if mgBtn(c.Key(bgSpec.keyPrefix+"-choose"), p, btnOpt{V: btnOutlineSm, Icon: siTcUpload, Label: label}).Clicked() {
				a.paneBgPick(bgSpec.imagePath)
			}
		}
		if img != "" {
			if mgBtn(c.Key(bgSpec.keyPrefix+"-remove"), p, btnOpt{V: btnDanger, Sm: true, Icon: siTcTrash2, Label: T("settings.themeEditor.backgroundRemove", "Remove")}).Clicked() {
				s.set(bgSpec.imagePath, "")
			}
		}
		a.paneBgImporterControl(c, p, bgSpec)
		if img != "" && peerDiffers {
			if mgBtn(c.Key(bgSpec.keyPrefix+"-"+bgSpec.syncKey), p, btnOpt{V: btnOutlineSm, Label: bgSpec.syncLabel}).Clicked() {
				s.set(bgSpec.peerImagePath, img)
				s.set(bgSpec.peerOpacity, math.Round(opacity*100)/100)
				s.set(bgSpec.peerStretch, stretch)
				s.set(bgSpec.peerAlign, align)
				a.showSuccess(bgSpec.syncToast, "")
			}
		}
	}

	opacityControl := func() {
		v := opacity
		ui.Column(c).Width(140).Children(func() {
			if netSSlider(c, p, bgSpec.keyPrefix+"-opacity", T("settings.ui.terminalBgOpacity", "Opacity"), &v, 0, 1, 0.05) {
				s.set(bgSpec.opacityPath, math.Round(v*100)/100)
			}
		})
		ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(v*100)))).FontSize(textSm).LineHeight(lhSm).
			FontFeatures("tnum").TextColor(p.MutedForeground).Width(42).TextAlign(ui.End)
	}

	fitControl := func() {
		if v, ok := sSegmented(c, p, bgSpec.keyPrefix+"-fit", stretch, termBgFitOptions()); ok {
			s.set(bgSpec.stretchPath, v)
		}
	}

	alignControl := func() {
		if v, ok := s.rowSelect(c, p, bgSpec.keyPrefix+"-align", align, termBgAlignOptions()); ok {
			s.set(bgSpec.alignPath, v)
		}
	}

	coverLabel := T("settings.ui.terminalBgCoverSidebar", "Cover Sidebar")
	coverControl := func() {
		if sSwitch(c.Key(bgSpec.keyPrefix+"-cover-sidebar"), p, coverLabel, s.on(bgCoverSidebarPath)) {
			s.set(bgCoverSidebarPath, !s.on(bgCoverSidebarPath))
		}
	}

	if a2Anc.reveal && bgSpec.anchors[a2Anc.id] {
		sAdvOpen[bgSpec.foldKey] = true
	}
	open := sAdvOpen[bgSpec.foldKey]
	summary := termBgSummary(img, opacity, stretch, align)

	rowSpec := sRowSpec{
		title: bgSpec.title,
		reset: a.paneBgParentReset(bgSpec, img),
		control: func() {
			ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Children(func() {
				if img != "" && bm != nil {
					preview := termBgLayer{bm: bm, opacity: float32(opacity), stretch: stretch, align: align}
					box := ui.Box(c.Key(bgSpec.keyPrefix+"-thumb-parent")).Size(36, 22).Radius(radiusSm).Border(sgRule, p.Border).Background(p.Background).Clip()
					box.Draw(func(pt *ui.Painter, r ui.Rect) {
						termBgPaint(pt, r, preview)
					})
				}
				b := ui.ButtonBase(c.Key(bgSpec.keyPrefix+"-toggle")).Height(26).Gap(sgIconX).Padding(0, sgIconX).Radius(radiusSm).
					AlignItems(ui.Center).Label(bgSpec.title + ", " + summary)
				fg := p.MutedForeground
				if b.Hovered() || open {
					fg = p.Foreground
				}
				fg = fadeColor(b, fgKey{}, fg, hoverDuration)
				deg := float32(-90)
				if open {
					deg = 0
				}
				deg = b.AnimateWith(advChevKey{}, deg, hoverDuration, a2PulseEase)
				b.Children(func() {
					ui.Text(c, summary).FontSize(textSm).LineHeight(lhSm).FontFeatures("tnum").TextColor(fg)
					ui.Icon(c, siChevronDown).Size(13, 13).TextColor(fg).Rotate(deg)
				})
				if b.Clicked() || sTakeEnter() {
					sAdvOpen[bgSpec.foldKey] = !open
					c.Invalidate()
				}
			})
		},
	}

	if open && sCap == nil {
		rowSpec.below = func() {
			ui.Column(c.Key(bgSpec.keyPrefix+"-sub")).Margin(sgStep4, 0, sgStep2, 0).Radius(radiusMd).
				Border(sgRule, p.Border).Background(p.Muted.Alpha(0.45)).Children(func() {
				a2Mark(c, p, bgSpec.anchorPrefix+"-image", termBgSubRow(
					c, p, bgSpec.keyPrefix+"-image", T("settings.ui.terminalBgSubImage", "Image"), true, nil, imageControl,
				))
				if img == "" {
					return
				}
				a2Mark(c, p, bgSpec.anchorPrefix+"-opacity", termBgSubRow(
					c, p, bgSpec.keyPrefix+"-opacity", T("settings.ui.terminalBgSubOpacity", "Opacity"), false, s.resetFor(bgSpec.opacityPath), opacityControl,
				))
				a2Mark(c, p, bgSpec.anchorPrefix+"-fit", termBgSubRow(
					c, p, bgSpec.keyPrefix+"-fit", T("settings.ui.terminalBgSubFit", "Fit"), false, s.resetFor(bgSpec.stretchPath), fitControl,
				))
				if stretch != "fill" {
					a2Mark(c, p, bgSpec.anchorPrefix+"-align", termBgSubRow(
						c, p, bgSpec.keyPrefix+"-align", T("settings.ui.terminalBgSubAlign", "Alignment"), false, s.resetFor(bgSpec.alignPath), alignControl,
					))
				}
				a2Mark(c, p, bgSpec.anchorPrefix+"-cover-sidebar", termBgSubRow(
					c, p, bgSpec.keyPrefix+"-cover-sidebar", coverLabel, false, s.resetFor(bgCoverSidebarPath), coverControl,
				))
			})
		}
	}

	a2Mark(c, p, bgSpec.anchorPrefix, sRowOf(c.Key(bgSpec.keyPrefix), p, rowSpec))

	// Index child rows for settingsCapture / command palette search regardless of fold state.
	if sCap != nil {
		a2Mark(c, p, bgSpec.anchorPrefix+"-image", sRowOf(c.Key(bgSpec.keyPrefix+"-image-cap"), p, sRowSpec{
			title:   T("settings.ui.terminalBgSubImage", "Image"),
			desc:    T("settings.ui.terminalBgImportMenu", "Import from Other Terminal"),
			reset:   s.resetFor(bgSpec.imagePath),
			control: imageControl,
		}))
		a2Mark(c, p, bgSpec.anchorPrefix+"-opacity", sRowOf(c.Key(bgSpec.keyPrefix+"-opacity-cap"), p, sRowSpec{
			title:   T("settings.ui.terminalBgSubOpacity", "Opacity"),
			reset:   s.resetFor(bgSpec.opacityPath),
			control: opacityControl,
		}))
		a2Mark(c, p, bgSpec.anchorPrefix+"-fit", sRowOf(c.Key(bgSpec.keyPrefix+"-fit-cap"), p, sRowSpec{
			title:   T("settings.ui.terminalBgSubFit", "Fit"),
			reset:   s.resetFor(bgSpec.stretchPath),
			control: fitControl,
		}))
		a2Mark(c, p, bgSpec.anchorPrefix+"-align", sRowOf(c.Key(bgSpec.keyPrefix+"-align-cap"), p, sRowSpec{
			title:   T("settings.ui.terminalBgSubAlign", "Alignment"),
			reset:   s.resetFor(bgSpec.alignPath),
			control: alignControl,
		}))
		a2Mark(c, p, bgSpec.anchorPrefix+"-cover-sidebar", sRowOf(c.Key(bgSpec.keyPrefix+"-cover-sidebar-cap"), p, sRowSpec{
			title:   coverLabel,
			reset:   s.resetFor(bgCoverSidebarPath),
			control: coverControl,
		}))
	}
}

func (a *App) paneBgPick(targetPath string) {
	if webBuild || a.win == nil {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  win,
			Filters: []mygo.FileFilter{{Name: "Images", Extensions: tcBgExtensions}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		dst, err := termBgImport(paths[0])
		a.update(func() {
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.sw.set(targetPath, dst)
		})
	}()
}
