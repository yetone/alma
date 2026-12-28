package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func approxEq(a, b float32) bool { return math.Abs(float64(a-b)) < 0.01 }

func mustJSONStr(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal %q: %v", s, err)
	}
	return string(b)
}

func TestTermBgRects(t *testing.T) {
	dst := ui.Rect{X: 10, Y: 20, W: 200, H: 100}
	aligns := map[string][2]float32{
		"center":      {0.5, 0.5},
		"left":        {0, 0.5},
		"top":         {0.5, 0},
		"right":       {1, 0.5},
		"bottom":      {0.5, 1},
		"topLeft":     {0, 0},
		"topRight":    {1, 0},
		"bottomLeft":  {0, 1},
		"bottomRight": {1, 1},
	}

	// Zero-size guards.
	for _, tc := range []struct {
		iw, ih float32
		r      ui.Rect
	}{
		{0, 100, dst},
		{100, 0, dst},
		{100, 100, ui.Rect{W: 0, H: 100}},
		{100, 100, ui.Rect{W: 100, H: 0}},
	} {
		if _, _, ok := termBgRects(tc.iw, tc.ih, tc.r, "uniformToFill", "center"); ok {
			t.Errorf("expected ok=false for %vx%v in %+v", tc.iw, tc.ih, tc.r)
		}
	}

	// All 4 stretch modes x all 9 alignments.
	for align, frac := range aligns {
		ax, ay := frac[0], frac[1]

		// fill: ignores alignment, always maps full source to full dst.
		src, draw, ok := termBgRects(400, 400, dst, "fill", align)
		if !ok || src != (ui.Rect{W: 400, H: 400}) || draw != dst {
			t.Fatalf("fill/%s: src=%+v draw=%+v ok=%v", align, src, draw, ok)
		}

		// uniformToFill (cover): square 400x400 into 200x100 crops vertically to 400x200.
		src, draw, ok = termBgRects(400, 400, dst, "uniformToFill", align)
		wantSrcY := float32(200) * ay
		if !ok || draw != dst || !approxEq(src.X, 0) || !approxEq(src.Y, wantSrcY) || !approxEq(src.W, 400) || !approxEq(src.H, 200) {
			t.Fatalf("uniformToFill/%s: src=%+v draw=%+v (want src.Y=%v)", align, src, draw, wantSrcY)
		}

		// uniform (contain): square 400x400 into 200x100 fits to 100x100 inside dst.
		src, draw, ok = termBgRects(400, 400, dst, "uniform", align)
		wantDrawX := dst.X + 100*ax
		if !ok || src != (ui.Rect{W: 400, H: 400}) || !approxEq(draw.X, wantDrawX) || !approxEq(draw.Y, dst.Y) || !approxEq(draw.W, 100) || !approxEq(draw.H, 100) {
			t.Fatalf("uniform/%s: src=%+v draw=%+v (want draw.X=%v)", align, src, draw, wantDrawX)
		}

		// none (smaller image 50x40 inside 200x100): positioned without scaling.
		src, draw, ok = termBgRects(50, 40, dst, "none", align)
		wantX := dst.X + 150*ax
		wantY := dst.Y + 60*ay
		if !ok || src != (ui.Rect{W: 50, H: 40}) || !approxEq(draw.X, wantX) || !approxEq(draw.Y, wantY) || !approxEq(draw.W, 50) || !approxEq(draw.H, 40) {
			t.Fatalf("none(small)/%s: src=%+v draw=%+v (want %v,%v)", align, src, draw, wantX, wantY)
		}

		// none (larger image 400x300 inside 200x100): clipped to dst bounds.
		src, draw, ok = termBgRects(400, 300, dst, "none", align)
		if !ok || draw != dst || !approxEq(src.X, 200*ax) || !approxEq(src.Y, 200*ay) || !approxEq(src.W, 200) || !approxEq(src.H, 100) {
			t.Fatalf("none(large)/%s: src=%+v draw=%+v", align, src, draw)
		}
	}

	// Normalization of case and unknown values.
	if got := termBgNormalizeStretch("UNIFORM"); got != "uniform" {
		t.Errorf("stretch = %q, want uniform", got)
	}
	if got := termBgNormalizeStretch("bogus"); got != "uniformToFill" {
		t.Errorf("stretch fallback = %q, want uniformToFill", got)
	}
	if got := termBgNormalizeAlign("TOPLEFT"); got != "topLeft" {
		t.Errorf("align = %q, want topLeft", got)
	}
	if got := termBgNormalizeAlign("bogus"); got != "center" {
		t.Errorf("align fallback = %q, want center", got)
	}
}

func TestWTStripJSONC(t *testing.T) {
	input := "\xef\xbb\xbf{\n" +
		"  // line comment with \"quote\"\n" +
		"  \"url\": \"https://example.com/a//b/*c*/\", /* block\n" +
		"     comment */ \"note\": \"escaped \\\"quote\\\" and trailing,}\",\n" +
		"  \"arr\": [1, 2, /* c */ ],\n" +
		"}\n"
	clean := wtStripJSONC(input)
	var m map[string]any
	if err := json.Unmarshal(clean, &m); err != nil {
		t.Fatalf("unmarshal stripped JSONC failed: %v\nclean=%s", err, clean)
	}
	if got := m["url"]; got != "https://example.com/a//b/*c*/" {
		t.Errorf("url = %q", got)
	}
	if got := m["note"]; got != "escaped \"quote\" and trailing,}" {
		t.Errorf("note = %q", got)
	}
}

