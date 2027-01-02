//go:build e2e

package app

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// TestModelPresetsChipShots draws the sidebar footer with the 模型方案 chip
// (mps_sidebar.go): two schemes, "GPT 主档" active. Design review: the PNGs
// go to $ALMA_SIDEBAR_SHOTS (or $ALMA_SHOTS), a whole-window shot and the
// footer's own band cut out of it. Without the variable the test only draws.
func TestModelPresetsChipShots(t *testing.T) {
	dir := os.Getenv("ALMA_SIDEBAR_SHOTS")
	if dir == "" {
		dir = os.Getenv("ALMA_SHOTS")
	}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("shots dir: %v", err)
		}
	}
	prev := i18n.Language()
	i18n.SetLanguage("zh")
	defer i18n.SetLanguage(prev)

	presets := []api.ModelPreset{
		{ID: "gpt", Name: "GPT 主档", Models: map[string]string{
			"designer": "my5vplyim8xrq09132g:gpt-6.3-astra",
			"planner":  "my5vplyim8xrq09132g:gpt-6.3-astra",
			"thread":   "my5vplyim8xrq09132g:gpt-6.3-astra",
		}},
		{ID: "backup", Name: "Go 备份", Models: map[string]string{
			"designer": "opencode-go:glm-5.4",
			"planner":  "opencode-go:kimi-k3.1-pro",
			"thread":   "opencode-go:glm-5.4",
		}},
	}
	const w, h = 1100, 760
	for _, dark := range []bool{false, true} {
		a, _ := liveApp()
		a.client = api.NewClient("http://127.0.0.1:1") // nothing is fetched: the schemes are set below
		now := time.Now().UTC().Format(time.RFC3339)
		a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
		for _, title := range []string{"修复登录跳转", "周报草稿"} {
			a.threads = append(a.threads, api.Thread{ID: title, Title: title, UpdatedAt: now})
		}
		a.sidebarMode = "simple"
		a.sidebarShown = true
		a.sb.pers = sbPersonal{id: "main", asked: true}
		scheme := "light"
		if dark {
			scheme = "dark"
		}
		a.settingsTree = map[string]any{"general": map[string]any{"theme": scheme}}
		a.themeSetting = scheme
		a.bots.loaded = true
		a.bots.bots = []api.BotProfile{{Slug: "developer", Name: "Developer"}}
		a.mps.loaded = true
		a.mps.active = "gpt"
		a.mps.presets = presets
		a.sbTouch()

		tt := ui.NewTester(a.View, w, h)
		tt.SetScale(2)
		tt.SetDark(dark)
		for i := 0; i < 40; i++ {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
		if r, ok := tt.Find("GPT 主档"); !ok {
			labels := []string{}
			for _, s := range tt.Texts() {
				if strings.Contains(s, "GPT") || strings.Contains(s, "模型方案") {
					labels = append(labels, s)
				}
			}
			t.Fatalf("the chip is not drawn: %v", labels)
		} else {
			t.Logf("chip label %q at x=%.1f y=%.1f w=%.1f", "GPT 主档", r.X, r.Y, r.W)
		}
		{
			a.cmp.models = []api.CmpModel{{ProviderID: "codex", ProviderName: "Codex (ChatGPT subscription)", ID: "gpt-6.3-astra"}, {ProviderID: "go", ProviderName: "OpenCode Go", ID: "deepseek-v4.1-flash"}, {ProviderID: "deepseek", ProviderName: "DeepSeek", ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro"}}
			a.cmp.modelsSig = a.cmpModelsSig()
			if err := tt.Click("GPT 主档"); err != nil {
				t.Fatalf("open chip: %v", err)
			}
			for range 8 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			for _, want := range []string{"GPT 主档", "Go 备份", "＋ 新建方案"} {
				if _, ok := tt.Find(want); !ok {
					t.Fatalf("preset list is missing %q", want)
				}
			}
			if err := tt.Click("编辑"); err != nil {
				t.Fatalf("edit: %v", err)
			}
			for range 8 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if a.mps.edit == nil {
				t.Fatal("editor not opened")
			}
			for _, n := range []string{"主对话", "Designer", "Planner", "＋ 添加角色"} {
				if _, ok := tt.Find(n); !ok {
					t.Fatalf("editor is missing %q", n)
				}
			}
			// Opening a role's model picker must not lose the editor.
			sel, ok := tt.Find("主对话 · gpt-6.3-astra")
			if !ok {
				t.Fatalf("no model selector on the chat row: %v", tt.Texts())
			}
			tt.ClickAt(sel.X+sel.W/2, sel.Y+sel.H/2)
			for range 8 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if _, ok := tt.Find("deepseek-v4-pro"); !ok {
				t.Fatalf("the model picker did not open: %v", tt.Texts())
			}
			_ = sel
			if a.mps.edit == nil {
				t.Fatal("picker closed the editor")
			}
		}
		name := "model-presets-light"
		if dark {
			name = "model-presets-dark"
		}

		for range 6 {
			tt.Frame()
		}
		a.mps.edit.Name = "主力 · 均衡"
		for _, role := range []string{"thread", "designer", "developer", "evaluator", "product-manager", "alma"} {
			a.mps.edit.Models[role] = "deepseek:deepseek-v4-pro"
		}
		for _, role := range []string{"operator", "researcher"} {
			a.mps.edit.Models[role] = "go:deepseek-v4.1-flash"
		}
		a.mps.edit.Models["planner"] = "codex:gpt-6.3-astra"
		for range 6 {
			tt.Frame()
		}
		if dir == "" {
			continue
		}
		writePng(t, tt.Image().SubImage(image.Rect(48, 496, 1232, 1480)), filepath.Join(dir, name+"-editor.png"))
		writePng(t, tt.Image(), filepath.Join(dir, name+".png"))
		// The footer's band: the sidebar card's full width, the last ~70 DIP.
		right := (sidebarMargin + a.sb.width + 10) * 2
		img := tt.Image()
		band := image.Rect(0, int(float32(h-70)*2), int(right), img.Bounds().Dy())
		writePng(t, img.SubImage(band).(*image.RGBA), filepath.Join(dir, name+"-footer.png"))
	}
}

func writePng(t *testing.T, img image.Image, path string) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	t.Logf("wrote %s", path)
}
