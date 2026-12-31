package app

import (
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestCmpDollar(t *testing.T) {
	a := &App{}
	a.cmpInit()
	a.cmp.skillList = []api.SKSkill{
		{ID: "s2", Name: "pdf-tools", Enabled: true, Description: "merge pages"},
		{ID: "s1", Name: "pdf", Enabled: true}, {ID: "s3", Name: "off"},
		{ID: "s4", Name: "home", Enabled: true}, {ID: "s5", Name: "path", Enabled: true},
	}
	a.cmp.prompts = []api.Prompt{{ID: "p", Name: "pdf"}}
	for _, text := range []string{"$1", "费用 $19.99", "US$pd", "echo $HOME", "$PATH", "$HOME/bin", "$env:PATH", "$()", "$" + "{pdf}", "\\$pdf", "$$", "$off", "$missing", "$merge", "@pdf"} {
		if s := a.cmpSlashRefresh("t", text); s.match || len(s.items) != 0 {
			t.Errorf("unexpected menu for %q: %v", text, s.items)
		}
		if got := a.cmpSlashSkills(text); len(got) > 0 {
			t.Errorf("%q selected %v", text, got)
		}
	}
	const head = "第一行\n  请用$pdf"
	s := a.cmpSlashRefresh("t", head)
	if !s.match || len(s.items) != 2 || s.items[0].label != "$pdf" {
		t.Fatalf("matches %v", s.items)
	}
	pick := s.items[0]
	no := func(string) bool { t.Fatal("sent on pick"); return false }
	got, at := a.cmpSlashPick("t", pick, head+"检查尾段", utf8.RuneCountInString(head), no)
	if got != "第一行\n  请用<pdf> 检查尾段" || at != utf8.RuneCountInString("第一行\n  请用<pdf> ") {
		t.Fatalf("%q @%d", got, at)
	}
	got, _ = a.cmpSlashPick("t", pick, got+"　$pd", -1, no)
	if got != "第一行\n  请用<pdf> 检查尾段　<pdf> " || !a.cmpSkills("t").auto {
		t.Fatal(got)
	}
	if sk := a.cmpSlashSkills(got + " <off> <missing>"); len(sk) != 1 || sk[0]["id"] != "s1" || sk[0]["name"] != "pdf" {
		t.Fatalf("metadata %v", sk)
	}
	if s := a.cmpSlashRefresh("t", "/pd"); !s.match || s.items[0].label != "/skills:pdf-tools" {
		t.Fatalf("slash %v", s.items)
	}
	if _, q, ok := cmpRefRun("<pdf> @file", false); !ok || q != "file" {
		t.Fatal("lost @ query")
	}
	a.cmp.skills["t"] = &cmpSel{ids: []string{"s1"}}
	if s := a.cmpSlashRefresh("t", "$"); len(s.items) != 1 || s.items[0].id != "s1" {
		t.Fatalf("restricted %v", s.items)
	}
}

func TestCmpDollarPicker(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("ALMA_DATA_DIR", t.TempDir())
	a, _ := liveApp()
	a.defaultModel = "p:m"
	a.cmp.skillList = []api.SKSkill{{ID: "s1", Name: "pdf", Description: "Read a document", Enabled: true}, {ID: "s2", Name: "pdf-tools", Description: "Merge selected pages", Enabled: true}}
	tt := ui.NewTester(a.View, 1100, 760)
	expandSettle(tt)
	if err := tt.Click(alField); err != nil {
		t.Fatal(err)
	}
	tt.Type("请用 $pd")
	expandSettle(tt)
	if !tt.HasText("$pdf-tools") {
		t.Fatalf("no menu: %q", tt.Texts())
	}
	expandShot(t, tt, "inline-menu")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	expandSettle(tt)
	if got := a.draft["t1"]; got != "请用 <pdf-tools> " {
		t.Fatalf("Enter: %q", got)
	}
	tt.Type("$p")
	expandSettle(tt)
	tt.Key(0, ui.KeyTab)
	expandSettle(tt)
	if got := a.draft["t1"]; got != "请用 <pdf-tools> <pdf> " {
		t.Fatalf("Tab: %q", got)
	}
	expandShot(t, tt, "inline-chips")
	tt.Type("$")
	expandSettle(tt)
	tt.Key(0, ui.KeyEscape)
	expandSettle(tt)
	if a.cmp.slash.p.open {
		t.Fatal("Escape left menu open")
	}
	tt.Type("pd")
	expandSettle(tt)
	if err := tt.Click("$pdf"); err != nil {
		t.Fatal(err)
	}
	expandSettle(tt)
	if got := a.draft["t1"]; got != "请用 <pdf-tools> <pdf> <pdf> " {
		t.Fatalf("click: %q", got)
	}
	tt.Type("@file")
	expandSettle(tt)
	if !a.cmp.refs.want {
		t.Fatal("@ did not open after a skill")
	}
	tt.Type(" $pd")
	expandSettle(tt)
	if a.cmp.refs.want || !a.cmp.slash.p.open {
		t.Fatal("@ swallowed a new skill query")
	}
}
