package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestMpsRosterIncludesGlobalModelRoles(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	a := &App{}
	a.settingsTree = map[string]any{"agents": map[string]any{"profiles": []any{
		map[string]any{"id": "designer", "name": "Designer"},
	}}}
	a.bots.bots = []api.BotProfile{{Slug: "dev", Name: "Dev"}}
	got := a.mpsRoster()
	want := []mpsRoleOpt{
		{"thread", "Chat"},
		{"toolModel", "Tool model"},
		{"autoCompact", "Compaction summary"},
		{"opencode", "OpenCode / Herdr"},
		{"alma", "Alma"},
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("roster[%d] = %v, want %v (roster %v)", i, got, want[i], got)
		}
	}
	labels := map[string]string{}
	for _, o := range got {
		labels[o.key] = o.label
	}
	if labels["designer"] != "Designer" || labels["dev"] != "Dev" {
		t.Errorf("profiles and bots missing from roster: %v", got)
	}
}

func TestMpsOpencodeModel(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"deepseek:deepseek-flash", "deepseek/deepseek-flash"},
		{"opencode-go:deepseek-v4.1-flash", "opencode-go/deepseek-v4.1-flash"},
		{"deepseek/deepseek-flash", "deepseek/deepseek-flash"},
		{"", ""},
	} {
		if got := mpsOpencodeModel(tc.in); got != tc.want {
			t.Errorf("mpsOpencodeModel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
