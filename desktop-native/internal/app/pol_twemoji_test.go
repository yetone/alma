package app

// Message emoji draw as Twemoji again (they had been the system's since
// the native rewrite): the scan finds the sequences twemoji.parse does and
// names their files as it does, and a message lays them out as objects
// that copy, select and read as the emoji they stand for.

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestPolTwFind(t *testing.T) {
	for _, c := range []struct {
		in, emoji, key string // emoji "" when none is found
	}{
		{"😀", "😀", "1f600"},
		{"hi 👋 there", "👋", "1f44b"},
		{"❤️", "❤️", "2764"},
		{"👍🏽", "👍🏽", "1f44d-1f3fd"},
		{"👩‍💻", "👩‍💻", "1f469-200d-1f4bb"},
		{"👩🏽‍💻!", "👩🏽‍💻", "1f469-1f3fd-200d-1f4bb"},
		{"👨‍👩‍👧‍👦", "👨‍👩‍👧‍👦", "1f468-200d-1f469-200d-1f467-200d-1f466"},
		{"🏳️‍🌈", "🏳️‍🌈", "1f3f3-200d-1f308"},
		{"🏳‍🌈", "🏳‍🌈", "1f3f3-200d-1f308"}, // its U+FE0F left out
		{"🏴‍☠️", "🏴‍☠️", "1f3f4-200d-2620"},
		{"👁️‍🗨️", "👁️‍🗨️", "1f441-200d-1f5e8"},
		{"🇺🇸 and 🇯🇵", "🇺🇸", "1f1fa-1f1f8"},
		{"🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "1f3f4-e0067-e0062-e0065-e006e-e0067-e007f"},
		{"press 1️⃣", "1️⃣", "31-20e3"},
		{"#️⃣", "#️⃣", "23-20e3"},
		{"*⃣", "*⃣", "2a-20e3"},
		{"©️", "©️", "a9"},
		{"😀🏽", "😀", "1f600"},  // no tone for it: the emoji alone
		{"😀‍😀", "😀", "1f600"}, // a sequence Twemoji lacks: its longest prefix
		{"🧑‍🧑‍🧒", "🧑‍🧑‍🧒", "1f9d1-200d-1f9d1-200d-1f9d2"}, // Emoji 15.1, in jdecked's set
		{"© 2026 ®", "", ""},   // text unless asked for as emoji
		{"☺︎ text ❤︎", "", ""}, // U+FE0E: text presentation
		{"a 12 #3 *", "", ""},
		{"plain ASCII", "", ""},
		{"你好，世界。こんにちは", "", ""},
		{"", "", ""},
	} {
		start, end, svg, ok := polTwFind(c.in)
		if c.emoji == "" {
			if ok {
				t.Errorf("%q: found %q, want none", c.in, c.in[start:end])
			}
			continue
		}
		if !ok || svg == nil {
			t.Errorf("%q: no emoji, want %q", c.in, c.emoji)
			continue
		}
		if got := c.in[start:end]; got != c.emoji {
			t.Errorf("%q: found %q, want %q", c.in, got, c.emoji)
		}
		if got := polTwKey(c.in[start:end]); got != c.key {
			t.Errorf("%q: key %s, want %s", c.in, got, c.key)
		}
	}
}

// Every file's first code point gets past the scan's cheap reject.
func TestPolTwStartsCovered(t *testing.T) {
	polTwOnce.Do(func() { polTwLoad(polTwArchive()) })
	if len(polTwIndex) < 4000 {
		t.Fatalf("index holds %d files", len(polTwIndex))
	}
	for key := range polTwIndex {
		first, _, _ := strings.Cut(key, "-")
		var r rune
		for _, h := range first {
			r = r*16 + rune(strings.IndexRune("0123456789abcdef", h))
		}
		if r < 0x80 || r >= 0xe000 && r <= 0xf8ff {
			continue // a keycap's ASCII, or private use
		}
		if !polTwStart(r) {
			t.Errorf("%s: its first code point %x does not start a sequence", key, r)
		}
	}
}

func BenchmarkPolTwFindPlain(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps over the lazy dog. 敏捷的棕色狐狸跳过了懒狗。", 20)
	for b.Loop() {
		polTwFind(s)
	}
}

const twReply = "# Release 🎉\n\nShip it 🚀 now 👍🏽, the 🇯🇵 build too.\n\n" +
	"- tests ✅ pass\n- 👩‍💻 reviewed, 1️⃣ note\n\n🎉🚀✨\n\n`inline 😀 code` stays text."

// twApp is a thread with a user message and a reply holding emoji.
func twApp(t *testing.T) (*App, *threadState) {
	t.Helper()
	a, ts := liveApp()
	d0, d1 := 0, 1
	ts.data.Messages = []api.Message{
		{ID: "u1", ThreadID: "t1", Message: api.UIMessage{ID: "u1", Role: "user", Parts: []api.Part{
			narrowPart(t, map[string]any{"type": "text", "text": "Hi 👋 does 🏳️‍🌈 work?"}),
		}}, Metadata: api.Meta{Depth: &d0}},
		{ID: "a1", ThreadID: "t1", Message: api.UIMessage{ID: "a1", Role: "assistant", Parts: []api.Part{
			narrowPart(t, map[string]any{"type": "text", "state": "done", "text": twReply}),
		}}, Metadata: api.Meta{Depth: &d1}},
	}
	return a, ts
}

func TestMessageEmojiTwemoji(t *testing.T) {
	a, _ := twApp(t)
	var sel ui.TextSelection
	tt := ui.NewTester(func(c *ui.Context) {
		a.View(c)
		sel, _ = c.TextSelection()
	}, 1100, 900)
	for range 4 {
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	// The paragraphs read (and announce) as their text, emoji and all.
	for _, s := range []string{"Ship it 🚀 now 👍🏽, the 🇯🇵 build too.", "Release 🎉", "🎉🚀✨", "Hi 👋 does 🏳️‍🌈 work?"} {
		if !tt.HasText(s) {
			t.Errorf("no text %q: %q", s, tt.Texts())
		}
	}
	// Select the reply's paragraph and copy it.
	r, ok := tt.Find("Ship it 🚀 now 👍🏽, the 🇯🇵 build too.")
	if !ok {
		t.Fatal("reply paragraph not shown")
	}
	tt.Press(r.X+1, r.Y+r.H/2)
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Move(r.X+r.W-1, r.Y+r.H/2)
	tt.Release(r.X+r.W-1, r.Y+r.H/2)
	tt.Frame()
	tt.Frame()
	if len(sel.Parts) == 0 {
		t.Fatal("dragging over the paragraph selected nothing")
	}
	// The emoji are laid out as objects…
	objects := 0
	var parts []string
	for _, p := range sel.Parts {
		objects += strings.Count(p.Text, "\uFFFC")
		parts = append(parts, msgSelPartText(p))
	}
	if objects < 3 {
		t.Errorf("paragraph lays out %d objects, want the 3 emoji: %+v", objects, sel.Parts)
	}
	// …which the selection toolbar's text and the clipboard give back.
	if got := strings.Join(parts, ""); !strings.Contains(got, "🚀 now 👍🏽, the 🇯🇵 build") || strings.ContainsRune(got, '\uFFFC') {
		t.Errorf("selected text %q", got)
	}
	tt.Key(ui.Super, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "🚀 now 👍🏽, the 🇯🇵 build") || strings.ContainsRune(got, '\uFFFC') {
		t.Errorf("copied %q", got)
	}
}

func TestPolEmojiStyle(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, "twemoji"},
		{"", "twemoji"},
		{"twemoji", "twemoji"},
		{"unknown", "twemoji"},
		{123, "twemoji"},
		{"system", "system"},
	} {
		if got := polEmojiStyle(c.in); got != c.want {
			t.Errorf("polEmojiStyle(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
	if (*App)(nil).polSystemEmoji() {
		t.Error("nil App must default to twemoji")
	}
	a := New()
	defer a.Close()
	if a.polSystemEmoji() || a.polInlineEmoji() == nil {
		t.Error("default App must use twemoji")
	}
	// Client-only / launch UI fallback when settingsTree is nil.
	a.launchUI = map[string]any{"emojiStyle": "system"}
	if !a.polSystemEmoji() || a.polInlineEmoji() != nil {
		t.Error("launchUI emojiStyle=system must disable InlineEmoji")
	}
	// settingsTree overrides launchUI.
	a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "twemoji"}}
	if a.polSystemEmoji() || a.polInlineEmoji() == nil {
		t.Error("settingsTree emojiStyle=twemoji must re-enable InlineEmoji")
	}
	a.settingsTree["ui"].(map[string]any)["emojiStyle"] = "system"
	if !a.polSystemEmoji() || a.polInlineEmoji() != nil {
		t.Error("settingsTree emojiStyle=system must disable InlineEmoji")
	}
}

func TestMessageEmojiStyleToggle(t *testing.T) {
	a, _ := twApp(t)
	defer a.Close()
	var sel ui.TextSelection
	tt := ui.NewTester(func(c *ui.Context) {
		a.View(c)
		sel, _ = c.TextSelection()
	}, 1100, 900)
	selectLine := func(target string) (int, string) {
		for range 4 {
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
		}
		r, ok := tt.Find(target)
		if !ok {
			t.Fatalf("target %q not shown: %q", target, tt.Texts())
		}
		tt.Press(r.X+1, r.Y+r.H/2)
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Move(r.X+r.W-1, r.Y+r.H/2)
		tt.Release(r.X+r.W-1, r.Y+r.H/2)
		tt.Frame()
		tt.Frame()
		if len(sel.Parts) == 0 {
			t.Fatalf("dragging over %q selected nothing", target)
		}
		n := 0
		var parts []string
		for _, p := range sel.Parts {
			n += strings.Count(p.Text, "\uFFFC")
			parts = append(parts, msgSelPartText(p))
		}
		return n, strings.Join(parts, "")
	}

	replyLine := "Ship it 🚀 now 👍🏽, the 🇯🇵 build too."
	userLine := "Hi 👋 does 🏳️‍🌈 work?"

	if got, txt := selectLine(replyLine); got < 3 || !strings.Contains(txt, "🚀 now 👍🏽, the 🇯🇵") {
		t.Fatalf("default twemoji reply objects=%d text=%q, want >=3", got, txt)
	}
	if got, txt := selectLine(userLine); got < 2 || !strings.Contains(txt, "👋") || !strings.Contains(txt, "🏳️‍🌈") {
		t.Fatalf("default twemoji user objects=%d text=%q, want >=2", got, txt)
	}

	// Switch live to system emoji without restarting.
	a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "system"}}
	if got, txt := selectLine(replyLine); got != 0 || !strings.Contains(txt, "🚀 now 👍🏽, the 🇯🇵") {
		t.Fatalf("system emoji reply objects=%d text=%q, want 0 with emoji intact", got, txt)
	}
	if got, txt := selectLine(userLine); got != 0 || !strings.Contains(txt, "👋") || !strings.Contains(txt, "🏳️‍🌈") {
		t.Fatalf("system emoji user objects=%d text=%q, want 0 with emoji intact", got, txt)
	}
	// Switching back to twemoji restores inline SVG objects immediately in both.
	a.settingsTree["ui"].(map[string]any)["emojiStyle"] = "twemoji"
	if got, _ := selectLine(replyLine); got < 3 {
		t.Fatalf("restored twemoji reply objects = %d, want >= 3", got)
	}
	if got, _ := selectLine(userLine); got < 2 {
		t.Fatalf("restored twemoji user objects = %d, want >= 2", got)
	}
}

