package settings

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func obj(t *testing.T, s string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.Object)
}

func js(v any) string { return string(jsonx.Marshal(v)) }

func TestDeepMerge(t *testing.T) {
	target := obj(t, `{"a":{"x":1,"y":{"p":1}},"arr":[1,2],"keep":true,"n":null}`)
	source := obj(t, `{"a":{"y":{"q":2},"z":3},"arr":[3],"n":{"m":1},"keep":null,"new":"v"}`)
	got := js(deepMerge(target, source))
	want := `{"a":{"x":1,"y":{"p":1,"q":2},"z":3},"arr":[3],"keep":null,"n":{"m":1},"new":"v"}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if js(target) != `{"a":{"x":1,"y":{"p":1}},"arr":[1,2],"keep":true,"n":null}` {
		t.Fatalf("target mutated: %s", js(target))
	}
}

func TestNetworkTimeouts(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"timeout":0}`, `{"timeout":30000}`},
		{`{"timeout":"abc"}`, `{"timeout":30000}`},
		{`{"timeout":1}`, `{"timeout":5000}`},
		{`{"timeout":"60000"}`, `{"timeout":60000}`},
		{`{"timeout":1e9}`, `{"timeout":120000}`},
		{`{"llmTimeout":-5,"streamIdleTimeout":"x"}`, `{"llmTimeout":0,"streamIdleTimeout":0}`},
		{`{"llmTimeout":"x","streamIdleTimeout":5}`, `{"llmTimeout":300000,"streamIdleTimeout":10000}`},
		{`{"llmTimeout":1e12}`, `{"llmTimeout":3600000}`},
		{`{"toolModelTimeout":5}`, `{"toolModelTimeout":10000}`},
		{`{"toolModelTimeout":"x"}`, `{"toolModelTimeout":0}`},
		{`{"other":1}`, `{"other":1}`},
	} {
		o := obj(t, c.in)
		normalizeStoredNetworkTimeouts(o)
		if js(o) != c.want {
			t.Errorf("%s \u2192 %s, want %s", c.in, js(o), c.want)
		}
	}
}

