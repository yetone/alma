package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestBotPinStateAndOrdering(t *testing.T) {
	a := New()
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	a.threadsReady = true
	a.sb.pers.none = true
	a.bots.loaded = true
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true},
		{ID: "b1", Slug: "research", Name: "调研助手", Enabled: true},
		{ID: "b2", Slug: "review", Name: "代码审查", Enabled: true},
		{ID: "b3", Slug: "finance", Name: "财务助手", Enabled: true},
	}

	a.sbBotSetPinned("b2", true)
	a.sbBotSetPinned("b1", true)
	a.sbBotSetPinned("b2", true) // duplicate should not repeat
	a.sbBotSetPinned("alma", true) // default bot cannot be pinned separately

	pinned := a.sbPinnedBotsListed()
	if len(pinned) != 2 || pinned[0].ID != "b2" || pinned[1].ID != "b1" {
		t.Fatalf("unexpected pinned order: %+v", pinned)
	}
	unpinned := a.sbUnpinnedBotsListed()
	if len(unpinned) != 1 || unpinned[0].ID != "b3" {
		t.Fatalf("unexpected unpinned list: %+v", unpinned)
	}

	a.sbPrunePinnedBot("b2")
	pinned = a.sbPinnedBotsListed()
	if len(pinned) != 1 || pinned[0].ID != "b1" {
		t.Fatalf("expected b2 pruned, got %+v", pinned)
	}
	a.sbBotSetPinned("b1", false)
	if len(a.sbPinnedBotsListed()) != 0 {
		t.Fatalf("expected empty pinned list")
	}
}

func TestBotPortraitsEmbedded(t *testing.T) {
	list := loadBotPortraits()
	if len(list) != 8 {
		t.Fatalf("expected 8 embedded portraits, got %d", len(list))
	}
	for i, bm := range list {
		if bm == nil {
			t.Fatalf("portrait %d is nil", i+1)
		}
	}
	p1 := "p:1"
	p8 := "p:8"
	if botPortraitFor(&p1, "any") != list[0] {
		t.Fatal("expected p:1 to select portrait 1")
	}
	if botPortraitFor(&p8, "any") != list[7] {
		t.Fatal("expected p:8 to select portrait 8")
	}
	if botPortraitFor(nil, "research") != botPortraitFor(nil, "research") {
		t.Fatal("expected deterministic portrait per slug")
	}
}

func TestBotPinSidebarLayoutAndPreview(t *testing.T) {
	fxWithLang(t, "zh")
	a := New()
	a.SetEasyTierMode(true)
	a.settingsTree = map[string]any{
		"general": map[string]any{"language": "zh"},
		"ui": map[string]any{
			sbPinnedBotsUIKey: []any{"bot_research"},
		},
	}
	a.connected = true
	a.threadsReady = true
	a.sidebarShown = true
	a.modelsLoaded = true
	a.models = []api.Model{{ID: "my8n4mxumjfkl9smypz:qwen4-35b-a3b", Name: "qwen4-35b-a3b"}}
	a.defaultModel = "my8n4mxumjfkl9smypz:qwen4-35b-a3b"
	a.draftModel = "my8n4mxumjfkl9smypz:qwen4-35b-a3b"
	a.sb.pers = sbPersonal{none: true, asked: true}
	a.bots.loaded = true
	a.client = api.NewClient("http://127.0.0.1:1")
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Alma", Avatar: strPtr("f:pebble:calm"), Color: "#1f1f23", IsDefault: true, Enabled: true},
		{ID: "bot_research", Slug: "research", Name: "调研助手", Avatar: strPtr("p:1"), Color: "#527966", Enabled: true},
		{ID: "bot_review", Slug: "review", Name: "代码审查", Avatar: strPtr("p:2"), Color: "#565e8a", Enabled: true},
		{ID: "bot_finance", Slug: "finance", Name: "财务助手", Avatar: strPtr("p:5"), Color: "#a8844c", Enabled: true},
		{ID: "bot_translate", Slug: "translate", Name: "翻译官", Avatar: strPtr("p:3"), Color: "#9a6374", Enabled: true},
	}
	a.sbTouch()

	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetScale(2)
	for i := 0; i < 40; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	almaBox, ok := tt.Find("Alma")
	if !ok {
		t.Fatalf("Alma tile not found in sidebar: %q", tt.Texts())
	}
	pinnedBox, ok := tt.Find("调研助手")
	if !ok {
		t.Fatalf("pinned bot 调研助手 not found: %q", tt.Texts())
	}
	dy := almaBox.Y - pinnedBox.Y
	if dy < 0 {
		dy = -dy
	}
	if dy >= 8 {
		t.Fatalf("expected pinned bot on same row as Alma: alma.Y=%.1f pinned.Y=%.1f", almaBox.Y, pinnedBox.Y)
	}
	for _, name := range []string{"代码审查", "财务助手", "翻译官"} {
		box, found := tt.Find(name)
		if !found {
			t.Fatalf("unpinned bot %s not found", name)
		}
		if box.Y <= almaBox.Y+50 {
			t.Fatalf("expected unpinned bot %s below top row: alma.Y=%.1f bot.Y=%.1f", name, almaBox.Y, box.Y)
		}
	}

	if os.Getenv("ALMA_BOTS_PIN_SHOT") == "1" {
		shotDir := filepath.Join(os.Getenv("HOME"), "alma-docker", "screenshots")
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(shotDir, "04-sidebar-bots-pin-demo.png")
		f, err := os.Create(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		t.Logf("saved %s", dest)
	}
}

func TestBotAvatarPickerPortraitSwitch(t *testing.T) {
	spec := resolveBotAvatar(strPtr("p:3"), "demo")
	if spec.portrait != 3 || spec.token() != "p:3" {
		t.Fatalf("unexpected spec for p:3: %+v token=%q", spec, spec.token())
	}

	fxWithLang(t, "zh")
	a := New()
	a.SetEasyTierMode(true)
	a.settingsTree = map[string]any{"general": map[string]any{"language": "zh"}}
	a.bots.loaded = true
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Alma", Avatar: strPtr("f:pebble:calm"), Color: "#1f1f23", IsDefault: true, Enabled: true},
		{ID: "bot_research", Slug: "research", Name: "调研助手", Avatar: strPtr("p:1"), Color: "#527966", Description: "专注技术调研与资料整理", Enabled: true},
	}
	a.sw.tab, a.settingsTab = "bots", "bots"
	st := pageState[botsSettingsState](&a.sw, "bots")
	st.selectedBotID = "bot_research"
	st.editPickerOpen = true
	st.soulOf = "bot_research"

	tt := ui.NewTester(a.SettingsView, 980, 860)
	tt.SetScale(2)
	for i := 0; i < 40; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	if os.Getenv("ALMA_BOTS_PICKER_SHOT") == "1" {
		shotDir := filepath.Join(os.Getenv("HOME"), "alma-docker", "screenshots")
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(shotDir, "06-settings-bots-avatar-picker.png")
		f, err := os.Create(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		t.Logf("saved %s", dest)
	}

	btn, ok := tt.Find("5 · 贝雷帽")
	if !ok {
		t.Fatalf("portrait picker tile '5 · 贝雷帽' not found: %q", tt.Texts())
	}
	tt.ClickAt(btn.X+btn.W/2, btn.Y+btn.H/2)
	tt.Frame()
	tt.Frame()
	if st.editAvatar != "p:5" {
		t.Fatalf("expected editAvatar=p:5 after clicking portrait 5, got %q", st.editAvatar)
	}
}
