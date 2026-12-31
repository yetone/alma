package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// An agy chat's composer names its model, level and mode as a Claude
// Code chat's does: "Gemini 4 Neon · High" on the pickers, where it showed
// only the paperclip (X: @liukaybee). The row reads as Alma's own: the
// permission shield, one of it and no words, stands before the model and how
// full the context is after it (X: @LockUrLep).
// ALMA_SHOTS=<dir> saves the composer, light and dark.
func TestHdcAgyComposerRow(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	opts := herdr.AgentLaunch{Efforts: herdr.AgyEfforts, Models: []herdr.AgentModelOption{
		{ID: "gemini-4-neon-high", Label: "Gemini 4 Neon (High)"}, {ID: "gemini-4-neon-low", Label: "Gemini 4 Neon (Low)"},
		{ID: "gemini-4-carbon-high", Label: "Gemini 4 Carbon (High)"},
	}}
	st := herdr.ChatState{Settings: &herdr.AgentSettings{Model: "Gemini 4 Neon", Effort: "high", PermissionMode: "auto", ContextTokens: 48210}}
	for _, dark := range []bool{false, true} {
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		pane := herdr.ChatPane{ID: "p1", Agent: "agy", Cwd: "/w", AgentStatus: "idle", PermissionMode: herdr.PermissionModeBypass}
		s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
		ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane}}
		d := s.draft(ps.key)
		d.picker.opts, d.picker.askFor, d.picker.askAt = opts, "local\x00agy\x00/w", time.Now()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
				a.hdcComposer(c, p, s, ps, st)
			})
		}, 672, 150)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()
		left := float32(-1)
		for _, want := range []string{"Full access", "Gemini 4 Neon", "High", "48k"} {
			r, ok := tt.Find(want)
			if !ok {
				t.Errorf("dark=%v: no %q in %q", dark, want, tt.Texts())
				continue
			}
			if r.X <= left {
				t.Errorf("dark=%v: %q stands at %.1f, before the one it follows (%.1f)", dark, want, r.X, left)
			}
			left = r.X
			if want == "Full access" && r.W > 24 {
				t.Errorf("dark=%v: the shield is %.1f wide: it carries words", dark, r.W)
			}
		}
		if tt.HasText("auto mode") || tt.HasText("Auto mode") {
			t.Errorf("dark=%v: a second permission mark: %q", dark, tt.Texts())
		}
		if tt.HasText("Gemini 4 Neon (High)") {
			t.Errorf("dark=%v: the level twice: %q", dark, tt.Texts())
		}
		if dir := os.Getenv("ALMA_SHOTS"); dir != "" {
			var b bytes.Buffer
			_ = png.Encode(&b, tt.Image())
			name := "agy-composer-light.png"
			if dark {
				name = "agy-composer-dark.png"
			}
			_ = os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644)
		}
	}
}