func TestImageOnlyModelName(t *testing.T) {
	for s, want := range map[string]bool{
		"google:imagen-3": true, "Imagen": true, "x:my_imagen_2": true, "imagenet": false, "myimagen": false,
		"openai:dall-e-3": true, "gemini-2.5-flash-image-generation": true, "nano-banana": true,
		"anthropic:claude-sonnet": false, "": false,
	} {
		if isImageOnlyModelName(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
	if msg := imageOnlyViolation(obj(t, `{"chat":{"defaultModel":"openai:dall-e-3"}}`)); msg != "Cannot set chat.defaultModel to an image generation model. Use the image-gen skill instead." {
		t.Errorf("chat: %q", msg)
	}
	if msg := imageOnlyViolation(obj(t, `{"telegram":{"defaultModel":"g:imagen-4"}}`)); msg == "" {
		t.Error("telegram not checked")
	}
	if msg := imageOnlyViolation(obj(t, `{"chat":{"defaultModel":7}}`)); msg != "" {
		t.Error("non-string checked")
	}
}

func TestExtractModelId(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "gpt-4o": "gpt-4o", "openai:gpt-4o": "gpt-4o", "openai:": "openai:", "a:b:c": "b:c",
		"plugin:p:x:model:v": "model:v", "plugin:p:x": "plugin:p:x",
	} {
		if got := extractModelId(in); got != want {
			t.Errorf("%q \u2192 %q, want %q", in, got, want)
		}
	}
	if id, ok := embeddingModelID(obj(t, `{"memory":{"embeddingModel":"openai:text-embedding-3-small"}}`)); !ok || id != "text-embedding-3-small" {
		t.Errorf("embeddingModelID: %q %v", id, ok)
	}
	if _, ok := embeddingModelID(obj(t, `{"memory":{"embeddingModel":5}}`)); ok {
		t.Error("a number is a TypeError in the TS")
	}
	if id, ok := embeddingModelID(obj(t, `{}`)); !ok || id != "" {
		t.Error("absent")
	}
}

func TestMergeForUpdate(t *testing.T) {
	existing := obj(t, `{"plugin-provider-models:p":["m1"],"remoteLaunch":{"lastHostId":"h1","enabled":true},"network":{"timeout":30000},"theme":"dark"}`)
	incoming := obj(t, `{"plugin-provider-models:p":["evil"],"remoteLaunch":{"lastHostId":"forged","lastWindow":"w","enabled":false},"network":{"timeout":1},"theme":"light"}`)
	got := js(mergeForUpdate(existing, incoming))
	want := `{"plugin-provider-models:p":["m1"],"remoteLaunch":{"lastHostId":"h1","enabled":false},"network":{"timeout":5000},"theme":"light"}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A field cleared in Settings → Voice comes as null and replaces the saved
// value; a section that leaves a key out keeps it, which is why the
// desktop sends null rather than dropping the key (X: @gpt666666).
func TestMergeForUpdateClearsSpeechField(t *testing.T) {
	existing := obj(t, `{"speechProviders":{"dashscope":{"apiKey":"sk","sttModel":"fun-asr","ttsModel":"qwen-audio-3.0-tts-plus","ttsVoice":"longanlingxi","ttsInstructions":"四川话"}}}`)
	incoming := obj(t, `{"speechProviders":{"dashscope":{"apiKey":"sk","sttModel":null,"ttsModel":null,"ttsVoice":null,"ttsInstructions":null}}}`)
	got := js(mergeForUpdate(existing, incoming))
	want := `{"speechProviders":{"dashscope":{"apiKey":"sk","sttModel":null,"ttsModel":null,"ttsVoice":null,"ttsInstructions":null}}}`
	if got != want {
		t.Fatalf("cleared: got  %s\nwant %s", got, want)
	}
	left := js(mergeForUpdate(existing, obj(t, `{"speechProviders":{"dashscope":{"apiKey":"sk"}}}`)))
	if left != js(existing) {
		t.Fatalf("a key left out: %s", left)
	}
}

func TestManagedAgents(t *testing.T) {
	merged := mergeForUpdate(jsonx.NewObject(), obj(t, `{"agents":{"enabled":false,"profiles":[{"name":"My Helper"},{"id":"designer","name":"Designer"},{"id":"designer","name":"Dup"}]}}`))
	a := merged.Val("agents").(*jsonx.Object)
	if a.Val("enabled") != false || a.Val("allowSubagentDelegation") != true || a.Val("subagentFastMode") != "inherit" || a.Val("subagents") != true {
		t.Fatalf("flags: %s", js(a))
	}
	if a.Val("subagentMaxSteps") != float64(100) {
		t.Fatalf("subagentMaxSteps default: %s", js(a))
	}
	profiles := a.Val("profiles").([]any)
	ids := map[string]bool{}
	for _, p := range profiles {
		ids[p.(*jsonx.Object).Val("id").(string)] = true
	}
	for _, id := range []string{"designer", "designer-2", "product-manager", "developer", "researcher", "operator", "planner", "evaluator"} {
		if !ids[id] {
			t.Errorf("missing profile %q in %v", id, ids)
		}
	}
	if len(profiles) != 9 {
		t.Errorf("%d profiles: %v", len(profiles), ids)
	}
	// Defaults rank first, in their own order.
	if first := profiles[0].(*jsonx.Object).Val("id"); first != "designer" {
		t.Errorf("first = %v", first)
	}
	// Sub-agents switched off stay off.
	merged = mergeForUpdate(jsonx.NewObject(), obj(t, `{"agents":{"subagents":false}}`))
	if v := merged.Val("agents").(*jsonx.Object).Val("subagents"); v != false {
		t.Errorf("subagents off = %v", v)
	}
	// A profile the TS would throw on leaves `agents` as sent.
	merged = mergeForUpdate(jsonx.NewObject(), obj(t, `{"agents":{"profiles":[null]}}`))
	if js(merged.Val("agents")) != `{"profiles":[null]}` {
		t.Errorf("throwing input: %s", js(merged.Val("agents")))
	}
}

func TestNormalizeSubagentMaxSteps(t *testing.T) {
	for _, c := range []struct {
		in   any
		want int
		ok   bool
	}{
		{float64(200), 200, true}, {"250", 250, true}, {float64(3), 10, true}, {float64(9000), 500, true},
		{120.5, 121, true}, {"lots", 0, false}, {nil, 0, false}, {true, 0, false},
	} {
		got, ok := NormalizeSubagentMaxSteps(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("NormalizeSubagentMaxSteps(%v) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestTelegramAccountList(t *testing.T) {
	legacy := obj(t, `{"telegram":{"enabled":true,"botToken":"existing","allowedUserIds":["1"]}}`)
	merged := mergeForUpdate(legacy, obj(t, `{"telegram":{"accounts":[{"botId":"trader","enabled":true,"botToken":"other","allowedUserIds":["2"],"reasoningEffort":"medium"}]}}`))
	if msg := telegramAccountViolation(merged.Val("telegram")); msg != "" {
		t.Fatal(msg)
	}
	removed := mergeForUpdate(merged, obj(t, `{"telegram":{"accounts":[]}}`))
	want := `{"enabled":true,"botToken":"existing","allowedUserIds":["1"],"accounts":[]}`
	if js(removed.Val("telegram")) != want {
		t.Fatal("legacy settings changed")
	}
	for _, raw := range []string{`{"botToken":"shared","accounts":[{"botId":"b","botToken":"shared"}]}`, `{"accounts":[{"botId":"b"},{"botId":"b"}]}`, `{"accounts":[{"botId":"b","allowedUserIds":[5]}]}`} {
		if telegramAccountViolation(obj(t, raw)) == "" {
			t.Fatal("accepted ambiguous or unsafe account")
		}
	}
}
