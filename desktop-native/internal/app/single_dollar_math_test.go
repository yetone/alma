package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func collectInlineMath(ext parser.Extensions, src string) []string {
	d := parser.New(ext)
	d.Set(src)
	var out []string
	for j := 1; j < d.Len(); j++ {
		for _, in := range d.Inlines(j) {
			if in.Kind == parser.Math {
				out = append(out, in.Text)
			}
		}
	}
	return out
}

// Default (unset) chat.singleDollarTextMath enables ExtDollarMath across chat
// prose, thinking, user bubbles, and other desktop chat markdown surfaces,
// while an explicit false opts out.
func TestSingleDollarMathDefaultAndOptOut(t *testing.T) {
	if settingsDefaults["chat.singleDollarTextMath"] != true {
		t.Fatalf("settingsDefaults[chat.singleDollarTextMath] = %v, want true", settingsDefaults["chat.singleDollarTextMath"])
	}
	if paletteDefaults["chat.singleDollarTextMath"] != true {
		t.Fatalf("paletteDefaults[chat.singleDollarTextMath] = %v, want true", paletteDefaults["chat.singleDollarTextMath"])
	}

	a := New()
	t.Cleanup(a.Close)

	// Unset settings: default enables single-dollar math.
	if !a.chatDollarMath() {
		t.Fatal("chatDollarMath() = false with unset settings, want true")
	}
	var sw settingsWindow
	if !sw.on("chat.singleDollarTextMath") {
		t.Fatal("settingsWindow.on(chat.singleDollarTextMath) = false when unset, want true")
	}
	if !sw.atDefault("chat.singleDollarTextMath") {
		t.Fatal("unset chat.singleDollarTextMath should count as at default")
	}

	s := a.msgMarkdown(paletteLight)
	if s.prose.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("default prose extensions = %b, missing ExtDollarMath", s.prose.Extensions)
	}
	if s.think.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("default think extensions = %b, missing ExtDollarMath", s.think.Extensions)
	}
	if u := a.mzUserOptions(paletteLight); u.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("default user bubble extensions = %b, missing ExtDollarMath", u.Extensions)
	}
	if r := a.w5ReasonOptions(paletteLight); r.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("default reasoning-with-images extensions = %b, missing ExtDollarMath", r.Extensions)
	}
	if h := a.hdcMarkdown(paletteLight); h.reply.Extensions&parser.ExtDollarMath == 0 || h.think.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("default herdr extensions reply=%b think=%b, missing ExtDollarMath", h.reply.Extensions, h.think.Extensions)
	}
	if a.md.Extensions&parser.ExtDollarMath == 0 || a.md.Math == nil || a.md.InlineMath == nil {
		t.Fatalf("default a.md missing ExtDollarMath or math callbacks: ext=%b math=%v inline=%v", a.md.Extensions, a.md.Math != nil, a.md.InlineMath != nil)
	}
	if pc := a.pjConsultTheme(paletteLight); pc.Extensions&parser.ExtDollarMath == 0 || pc.Math == nil || pc.InlineMath == nil {
		t.Fatalf("default pjConsultTheme missing ExtDollarMath or math callbacks")
	}
	if om := a.outMdOptions(paletteLight, &outPanelSt{}); om.Extensions&parser.ExtDollarMath == 0 || om.Math == nil || om.InlineMath == nil {
		t.Fatalf("default outMdOptions missing ExtDollarMath or math callbacks")
	}

	// Explicit opt-out: setting chat.singleDollarTextMath=false turns it off.
	a.settingsTree = map[string]any{"chat": map[string]any{"singleDollarTextMath": false}}
	if a.chatDollarMath() {
		t.Fatal("chatDollarMath() = true when explicitly false, want false")
	}
	sw.set("chat.singleDollarTextMath", false)
	if sw.on("chat.singleDollarTextMath") {
		t.Fatal("settingsWindow.on(chat.singleDollarTextMath) = true when explicitly false")
	}
	if sw.atDefault("chat.singleDollarTextMath") {
		t.Fatal("explicit false should not count as at default")
	}

	s = a.msgMarkdown(paletteLight)
	if s.prose.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out prose extensions = %b, still has ExtDollarMath", s.prose.Extensions)
	}
	if s.think.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out think extensions = %b, still has ExtDollarMath", s.think.Extensions)
	}
	if u := a.mzUserOptions(paletteLight); u.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out user bubble extensions = %b, still has ExtDollarMath", u.Extensions)
	}
	if r := a.w5ReasonOptions(paletteLight); r.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out reasoning extensions = %b, still has ExtDollarMath", r.Extensions)
	}
	if h := a.hdcMarkdown(paletteLight); h.reply.Extensions&parser.ExtDollarMath != 0 || h.think.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out herdr extensions reply=%b think=%b, still has ExtDollarMath", h.reply.Extensions, h.think.Extensions)
	}
	if a.md.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out a.md extensions = %b, still has ExtDollarMath", a.md.Extensions)
	}
	if pc := a.pjConsultTheme(paletteLight); pc.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("opted-out pjConsultTheme extensions = %b, still has ExtDollarMath", pc.Extensions)
	}
	// Codex \(...\), \[...\], and $$...$$ stay enabled even when opted out.
	if got := collectInlineMath(s.prose.Extensions, `\(q_\theta\)`); !slices.Equal(got, []string{`q_\theta`}) {
		t.Fatalf("opted-out Codex inline math = %q, want [q_\\theta]", got)
	}
}