func TestPolEmojiElement(t *testing.T) {
	a := New()
	defer a.Close()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Padding(10).Children(func() { a.polEmoji(c, "🦊", 16) })
	}, 120, 60)
	tt.Frame()
	if tt.HasText("🦊") {
		t.Fatalf("twemoji mode drew text %q instead of SVG image", tt.Texts())
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "system"}}
	tt.Frame()
	if !tt.HasText("🦊") {
		t.Fatalf("system mode did not draw native emoji text: %q", tt.Texts())
	}
}

func TestBotIMAndLiveTranslateEmojiStyle(t *testing.T) {
	a := New()
	defer a.Close()
	p := paletteLight

	tt := ui.NewTester(func(c *ui.Context) {
		a.botIMMarkdownText(c, p, "Hello 🦊")
	}, 400, 120)
	tt.Frame()
	if botIMMds[a] == nil || botIMMds[a].o.InlineEmoji == nil {
		t.Fatal("Bot IM should start with Twemoji InlineEmoji")
	}
	st := a.lt()
	s := a.msgMarkdown(p)
	if lo := st.optsFor(&s.prose, p); lo.plain.InlineEmoji == nil || lo.muted.InlineEmoji == nil {
		t.Fatal("Live Translate should start with Twemoji InlineEmoji")
	}

	a.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "system"}}
	tt.Frame()
	if botIMMds[a].o.InlineEmoji != nil {
		t.Fatal("Bot IM InlineEmoji stayed non-nil in system mode")
	}
	s = a.msgMarkdown(p)
	if lo := st.optsFor(&s.prose, p); lo.plain.InlineEmoji != nil || lo.muted.InlineEmoji != nil {
		t.Fatal("Live Translate InlineEmoji stayed non-nil in system mode")
	}

	a.settingsTree["ui"].(map[string]any)["emojiStyle"] = "twemoji"
	tt.Frame()
	if botIMMds[a].o.InlineEmoji == nil {
		t.Fatal("Bot IM InlineEmoji did not restore in twemoji mode")
	}
	s = a.msgMarkdown(p)
	if lo := st.optsFor(&s.prose, p); lo.plain.InlineEmoji == nil || lo.muted.InlineEmoji == nil {
		t.Fatal("Live Translate InlineEmoji did not restore in twemoji mode")
	}
}

