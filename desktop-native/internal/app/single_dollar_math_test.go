package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/yetone/alma/desktop-native/internal/api"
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

func dollarMathMsg(model string) *api.Message {
	raw, _ := json.Marshal(model)
	return &api.Message{
		ID:       "a1",
		ThreadID: "t1",
		Message:  api.UIMessage{ID: "a1", Role: "assistant"},
		Metadata: api.Meta{Extra: map[string]json.RawMessage{"model": raw}},
	}
}

func TestModelUsesSingleDollarMath(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  bool
	}{
		{"antigravity-acp:gemini-pro-orchestrator", true},
		{"google:gemini-2.5-pro", true},
		{"Gemini 4 Neon", true},
		{"plugin:openai-codex-auth:openai-codex:gpt-6.2-sol", false},
		{"xai:grok-4.7", false},
		{"anthropic:claude-opus-4-6", false},
		{"cursor:gemini-2.5-pro[effort=high]", true},
	} {
		if got := modelUsesSingleDollarMath(tc.model); got != tc.want {
			t.Errorf("modelUsesSingleDollarMath(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}

// Unset chat.singleDollarTextMath stays off. Gemini and Antigravity replies
// still parse $...$; Codex and Grok keep \(...\). An explicit true turns
// $...$ on for every reply.
func TestSingleDollarMathDefaultAndOptOut(t *testing.T) {
	if settingsDefaults["chat.singleDollarTextMath"] != false {
		t.Fatalf("settingsDefaults[chat.singleDollarTextMath] = %v, want false", settingsDefaults["chat.singleDollarTextMath"])
	}
	if _, ok := paletteDefaults["chat.singleDollarTextMath"]; ok {
		t.Fatalf("paletteDefaults should leave chat.singleDollarTextMath unset, got %v", paletteDefaults["chat.singleDollarTextMath"])
	}

	a := New()
	t.Cleanup(a.Close)

	if a.chatDollarMath() {
		t.Fatal("chatDollarMath() = true with unset settings, want false")
	}
	var sw settingsWindow
	if sw.on("chat.singleDollarTextMath") {
		t.Fatal("settingsWindow.on(chat.singleDollarTextMath) = true when unset, want false")
	}
	if !sw.atDefault("chat.singleDollarTextMath") {
		t.Fatal("unset chat.singleDollarTextMath should count as at default")
	}

	s := a.msgMarkdown(paletteLight)
	if s.prose.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default prose extensions = %b, still has ExtDollarMath", s.prose.Extensions)
	}
	if s.think.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default think extensions = %b, still has ExtDollarMath", s.think.Extensions)
	}
	if s.proseDollar.Extensions&parser.ExtDollarMath == 0 || s.thinkDollar.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("dollar copies missing ExtDollarMath: prose=%b think=%b", s.proseDollar.Extensions, s.thinkDollar.Extensions)
	}
	if u := a.mzUserOptions(paletteLight); u.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default user bubble extensions = %b, still has ExtDollarMath", u.Extensions)
	}
	if r := a.w5ReasonOptions(paletteLight, dollarMathMsg("plugin:openai-codex-auth:openai-codex:gpt-6.2-sol")); r.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("Codex reasoning extensions = %b, still has ExtDollarMath", r.Extensions)
	}
	if r := a.w5ReasonOptions(paletteLight, dollarMathMsg("antigravity-acp:gemini-pro-orchestrator")); r.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("Gemini reasoning extensions = %b, missing ExtDollarMath", r.Extensions)
	}
	if h := a.hdcMarkdown(paletteLight); h.reply.Extensions&parser.ExtDollarMath != 0 || h.think.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default herdr extensions reply=%b think=%b, still has ExtDollarMath", h.reply.Extensions, h.think.Extensions)
	}
	if a.md.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default a.md extensions = %b, still has ExtDollarMath", a.md.Extensions)
	}
	if a.md.Math == nil || a.md.InlineMath == nil {
		t.Fatal("a.md is missing math callbacks")
	}
	if pc := a.pjConsultTheme(paletteLight); pc.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default pjConsultTheme extensions = %b, still has ExtDollarMath", pc.Extensions)
	}
	if om := a.outMdOptions(paletteLight, &outPanelSt{}); om.Extensions&parser.ExtDollarMath != 0 {
		t.Fatalf("default outMdOptions extensions = %b, still has ExtDollarMath", om.Extensions)
	}

	gemini := dollarMathMsg("antigravity-acp:gemini-pro-orchestrator")
	codex := dollarMathMsg("plugin:openai-codex-auth:openai-codex:gpt-6.2-sol")
	if !a.msgWantsDollarMath(gemini) {
		t.Fatal("Gemini reply should parse $...$")
	}
	if a.msgWantsDollarMath(codex) {
		t.Fatal("Codex reply should leave $...$ as text")
	}
	if a.msgProseOpts(paletteLight, gemini).Extensions&parser.ExtDollarMath == 0 {
		t.Fatal("Gemini prose missing ExtDollarMath")
	}
	if a.msgProseOpts(paletteLight, codex).Extensions&parser.ExtDollarMath != 0 {
		t.Fatal("Codex prose still has ExtDollarMath")
	}

	a.settingsTree = map[string]any{"chat": map[string]any{"singleDollarTextMath": true}}
	if !a.chatDollarMath() {
		t.Fatal("chatDollarMath() = false when explicitly true")
	}
	if !a.msgWantsDollarMath(codex) {
		t.Fatal("explicit true should parse $...$ on a Codex reply")
	}
	s = a.msgMarkdown(paletteLight)
	if s.prose.Extensions&parser.ExtDollarMath == 0 || s.think.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in prose/think missing ExtDollarMath: prose=%b think=%b", s.prose.Extensions, s.think.Extensions)
	}
	if u := a.mzUserOptions(paletteLight); u.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in user bubble extensions = %b, missing ExtDollarMath", u.Extensions)
	}
	if r := a.w5ReasonOptions(paletteLight, codex); r.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in Codex reasoning extensions = %b, missing ExtDollarMath", r.Extensions)
	}
	if h := a.hdcMarkdown(paletteLight); h.reply.Extensions&parser.ExtDollarMath == 0 || h.think.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in herdr extensions reply=%b think=%b, missing ExtDollarMath", h.reply.Extensions, h.think.Extensions)
	}
	if a.md.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in a.md extensions = %b, missing ExtDollarMath", a.md.Extensions)
	}
	if pc := a.pjConsultTheme(paletteLight); pc.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in pjConsultTheme extensions = %b, missing ExtDollarMath", pc.Extensions)
	}
	if om := a.outMdOptions(paletteLight, &outPanelSt{}); om.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("opted-in outMdOptions extensions = %b, missing ExtDollarMath", om.Extensions)
	}

	a.settingsTree = map[string]any{"chat": map[string]any{"singleDollarTextMath": false}}
	sw.set("chat.singleDollarTextMath", false)
	if sw.on("chat.singleDollarTextMath") {
		t.Fatal("settingsWindow.on(chat.singleDollarTextMath) = true when explicitly false")
	}
	if !sw.atDefault("chat.singleDollarTextMath") {
		t.Fatal("explicit false should count as at default")
	}
	if a.msgWantsDollarMath(gemini) != true {
		t.Fatal("explicit false should still parse $...$ on a Gemini reply")
	}
}

