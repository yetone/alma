package refs

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The expected values are core.ts sanitizeReferenceLabel's.
func TestSanitizeReferenceLabel(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "untitled"},
		{" [ ]() \t", "untitled"},
		{"a [b](c)\r\n\td", "a b c d"},
		{"x 　y", "x y"},
		{strings.Repeat("a", 80), strings.Repeat("a", 80)},
		{strings.Repeat("a", 81), strings.Repeat("a", 79) + "…"},
		{strings.Repeat("a", 78) + " bcd", strings.Repeat("a", 78) + "…"},
		{strings.Repeat("a", 77) + "😀xyz", strings.Repeat("a", 77) + "😀…"},
	} {
		got, ok := sanitizeReferenceLabel(c.in)
		if !ok || got != c.want {
			t.Errorf("%q = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	if _, ok := sanitizeReferenceLabel(strings.Repeat("a", 78) + "😀tail"); ok {
		t.Error("a cut through a surrogate pair: want a decline")
	}
}

// CORRECTION_HINTS is /…/i without u: ASCII letters fold, nothing else.
func TestCorrectionHints(t *testing.T) {
	for in, want := range map[string]bool{
		"好的，继续":                false,
		"这里不对":                 true,
		"Should Be weekly":     true,
		"ACTUALLY no":          true,
		"re do":                false,
		"ſhould be":            false, // U+017F does not fold to s without u
		"use Kelvin":           false,
		"change it to monthly": true,
	} {
		if got := hasCorrectionHint(in); got != want {
			t.Errorf("%q = %v, want %v", in, got, want)
		}
	}
}
func TestRecipeLocalization(t *testing.T) {
	tests := []struct {
		lang, title, materials, fallback string
	}{
		{"en-US", "Repeatable document/report task", "Materials:", "User message"},
		{"ja", "繰り返せる文書／レポート作業", "資料：", "ユーザーメッセージ"},
		{"ko", "반복 가능한 문서/보고서 작업", "자료:", "사용자 메시지"},
		{"ru", "Повторяемая работа с документами/отчётами", "Материалы:", "Сообщение пользователя"},
		{"tr", "Tekrarlanabilir belge/rapor görevi", "Malzemeler:", "Kullanıcı mesajı"},
		{"vi", "Tác vụ tài liệu/báo cáo có thể lặp lại", "Tài liệu:", "Tin nhắn người dùng"},
		{"zh", "可重复的文档/报表任务", "材料：", "用户消息"},
		{"zh-TW", "可重复的文档/报表任务", "材料：", "用户消息"},
	}
	threadValue, err := jsonx.Parse([]byte(`{"title":"Report"}`))
	if err != nil {
		t.Fatal(err)
	}
	thread, ok := jsonx.AsObject(threadValue)
	if !ok {
		t.Fatal("thread is not an object")
	}
	for _, tc := range tests {
		got := localizedRecipes(tc.lang)
		if got[0].title != tc.title {
			t.Errorf("%s title = %q, want %q", tc.lang, got[0].title, tc.title)
		}
		if got[0].slots[0].label == "" {
			t.Errorf("%s input label is empty", tc.lang)
		}
		if promptForLanguage(tc.lang).materials != tc.materials {
			t.Errorf("%s prompt heading = %q, want %q", tc.lang, promptForLanguage(tc.lang).materials, tc.materials)
		}
		prompt, err := buildExtractPrompt(&got[0], &recipeSignals{threadID: "thread", userAnchors: []recipeAnchor{{slotID: "message"}}}, thread, tc.lang)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, tc.fallback) {
			t.Errorf("%s attachment-only fallback = %q, want %q", tc.lang, prompt, tc.fallback)
		}
		if tc.lang == "ko" {
			if strings.Contains(prompt, "「") || !strings.Contains(prompt, "skill") || !strings.Contains(prompt, "turn") {
				t.Errorf("Korean prompt punctuation/glossary = %q", prompt)
			}
		}
	}
	prompt, err := buildExtractPrompt(&localizedRecipes("en")[0], &recipeSignals{threadID: "thread"}, thread, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Extract the already-working") || !strings.Contains(prompt, "Materials:") || !strings.Contains(prompt, "Requirements:") {
		t.Fatalf("English prefilled prompt = %q", prompt)
	}

	english := localizedRecipes("en-US")
	_ = localizedRecipes("ja")
	_ = localizedRecipes("zh-TW")
	if got := english[0].slots[0].label; got != "Input materials (attachments or file references)" {
		t.Fatalf("interleaved English checklist label = %q", got)
	}
	simplified := localizedRecipes("zh")
	traditional := localizedRecipes("zh-TW")
	for i := range recipes {
		if simplified[i].title != recipes[i].title || simplified[i].description != recipes[i].description {
			t.Fatalf("Chinese recipe %q changed from legacy copy", recipes[i].id)
		}
		if traditional[i].title != recipes[i].title || traditional[i].description != recipes[i].description {
			t.Fatalf("Traditional Chinese recipe %q changed from legacy copy", recipes[i].id)
		}
		for j := range recipes[i].slots {
			if simplified[i].slots[j].label != recipes[i].slots[j].label || traditional[i].slots[j].label != recipes[i].slots[j].label {
				t.Fatalf("Chinese slot %q changed from legacy copy", recipes[i].slots[j].key)
			}
		}
	}
	if simplified[2].title != traditional[2].title || simplified[2].description != traditional[2].description {
		t.Fatal("Chinese recipe copy differs between zh and zh-TW")
	}
	for i := range simplified[2].slots {
		if simplified[2].slots[i].label != traditional[2].slots[i].label {
			t.Fatalf("Chinese slot %q differs between zh and zh-TW", simplified[2].slots[i].key)
		}
	}
}