func TestPromptRunnerEmojiOwnership(t *testing.T) {
	root := New()
	defer root.Close()
	remote := New()
	defer remote.Close()
	remote.rc.parent = root
	child := New()
	defer child.Close()

	// Child has opposite setting from local root; both runner title and History
	// icon must follow local root.
	root.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "system"}}
	child.settingsTree = map[string]any{"ui": map[string]any{"emojiStyle": "twemoji"}}
	icon := "🦊"
	r := &qwPaRunner{
		main:     remote,
		child:    child,
		app:      &api.QwPaApp{ID: "pa1", Name: "Fox App", Icon: &icon},
		hist:     &qwPaHist{appID: "pa1", name: "Fox App", icon: "🦊", open: map[string]bool{}},
		histOpen: true,
	}
	render := func() (titleHasText, histHasText bool) {
		t1 := ui.NewTester(func(c *ui.Context) { r.titleBar(c, paletteLight) }, 400, 60)
		t1.Frame()
		t2 := ui.NewTester(func(c *ui.Context) {
			qwPaHistoryDialog(c, paletteLight, child, r.emojiOwner(), r.hist, &r.histPres, true, func() {}, func(string) {}, func(map[string]any) {})
		}, 600, 500)
		t2.Frame()
		t2.Advance(300 * time.Millisecond)
		t2.Frame()
		return t1.HasText("🦊"), t2.HasText("🦊")
	}

	if title, hist := render(); !title || !hist {
		t.Fatalf("root=system, child=twemoji: title=%v hist=%v, want both true", title, hist)
	}
	root.settingsTree["ui"].(map[string]any)["emojiStyle"] = "twemoji"
	child.settingsTree["ui"].(map[string]any)["emojiStyle"] = "system"
	if title, hist := render(); title || hist {
		t.Fatalf("root=twemoji, child=system: title=%v hist=%v, want both false", title, hist)
	}
}

