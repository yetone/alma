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
		{"antigravity-acp:Orchestrator (Neon)", true},
		{"antigravity-acp:Claude Sonnet 4.6", false},
		{`dsh:["magpie","Gemini 3.1 Pro (High)"]`, true},
		{`dsh:["magpie","claude-opus-4-6"]`, false},
		{`dsh:["gemini-gateway","claude-opus-4-6"]`, false},
		{"cursor:gemini-2.5-pro[effort=high]", true},
		{"gemini-proxy:claude-opus-4-6", false},
		{"antigravity-proxy:gpt-5.2", false},
		{"openrouter:google/gemini-2.5-pro", true},
		{"custom:gemini-gateway/claude-opus-4-6", false},
		{"plugin:gemini-auth:google:gemini-2.5-pro", true},
		{"plugin:gemini-proxy:custom:claude-opus-4-6", false},
		{"google:gemini-2.5-pro", true},
		{"Gemini 4 Neon", true},
		{"plugin:openai-codex-auth:openai-codex:gpt-6.2-sol", false},
		{"xai:grok-4.7", false},
		{"anthropic:claude-opus-4-6", false},
		{"gemini:", false},
		{":gemini-2.5-pro", true},
	} {
		if got := modelUsesSingleDollarMath(tc.model); got != tc.want {
			t.Errorf("modelUsesSingleDollarMath(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}

// Unset chat.singleDollarTextMath stays off. Gemini replies still parse $...$;
// Codex, Claude, and Grok keep \(...\). An explicit true turns $...$ on for
// every reply.
func TestSingleDollarMathDefaultAndOptIn(t *testing.T) {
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

func TestMsgReplyModelFallbackChain(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)

	// Loaded model catalog offers only Codex and Gemini; historical disabled
	// models ("old-google:gemini-2.0-flash", "old-anthropic:claude-3-5-sonnet")
	// are intentionally absent from a.models.
	a.modelsLoaded = true
	a.models = []api.Model{
		{ProviderID: "openai", ID: "gpt-5.2"},
		{ProviderID: "google", ID: "gemini-2.5-pro"},
	}
	a.defaultModel = "openai:gpt-5.2"

	// 1. metadata.model wins over fallbackModel and thread model.
	m1 := &api.Message{
		ID:       "m1",
		ThreadID: "t1",
		Message:  api.UIMessage{ID: "m1", Role: "assistant"},
		Metadata: api.Meta{Extra: map[string]json.RawMessage{
			"model":         json.RawMessage(`"google:gemini-2.5-pro"`),
			"fallbackModel": json.RawMessage(`"anthropic:claude-opus-4-6"`),
		}},
	}
	a.states["t1"] = &threadState{id: "t1", data: &api.ThreadWithMessages{Thread: api.Thread{ID: "t1", Model: "openai:gpt-5.2"}}}
	if got := a.msgReplyModel(m1); got != "google:gemini-2.5-pro" || !a.msgWantsDollarMath(m1) {
		t.Fatalf("metadata.model: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m1))
	}

	// 2. metadata.fallbackModel wins when metadata.model is absent.
	m2 := &api.Message{
		ID:       "m2",
		ThreadID: "t1",
		Message:  api.UIMessage{ID: "m2", Role: "assistant"},
		Metadata: api.Meta{Extra: map[string]json.RawMessage{
			"fallbackModel": json.RawMessage(`"google:gemini-2.5-pro"`),
		}},
	}
	if got := a.msgReplyModel(m2); got != "google:gemini-2.5-pro" || !a.msgWantsDollarMath(m2) {
		t.Fatalf("fallbackModel: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m2))
	}

	// 3. Stored thread model (usable) is read when reply has no model metadata.
	a.states["t2"] = &threadState{id: "t2", data: &api.ThreadWithMessages{Thread: api.Thread{ID: "t2", Model: "google:gemini-2.5-pro"}}}
	m3 := &api.Message{ID: "m3", ThreadID: "t2", Message: api.UIMessage{ID: "m3", Role: "assistant"}}
	if got := a.msgReplyModel(m3); got != "google:gemini-2.5-pro" || !a.msgWantsDollarMath(m3) {
		t.Fatalf("stored usable thread model: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m3))
	}

	// 4. Disabled/unusable stored Gemini thread model is still read before
	// pickModelFor falls back to the non-Gemini defaultModel.
	a.defaultModel = "openai:gpt-5.2"
	a.states["t-disabled-gemini"] = &threadState{
		id:   "t-disabled-gemini",
		data: &api.ThreadWithMessages{Thread: api.Thread{ID: "t-disabled-gemini", Model: "removed-google:gemini-2.0-flash"}},
	}
	m4 := &api.Message{ID: "m4", ThreadID: "t-disabled-gemini", Message: api.UIMessage{ID: "m4", Role: "assistant"}}
	if got := a.msgReplyModel(m4); got != "removed-google:gemini-2.0-flash" || !a.msgWantsDollarMath(m4) {
		t.Fatalf("disabled Gemini thread model: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m4))
	}

	// 5. Disabled/unusable stored Claude thread model (via sidebar a.threads) is
	// still read even when current defaultModel is Gemini.
	a.defaultModel = "google:gemini-2.5-pro"
	a.threads = []api.Thread{{ID: "t-disabled-claude", Model: "removed-anthropic:claude-3-5-sonnet"}}
	m5 := &api.Message{ID: "m5", ThreadID: "t-disabled-claude", Message: api.UIMessage{ID: "m5", Role: "assistant"}}
	if got := a.msgReplyModel(m5); got != "removed-anthropic:claude-3-5-sonnet" || a.msgWantsDollarMath(m5) {
		t.Fatalf("disabled Claude thread model: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m5))
	}

	// 6. Empty stored thread model falls back through pickModelFor.
	a.states["t-empty"] = &threadState{id: "t-empty", data: &api.ThreadWithMessages{Thread: api.Thread{ID: "t-empty", Model: ""}}}
	m6 := &api.Message{ID: "m6", ThreadID: "t-empty", Message: api.UIMessage{ID: "m6", Role: "assistant"}}
	if got := a.msgReplyModel(m6); got != "google:gemini-2.5-pro" || !a.msgWantsDollarMath(m6) {
		t.Fatalf("empty stored thread model fallback: got %q wantsDollar=%v", got, a.msgWantsDollarMath(m6))
	}
}

func TestSingleDollarMathSurfacesAndCaches(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)

	geminiMsg := dollarMathMsg("google:gemini-2.5-pro")
	codexMsg := dollarMathMsg("openai:gpt-5.2")

	// 1. w5ReasonOptions keeps separate opts and optsDollar caches without thrashing.
	rCodex1 := a.w5ReasonOptions(paletteLight, codexMsg)
	rGemini1 := a.w5ReasonOptions(paletteLight, geminiMsg)
	rCodex2 := a.w5ReasonOptions(paletteLight, codexMsg)
	rGemini2 := a.w5ReasonOptions(paletteLight, geminiMsg)
	if rCodex1 == rGemini1 {
		t.Fatal("w5ReasonOptions returned the same pointer for Codex and Gemini")
	}
	if rCodex1 != rCodex2 || rGemini1 != rGemini2 {
		t.Fatalf("w5ReasonOptions reallocated on mixed Gemini/Codex frame: codex %p vs %p, gemini %p vs %p", rCodex1, rCodex2, rGemini1, rGemini2)
	}

	// 2. mzResultMD keeps separate caches for plain and $...$ task results.
	md := a.msgMarkdown(paletteLight)
	resPlain1 := a.mzResultMD(md, false)
	resDollar1 := a.mzResultMD(md, true)
	resPlain2 := a.mzResultMD(md, false)
	resDollar2 := a.mzResultMD(md, true)
	if resPlain1 != resPlain2 || resDollar1 != resDollar2 {
		t.Fatal("mzResultMD reallocated on mixed Gemini/Codex task cards")
	}
	if resPlain1.Extensions&parser.ExtDollarMath != 0 || resDollar1.Extensions&parser.ExtDollarMath == 0 {
		t.Fatalf("mzResultMD extensions: plain=%b dollar=%b", resPlain1.Extensions, resDollar1.Extensions)
	}

	// 3. w5ProseW bumps both prose.Revision and proseDollar.Revision on resize.
	revPlainBefore := a.msgState().prose.Revision
	revDollarBefore := a.msgState().proseDollar.Revision
	ttResize := ui.NewTester(func(c *ui.Context) {
		a.w5ProseW(c, ui.Rect{W: 420, H: 100})
	}, 500, 200)
	ttResize.Frame()
	if a.msgState().prose.Revision != revPlainBefore+1 || a.msgState().proseDollar.Revision != revDollarBefore+1 {
		t.Fatalf("w5ProseW revisions: prose %d->%d, proseDollar %d->%d",
			revPlainBefore, a.msgState().prose.Revision, revDollarBefore, a.msgState().proseDollar.Revision)
	}

	// 4. msgTextWithArtifacts renders $...$ on Gemini replies with inline artifacts,
	// while leaving $...$ literal on Codex replies with inline artifacts.
	artBody := "Value $q_\\theta = 0$ before\n\n<artifact type=\"html\" title=\"Demo\"><div>ok</div></artifact>\n\nafter $\\tilde{q} = 1$"
	renderArt := func(model string) string {
		m := dollarMathMsg(model)
		m.Message.Parts = []api.Part{{Type: "text", Text: artBody, State: "done"}}
		ts := &threadState{id: m.ThreadID, data: &api.ThreadWithMessages{Thread: api.Thread{ID: m.ThreadID}}}
		tt := ui.NewTester(func(c *ui.Context) {
			p := a.palette(c)
			ui.Column(c).Width(600).Height(400).Children(func() {
				if !a.msgTextWithArtifacts(c, p, ts, m, 0, false) {
					t.Error("msgTextWithArtifacts returned false")
				}
			})
		}, 600, 400)
		for range 3 {
			tt.Frame()
		}
		return strings.Join(tt.Texts(), "\n")
	}
	if got := renderArt("google:gemini-2.5-pro"); strings.Contains(got, "$q_") || strings.Contains(got, `\tilde`) {
		t.Errorf("Gemini msgTextWithArtifacts leaked raw $...$ math: %q", got)
	}
	if got := renderArt("openai:gpt-5.2"); !strings.Contains(got, "$q_") {
		t.Errorf("Codex msgTextWithArtifacts parsed $...$ as math: %q", got)
	}

	// 5. qwShareExportView renders $...$ for Gemini assistant replies while keeping
	// user bubbles and Codex assistant replies literal.
	userMsg := api.Message{
		ID: "u1", ThreadID: "t1",
		Message: api.UIMessage{ID: "u1", Role: "user", Parts: []api.Part{{Type: "text", Text: "User $u_0 = 1$"}}},
	}
	gemShare := *dollarMathMsg("google:gemini-2.5-pro")
	gemShare.ID = "a-gem"
	gemShare.Message.Parts = []api.Part{{Type: "text", Text: "Gemini $g_\\theta = 2$"}}
	codShare := *dollarMathMsg("openai:gpt-5.2")
	codShare.ID = "a-cod"
	codShare.Message.Parts = []api.Part{{Type: "text", Text: "Codex $c_\\theta = 3$"}}
	ttShare := ui.NewTester(func(c *ui.Context) {
		a.qwShareExportView(c, []api.Message{userMsg, gemShare, codShare}, "Math Share", false, false, false, false)
	}, 800, 600)
	for range 3 {
		ttShare.Frame()
	}
	shareText := strings.Join(ttShare.Texts(), "\n")
	if !strings.Contains(shareText, "$u_0 = 1$") {
		t.Errorf("Share export user bubble should keep literal $...$: %q", shareText)
	}
	if strings.Contains(shareText, "$g_") {
		t.Errorf("Share export Gemini assistant reply leaked raw $...$: %q", shareText)
	}
	if !strings.Contains(shareText, "$c_") {
		t.Errorf("Share export Codex assistant reply parsed $...$ as math: %q", shareText)
	}

	// 6. d6RunWantsDollarMath and e1MentionRowWantsDollarMath follow the target
	// reply/thread model rather than the currently open thread's model.
	a.current = "open-codex"
	a.states["open-codex"] = &threadState{id: "open-codex", data: &api.ThreadWithMessages{Thread: api.Thread{ID: "open-codex", Model: "openai:gpt-5.2"}}}
	runThreadGemini := &api.ThreadWithMessages{Thread: api.Thread{ID: "cron-1", Model: "google:gemini-2.5-pro"}}
	runReply := &api.Message{ID: "r1", ThreadID: "cron-1", Message: api.UIMessage{ID: "r1", Role: "assistant"}}
	if !a.d6RunWantsDollarMath("cron-1", runThreadGemini, runReply) {
		t.Fatal("d6RunWantsDollarMath used open Codex thread instead of Gemini run thread")
	}
	runThreadClaude := &api.ThreadWithMessages{Thread: api.Thread{ID: "cron-2", Model: "antigravity-acp:Claude Sonnet 4.6"}}
	a.current = "open-gemini"
	a.states["open-gemini"] = &threadState{id: "open-gemini", data: &api.ThreadWithMessages{Thread: api.Thread{ID: "open-gemini", Model: "google:gemini-2.5-pro"}}}
	if a.d6RunWantsDollarMath("cron-2", runThreadClaude, &api.Message{ID: "r2", ThreadID: "cron-2", Message: api.UIMessage{ID: "r2", Role: "assistant"}}) {
		t.Fatal("d6RunWantsDollarMath parsed $...$ for antigravity-acp:Claude Sonnet 4.6 run thread")
	}
	if !a.e1MentionRowWantsDollarMath(runReply, nil, "google:gemini-2.5-pro") {
		t.Fatal("e1MentionRowWantsDollarMath missed Gemini payload model")
	}
	if a.e1MentionRowWantsDollarMath(&userMsg, runThreadGemini, "google:gemini-2.5-pro") {
		t.Fatal("e1MentionRowWantsDollarMath should keep user row on global setting")
	}
	if a.e1MentionRowWantsDollarMath(&api.Message{ID: "r3", ThreadID: "m-codex", Message: api.UIMessage{ID: "r3", Role: "assistant"}}, nil, "antigravity-acp:Claude Sonnet 4.6") {
		t.Fatal("e1MentionRowWantsDollarMath parsed $...$ for Claude mention row")
	}
}
