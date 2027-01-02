package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestCmpSkillCommand(t *testing.T) {
	a := &App{}
	a.cmp.skills = map[string]*cmpSel{}
	a.cmp.skillList = []api.SKSkill{{ID: "s1", Name: "pdf-tools", Enabled: true}, {ID: "s2", Name: "off", Enabled: false}}
	a.cmp.skills["t"] = &cmpSel{auto: true}
	cases := []struct {
		in, out string
		ok      bool
	}{
		{"/pdf-tools merge these", "<pdf-tools> merge these", true},
		{"  /skills:PDF-tools merge", "<pdf-tools> merge", true},
		{"/pdf-tools", "<pdf-tools>", true},
		{"/pdf-tools <pdf-tools> again", "<pdf-tools> again", true},
		{"/off do it", "/off do it", false},
		{"/usr/bin/env", "/usr/bin/env", false},
		{"hello /pdf-tools", "hello /pdf-tools", false},
	}
	for _, c := range cases {
		out, ok := a.cmpSkillCommand("t", c.in)
		if out != c.out || ok != c.ok {
			t.Errorf("%q = %q %v, want %q %v", c.in, out, ok, c.out, c.ok)
		}
	}
	if !a.cmp.skills["t"].auto {
		t.Error("naming a skill changed the chat's selection")
	}
	if !cmpForkCommand(" /FORK ") || cmpForkCommand("/fork this") {
		t.Fatal("fork command")
	}
}
