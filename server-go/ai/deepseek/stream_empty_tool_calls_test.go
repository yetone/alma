package deepseek

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/provider"
)

// A gateway that serializes an empty "tool_calls": [] on every streaming
// delta sends a non-nil, zero-length slice in Go. Ending the reasoning block
// on that split one thought into a part per token ("Thought" rendered one
// word per line). (GitHub: #851)
func TestDoStreamEmptyToolCallsKeepsOneReasoningBlock(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"d1","created":1700000500,"model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[],"reasoning_content":"The"},"finish_reason":null}]}`,
		`data: {"id":"d1","created":1700000500,"model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":null,"tool_calls":[],"reasoning_content":" user"},"finish_reason":null}]}`,
		`data: {"id":"d1","created":1700000500,"model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":" is"},"finish_reason":null}]}`,
		`data: {"id":"d1","created":1700000500,"model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[],"content":"Sure."},"finish_reason":null}]}`,
		`data: {"id":"d1","created":1700000500,"model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	key := "ds-test"
	m := New(Settings{
		APIKey:  &key,
		BaseURL: "https://api.deepseek.test",
		Fetch: func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		},
	}).Chat("deepseek-v4.1-flash")

	res, err := m.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	starts, ends := 0, 0
	var reasoning, text strings.Builder
	for p := range res.Stream {
		switch p.Type {
		case provider.StreamError:
			t.Fatalf("unexpected stream error: %v", p.Error)
		case provider.StreamReasoningStart:
			starts++
		case provider.StreamReasoningEnd:
			ends++
		case provider.StreamReasoningDelta:
			reasoning.WriteString(p.Delta)
		case provider.StreamTextDelta:
			text.WriteString(p.Delta)
		}
	}

	if starts != 1 || ends != 1 {
		t.Fatalf("reasoning block split by empty tool_calls: %d start(s), %d end(s), want 1/1", starts, ends)
	}
	if got, want := reasoning.String(), "The user is"; got != want {
		t.Fatalf("reasoning %q, want %q", got, want)
	}
	if got, want := text.String(), "Sure."; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
}
