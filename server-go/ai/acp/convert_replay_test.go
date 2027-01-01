package acp

import (
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

func TestReplayUserImageBeforeTextOnlyTurn(t *testing.T) {
	a := newFakeAgent()
	a.initResult = agentInit("acp-extension-claude", false)
	m := agyModel(t, a, Settings{SystemPromptAppend: true})
	defer m.ForceCleanup()

	earlier := userMsg("look")
	earlier.Content = append(earlier.Content, provider.Part{Type: provider.PartFile, MediaType: "image/png", Data: provider.DataFromBase64("QUJD")})
	prompt := sysTurn("Be brief", earlier,
		provider.Message{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "done"}}},
		userMsg("next"))
	streamTurn(t, m, prompt)
	want := jsjson.MarshalString([]any{
		text("Earlier user: look"), text("[Earlier user image]"),
		jsjson.Obj("type", "image", "mimeType", "image/png", "data", "QUJD"),
		text("Assistant: done"), text("[Current user turn]"), text("next"),
	})
	if got := lastPrompt(a); got != want {
		t.Errorf("fresh session/prompt:\n got %s\nwant %s", got, want)
	}
	if got := jsjson.MarshalString(mustGet(a.params(MethodSessionNew), "_meta")); got != `{"systemPrompt":{"append":"Be brief"}}` {
		t.Fatalf("session metadata %s", got)
	}

	streamTurn(t, m, prompt)
	if got := lastPrompt(a); got != jsjson.MarshalString([]any{text("next")}) {
		t.Fatalf("reused session/prompt %s", got)
	}
}

func TestConvertMessagesToACPImageOnlyHistoryAndFoldedTurn(t *testing.T) {
	image := func(data provider.FileData) provider.Message {
		return provider.Message{Role: provider.RoleUser, Content: []provider.Part{
			{Type: provider.PartFile, MediaType: "image/png", Data: data},
		}}
	}
	prompt := provider.Prompt{
		image(provider.DataFromBase64("QUJD")),
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "done"}}},
		image(provider.DataFromBase64("REVG")), userMsg("compare"),
	}
	current := []any{jsjson.Obj("type", "image", "mimeType", "image/png", "data", "REVG"), text("compare")}
	replay := append([]any{
		text("[Earlier user image]"), jsjson.Obj("type", "image", "mimeType", "image/png", "data", "QUJD"),
		text("Assistant: done"), text("[Current user turn]"),
	}, current...)
	check := func(name string, p provider.Prompt, fresh bool, want []any) {
		t.Helper()
		if got := jsjson.MarshalString(ConvertMessagesToACP(p, fresh)); got != jsjson.MarshalString(want) {
			t.Errorf("%s: got %s, want %s", name, got, jsjson.MarshalString(want))
		}
	}
	check("fresh", prompt, true, replay)
	check("reused", prompt, false, current)
	check("first turn", prompt[2:], true, current)
	prompt[0] = image(provider.DataFromURL("https://example.invalid/old.png"))
	check("skipped URL", prompt, true, append([]any{text("Assistant: done")}, current...))
}
