package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	ui "github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The skills tab's header is the tools tab's: the same Auto / Select all /
// Clear all buttons and the same line under them (X: @zhangwj9991).
func TestCmpSkillsHeaderMatchesTools(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	theme.RegisterFonts()
	i18n.SetLanguage("zh")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	a, _ := liveApp()
	if a.cmp.skills == nil {
		a.cmp.skills = map[string]*cmpSel{}
	}
	a.cmp.skillList = []api.SKSkill{
		{ID: "alchemy", Name: "alchemy", Description: "fuse the objects the user @-referenced", Source: "bundled", Enabled: true},
		{ID: "browser", Name: "browser", Description: "Browser automation for AI agents", Source: "bundled", Enabled: true},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Dark()
		ui.Row(c).Fill().Gap(20).Padding(10).Background(p.Background).TextColor(p.Foreground).Children(func() {
			ui.Column(c.Key("tools")).Width(320).Height(520).Background(p.Popover).Children(func() {
				a.cmpToolsPanel(c, p, "t1", a.cmpTools("t1"), false, false)
			})
			ui.Column(c.Key("skills")).Width(320).Height(520).Background(p.Popover).Children(func() {
				a.cmpSkillsPanel(c, p, "t1", a.cmpSkills("t1"), false)
			})
		})
	}, 700, 540)
	tt.SetScale(2)
	tt.SetDark(true)
	for range 5 {
		tt.Frame()
	}
	if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
		var b bytes.Buffer
		_ = png.Encode(&b, tt.Image())
		_ = os.WriteFile(filepath.Join(dir, "caps-header.png"), b.Bytes(), 0o644)
	}
	for _, s := range []string{"自动", "全选", "全不选"} {
		// a button's label is found twice: its text and its accessible name
		if n := len(tt.FindAll(s)); n != 4 {
			t.Fatalf("%q shows %d times, want once in each tab (texts %q)", s, n, tt.Texts())
		}
	}
	if tt.HasText("|") || tt.HasText("清除全部") {
		t.Fatalf("the skills header still has the old links: %q", tt.Texts())
	}
	if !tt.HasText("让 Alma 根据你的消息自动选择最相关的技能。") {
		t.Fatalf("no auto line under the skills buttons: %q", tt.Texts())
	}
	var sk ui.Rect
	for _, r := range tt.FindAll("全不选") {
		if r.X > sk.X {
			sk = r
		}
	}
	tt.ClickAt(sk.X+sk.W/2, sk.Y+sk.H/2)
	tt.Frame()
	if s := a.cmpSkills("t1"); s.auto || len(s.ids) != 0 {
		t.Fatalf("Clear all in the skills tab left %+v", s)
	}
	// ticked skills are the whole chat's: the line says so, and how to use
	// one for a message only (X: @zyh6036)
	tt.Frame()
	if dir := os.Getenv("ALMA_SHOT_DIR"); dir != "" {
		var b bytes.Buffer
		_ = png.Encode(&b, tt.Image())
		_ = os.WriteFile(filepath.Join(dir, "caps-picked.png"), b.Bytes(), 0o644)
	}
	if !tt.HasText("整个对话只用勾选的技能。只想用一次，就在消息里输入 / 点名。") {
		t.Fatalf("no line about picked skills: %q", tt.Texts())
	}
	// the group's select button, as in the tools tab
	var gb ui.Rect
	for _, r := range tt.FindAll("全选该分类") {
		if r.X > gb.X {
			gb = r
		}
	}
	if gb.X < 340 {
		t.Fatalf("no select-group button in the skills tab: %q", tt.Texts())
	}
	tt.ClickAt(gb.X+gb.W/2, gb.Y+gb.H/2)
	tt.Frame()
	if s := a.cmpSkills("t1"); s.auto || len(s.ids) != 2 {
		t.Fatalf("select group in the skills tab left %+v", s)
	}
	if s := a.cmpTools("t1"); !s.auto {
		t.Fatalf("Clear all in the skills tab changed the tools: %+v", s)
	}
}