// Default desktop chat parsing handles Gemini/Antigravity $...$ formulas,
// keeps Codex \(...\) / \[...\] / $$...$$ working, and preserves the money rule.
func TestGeminiAndCodexMathParsingWithDefaultExtensions(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	s := a.msgMarkdown(paletteLight)

	geminiSample := strings.Join([]string{
		`$A$ 区概率 $q_\theta = 0$， $B$ 区概率 $q_\theta = 1$`,
		`$\tilde{q}_0 = -5$、$\tilde{q}_1 = 5$`,
		`$\sigma(\tilde{q})$ and $\sigma(-5)$`,
		`$\tilde{q} \to -\infty$`,
		`$\tilde{q}_\theta \le -5$`,
	}, "\n\n")

	wantGemini := []string{
		`A`, `q_\theta = 0`, `B`, `q_\theta = 1`,
		`\tilde{q}_0 = -5`, `\tilde{q}_1 = 5`,
		`\sigma(\tilde{q})`, `\sigma(-5)`,
		`\tilde{q} \to -\infty`,
		`\tilde{q}_\theta \le -5`,
	}

	for _, tc := range []struct {
		name string
		ext  parser.Extensions
	}{
		{"prose", s.prose.Extensions},
		{"think", s.think.Extensions},
		{"user", a.mzUserOptions(paletteLight).Extensions},
		{"a.md", a.md.Extensions},
	} {
		got := collectInlineMath(tc.ext, geminiSample)
		if !slices.Equal(got, wantGemini) {
			t.Errorf("%s: Gemini inline math = %#v, want %#v", tc.name, got, wantGemini)
		}
		if got := collectInlineMath(tc.ext, `\(q_\theta\) and $\tilde{q}_\theta$`); !slices.Equal(got, []string{`q_\theta`, `\tilde{q}_\theta`}) {
			t.Errorf("%s: mixed Codex+Gemini math = %#v", tc.name, got)
		}
		if got := collectInlineMath(tc.ext, `costs $5 and $10 today`); len(got) != 0 {
			t.Errorf("%s: money phrase parsed as math: %#v", tc.name, got)
		}
	}

	// Display math blocks (\[...\] and $$...$$) continue to parse as MathBlock.
	for _, blockSrc := range []string{"$$\nq_\\theta = 0\n$$", "\\[\n\\tilde{q}_\\theta \\le -5\n\\]"} {
		d := parser.New(s.prose.Extensions)
		d.Set(blockSrc)
		found := false
		for j := 1; j < d.Len(); j++ {
			if d.Block(j).Kind == parser.MathBlock {
				found = true
			}
		}
		if !found {
			t.Errorf("%q did not parse as MathBlock", blockSrc)
		}
	}

	// Every extracted TeX expression lays out natively with KaTeX metrics.
	for _, tex := range append(wantGemini, `q_\theta`, `\tilde{q}_\theta`) {
		b, ok := mathLayout(tex, textBody, false)
		if !ok || b.w <= 0 {
			t.Errorf("mathLayout(%q) failed: ok=%v w=%v", tex, ok, b.w)
		}
	}
}

// End-to-end markdown.View render with default desktop chat options: Gemini
// single-dollar math and Codex \(...\) render as math objects (not raw dollars
// or backslash commands), while ordinary prices stay plain text.
func TestDefaultChatRendersGeminiMathAndKeepsMoneyText(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	s := a.msgMarkdown(paletteLight)

	src := "$A$ 区概率 $q_\\theta = 0$\n\n$\\tilde{q}_\\theta \\le -5$ and \\(q_\\theta\\)\n\ncosts $5 and $10 today"
	for _, tc := range []struct {
		name string
		opts *markdown.Options
	}{
		{"prose", &s.prose},
		{"think", &s.think},
	} {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Height(400).Padding(16).Children(func() {
				markdown.View(c, src, tc.opts)
			})
		}, 600, 400)
		for range 4 {
			tt.Frame()
		}
		joined := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(joined, "costs $5 and $10 today") {
			t.Errorf("%s: money phrase missing or mangled in rendered text: %q", tc.name, joined)
		}
		for _, raw := range []string{"$A$", "$q_", `\theta`, `\tilde`, `\(q_`} {
			if strings.Contains(joined, raw) {
				t.Errorf("%s: raw math token %q leaked into rendered text: %q", tc.name, raw, joined)
			}
		}
	}
}