func TestGeminiAndCodexMathParsingWithDefaultExtensions(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)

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

	geminiExt := a.msgProseOpts(paletteLight, dollarMathMsg("antigravity-acp:gemini-pro-orchestrator")).Extensions
	codexExt := a.msgProseOpts(paletteLight, dollarMathMsg("plugin:openai-codex-auth:openai-codex:gpt-6.2-sol")).Extensions

	if got := collectInlineMath(geminiExt, geminiSample); !slices.Equal(got, wantGemini) {
		t.Errorf("Gemini inline math = %#v, want %#v", got, wantGemini)
	}
	if got := collectInlineMath(codexExt, geminiSample); len(got) != 0 {
		t.Errorf("Codex parsed Gemini $...$ as math: %#v", got)
	}
	if got := collectInlineMath(codexExt, `\(q_\theta\)`); !slices.Equal(got, []string{`q_\theta`}) {
		t.Errorf("Codex inline math = %#v, want [q_\\theta]", got)
	}
	if got := collectInlineMath(geminiExt, `\(q_\theta\) and $\tilde{q}_\theta$`); !slices.Equal(got, []string{`q_\theta`, `\tilde{q}_\theta`}) {
		t.Errorf("mixed Codex+Gemini math = %#v", got)
	}
	for _, ext := range []parser.Extensions{geminiExt, codexExt} {
		if got := collectInlineMath(ext, `costs $5 and $10 today`); len(got) != 0 {
			t.Errorf("money phrase parsed as math: %#v", got)
		}
	}

	for _, blockSrc := range []string{"$$\nq_\\theta = 0\n$$", "\\[\n\\tilde{q}_\\theta \\le -5\n\\]"} {
		d := parser.New(codexExt)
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

	for _, tex := range append(wantGemini, `q_\theta`, `\tilde{q}_\theta`) {
		b, ok := mathLayout(tex, textBody, false)
		if !ok || b.w <= 0 {
			t.Errorf("mathLayout(%q) failed: ok=%v w=%v", tex, ok, b.w)
		}
	}
}

func TestDefaultChatRendersGeminiMathAndKeepsMoneyText(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)

	src := "$A$ 区概率 $q_\\theta = 0$\n\n$\\tilde{q}_\\theta \\le -5$ and \\(q_\\theta\\)\n\ncosts $5 and $10 today"
	gemini := a.msgProseOpts(paletteLight, dollarMathMsg("antigravity-acp:gemini-pro-orchestrator"))
	codex := a.msgProseOpts(paletteLight, dollarMathMsg("plugin:openai-codex-auth:openai-codex:gpt-6.2-sol"))

	render := func(opts *markdown.Options) string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Height(400).Padding(16).Children(func() {
				markdown.View(c, src, opts)
			})
		}, 600, 400)
		for range 4 {
			tt.Frame()
		}
		return strings.Join(tt.Texts(), "\n")
	}

	geminiText := render(gemini)
	if !strings.Contains(geminiText, "costs $5 and $10 today") {
		t.Errorf("Gemini: money phrase missing or mangled in rendered text: %q", geminiText)
	}
	for _, raw := range []string{"$A$", "$q_", `\theta`, `\tilde`, `\(q_`} {
		if strings.Contains(geminiText, raw) {
			t.Errorf("Gemini: raw math token %q leaked into rendered text: %q", raw, geminiText)
		}
	}

	codexText := render(codex)
	if !strings.Contains(codexText, "costs $5 and $10 today") {
		t.Errorf("Codex: money phrase missing or mangled in rendered text: %q", codexText)
	}
	if !strings.Contains(codexText, "$A$") {
		t.Errorf("Codex: Gemini $...$ should stay source, got %q", codexText)
	}
	if strings.Contains(codexText, `\(q_`) {
		t.Errorf("Codex: \\(...\\) leaked into rendered text: %q", codexText)
	}
}
