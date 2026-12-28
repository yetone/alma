package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestSbThreadIconsDefaultOff(t *testing.T) {
	if v, ok := settingsDefaults[sbThreadIconsPath]; !ok || v != false || sbThreadIconsDefault {
		t.Fatalf("default = %v (set %v)", v, ok)
	}
	a := &App{}
	if a.sbThreadIconsOn() {
		t.Fatal("thread icons should be off by default")
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"sidebarThreadIcons": true}}
	if !a.sbThreadIconsOn() {
		t.Fatal("thread icons should be on when enabled")
	}
}

func TestSbResolveThreadIcon(t *testing.T) {
	cases := []struct {
		name         string
		model        string
		importedFrom string
		ptype, picon string
		wantNonNil   bool
		wantTip      string
		wantSVG      *ui.SVG
	}{
		{"acp antigravity", "antigravity-acp:gemini-helium", "", "acp", "", true, "Antigravity", hdsAgyMutedSVG},
		{"acp claude", "claude-code-acp:claude-sonnet-4", "", "acp", "", true, "Claude", hdsClaudeMutedSVG},
		{"acp codex", "codex-acp:gpt-5", "", "acp", "", true, "Codex", provBrand("OpenAI")},
		{"acp model fallback", "custom-acp:claude-opus-4", "", "acp", "", true, "Claude", hdsClaudeMutedSVG},
		{"acp generic fallback", "custom-acp:my-agent", "", "acp", "", true, "custom-acp", siProvTerminal},
		{"provider type openai", "my-openai:custom", "", "openai", "", true, "OpenAI", provBrand("OpenAI")},
		{"provider type google", "g:gemini-2.5-flash", "", "google", "", true, "Gemini", provBrand("Gemini")},
		{"provider type kimi", "k:moonshot", "", "kimi-coding-plan", "", true, "Kimi", provKimiIcon},
		{"custom magpie icon", "mg:auto/test", "", "custom", provMagpieIconID, true, "mg", provMagpieIcon},
		{"custom brand icon", "my-gw:m", "", "custom", "DeepSeek", true, "DeepSeek", provBrand("DeepSeek")},
		{"prefix infer without catalog", "anthropic:claude-opus-4", "", "", "", true, "Anthropic", provBrand("Anthropic")},
		{"model infer without catalog", "local:qwen3-coder", "", "", "", true, "Qwen", provBrand("Qwen")},
		{"no false positive on pi in api", "api:custom-model", "", "", "", false, "", nil},
		{"imported codex", "", "codex", "", "", true, "Codex", provBrand("OpenAI")},
		{"imported claude-code", "", "claude-code", "", "", true, "Claude", hdsClaudeMutedSVG},
		{"imported claude-cowork", "", "claude-cowork", "", "", true, "Claude", hdsClaudeMutedSVG},
		{"imported antigravity", "", "antigravity", "", "", true, "Antigravity", hdsAgyMutedSVG},
		{"imported opencode", "", "opencode", "", "", true, "OpenCode", hdsOpenCodeSVG},
		{"imported pi", "", "pi", "", "", true, "Pi", hdsPiMutedSVG},
		{"imported unknown", "", "some-other-tool", "", "", false, "", nil},
		{"all empty", "", "", "", "", false, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svg, tip := sbResolveThreadIcon(tc.model, tc.importedFrom, tc.ptype, tc.picon)
			if tc.wantNonNil && svg == nil {
				t.Fatalf("got nil svg, want tip %q", tc.wantTip)
			}
			if !tc.wantNonNil && svg != nil {
				t.Fatalf("got unexpected svg with tip %q", tip)
			}
			if tip != tc.wantTip {
				t.Fatalf("tip = %q, want %q", tip, tc.wantTip)
			}
			if tc.wantSVG != nil && svg != tc.wantSVG {
				t.Fatalf("svg mismatch for %s", tc.name)
			}
		})
	}
}

func TestSbThreadIconsRenderModes(t *testing.T) {
	codexMeta, _ := json.Marshal(map[string]any{"importedFrom": "codex"})
	for _, mode := range []string{"simple", "project", "gtd"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := liveApp()
			a.threads = []api.Thread{
				{ID: "t-agy", Title: "Agy Thread", Model: "antigravity-acp:gemini-helium", UpdatedAt: "2026-12-27T10:00:00Z", CreatedAt: "2026-12-27T09:00:00Z"},
				{ID: "t-codex", Title: "Codex Import", Metadata: codexMeta, UpdatedAt: "2026-12-27T09:50:00Z", CreatedAt: "2026-12-27T09:00:00Z"},
				{ID: "t-plain", Title: "Plain Thread", UpdatedAt: "2026-12-27T09:40:00Z", CreatedAt: "2026-12-27T09:00:00Z"},
			}
			a.settingsTree = map[string]any{"ui": map[string]any{"sidebarMode": mode, "sidebarThreadIcons": false}}
			tt := ui.NewTester(a.View, 1200, 720)
			tt.Frame()
			tt.Frame()
			if _, ok := tt.Find("Antigravity"); ok {
				t.Fatalf("Antigravity icon rendered while setting is off in %s mode", mode)
			}
			a.settingsTree = map[string]any{"ui": map[string]any{"sidebarMode": mode, "sidebarThreadIcons": true}}
			tt.Frame()
			tt.Frame()
			if !tt.HasText("Agy Thread") {
				t.Logf("mode %s did not show Agy Thread in initial view (texts=%d)", mode, len(tt.Texts()))
			} else if _, ok := tt.Find("Antigravity"); !ok {
				t.Fatalf("expected Antigravity icon in %s mode when enabled", mode)
			} else {
				t.Logf("verified Antigravity icon rendered in %s mode", mode)
			}
			if !tt.HasText("Codex Import") {
				t.Logf("mode %s did not show Codex Import in initial view (texts=%d)", mode, len(tt.Texts()))
			} else if _, ok := tt.Find("Codex"); !ok {
				t.Fatalf("expected Codex icon in %s mode when enabled", mode)
			} else {
				t.Logf("verified Codex icon rendered in %s mode", mode)
			}
		})
	}
}
