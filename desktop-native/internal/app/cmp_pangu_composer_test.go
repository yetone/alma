package app

import (
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func autoSpaceApp(on bool) (*App, *ui.Tester) {
	a, _ := liveApp()
	a.defaultModel = "p:m"
	if on {
		a.settingsTree = map[string]any{"chat": map[string]any{"autoSpaceCjk": true}}
	}
	tt := ui.NewTester(a.View, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	return a, tt
}

// setDraft puts s in the composer with the caret after it.
func setDraft(a *App, tt *ui.Tester, s string) {
	a.draft[a.current] = s
	a.cmp.caret, a.cmp.caretKey = utf8.RuneCountInString(s), a.current
	tt.Frame()
	tt.Frame()
}

// The desktop composer adds Pangu spaces to typed and IME-committed text
// only when chat.autoSpaceCjk is on.
func TestComposerAutoSpaceCjk(t *testing.T) {
	a, tt := autoSpaceApp(true)
	tt.Type("打开alma的settings页面")
	tt.Frame()
	if got, want := a.draft[a.current], "打开 alma 的 settings 页面"; got != want {
		t.Fatalf("IME/typed commit = %q, want %q", got, want)
	}

	// Per-keystroke typing matches the same rule.
	a, tt = autoSpaceApp(true)
	for _, s := range []string{"打", "开", "a", "l", "的"} {
		tt.Type(s)
		tt.Frame()
	}
	if got, want := a.draft[a.current], "打开 al 的"; got != want {
		t.Fatalf("per-keystroke = %q, want %q", got, want)
	}

	// Typing undo takes the character and its automatic space together.
	a, tt = autoSpaceApp(true)
	setDraft(a, tt, "打开")
	tt.Type("a")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开 a" {
		t.Fatalf("typed %q", got)
	}
	tt.Command("undo")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开" {
		t.Fatalf("undo left %q, want %q", got, "打开")
	}
	tt.Command("redo")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开 a" {
		t.Fatalf("redo left %q", got)
	}
}

// A trailing automatic space keeps the caret before it, so the next typed
// character attaches to the Latin word instead of jumping past the space.
func TestComposerAutoSpaceCjkCaret(t *testing.T) {
	a, tt := autoSpaceApp(true)
	a.draft[a.current] = "a文"
	a.cmp.caret, a.cmp.caretKey = 1, a.current
	tt.Frame()
	tt.Frame()
	tt.Type("b")
	tt.Frame()
	if got := a.draft[a.current]; got != "ab 文" {
		t.Fatalf("after b: %q", got)
	}
	tt.Type("c")
	tt.Frame()
	if got, want := a.draft[a.current], "abc 文"; got != want {
		t.Fatalf("caret was after the auto space: %q, want %q", got, want)
	}
}

// Only the final commit of a composition is spaced; the preedit leaves
// the draft alone.
func TestComposerAutoSpaceCjkCompose(t *testing.T) {
	a, tt := autoSpaceApp(true)
	tt.Compose("zhong", 5)
	tt.Frame()
	tt.Compose("中", 1)
	tt.Frame()
	if got := a.draft[a.current]; got != "" {
		t.Fatalf("preedit changed the draft: %q", got)
	}
	tt.Type("中")
	tt.Frame()
	if got := a.draft[a.current]; got != "中" {
		t.Fatalf("commit = %q", got)
	}

	// A multi-character commit gets its internal spaces too.
	a, tt = autoSpaceApp(true)
	tt.Compose("打开alma的settings页面", 1)
	tt.Frame()
	tt.Type("打开alma的settings页面")
	tt.Frame()
	if got, want := a.draft[a.current], "打开 alma 的 settings 页面"; got != want {
		t.Fatalf("multi-char commit = %q, want %q", got, want)
	}

	// Enter while composing commits the candidate with spacing and does
	// not submit.
	a, tt = autoSpaceApp(true)
	setDraft(a, tt, "abc")
	tt.Compose("中", 1)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.draft[a.current]; got != "abc 中" {
		t.Fatalf("composing Enter = %q", got)
	}
}

// A multi-character commit that itself introduces Markdown code is not
// spaced inside that code.
func TestComposerAutoSpaceCjkCommitIntroducesCode(t *testing.T) {
	for _, tc := range []struct {
		name, insert string
	}{
		{"inline code", "`中文abc`"},
		{"fenced code", "```\n中文abc\n```"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := autoSpaceApp(true)
			tt.Type(tc.insert)
			tt.Frame()
			if got := a.draft[a.current]; got != tc.insert {
				t.Fatalf("commit = %q, want %q", got, tc.insert)
			}
		})
	}
}

