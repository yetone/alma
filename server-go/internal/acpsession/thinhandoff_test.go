package acpsession

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
)

func thinHistory() []ai.ModelMessage {
	imagePart := ai.ModelPart{Type: "image", MediaType: "image/png", Data: "abc"}
	return []ai.ModelMessage{
		ai.SystemMessage("You are a thin agent."),
		ai.UserMessage("Fix /Users/me/project/a.ts and keep tests green."),
		ai.AssistantMessage("I found the root cause and updated /Users/me/project/a.ts; tests pass."),
		ai.UserMessage("Now also check /Users/me/project/b.ts"),
		ai.AssistantMessage("Checked b.ts: one remaining issue; waiting for your go-ahead."),
		{Role: "user", Parts: []ai.ModelPart{ai.TextPart("Go ahead with the fix"), imagePart}},
	}
}

func TestThinHandoffText(t *testing.T) {
	text := ThinHandoffText(thinHistory(), "Fix project A", 0)
	for _, want := range []string{
		"<handoff>", "Goal: Fix project A", "Last conclusion: Checked b.ts",
		"Recent turns (bounded):", "/Users/me/project/a.ts", "/Users/me/project/b.ts",
		"Constraints:", "</handoff>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}

func TestThinHandoffMessagesKeepsLatestUserAndAttachments(t *testing.T) {
	out := ThinHandoffMessages(thinHistory(), "Fix project A")
	if len(out) != 2 || out[0].Role != "system" || out[0].Content != "You are a thin agent." {
		t.Fatalf("leading: %+v", out)
	}
	if out[1].Role != "user" || len(out[1].Parts) < 3 || out[1].Parts[0].Type != "text" {
		t.Fatalf("latest: %+v", out[1])
	}
	if !strings.Contains(out[1].Parts[0].Text, "<handoff>") || out[1].Parts[1].Text != "Go ahead with the fix" || out[1].Parts[2].Type != "image" {
		t.Fatalf("parts: %+v", out[1].Parts)
	}
	all := ""
	for _, m := range out {
		all += m.Content + " "
		for _, p := range m.Parts {
			all += p.Text
		}
	}
	if len(out) != 2 || strings.Count(all, "Fix /Users/me/project/a.ts and keep tests green.") > 1 {
		t.Fatalf("old history replayed as rows: %d %q", len(out), all)
	}
}

func TestThinHandoffTextClips(t *testing.T) {
	msgs := []ai.ModelMessage{ai.UserMessage(strings.Repeat("x", 1000)), ai.AssistantMessage(strings.Repeat("y", 1000)), ai.UserMessage("now")}
	text := ThinHandoffText(msgs, "", 50)
	if strings.Contains(text, strings.Repeat("y", 100)) || !strings.Contains(text, strings.Repeat("y", 49)+"…") {
		t.Fatalf("clip: %q", text)
	}
}
