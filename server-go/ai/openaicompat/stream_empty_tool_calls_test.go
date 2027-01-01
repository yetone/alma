package openaicompat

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
// word per line). Consecutive reasoning_content deltas must stay one block.
// (GitHub: #851)
func TestDoStreamEmptyToolCallsKeepsOneReasoningBlock(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[],"reasoning_content":"The"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"content":null,"tool_calls":[],"reasoning_content":" user"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":" is"}, "finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":" asking"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"content":"Sure."},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	m := New(Settings{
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
	if got, want := reasoning.String(), "The user is asking"; got != want {
		t.Fatalf("reasoning %q, want %q", got, want)
	}
	if got, want := text.String(), "Sure."; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
}

// The same empty array must not stop a real tool call from being read.
func TestDoStreamEmptyToolCallsStillReadsRealCall(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"reasoning_content":"Check"},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"Bash","arguments":"{\"command\":"}}]},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[],"function_call":null},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"pwd\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"c1","created":1700000000,"model":"m-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	m := New(Settings{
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

	res, err := m.DoStream(context.Background(), provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var calls []provider.StreamPart
	for p := range res.Stream {
		if p.Type == provider.StreamError {
			t.Fatalf("unexpected stream error: %v", p.Error)
		}
		if p.Type == provider.StreamToolCall {
			calls = append(calls, p)
		}
	}
	if len(calls) != 1 || calls[0].ToolName != "Bash" || calls[0].Input != `{"command":"pwd"}` {
		t.Fatalf("got calls %+v", calls)
	}
}