// Paste, app fills and edits inside code are never spaced; turning the
// setting off stops spacing on the next keystroke.
func TestComposerAutoSpaceCjkScope(t *testing.T) {
	a, tt := autoSpaceApp(true)
	tt.SetClipboard("打开alma")
	tt.Command("paste")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开alma" {
		t.Fatalf("paste was spaced: %q", got)
	}

	a, tt = autoSpaceApp(true)
	setDraft(a, tt, "```\n")
	tt.Type("打开alma")
	tt.Frame()
	if got := a.draft[a.current]; got != "```\n打开alma" {
		t.Fatalf("fenced code was spaced: %q", got)
	}
	setDraft(a, tt, "`")
	tt.Type("打开alma")
	tt.Frame()
	if got := a.draft[a.current]; got != "`打开alma" {
		t.Fatalf("inline code was spaced: %q", got)
	}
	setDraft(a, tt, "`x`中")
	tt.Type("a")
	tt.Frame()
	if got := a.draft[a.current]; got != "`x`中a" {
		t.Fatalf("text after inline code was spaced: %q", got)
	}

	// An app fill of the draft is not spaced.
	a, tt = autoSpaceApp(true)
	setDraft(a, tt, "打开alma")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开alma" {
		t.Fatalf("app fill was spaced: %q", got)
	}

	// Default off: text is left exactly as typed.
	a, tt = autoSpaceApp(false)
	tt.Type("打开alma的settings页面")
	tt.Frame()
	if got := a.draft[a.current]; got != "打开alma的settings页面" {
		t.Fatalf("setting off still spaced: %q", got)
	}

	// Turning it on and off takes effect without reloading the composer.
	a, tt = autoSpaceApp(false)
	tt.Type("打开alma")
	tt.Frame()
	a.settingsTree = map[string]any{"chat": map[string]any{"autoSpaceCjk": true}}
	tt.Frame()
	tt.Type("的settings")
	tt.Frame()
	if got, want := a.draft[a.current], "打开alma 的 settings"; got != want {
		t.Fatalf("turned on: %q, want %q", got, want)
	}
	a.settingsTree = map[string]any{"chat": map[string]any{"autoSpaceCjk": false}}
	tt.Frame()
	tt.Type("页面")
	tt.Frame()
	if got, want := a.draft[a.current], "打开alma 的 settings页面"; got != want {
		t.Fatalf("turned off: %q, want %q", got, want)
	}
}

// Settings → Chat has the switch, saves it, puts it back on reset and
// Restore defaults, and search finds it.
func TestChatAutoSpaceCjkSetting(t *testing.T) {
	if v, ok := settingsDefaults["chat.autoSpaceCjk"]; !ok || v != false {
		t.Fatalf("settingsDefaults[chat.autoSpaceCjk] = %v (%v), want false", v, ok)
	}
	if v, ok := paletteDefaults["chat.autoSpaceCjk"]; !ok || v != false {
		t.Fatalf("paletteDefaults[chat.autoSpaceCjk] = %v (%v), want false", v, ok)
	}
	// Existing chat defaults stay as they were.
	for path, want := range map[string]any{
		"chat.streamResponse":          true,
		"chat.showTokenUsage":          true,
		"chat.autoCollapseReasoning":   false,
		"chat.autoSuggestions.enabled": true,
	} {
		if got := settingsDefaults[path]; got != want {
			t.Errorf("settingsDefaults[%s] = %v, want %v", path, got, want)
		}
	}

	sAdvOpen = map[string]bool{}
	t.Cleanup(func() { sAdvOpen = map[string]bool{} })
	sh := newSettingsHarness(t, "chat", 3600)
	sh.frames(20)
	if !sh.tt.HasText("Space between Chinese and English") {
		t.Fatalf("no space row: %q", sh.tt.Texts())
	}
	if !sh.tt.HasText("Add a space between Chinese characters and Latin letters or numbers while typing") {
		t.Fatalf("no space description: %q", sh.tt.Texts())
	}
	hits := sh.a.settingsSearch("pangu")
	if len(hits) == 0 || hits[0].anchor != "settings-chat-auto-space-cjk" {
		t.Fatalf("search pangu = %+v", hits)
	}

	sh.clickSwitch(t, "Space between Chinese and English")
	sh.waitPut(t, 1)
	sh.frames(5)
	if !sh.a.sw.on("chat.autoSpaceCjk") {
		t.Fatal("the switch did not turn the setting on")
	}
	sh.mu.Lock()
	saved := sh.puts[len(sh.puts)-1]["chat"].(map[string]any)["autoSpaceCjk"]
	sh.mu.Unlock()
	if saved != true {
		t.Fatalf("saved chat.autoSpaceCjk = %v, want true", saved)
	}

	// The row's reset puts it back to the default, off.
	sh.a.resetPath("chat.autoSpaceCjk")
	if sh.a.sw.on("chat.autoSpaceCjk") || !sh.a.isDefault("chat.autoSpaceCjk") {
		t.Fatal("reset did not turn the setting off")
	}

	// Restore defaults on the Chat page covers it too.
	sh.a.sw.set("chat.autoSpaceCjk", true)
	if sh.a.pageAtDefaults("chat") {
		t.Fatal("chat page reads at defaults with auto spacing on")
	}
	sh.a.restoreDefaults("chat")
	if sh.a.sw.on("chat.autoSpaceCjk") {
		t.Fatal("Restore defaults left auto spacing on")
	}
}