func TestClientOnlyEmojiStyleAndLiveTranslate(t *testing.T) {
	r, k, row := gd1ClientApp(t, gd1TestSettings)
	r.sw = settingsWindow{}
	r.showSettings("ui", "")
	tt := ui.NewTester(r.SettingsView, 980, 740)
	tt.Frame()
	r.sw.set("ui.emojiStyle", "system")
	r.saveSettings()
	row.wait(t, "emojiStyle saved to client-only row", func() bool {
		u, _ := row.tree()["ui"].(map[string]any)
		return u["emojiStyle"] == "system"
	})
	row.wait(t, "save applied", func() bool { return !r.sw.saving })
	if !r.polSystemEmoji() {
		t.Fatal("client-only root did not apply system emoji")
	}
	// Clicking Live Translate in client-only mode must not manufacture a
	// backend settingsTree and wipe out launchUI.
	r.ltSetMode(ltBilingual)
	if r.settingsTree != nil || !r.swClientOnly() {
		t.Fatalf("ltSetMode broke client-only state: settingsTree=%v swClientOnly=%v", r.settingsTree, r.swClientOnly())
	}
	if !r.polSystemEmoji() {
		t.Fatal("client-only root lost system emoji after ltSetMode")
	}
	k.rcSync()
	if !k.polSystemEmoji() {
		t.Fatal("remote chat did not inherit client-only system emoji after rcSync")
	}
}

