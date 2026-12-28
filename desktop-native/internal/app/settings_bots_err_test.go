package app

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestBotsErrTextLocalizesTakenSlug(t *testing.T) {
	prev := i18n.Tag()
	t.Cleanup(func() { i18n.SetLanguage(prev) })

	taken := &api.Error{Status: 409, Message: "Bot slug @planner is already in use"}
	cases := []struct {
		lang string
		want string
	}{
		{"en", "The handle @planner is already in use. Pick another one."},
		{"zh-CN", "别名 @planner 已被占用，请换一个。"},
		{"ja", "ハンドル @planner はすでに使われています。別の名前にしてください。"},
		{"ru-RU", "Имя @planner уже занято. Выберите другое."},
	}
	for _, tc := range cases {
		i18n.SetLanguage(tc.lang)
		got := botsErrText(taken)
		if got != tc.want {
			t.Errorf("%s: botsErrText = %q, want %q", tc.lang, got, tc.want)
		}
		if strings.Contains(got, "alma api") {
			t.Errorf("%s: raw API error leaked: %q", tc.lang, got)
		}
	}

	i18n.SetLanguage("en")
	if got := botsErrText(&api.Error{Status: 409, Message: "Bot slug @planner-2 is already in use"}); got != "The handle @planner-2 is already in use. Pick another one." {
		t.Errorf("suffixed slug = %q", got)
	}
	// Other errors keep the text they had.
	other := &api.Error{Status: 409, Message: "Room title is already in use"}
	if got := botsErrText(other); got != other.Error() {
		t.Errorf("other 409 = %q, want %q", got, other.Error())
	}
	badReq := &api.Error{Status: 400, Message: "Bot slug @planner is already in use"}
	if got := botsErrText(badReq); got != badReq.Error() {
		t.Errorf("non-409 = %q, want %q", got, badReq.Error())
	}
	plain := errors.New("network down")
	if got := botsErrText(plain); got != "network down" {
		t.Errorf("plain error = %q", got)
	}
	if got := botsErrText(nil); got != "" {
		t.Errorf("nil error = %q", got)
	}
}

func TestBotsCreateFromTemplateShowsLocalizedSlugConflict(t *testing.T) {
	serve := func(w http.ResponseWriter, r *http.Request) bool {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/bots":
			w.Write([]byte(`{"bots":[{"id":"alma","slug":"alma","name":"Alma","color":"#1f1f23","isDefault":true,"enabled":true}],"proposals":[]}`))
			return true
		case "GET /api/bots/templates":
			w.Write([]byte(`{"templates":[{"id":"planner","name":"Planner","slug":"planner","avatar":"f:shield:calm","color":"#565e8a","description":"Plans","soul":"# Planner"}]}`))
			return true
		case "POST /api/bots/from-template":
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"Bot slug @planner is already in use"}`))
			return true
		}
		return false
	}
	sh := newSettingsHarnessWith(t, "bots", 2400, serve)
	sh.frames(2)
	i18n.SetLanguage("zh-CN")
	st := pageState[botsSettingsState](&sh.a.sw, "bots")
	sh.a.botsCreateFromTemplate(st, "planner")
	sh.until(t, "the create error", func() bool { return !st.busy && st.err != "" })
	if st.err != "别名 @planner 已被占用，请换一个。" {
		t.Fatalf("st.err = %q, want the localized taken-handle hint", st.err)
	}
}
