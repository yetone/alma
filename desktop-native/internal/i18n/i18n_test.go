package i18n

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestT(t *testing.T) {
	if got := T("settings.general.title", ""); got != "General" {
		t.Errorf("general = %q", got)
	}
	SetLanguage("zh-CN")
	defer SetLanguage("en")
	if got := T("settings.general.title", ""); got == "General" || got == "" {
		t.Errorf("zh general = %q", got)
	}
	if got := T("no.such.key", "Fallback"); got != "Fallback" {
		t.Errorf("fallback = %q", got)
	}
}

// The embedded copies must match the renderer's (scripts/sync-locales.sh).
func TestLocalesInSync(t *testing.T) {
	for _, f := range []string{"en", "ja", "zh", "ru", "ko"} {
		src, err := os.ReadFile("../../../shared/locales/" + f + ".json")
		if err != nil {
			t.Skip("renderer sources not present")
		}
		own, _ := files.ReadFile("locales/" + f + ".json")
		if !bytes.Equal(src, own) {
			t.Errorf("%s.json differs from shared/locales; run scripts/sync-locales.sh", f)
		}
	}
}

func TestKoreanIsWhole(t *testing.T) {
	marks := func(s string) []string {
		m := regexp.MustCompile(`\{\{[^}]*\}\}`).FindAllString(s, -1)
		slices.Sort(m)
		return slices.Compact(m)
	}
	en, ko := load("en"), load("ko")
	for k, s := range en {
		if own, ok := ko[k]; !ok {
			t.Errorf("%s: no Korean for %q", k, s)
		} else if !slices.Equal(marks(own), marks(s)) {
			t.Errorf("%s: %q has other placeholders than %q", k, own, s)
		}
	}
	for k := range ko {
		if _, ok := en[k]; !ok {
			t.Errorf("%s: Korean only", k)
		}
	}
	SetLanguage("ko-KR")
	defer SetLanguage("en")
	if got := T("herdr.sidebar.panes_one", "", "count", 1); Language() != "ko" || got != "Pane 1개" {
		t.Errorf("%s: one pane = %q", Language(), got)
	}
}

// Russian picks one, few or many by the count, as i18next does with
// CLDR, whichever form the caller asked for (yetone/alma-releases#961).
func TestRussianPlurals(t *testing.T) {
	SetLanguage("ru-RU")
	defer SetLanguage("en")
	if Language() != "ru" {
		t.Fatalf("language %q", Language())
	}
	want := map[int]string{1: "_one", 21: "_one", 2: "_few", 24: "_few", 5: "_many", 11: "_many", 12: "_many", 25: "_many", 0: "_many", 111: "_many"}
	for n, form := range want {
		key := "herdr.sidebar.wsTabs_other"
		if n == 1 {
			key = "herdr.sidebar.wsTabs_one"
		}
		got := T(key, "", "count", strconv.Itoa(n))
		exp := strings.ReplaceAll(load("ru")["herdr.sidebar.wsTabs"+form], "{{count}}", strconv.Itoa(n))
		if got != exp || exp == "" {
			t.Errorf("%d: %q, want %q", n, got, exp)
		}
	}
	if got, exp := T("herdr.sidebar.wsTabs_other", ""), load("ru")["herdr.sidebar.wsTabs_other"]; got != exp {
		t.Errorf("no count: %q, want %q", got, exp)
	}
	if got := T("settings.general.title", ""); got == "General" || got == "" {
		t.Errorf("ru general = %q", got)
	}
}