func TestWTParseSettings(t *testing.T) {
	// Matches the real Windows Terminal profile layout from the spec:
	// profiles.defaults supplies background fields, defaultProfile overrides font.
	sample := `{
  // Windows Terminal settings
  "defaultProfile": "{61c54bbd-c2c6-5271-96e7-009a87ff44bf}",
  "profiles": {
    "defaults": {
      "backgroundImage": "%USERPROFILE%\\Pictures\\wall.jpg",
      "backgroundImageAlignment": "center",
      "backgroundImageOpacity": 0.25,
      "backgroundImageStretchMode": "uniformToFill",
      "colorScheme": "One Half Dark",
      "font": { "face": "Hack NF", "size": 16, },
    },
    "list": [
      {
        "guid": "{61c54bbd-c2c6-5271-96e7-009a87ff44bf}",
        "name": "Windows PowerShell7",
        "font": { "face": "Hack Nerd Font", "size": 12 },
      },
    ],
  },
}`
	prof, err := wtParseBgSettings([]byte(sample))
	if err != nil {
		t.Fatalf("wtParseBgSettings: %v", err)
	}
	if prof.ImagePath != `%USERPROFILE%\Pictures\wall.jpg` {
		t.Errorf("ImagePath = %q", prof.ImagePath)
	}
	if !prof.HasOpacity || prof.Opacity != 0.25 {
		t.Errorf("Opacity = %v (has=%v), want 0.25", prof.Opacity, prof.HasOpacity)
	}
	if prof.StretchMode != "uniformToFill" || prof.Alignment != "center" {
		t.Errorf("Stretch=%q Align=%q", prof.StretchMode, prof.Alignment)
	}

	// Default profile under profiles.defaultProfile + name fallback + omitted opacity.
	winDrive := "C:" + `\`
	winBg := winDrive + "bg.png"
	byName := `{
		"profiles": {
			"defaultProfile": "pwsh",
			"list": [{
				"name": "pwsh",
				"backgroundImage": ` + mustJSONStr(t, winBg) + `,
				"backgroundImageStretchMode": "uniform",
				"backgroundImageAlignment": "bottomRight",
				"font": { "face": "Ignored Font", "size": 40 }
			}]
		}
	}`
	p2, err := wtParseBgSettings([]byte(byName))
	if err != nil {
		t.Fatalf("byName: %v", err)
	}
	if p2.HasOpacity {
		t.Errorf("expected HasOpacity=false when omitted")
	}
	if p2.StretchMode != "uniform" || p2.Alignment != "bottomRight" {
		t.Errorf("unexpected p2: %+v", p2)
	}

	// Reject desktopWallpaper and unsupported URI schemes cleanly.
	for _, tc := range []struct {
		name, img string
		want      error
	}{
		{"desktopWallpaper", "desktopWallpaper", errWtDesktopWallpaper},
		{"ms-appx", "ms-appx:///ProfileIcons/pwsh.png", errWtUnsupportedImageURI},
		{"https", "https://example.com/bg.png", errWtUnsupportedImageURI},
	} {
		raw := `{"profiles":{"defaults":{"backgroundImage":"` + tc.img + `"}}}`
		if _, err := wtParseBgSettings([]byte(raw)); !errors.Is(err, tc.want) {
			t.Errorf("%s: err=%v, want %v", tc.name, err, tc.want)
		}
	}

	// Env var expansion and standard WT paths.
	userDir := winDrive + `Users\demo`
	localAppData := userDir + `\AppData\Local`
	env := envOf(map[string]string{
		"USERPROFILE":  userDir,
		"LOCALAPPDATA": localAppData,
	})
	if got := wtExpandEnv(`%USERPROFILE%\pic.png`, env, "windows"); got != userDir+`\pic.png` {
		t.Errorf("expand %%USERPROFILE%% = %q", got)
	}
	if got := wtExpandEnv(`~/pic.png`, env, "windows"); got != userDir+`/pic.png` {
		t.Errorf("expand ~ = %q", got)
	}
	paths := wtSettingsPaths(env)
	if len(paths) != 3 || !strings.Contains(paths[0], "Microsoft.WindowsTerminal_8wekyb3d8bbwe") ||
		!strings.Contains(paths[1], "Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe") ||
		!strings.Contains(paths[2], `Microsoft\Windows Terminal\settings.json`) {
		t.Fatalf("unexpected WT paths: %q", paths)
	}
}

func TestTermBgImport(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)

	src := filepath.Join(t.TempDir(), "wall.png")
	if err := os.WriteFile(src, makeTestPNG(t, 16, 12, color.RGBA{255, 0, 0, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	dst1, err := termBgImport(src)
	if err != nil {
		t.Fatalf("termBgImport: %v", err)
	}
	if !strings.Contains(dst1, "terminal-backgrounds") || filepath.Ext(dst1) != ".png" {
		t.Fatalf("unexpected dst: %q", dst1)
	}
	// Content-addressed dedup.
	src2 := filepath.Join(t.TempDir(), "copy.png")
	if err := os.WriteFile(src2, makeTestPNG(t, 16, 12, color.RGBA{255, 0, 0, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	dst2, err := termBgImport(src2)
	if err != nil || dst2 != dst1 {
		t.Fatalf("dedup failed: dst1=%q dst2=%q err=%v", dst1, dst2, err)
	}
	// Reject unsupported extension.
	badExt := filepath.Join(t.TempDir(), "bad.txt")
	_ = os.WriteFile(badExt, []byte("hi"), 0o644)
	if _, err := termBgImport(badExt); err == nil {
		t.Error("expected error for .txt")
	}
	// Reject corrupt PNG bytes.
	badPNG := filepath.Join(t.TempDir(), "corrupt.png")
	_ = os.WriteFile(badPNG, []byte("not a png"), 0o644)
	if _, err := termBgImport(badPNG); err == nil {
		t.Error("expected error for corrupt png")
	}
}

func TestTermBgImporterSlotsAndBgOnlyImport(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)

	prevOverride := termBgImporterSlotsOverride
	prevWtPath := termBgWtPathOverride
	prevWtShow := termBgWtShowOverride
	t.Cleanup(func() {
		termBgImporterSlotsOverride = prevOverride
		termBgWtPathOverride = prevWtPath
		termBgWtShowOverride = prevWtShow
	})
	termBgImporterSlotsOverride = nil

	slots := termBgAllImporterSlots()
	gotSupport := map[string]bool{}
	for _, sl := range slots {
		gotSupport[sl.ID] = sl.Supported
	}
	if !gotSupport["windows-terminal"] {
		t.Fatalf("expected windows-terminal slot Supported=true, got %+v", gotSupport)
	}
	for _, reserved := range []string{"wezterm", "kitty", "iterm2", "alacritty"} {
		sup, ok := gotSupport[reserved]
		if !ok {
			t.Errorf("missing reserved slot %q in termBgAllImporterSlots", reserved)
		} else if sup {
			t.Errorf("reserved slot %q must have Supported=false", reserved)
		}
	}

	// Background-only import must leave terminal.fontFamily & terminal.fontSize untouched.
	bgFile := filepath.Join(t.TempDir(), "wt-wall.png")
	if err := os.WriteFile(bgFile, makeTestPNG(t, 12, 10, color.RGBA{40, 120, 220, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	wtCfg := filepath.Join(t.TempDir(), "settings.json")
	wtJSON := `{
		"defaultProfile": "{11111111-1111-1111-1111-111111111111}",
		"profiles": {
			"defaults": {
				"backgroundImage": ` + mustJSONStr(t, bgFile) + `,
				"backgroundImageOpacity": 0.35,
				"backgroundImageStretchMode": "uniform",
				"backgroundImageAlignment": "topRight",
				"font": { "face": "Should Be Ignored", "size": 22 }
			},
			"list": [{
				"guid": "{11111111-1111-1111-1111-111111111111}",
				"name": "pwsh",
				"font": { "face": "Also Ignored", "size": 19 }
			}]
		}
	}`
	if err := os.WriteFile(wtCfg, []byte(wtJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	show := true
	termBgWtShowOverride = &show
	termBgWtPathOverride = func() string { return wtCfg }

	sh := newSettingsHarness(t, "ui", 4200)
	s := &sh.a.sw
	s.set("terminal.fontFamily", "Alma Original Mono")
	s.set("terminal.fontSize", float64(14))

	if err := sh.a.termBgImportFromNow("windows-terminal"); err != nil {
		t.Fatalf("termBgImportFromNow: %v", err)
	}
	if s.str(termBgImagePath) == "" {
		t.Fatalf("expected background image to be imported")
	}
	if s.num(termBgOpacityPath) != 0.35 || s.str(termBgStretchPath) != "uniform" || s.str(termBgAlignPath) != "topRight" {
		t.Fatalf("unexpected imported bg values: op=%v stretch=%q align=%q",
			s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
	}
	if s.str("terminal.fontFamily") != "Alma Original Mono" || s.num("terminal.fontSize") != 14 {
		t.Fatalf("importer must NOT touch fonts: family=%q size=%v",
			s.str("terminal.fontFamily"), s.num("terminal.fontSize"))
	}

	// WT config with font settings only and NO backgroundImage must return errWtBackgroundImageUnset.
	fontOnlyCfg := filepath.Join(t.TempDir(), "font-only.json")
	fontOnlyJSON := `{"profiles":{"defaults":{"font":{"face":"Hack Nerd Font","size":16}}}}`
	if err := os.WriteFile(fontOnlyCfg, []byte(fontOnlyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	termBgWtPathOverride = func() string { return fontOnlyCfg }
	if err := sh.a.termBgImportFromNow("windows-terminal"); !errors.Is(err, errWtBackgroundImageUnset) {
		t.Fatalf("expected errWtBackgroundImageUnset, got %v", err)
	}
}

func TestTermBgMultiImporterAdaptiveUI(t *testing.T) {
	countText := func(texts []string, want string) int {
		n := 0
		for _, txt := range texts {
			if txt == want {
				n++
			}
		}
		return n
	}

	// Subtest 1: single active importer (Windows Terminal only) still uses the
	// unified "Import from Other Terminal" dropdown with no dummy empty item.
	t.Run("single-slot", func(t *testing.T) {
		cfg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", cfg)
		t.Setenv("HOME", cfg)

		prevOverride := termBgImporterSlotsOverride
		prevOpen := sAdvOpen[termBgFoldKey]
		t.Cleanup(func() {
			termBgImporterSlotsOverride = prevOverride
			sAdvOpen[termBgFoldKey] = prevOpen
		})

		bg1 := filepath.Join(t.TempDir(), "wt-bg.png")
		if err := os.WriteFile(bg1, makeTestPNG(t, 12, 10, color.RGBA{40, 120, 220, 255}), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg1 := filepath.Join(t.TempDir(), "settings.json")
		wtJSON := `{
			"defaultProfile": "{11111111-1111-1111-1111-111111111111}",
			"profiles": {
				"defaults": {
					"backgroundImage": ` + mustJSONStr(t, bg1) + `,
					"backgroundImageOpacity": 0.35,
					"backgroundImageStretchMode": "uniform",
					"backgroundImageAlignment": "topRight",
					"font": { "face": "Should Be Ignored", "size": 22 }
				},
				"list": [{
					"guid": "{11111111-1111-1111-1111-111111111111}",
					"name": "pwsh",
					"font": { "face": "Also Ignored", "size": 19 }
				}]
			}
		}`
		if err := os.WriteFile(cfg1, []byte(wtJSON), 0o644); err != nil {
			t.Fatal(err)
		}

		termBgImporterSlotsOverride = []termBgImporterSlot{
			{
				ID:         "windows-terminal",
				Name:       "Windows Terminal",
				Supported:  true,
				DetectPath: func() string { return cfg1 },
				Parse:      wtParseBgSettings,
			},
		}

		sAdvOpen[termBgFoldKey] = true
		sh := newSettingsHarness(t, "ui", 4200)
		s := &sh.a.sw
		s.set("terminal.fontFamily", "Keep Single Font")
		s.set("terminal.fontSize", float64(14))
		sh.frames(10)

		if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
			t.Fatalf("grid violations (single-slot closed): %v", l.Bad)
		}
		if sh.tt.HasText("Import from Windows Terminal") {
			t.Fatalf("expected unified dropdown instead of standalone WT button: %q", sh.tt.Texts())
		}
		beforeTexts := sh.tt.Texts()
		beforeTrigCount := countText(beforeTexts, "Import from Other Terminal")
		if beforeTrigCount == 0 {
			t.Fatalf("expected 'Import from Other Terminal' dropdown trigger: %q", beforeTexts)
		}

		if err := sh.tt.Click("Import from Other Terminal"); err != nil {
			t.Fatalf("failed to click 'Import from Other Terminal' trigger: %v", err)
		}
		sh.frames(6)
		texts := sh.tt.Texts()
		if got := countText(texts, "Import from Other Terminal"); got != beforeTrigCount {
			t.Fatalf("expected no duplicate trigger text inside popup menu (closed=%d open=%d); texts=%q", beforeTrigCount, got, texts)
		}
		if !sh.tt.HasText("Windows Terminal") {
			t.Fatalf("expected 'Windows Terminal' option in popup menu: %q", texts)
		}
		if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
			t.Fatalf("grid violations (single-slot open): %v", l.Bad)
		}

		if err := sh.tt.Click("Windows Terminal"); err != nil {
			t.Fatalf("failed to pick Windows Terminal option: %v; texts=%q", err, texts)
		}
		deadline := time.Now().Add(2 * time.Second)
		for s.str(termBgImagePath) == "" && time.Now().Before(deadline) {
			sh.frames(1)
			time.Sleep(10 * time.Millisecond)
		}
		if s.str(termBgImagePath) == "" {
			t.Fatalf("expected WT background import to set %s (toasts=%+v)", termBgImagePath, sh.a.toasts)
		}
		if s.num(termBgOpacityPath) != 0.35 || s.str(termBgStretchPath) != "uniform" || s.str(termBgAlignPath) != "topRight" {
			t.Fatalf("unexpected WT imported values: op=%v stretch=%q align=%q",
				s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
		}
		if s.str("terminal.fontFamily") != "Keep Single Font" || s.num("terminal.fontSize") != 14 {
			t.Fatalf("single-slot importer must NOT overwrite fonts: family=%q size=%v",
				s.str("terminal.fontFamily"), s.num("terminal.fontSize"))
		}
		if gotToast := sh.a.toasts; len(gotToast) == 0 || !strings.Contains(gotToast[len(gotToast)-1].title, "Imported background from Windows Terminal") {
			t.Fatalf("expected success toast 'Imported background from Windows Terminal', got %+v", gotToast)
		}
	})

	// Subtest 2: multiple active importers (Windows Terminal + kitty).
	t.Run("multi-slot", func(t *testing.T) {
		cfg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", cfg)
		t.Setenv("HOME", cfg)

		prevOverride := termBgImporterSlotsOverride
		prevOpen := sAdvOpen[termBgFoldKey]
		t.Cleanup(func() {
			termBgImporterSlotsOverride = prevOverride
			sAdvOpen[termBgFoldKey] = prevOpen
		})

		bg2 := filepath.Join(t.TempDir(), "kitty-bg.png")
		if err := os.WriteFile(bg2, makeTestPNG(t, 10, 10, color.RGBA{10, 200, 120, 255}), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg1 := filepath.Join(t.TempDir(), "wt.json")
		cfg2 := filepath.Join(t.TempDir(), "kitty.conf")
		_ = os.WriteFile(cfg1, []byte(`{}`), 0o644)
		_ = os.WriteFile(cfg2, []byte(bg2), 0o644)

		termBgImporterSlotsOverride = []termBgImporterSlot{
			{
				ID:         "windows-terminal",
				Name:       "Windows Terminal",
				Supported:  true,
				DetectPath: func() string { return cfg1 },
				Parse:      wtParseBgSettings,
			},
			{
				ID:         "kitty",
				Name:       "kitty",
				Supported:  true,
				DetectPath: func() string { return cfg2 },
				Parse: func(data []byte) (termBgImported, error) {
					return termBgImported{
						ImagePath:   strings.TrimSpace(string(data)),
						StretchMode: "uniform",
						Alignment:   "bottomLeft",
					}, nil
				},
			},
		}

		sAdvOpen[termBgFoldKey] = true
		sh := newSettingsHarness(t, "ui", 4200)
		s := &sh.a.sw
		s.set("terminal.fontFamily", "Keep This Font")
		s.set("terminal.fontSize", float64(13))
		sh.frames(10)

		if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
			t.Fatalf("grid violations (multi-slot closed): %v", l.Bad)
		}
		if sh.tt.HasText("Import from Windows Terminal") {
			t.Fatalf("expected multi-importer selector instead of standalone WT button")
		}
		beforeTexts := sh.tt.Texts()
		beforeTrigCount := countText(beforeTexts, "Import from Other Terminal")
		if beforeTrigCount == 0 {
			t.Fatalf("expected 'Import from Other Terminal' selector in expanded Image row: %q", beforeTexts)
		}

		if err := sh.tt.Click("Import from Other Terminal"); err != nil {
			t.Fatalf("failed to click 'Import from Other Terminal' selector: %v", err)
		}
		sh.frames(6)
		texts := sh.tt.Texts()
		if got := countText(texts, "Import from Other Terminal"); got != beforeTrigCount {
			t.Fatalf("expected no duplicate trigger text inside popup menu (closed=%d open=%d); texts=%q", beforeTrigCount, got, texts)
		}
		if !sh.tt.HasText("Windows Terminal") || !sh.tt.HasText("kitty") {
			t.Fatalf("expected both Windows Terminal and kitty options in popup menu: %q", texts)
		}
		if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
			t.Fatalf("grid violations (multi-slot open): %v", l.Bad)
		}

		if err := sh.tt.Click("kitty"); err != nil {
			t.Fatalf("failed to pick kitty option: %v; texts=%q", err, texts)
		}
		deadline := time.Now().Add(2 * time.Second)
		for s.str(termBgImagePath) == "" && time.Now().Before(deadline) {
			sh.frames(1)
			time.Sleep(10 * time.Millisecond)
		}
		if s.str(termBgImagePath) == "" {
			t.Fatalf("expected kitty background import to set %s (toasts=%+v)", termBgImagePath, sh.a.toasts)
		}
		// Omitted HasOpacity defaults to 1.0 per spec.
		if s.num(termBgOpacityPath) != 1.0 || s.str(termBgStretchPath) != "uniform" || s.str(termBgAlignPath) != "bottomLeft" {
			t.Fatalf("unexpected kitty imported values: op=%v stretch=%q align=%q",
				s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
		}
		if s.str("terminal.fontFamily") != "Keep This Font" || s.num("terminal.fontSize") != 13 {
			t.Fatalf("multi-importer must NOT overwrite fonts")
		}
		if gotToast := sh.a.toasts; len(gotToast) == 0 || !strings.Contains(gotToast[len(gotToast)-1].title, "Imported background from kitty") {
			t.Fatalf("expected success toast 'Imported background from kitty', got %+v", gotToast)
		}
	})
}

func TestTermBgSettingsDefaultsResetAndUI(t *testing.T) {
	// Defaults and reset registration.
	for _, path := range []string{termBgImagePath, termBgOpacityPath, termBgStretchPath, termBgAlignPath} {
		if _, ok := settingsDefaults[path]; !ok {
			t.Errorf("settingsDefaults missing %q", path)
		}
		if !slices.Contains(settingsResetPaths["ui"], path) {
			t.Errorf("settingsResetPaths[ui] missing %q", path)
		}
	}

	prevOpen := sAdvOpen[termBgFoldKey]
	prevReveal := a2Anc
	t.Cleanup(func() {
		sAdvOpen[termBgFoldKey] = prevOpen
		a2Anc = prevReveal
	})
	delete(sAdvOpen, termBgFoldKey)

	sh := newSettingsHarness(t, "ui", 4200)
	s := &sh.a.sw
	sh.frames(15)

	// Default collapsed state: single Background row showing "None"; child rows hidden.
	if !sh.tt.HasText("Background") || !sh.tt.HasText("None") {
		t.Fatalf("Background collapsed row missing: %q", sh.tt.Texts())
	}
	for _, hidden := range []string{"Image", "Opacity", "Fit", "Alignment"} {
		if sh.tt.HasText(hidden) {
			t.Fatalf("%q should be hidden while Background is collapsed", hidden)
		}
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations while collapsed (empty): %v", l.Bad)
	}

	// Unfold Background while img == "" => Image appears; Opacity/Fit/Alignment stay hidden.
	if err := sh.tt.Click("Background, None"); err != nil {
		t.Fatalf("failed to toggle Background open: %v; texts=%q", err, sh.tt.Texts())
	}
	sh.frames(15)
	if !sh.tt.HasText("Image") {
		t.Fatalf("Image sub-row missing after expanding Background: %q", sh.tt.Texts())
	}
	for _, hidden := range []string{"Opacity", "Fit", "Alignment"} {
		if sh.tt.HasText(hidden) {
			t.Fatalf("%q should be hidden when no image is set", hidden)
		}
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations while expanded (empty): %v", l.Bad)
	}

	// Set an image => Opacity, Fit, and Alignment appear inside the expanded sub-panel.
	tmpImg := filepath.Join(t.TempDir(), "bg.png")
	if err := os.WriteFile(tmpImg, makeTestPNG(t, 8, 8, color.RGBA{0, 120, 255, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	s.set(termBgImagePath, tmpImg)
	s.set(termBgOpacityPath, 0.5)
	s.set(termBgStretchPath, "uniform")
	s.set(termBgAlignPath, "bottomRight")
	sh.frames(15)

	for _, shown := range []string{"Image", "Opacity", "Fit", "Alignment", "50%", "50% · Contain · Bottom Right"} {
		if !sh.tt.HasText(shown) {
			t.Fatalf("%q missing after setting image: %q", shown, sh.tt.Texts())
		}
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations while expanded (with image): %v", l.Bad)
	}

	// Alignment hides when Fit is Fill.
	s.set(termBgStretchPath, "fill")
	sh.frames(10)
	if sh.tt.HasText("Alignment") {
		t.Fatalf("Alignment should hide when Fit is Fill")
	}

	// Collapse again => summary stays visible while child rows hide; grid stays clean.
	s.set(termBgStretchPath, "uniform")
	sAdvOpen[termBgFoldKey] = false
	sh.frames(10)
	if !sh.tt.HasText("50% · Contain · Bottom Right") {
		t.Fatalf("expected collapsed summary with align, got %q", sh.tt.Texts())
	}
	for _, hidden := range []string{"Opacity", "Fit", "Alignment"} {
		if sh.tt.HasText(hidden) {
			t.Fatalf("%q should be hidden when Background is collapsed", hidden)
		}
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations while collapsed (with image): %v", l.Bad)
	}

	// Parent reset clears all 4 settings back to defaults.
	reset := sh.a.termBgParentReset(s.str(termBgImagePath))
	if reset == nil {
		t.Fatalf("expected non-nil parent reset when background is configured")
	}
	reset()
	if s.str(termBgImagePath) != "" || s.num(termBgOpacityPath) != termBgOpacityDefault ||
		s.str(termBgStretchPath) != termBgStretchDefault || s.str(termBgAlignPath) != termBgAlignDefault {
		t.Fatalf("parent reset did not clear all 4 keys: img=%q op=%v stretch=%q align=%q",
			s.str(termBgImagePath), s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
	}

	// Reveal targeting a child anchor auto-opens the fold.
	sAdvOpen[termBgFoldKey] = false
	a2Anc.reveal = true
	a2Anc.id = "settings-ui-terminal-bg-opacity"
	sh.frames(5)
	if !sAdvOpen[termBgFoldKey] {
		t.Fatalf("expected reveal targeting child anchor to auto-open terminal-bg fold")
	}
	a2Anc.reveal = false

	// settingsCapture indexes parent and child rows even when collapsed.
	sAdvOpen[termBgFoldKey] = false
	rows := sh.a.settingsCaptureOf(sh.tt, "ui")
	for _, anchor := range []string{
		"settings-ui-terminal-bg",
		"settings-ui-terminal-bg-image",
		"settings-ui-terminal-bg-opacity",
		"settings-ui-terminal-bg-fit",
		"settings-ui-terminal-bg-align",
	} {
		if _, ok := rows[anchor]; !ok {
			t.Errorf("settingsCapture missing anchor %q", anchor)
		}
	}

	// Search finds Background Image.
	found := false
	for _, h := range sh.a.settingsSearch("wallpaper") {
		if h.tab == "ui" && h.anchor == "settings-ui-terminal-bg" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("settingsSearch(wallpaper) did not hit settings-ui-terminal-bg")
	}

	// restoreDefaults("ui") resets all 4 keys back to defaults.
	s.set(termBgImagePath, tmpImg)
	s.set(termBgOpacityPath, 0.7)
	sh.a.restoreDefaults("ui")
	if s.str(termBgImagePath) != "" || s.num(termBgOpacityPath) != termBgOpacityDefault ||
		s.str(termBgStretchPath) != termBgStretchDefault || s.str(termBgAlignPath) != termBgAlignDefault {
		t.Fatalf("restoreDefaults did not reset terminal bg keys: img=%q op=%v stretch=%q align=%q",
			s.str(termBgImagePath), s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
	}
}

func TestTermBgSpacingIsNamed(t *testing.T) {
	for _, bad := range sgLiteralSpacing(t, "term_bg.go") {
		t.Error(bad)
	}
}

func TestTermBgRenderDockAndHerdr(t *testing.T) {
	// Pre-populate tcBgCache with a solid pure red bitmap so painting is synchronous.
	key := filepath.Join(t.TempDir(), "red-test.png")
	bm, err := ui.DecodeBitmap(makeTestPNG(t, 40, 40, color.RGBA{255, 0, 0, 255}))
	if err != nil {
		t.Fatal(err)
	}
	tcBgCache.Lock()
	tcBgCache.bm[key] = bm
	tcBgCache.Unlock()
	t.Cleanup(func() {
		tcBgCache.Lock()
		delete(tcBgCache.bm, key)
		tcBgCache.Unlock()
	})

	a := &App{
		themeSetting: "dark",
		settingsTree: map[string]any{
			"terminal": map[string]any{
				"backgroundImage":            key,
				"backgroundImageOpacity":     0.5,
				"backgroundImageStretchMode": "uniformToFill",
				"backgroundImageAlignment":   "center",
			},
		},
	}

	bg := a.termBgResolved()
	if !bg.active() {
		t.Fatalf("expected active termBgLayer, got %+v", bg)
	}

	// 1. Dock terminal session draw: bgImg=true skips opaque th.bg fill so
	// wallpaper shows through default cells, while explicit ANSI bg stays opaque.
	th := artTermThemeFor(true)
	vt := newVT(20, 6)
	vt.Write([]byte("\x1b[48;2;0;255;0m  \x1b[0m"))
	ss := &artTermSession{vt: vt, bgImg: true}
	var st artTermState
	m := a.artTermMetrics(&st)

	tt := ui.NewTester(func(c *ui.Context) {
		box := ui.Box(c).Fill().Background(th.bg)
		box.Draw(func(pt *ui.Painter, r ui.Rect) {
			termBgPaint(pt, r, bg)
			ss.draw(pt, r, m, th, false, false)
		})
	}, 240, 120)
	tt.SetDark(true)
	tt.Frame()
	img := tt.Image()
	// Row 3 is blank (default bg): should show 50% red blended onto dark #282c34 (R=40 -> ~147).
	emptyPx := img.RGBAAt(180, 90)
	if emptyPx.R < 100 || emptyPx.R <= emptyPx.B+50 {
		t.Errorf("dock terminal empty cell did not show wallpaper: got %v", emptyPx)
	}
	// Cell (0,0) has explicit ANSI green background: must remain green.
	greenPx := img.RGBAAt(2, 4)
	if greenPx.G < 200 || greenPx.R > 40 {
		t.Errorf("dock terminal explicit ANSI bg did not stay opaque green: got %v", greenPx)
	}

	// Negative control: bgImg=false paints opaque th.bg over wallpaper.
	ss.bgImg = false
	tt.Frame()
	coveredPx := tt.Image().RGBAAt(180, 90)
	if math.Abs(float64(coveredPx.R)-float64(th.bg.R)) > 4 {
		t.Errorf("negative control: bgImg=false should cover wallpaper with th.bg (%v), got %v", th.bg, coveredPx)
	}

	// 2. Herdr screen background draw: !painted shows wallpaper, painted covers it.
	var hst hdtScreenState
	pal := theme.For(true)
	ttH := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(pal.Background).Draw(func(pt *ui.Painter, r ui.Rect) {
			paintBg, _, painted := hst.paintColors(pal)
			if painted {
				pt.Fill(r, paintBg, 0)
			} else if bg.active() {
				termBgPaint(pt, r, bg)
			}
		})
	}, 200, 100)
	ttH.SetDark(true)
	ttH.Frame()
	hPx := ttH.Image().RGBAAt(100, 50)
	if hPx.R < 100 || hPx.R <= hPx.B+50 {
		t.Errorf("herdr plain screen did not show wallpaper: got %v", hPx)
	}

	// Painted full-screen TUI covers wallpaper cleanly.
	hst.paintOK = true
	hst.paintBg = herdr.Color{Kind: herdr.ColorRGB, R: 10, G: 20, B: 30}
	ttH.Frame()
	pPx := ttH.Image().RGBAAt(100, 50)
	if math.Abs(float64(pPx.R)-10) > 4 || math.Abs(float64(pPx.B)-30) > 4 {
		t.Errorf("herdr painted TUI should cover wallpaper with rgb(10,20,30), got %v", pPx)
	}
}

func TestChatBgSettingsSyncAndPaint(t *testing.T) {
	// Defaults and reset registration.
	for _, path := range []string{chatBgImagePath, chatBgOpacityPath, chatBgStretchPath, chatBgAlignPath} {
		if _, ok := settingsDefaults[path]; !ok {
			t.Errorf("settingsDefaults missing %q", path)
		}
		if !slices.Contains(settingsResetPaths["ui"], path) {
			t.Errorf("settingsResetPaths[ui] missing %q", path)
		}
	}

	prevChatOpen := sAdvOpen[chatBgFoldKey]
	prevTermOpen := sAdvOpen[termBgFoldKey]
	prevReveal := a2Anc
	t.Cleanup(func() {
		sAdvOpen[chatBgFoldKey] = prevChatOpen
		sAdvOpen[termBgFoldKey] = prevTermOpen
		a2Anc = prevReveal
	})
	delete(sAdvOpen, chatBgFoldKey)
	delete(sAdvOpen, termBgFoldKey)

	sh := newSettingsHarness(t, "ui", 4200)
	s := &sh.a.sw
	sh.frames(12)

	if !sh.tt.HasText("Chat Background") || !sh.tt.HasText("Background") {
		t.Fatalf("expected both Chat Background and Background rows: %q", sh.tt.Texts())
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations while both collapsed: %v", l.Bad)
	}

	// Expand Chat Background and verify grid.
	if err := sh.tt.Click("Chat Background, None"); err != nil {
		t.Fatalf("failed to expand Chat Background: %v; texts=%q", err, sh.tt.Texts())
	}
	sh.frames(12)
	if !sh.tt.HasText("Image") {
		t.Fatalf("Image sub-row missing after expanding Chat Background")
	}
	if sh.tt.HasText("Apply to Terminal") {
		t.Fatalf("Apply to Terminal must stay hidden when chat image is empty")
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations with Chat Background expanded (empty): %v", l.Bad)
	}

	// Set a chat background image -> Apply to Terminal appears and copies all 4 keys.
	tmpImg := filepath.Join(t.TempDir(), "chat-bg.png")
	if err := os.WriteFile(tmpImg, makeTestPNG(t, 12, 12, color.RGBA{255, 40, 40, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	s.set(chatBgImagePath, tmpImg)
	s.set(chatBgOpacityPath, 0.4)
	s.set(chatBgStretchPath, "uniform")
	s.set(chatBgAlignPath, "topLeft")
	sh.frames(12)

	if !sh.tt.HasText("Apply to Terminal") {
		t.Fatalf("expected Apply to Terminal button when chat bg differs from terminal bg: %q", sh.tt.Texts())
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations with Chat Background expanded (with image): %v", l.Bad)
	}
	if err := sh.tt.Click("Apply to Terminal"); err != nil {
		t.Fatalf("click Apply to Terminal failed: %v", err)
	}
	sh.frames(8)
	if s.str(termBgImagePath) != tmpImg || s.num(termBgOpacityPath) != 0.4 ||
		s.str(termBgStretchPath) != "uniform" || s.str(termBgAlignPath) != "topLeft" {
		t.Fatalf("chat->terminal sync failed: img=%q op=%v stretch=%q align=%q",
			s.str(termBgImagePath), s.num(termBgOpacityPath), s.str(termBgStretchPath), s.str(termBgAlignPath))
	}
	if sh.tt.HasText("Apply to Terminal") {
		t.Fatalf("Apply to Terminal should hide once both panes match")
	}
	if got := append(slices.Clone(sh.a.toasts), w7SwToasts.toasts...); len(got) == 0 || !strings.Contains(got[0].title, "Applied background to terminal") && !sh.tt.HasText("Applied background to terminal") {
		t.Fatalf("expected sync-to-terminal toast, got main=%+v sw=%+v", sh.a.toasts, w7SwToasts.toasts)
	}

	// Change terminal bg and sync back via Apply to Chat.
	tmpImg2 := filepath.Join(t.TempDir(), "term-bg.png")
	if err := os.WriteFile(tmpImg2, makeTestPNG(t, 12, 12, color.RGBA{40, 200, 255, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	sAdvOpen[termBgFoldKey] = true
	s.set(termBgImagePath, tmpImg2)
	s.set(termBgOpacityPath, 0.35)
	s.set(termBgStretchPath, "uniformToFill")
	s.set(termBgAlignPath, "bottomRight")
	sh.frames(12)

	if !sh.tt.HasText("Apply to Chat") {
		t.Fatalf("expected Apply to Chat button when terminal bg differs from chat bg: %q", sh.tt.Texts())
	}
	if l := sgMeasure(sh.tt); len(l.Bad) > 0 {
		t.Fatalf("grid violations with both expanded: %v", l.Bad)
	}
	if err := sh.tt.Click("Apply to Chat"); err != nil {
		t.Fatalf("click Apply to Chat failed: %v", err)
	}
	sh.frames(8)
	if s.str(chatBgImagePath) != tmpImg2 || s.num(chatBgOpacityPath) != 0.35 ||
		s.str(chatBgStretchPath) != "uniformToFill" || s.str(chatBgAlignPath) != "bottomRight" {
		t.Fatalf("terminal->chat sync failed: img=%q op=%v stretch=%q align=%q",
			s.str(chatBgImagePath), s.num(chatBgOpacityPath), s.str(chatBgStretchPath), s.str(chatBgAlignPath))
	}
	if got := append(slices.Clone(sh.a.toasts), w7SwToasts.toasts...); len(got) == 0 || !strings.Contains(got[0].title, "Applied background to chat") && !sh.tt.HasText("Applied background to chat") {
		t.Fatalf("expected sync-to-chat toast, got main=%+v sw=%+v", sh.a.toasts, w7SwToasts.toasts)
	}

	// Reveal targeting a chat bg child anchor auto-opens the chat-bg fold.
	sAdvOpen[chatBgFoldKey] = false
	a2Anc.reveal = true
	a2Anc.id = "settings-ui-chat-bg-opacity"
	sh.frames(5)
	if !sAdvOpen[chatBgFoldKey] {
		t.Fatalf("expected reveal targeting chat-bg child anchor to auto-open chat-bg fold")
	}
	a2Anc.reveal = false

	// settingsCapture indexes all chat-bg anchors even when collapsed.
	sAdvOpen[chatBgFoldKey] = false
	rows := sh.a.settingsCaptureOf(sh.tt, "ui")
	for _, anchor := range []string{
		"settings-ui-chat-bg",
		"settings-ui-chat-bg-image",
		"settings-ui-chat-bg-opacity",
		"settings-ui-chat-bg-fit",
		"settings-ui-chat-bg-align",
	} {
		if _, ok := rows[anchor]; !ok {
			t.Errorf("settingsCapture missing anchor %q", anchor)
		}
	}

	// mainpane chatBgPaint renders chat background image directly when configured.
	key := filepath.Join(t.TempDir(), "chat-paint.png")
	bm, err := ui.DecodeBitmap(makeTestPNG(t, 40, 40, color.RGBA{0, 0, 255, 255}))
	if err != nil {
		t.Fatal(err)
	}
	tcBgCache.Lock()
	tcBgCache.bm[key] = bm
	tcBgCache.Unlock()
	t.Cleanup(func() {
		tcBgCache.Lock()
		delete(tcBgCache.bm, key)
		tcBgCache.Unlock()
	})
	a := &App{
		themeSetting: "dark",
		settingsTree: map[string]any{
			"ui": map[string]any{
				"chatBackgroundImage":            key,
				"chatBackgroundImageOpacity":     0.5,
				"chatBackgroundImageStretchMode": "uniformToFill",
				"chatBackgroundImageAlignment":   "center",
			},
		},
	}
	pal := theme.For(true)
	tt := ui.NewTester(func(c *ui.Context) {
		pane := ui.Column(c).Fill().Background(pal.Background)
		a.chatBgPaint(pane, pal)
	}, 200, 120)
	tt.SetDark(true)
	tt.Frame()
	px := tt.Image().RGBAAt(100, 60)
	if px.B < 100 || px.B <= px.R+50 {
		t.Errorf("chatBgPaint did not draw chat background image: got %v (base %v)", px, pal.Background)
	}
}

func TestTermBgImportPermissionFallback(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission test requires non-root")
	}
	base := t.TempDir()
	roDir := filepath.Join(base, "readonly")
	if err := os.MkdirAll(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	localDir := filepath.Join(base, "localappdata")
	t.Setenv("ALMA_DATA_DIR", roDir)
	t.Setenv("LOCALAPPDATA", localDir)

	src := filepath.Join(t.TempDir(), "fb.png")
	if err := os.WriteFile(src, makeTestPNG(t, 10, 10, color.RGBA{12, 200, 80, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	dst, err := termBgImport(src)
	if err != nil {
		t.Fatalf("expected fallback import to succeed on ErrPermission, got: %v", err)
	}
	wantPrefix := filepath.Join(localDir, "alma", "terminal-backgrounds")
	if !strings.HasPrefix(dst, wantPrefix) {
		t.Fatalf("expected dst under %q, got %q", wantPrefix, dst)
	}
}

func TestChatAndTerminalBgExactBrightnessParity(t *testing.T) {
	// Shared background image (saturated coral so blending vs double-stacking is unmistakable).
	key := filepath.Join(t.TempDir(), "parity-bg.png")
	bm, err := ui.DecodeBitmap(makeTestPNG(t, 40, 40, color.RGBA{255, 80, 120, 255}))
	if err != nil {
		t.Fatal(err)
	}
	tcBgCache.Lock()
	tcBgCache.bm[key] = bm
	tcBgCache.Unlock()
	t.Cleanup(func() {
		tcBgCache.Lock()
		delete(tcBgCache.bm, key)
		tcBgCache.Unlock()
	})

	const opacity = 0.25
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			a := &App{
				themeSetting: mode,
				settingsTree: map[string]any{
					"ui": map[string]any{
						"chatBackgroundImage":            key,
						"chatBackgroundImageOpacity":     opacity,
						"chatBackgroundImageStretchMode": "uniformToFill",
						"chatBackgroundImageAlignment":   "center",
					},
					"terminal": map[string]any{
						"backgroundImage":            key,
						"backgroundImageOpacity":     opacity,
						"backgroundImageStretchMode": "uniformToFill",
						"backgroundImageAlignment":   "center",
					},
				},
			}
			basePal := paletteLight
			if dark {
				basePal = paletteDark
			}
			cp := canvasPalette(basePal)
			bg := a.termBgResolved()
			if !bg.active() {
				t.Fatalf("expected termBg active")
			}

			// 1. Conversation canvas: opaque cp.Background + single termBgPaint.
			ttChat := ui.NewTester(func(c *ui.Context) {
				pane := ui.Column(c).Fill().Background(cp.Background)
				chatBg, _, active := a.activeMainBgLayer(cp)
				if !active || !chatBg.active() {
					t.Errorf("expected active chatBg layer")
				}
				pane.Draw(func(pt *ui.Painter, r ui.Rect) {
					termBgPaint(pt, r, chatBg)
				})
			}, 200, 120)
			ttChat.SetDark(dark)
			ttChat.Frame()
			chatPx := ttChat.Image().RGBAAt(100, 60)

			// 2. Herdr Terminal inside mainpane: pane paints once, sets bgPaintedOnMain,
			// hdtScreen skips second fill/paint even when st.paintOK=true with a dark TUI paintBg,
			// and hdtPaintOnBg skips defaultBg cell fills while keeping distinct highlight cells.
			defaultBg := herdr.Color{Kind: herdr.ColorRGB, R: 10, G: 20, B: 30}
			highlightBg := herdr.Color{Kind: herdr.ColorRGB, R: 0, G: 180, B: 60}
			rows := []*hdtRow{
				{
					runs: []hdtRun{
						{x: 0, w: 60, style: herdr.AnsiStyle{Bg: defaultBg}},
						{x: 60, w: 60, style: herdr.AnsiStyle{Bg: highlightBg}},
					},
				},
			}
			metrics := hdtMetrics{size: 13, lh: 20}
			var hst hdtScreenState
			hst.paintOK = true
			hst.paintBg = defaultBg
			hst.rows = rows
			hst.metrics = metrics

			ttHerdr := ui.NewTester(func(c *ui.Context) {
				pane := ui.Column(c).Fill().Background(cp.Background)
				pane.Draw(func(pt *ui.Painter, r ui.Rect) {
					termBgPaint(pt, r, bg)
				})
				a.bgPaintedOnMain = true
				defer func() { a.bgPaintedOnMain = false }()
				pane.Children(func() {
					paintedOnMain := a.bgPaintedOnMain
					g := ui.Box(c).Grow(1).FillWidth()
					g.Draw(func(pt *ui.Painter, r ui.Rect) {
						_, paintFg, painted := hst.paintColors(basePal)
						skipDefaultBg := false
						var defBg herdr.Color
						if bg.active() {
							if !paintedOnMain {
								pt.Fill(r, cp.Background, 0)
								termBgPaint(pt, r, bg)
							}
							if painted {
								skipDefaultBg = true
								defBg = hst.paintBg
							}
						}
						hdtPaintOnBg(pt, basePal, paintFg, hst.rows, hst.metrics, 0, 0, r, hdtSel{}, n3bLook{}, skipDefaultBg, defBg)
					})
				})
			}, 200, 120)
			ttHerdr.SetDark(dark)
			ttHerdr.Frame()
			herdrEmptyPx := ttHerdr.Image().RGBAAt(150, 60)
			herdrDefaultCellPx := ttHerdr.Image().RGBAAt(20, 10)
			herdrHighlightPx := ttHerdr.Image().RGBAAt(80, 10)

			// 3. Dock Terminal: canvasPalette(p).Background + single termBgPaint.
			ttDock := ui.NewTester(func(c *ui.Context) {
				area := ui.Column(c).Fill().Background(canvasPalette(basePal).Background)
				area.Draw(func(pt *ui.Painter, r ui.Rect) {
					termBgPaint(pt, r, bg)
				})
			}, 200, 120)
			ttDock.SetDark(dark)
			ttDock.Frame()
			dockPx := ttDock.Image().RGBAAt(100, 60)

			if herdrEmptyPx != chatPx {
				t.Errorf("%s: herdr empty pixel %v != chat pixel %v (double-stack or base mismatch)", mode, herdrEmptyPx, chatPx)
			}
			if herdrDefaultCellPx != chatPx {
				t.Errorf("%s: herdr defaultBg cell pixel %v != chat pixel %v (TUI defaultBg blotted wallpaper)", mode, herdrDefaultCellPx, chatPx)
			}
			if dockPx != chatPx {
				t.Errorf("%s: dock terminal pixel %v != chat pixel %v (canvasPalette mismatch)", mode, dockPx, chatPx)
			}
			if herdrHighlightPx.G < 160 || herdrHighlightPx.R > 40 {
				t.Errorf("%s: non-default highlight cell was lost: got %v", mode, herdrHighlightPx)
			}

			// 4. Negative control: double-stacking MUST differ visibly from single-layer chatPx.
			ttDouble := ui.NewTester(func(c *ui.Context) {
				pane := ui.Column(c).Fill().Background(cp.Background)
				pane.Draw(func(pt *ui.Painter, r ui.Rect) {
					termBgPaint(pt, r, bg)
					termBgPaint(pt, r, bg)
				})
			}, 200, 120)
			ttDouble.SetDark(dark)
			ttDouble.Frame()
			if doublePx := ttDouble.Image().RGBAAt(100, 60); doublePx == chatPx {
				t.Errorf("%s: negative control failed: double-stacked pixel equaled single pixel %v", mode, doublePx)
			}
		})
	}

	// 5. Negative control: Herdr terminal must NOT inherit chatBg when terminal bg is unset.
	prevTestSelect := hdcTestSelect
	t.Cleanup(func() { hdcTestSelect = prevTestSelect })
	aLeak := &App{
		cv: cvState{page: herdr.PaneRoute(herdr.LocalHostID, "p-term")},
		settingsTree: map[string]any{
			"ui": map[string]any{
				"chatBackgroundImage":        key,
				"chatBackgroundImageOpacity": opacity,
			},
			"terminal": map[string]any{
				"backgroundImage": "",
			},
		},
	}
	hs := &hdcState{
		panes: map[string]*hdcPaneSt{
			herdr.LocalHostID + ":p-term": {mode: "screen", shown: "screen"},
		},
		drafts: map[string]*hdcDraft{},
	}
	hdcStatesMu.Lock()
	hdcStates[aLeak] = hs
	hdcStatesMu.Unlock()
	t.Cleanup(func() {
		hdcStatesMu.Lock()
		delete(hdcStates, aLeak)
		hdcStatesMu.Unlock()
	})
	hdcTestSelect = func(app *App) *hdcSel {
		if app != aLeak {
			return nil
		}
		return &hdcSel{
			HostID:  herdr.LocalHostID,
			Backend: &herdr.ChatBackend{},
			Pane:    herdr.ChatPane{ID: "p-term"},
		}
	}
	if !aLeak.mainShowingHerdrTerminal() {
		t.Fatalf("expected mainShowingHerdrTerminal() == true for terminal pane")
	}
	if leakBg, useTc, active := aLeak.activeMainBgLayer(paletteLightCanvas); active || useTc || leakBg.active() {
		t.Fatalf("chatBg leaked into Herdr terminal when terminal bg is unset: bg.active=%v useTc=%v active=%v", leakBg.active(), useTc, active)
	}
	// Verify no side-effect allocation on empty peek.
	aEmpty := &App{}
	if ps := aEmpty.hdcPeekPane(&hdcSel{HostID: "h", Pane: herdr.ChatPane{ID: "p"}}); ps != nil {
		t.Fatalf("expected nil from hdcPeekPane on fresh App, got %+v", ps)
	}
}

func TestBgCoverSidebarSwitch(t *testing.T) {
	if def, ok := settingsDefaults[bgCoverSidebarPath]; !ok || def != false {
		t.Fatalf("settingsDefaults[%q] = %v (ok=%v), want false", bgCoverSidebarPath, def, ok)
	}
	if !slices.Contains(settingsResetPaths["ui"], bgCoverSidebarPath) {
		t.Fatalf("settingsResetPaths[ui] missing %q", bgCoverSidebarPath)
	}

	key := filepath.Join(t.TempDir(), "cover-bg.png")
	bm, err := ui.DecodeBitmap(makeTestPNG(t, 40, 40, color.RGBA{255, 80, 120, 255}))
	if err != nil {
		t.Fatal(err)
	}
	tcBgCache.Lock()
	tcBgCache.bm[key] = bm
	tcBgCache.Unlock()
	t.Cleanup(func() {
		tcBgCache.Lock()
		delete(tcBgCache.bm, key)
		tcBgCache.Unlock()
	})

	prevChatOpen := sAdvOpen[chatBgFoldKey]
	prevTermOpen := sAdvOpen[termBgFoldKey]
	prevSbCover := sbCoverBgActive
	t.Cleanup(func() {
		sAdvOpen[chatBgFoldKey] = prevChatOpen
		sAdvOpen[termBgFoldKey] = prevTermOpen
		sbCoverBgActive = prevSbCover
	})

	sh := newSettingsHarness(t, "ui", 4200)
	s := &sh.a.sw
	s.set(termBgImagePath, key)
	s.set(termBgStretchPath, "fill") // Cover Sidebar must remain visible even when stretch=="fill"!
	sAdvOpen[termBgFoldKey] = true
	sh.frames(8)

	if !sh.tt.HasText("Cover Sidebar") {
		t.Fatalf("expected Cover Sidebar switch row when terminal bg is set (even with stretch=fill): %q", sh.tt.Texts())
	}
	if sh.a.bgCoverSidebarOn() {
		t.Fatalf("expected bgCoverSidebarOn() false by default")
	}
	// Click the Cover Sidebar sSwitch button (rightmost match, distinct from its text label).
	rects := sh.tt.FindAll("Cover Sidebar")
	if len(rects) < 2 {
		t.Fatalf("expected both label and switch rects for Cover Sidebar, got %d (%v)", len(rects), rects)
	}
	swRect := rects[0]
	for _, r := range rects[1:] {
		if r.X > swRect.X {
			swRect = r
		}
	}
	sh.tt.ClickAt(swRect.X+swRect.W/2, swRect.Y+swRect.H/2)
	sh.frames(6)
	if !s.on(bgCoverSidebarPath) {
		t.Fatalf("expected %q to toggle true after clicking switch at %+v", bgCoverSidebarPath, swRect)
	}

	// Verify both anchors are indexed by settingsCapture even when collapsed.
	sAdvOpen[chatBgFoldKey] = false
	sAdvOpen[termBgFoldKey] = false
	rows := sh.a.settingsCaptureOf(sh.tt, "ui")
	for _, anchor := range []string{
		"settings-ui-chat-bg-cover-sidebar",
		"settings-ui-terminal-bg-cover-sidebar",
	} {
		if _, ok := rows[anchor]; !ok {
			t.Errorf("settingsCapture missing anchor %q", anchor)
		}
	}

	// Verify pixel behavior of sbFlat with sbCoverBgActive=false vs true.
	pal := paletteLight
	cp := canvasPalette(pal)
	bg := termBgLayer{bm: bm, opacity: 0.25, stretch: "uniformToFill", align: "center"}
	renderWindow := func(cover bool) (sidebarPx, mainPx color.RGBA) {
		prev := sbCoverBgActive
		sbCoverBgActive = cover
		defer func() { sbCoverBgActive = prev }()
		tt := ui.NewTester(func(c *ui.Context) {
			root := ui.Box(c).Fill()
			if cover {
				root.Background(cp.Background).Draw(func(pt *ui.Painter, r ui.Rect) {
					termBgPaint(pt, r, bg)
				})
			} else {
				root.Background(pal.Background)
			}
			root.Children(func() {
				ui.Row(c).Fill().Children(func() {
					card := ui.Column(c).Absolute()
					sbFlat(card, pal, 160)
					pane := ui.Column(c).Absolute().Left(170).Top(0).Bottom(0).Right(0)
					if !cover {
						pane.Background(cp.Background).Draw(func(pt *ui.Painter, r ui.Rect) {
							termBgPaint(pt, r, bg)
						})
					}
				})
			})
		}, 400, 200)
		tt.SetDark(false)
		tt.Frame()
		img := tt.Image()
		return img.RGBAAt(80, 100), img.RGBAAt(280, 100)
	}

	offSide, offMain := renderWindow(false)
	if offSide == offMain {
		t.Fatalf("expected stock sidebar pixel %v to differ from wallpaper main pixel %v when cover=false", offSide, offMain)
	}
	onSide, onMain := renderWindow(true)
	if onSide != onMain {
		t.Fatalf("expected sidebar pixel %v to match main pixel %v when cover=true (delta != 0)", onSide, onMain)
	}

	// Verify zero literal spacing violations in term_bg.go.
	if bad := sgLiteralSpacing(t, "term_bg.go"); len(bad) > 0 {
		t.Fatalf("sgLiteralSpacing(term_bg.go): %v", bad)
	}
}
