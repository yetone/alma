package ai_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/openaicompat"
)

// The whole pipeline, not just the decoder: a reasoning stream whose every
// delta carries an empty "tool_calls": [] must persist ONE reasoning part, so
// the thinking panel shows a paragraph instead of one word per line. The
// issue's numbers were 893 reasoning parts against 3 text parts. (GitHub: #851)
func TestReasoningStreamPersistsOnePartWhenToolCallsAreEmpty(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[],"reasoning_content":"The"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":" user"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":" is"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"content":"Sure."},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[]},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	m := openaicompat.New(openaicompat.Settings{
		Name:    "gateway",
		BaseURL: "https://example.test/v1",
		APIKey:  "k",
		Fetch: func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		},
	}).ChatModel("m-1")

	prompt := "hi"
	res := ai.StreamText(context.Background(), ai.StreamTextOptions{
		Model:         m,
		PromptOptions: ai.PromptOptions{Prompt: &prompt},
	})

	state := ai.CreateStreamingUIMessageState(nil, "msg-1")
	for _, err := range ai.ProcessUIMessageStream(ai.ToUIMessageStream(res.FullStream(), ai.UIMessageStreamOptions{}), ai.ProcessUIMessageStreamOptions{State: state}) {
		if err != nil {
			t.Fatalf("ui stream error: %v", err)
		}
	}

	reasoningParts, textParts := 0, 0
	var reasoning, text strings.Builder
	for _, p := range state.Message.Parts {
		switch p.Type {
		case "reasoning":
			reasoningParts++
			reasoning.WriteString(p.Text)
		case "text":
			textParts++
			text.WriteString(p.Text)
		}
	}

	if reasoningParts != 1 {
		t.Fatalf("persisted %d reasoning part(s), want 1 (one part per token was the bug)", reasoningParts)
	}
	if got, want := reasoning.String(), "The user is"; got != want {
		t.Fatalf("reasoning %q, want %q", got, want)
	}
	if textParts != 1 {
		t.Fatalf("persisted %d text part(s), want 1", textParts)
	}
	if got, want := text.String(), "Sure."; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
}