func TestSettingsEmojiStyleSaveAndReset(t *testing.T) {
	sh := newSettingsHarness(t, "ui", 2400)
	sh.frames(20)
	if sh.a.polSystemEmoji() {
		t.Fatal("default should be twemoji")
	}
	if _, ok := resetNear(sh, "Emoji Style"); ok {
		t.Fatal("Emoji Style shows reset at its default")
	}
	// Find the "System" segment on the Emoji Style row (nearest vertically to the title).
	titleRect, ok := sh.tt.Find("Emoji Style")
	if !ok {
		t.Fatalf("Emoji Style row not shown: %q", sh.tt.Texts())
	}
	var sysRect ui.Rect
	foundSys := false
	for _, r := range sh.tt.FindAll("System") {
		if r.Y+r.H/2 >= titleRect.Y-24 && r.Y+r.H/2 <= titleRect.Y+titleRect.H+24 {
			sysRect, foundSys = r, true
			break
		}
	}
	if !foundSys {
		t.Fatalf("System segment not found near Emoji Style row: %q", sh.tt.Texts())
	}
	sh.tt.ClickAt(sysRect.X+sysRect.W/2, sysRect.Y+sysRect.H/2)
	sh.waitPut(t, 1)
	sh.frames(5)
	if !sh.a.polSystemEmoji() {
		t.Fatal("clicking System did not apply ui.emojiStyle=system")
	}
	resetBtn, ok := resetNear(sh, "Emoji Style")
	if !ok {
		t.Fatalf("no reset button on Emoji Style after change: %q", sh.tt.Texts())
	}
	n := sh.putCount()
	sh.tt.ClickAt(resetBtn.X+resetBtn.W/2, resetBtn.Y+resetBtn.H/2)
	sh.waitPut(t, n+1)
	sh.frames(5)
	if sh.a.polSystemEmoji() {
		t.Fatal("reset did not restore ui.emojiStyle to twemoji")
	}
}

// TestTwemojiShots writes the thread in light and dark to $TWEMOJI_SHOTS.
func TestTwemojiShots(t *testing.T) {
	dir := os.Getenv("TWEMOJI_SHOTS")
	if dir == "" {
		t.Skip("TWEMOJI_SHOTS not set")
	}
	for _, dark := range []bool{false, true} {
		a, _ := twApp(t)
		tt := ui.NewTester(a.View, 1100, 760)
		tt.SetScale(2)
		tt.SetDark(dark)
		for range 5 {
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
		}
		name := "light"
		if dark {
			name = "dark"
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "twemoji-"+name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		a.Close()
	}
}
