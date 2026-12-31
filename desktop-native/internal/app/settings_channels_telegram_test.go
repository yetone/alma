package app

import (
	"net/http"
	"slices"
	"testing"
)

func TestTelegramAccountEditor(t *testing.T) {
	sh := newSettingsHarnessWith(t, "channels", 1800, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/bots" {
			return false
		}
		w.Write([]byte(`{"bots":[{"id":"alma","name":"Alma","isDefault":true,"enabled":true},{"id":"trader","name":"Trader","enabled":true},{"id":"editor","name":"Editor","enabled":true},{"id":"off","name":"Off","enabled":false}]}`))
		return true
	})
	s := &sh.a.sw
	s.seed("telegram", map[string]any{"enabled": false, "botToken": "legacy", "allowedUserIds": []any{"7"}, "defaultModel": "original"})
	sh.frames(40)
	add := func(name string, want []string) {
		t.Helper()
		sh.click(t, "Add account")
		sh.frames(2)
		if got := sh.tt.Menu(); !slices.Equal(got, want) {
			t.Fatalf("menu = %q, want %q", got, want)
		}
		if err := sh.tt.ChooseMenuItem(name); err != nil {
			t.Fatal(err)
		}
		sh.frames(10)
		if !sh.tt.HasText(name) || !sh.tt.HasText("Allowed users") || !sh.tt.HasText("Bot token") {
			t.Fatal("missing account editor")
		}
	}
	add("Trader", []string{"Trader", "Editor"})
	if tgAccount(s, "trader")["enabled"] != false {
		t.Fatal("enabled before configuration")
	}
	const key = tgAccountPrefix + "trader"
	for k, v := range map[string]any{"enabled": true, "botToken": "second", "allowedUserIds": []any{"42"}, "defaultModel": "p:custom", "reasoningEffort": "high"} {
		chUpdate(s, key, k, v)
	}
	add("Editor", []string{"Editor"})
	chUpdate(s, tgAccountPrefix+"editor", "botToken", "third")
	if chString(s, key, "botToken") != "second" || chString(s, key, "defaultModel") != "p:custom" || chString(s, key, "reasoningEffort") != "high" || !sh.tt.HasText("42") {
		t.Fatal("editing a sibling changed the first bot")
	}
	tgSetAccount(s, "trader", nil)
	if len(tgAccounts(s)) != 1 || chString(s, tgAccountPrefix+"editor", "botToken") != "third" {
		t.Fatal("wrong account removed")
	}
	if s.str("telegram.botToken") != "legacy" || s.str("telegram.defaultModel") != "original" || s.on("telegram.enabled") || !slices.Equal(chStrList(s.get("telegram.allowedUserIds")), []string{"7"}) {
		t.Fatal("changed legacy account")
	}
}
