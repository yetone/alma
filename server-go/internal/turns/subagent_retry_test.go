package turns

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestSubagentTransientStreamFailureResumesCompletedStep(t *testing.T) {
	oldBackoff := subagentTransientBackoffBase
	subagentTransientBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { subagentTransientBackoffBase = oldBackoff })

	l := &llm{script: []func(http.ResponseWriter, http.Flusher){
		// Step 1 finishes cleanly and calls echo once.
		sse(
			chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"echo","arguments":"{\"text\":\"step1\"}"}}]}`, ""),
			chunk(`{}`, "tool_calls"),
			usageChunk,
		),
		// Step 2 attempt 1 drops with an upstream mid-reply EOF / 502 error.
		func(w http.ResponseWriter, _ http.Flusher) {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"error":{"message":"connection lost mid-reply (unexpected EOF)","type":"api_error"}}`)
		},
		// Step 2 attempt 2 succeeds from lastPreparedMsgs without re-running Step 1.
		sse(
			chunk(`{"role":"assistant","content":"Recovered after transient drop."}`, ""),
			chunk(`{}`, "stop"),
			usageChunk,
		),
	}}

	var toolCalls int
	events := runSub(t, l, map[string]any{
		"runId": "r-transient-step2", "threadId": "t1", "providerId": "p1", "modelId": "m",
		"systemPrompt": "be helpful", "prompt": "run it",
		"tools": []any{echoTool()}, "maxSteps": 5, "progress": true,
		"deltaThreadId": "t1", "deltaMessageId": "m1",
	}, func(op string, raw json.RawMessage) any {
		switch op {
		case "validate":
			var v nodebridge.TurnValidateRequest
			_ = json.Unmarshal(raw, &v)
			return map[string]any{"success": true, "value": v.Input}
		case "tool":
			toolCalls++
			return map[string]any{"output": "step1-done"}
		}
		return map[string]any{}
	})

	if toolCalls != 1 {
		t.Fatalf("expected step 1 tool to execute once, got %d", toolCalls)
	}
	var end *subEvent
	for i := range events {
		if events[i].Type == "end" {
			end = &events[i]
		}
	}
	if end == nil {
		t.Fatalf("missing end event in %+v", events)
	}
	if len(end.Error) > 0 && string(end.Error) != "null" {
		t.Fatalf("expected retried subagent run to succeed, got error=%s", string(end.Error))
	}
	if end.Text != "Recovered after transient drop." || end.Steps.Count != 2 {
		t.Fatalf("unexpected end: text=%q steps=%d", end.Text, end.Steps.Count)
	}
}

func TestSubagentTransientMidStreamPartialTextDroppedOnRetry(t *testing.T) {
	oldBackoff := subagentTransientBackoffBase
	subagentTransientBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { subagentTransientBackoffBase = oldBackoff })

	l := &llm{script: []func(http.ResponseWriter, http.Flusher){
		// Attempt 1 streams partial SSE text and then drops the TCP connection mid-chunked body (real unexpected EOF).
		func(w http.ResponseWriter, f http.Flusher) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, chunk(`{"role":"assistant","content":"halfway before drop..."}`, ""))
			f.Flush()
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			fmt.Fprint(w, `data: {"error":{"message":"unexpected EOF"}}`+"\n\n")
			f.Flush()
		},
		// Attempt 2 completes cleanly.
		sse(
			chunk(`{"role":"assistant","content":"Clean full reply."}`, ""),
			chunk(`{}`, "stop"),
			usageChunk,
		),
	}}

	events := runSub(t, l, map[string]any{
		"runId": "r-partial-drop", "threadId": "t1", "providerId": "p1", "modelId": "m",
		"systemPrompt": "be helpful", "prompt": "say hi",
		"maxSteps": 3, "progress": true,
		"deltaThreadId": "t1", "deltaMessageId": "m1",
	}, nil)

	var end *subEvent
	for i := range events {
		if events[i].Type == "end" {
			end = &events[i]
		}
	}
	if end == nil {
		t.Fatalf("missing end event")
	}
	if len(end.Error) > 0 && string(end.Error) != "null" {
		t.Fatalf("expected clean recovery, got error=%s", string(end.Error))
	}
	if end.Text != "Clean full reply." {
		t.Fatalf("unexpected text=%q", end.Text)
	}
	if strings.Contains(string(end.FinalMessage), "halfway before drop") {
		t.Fatalf("expected aborted partial text to be discarded from finalMessage, got %s", string(end.FinalMessage))
	}
}

func TestSubagentNonTransientFailureDoesNotRetry(t *testing.T) {
	oldBackoff := subagentTransientBackoffBase
	subagentTransientBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { subagentTransientBackoffBase = oldBackoff })

	var attempts int
	l := &llm{script: []func(http.ResponseWriter, http.Flusher){
		func(w http.ResponseWriter, _ http.Flusher) {
			attempts++
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"Incorrect API key provided","code":"invalid_api_key"}}`)
		},
		sse(
			chunk(`{"role":"assistant","content":"should never reach"}`, ""),
			chunk(`{}`, "stop"),
			usageChunk,
		),
	}}

	events := runSub(t, l, map[string]any{
		"runId": "r-auth-fail", "threadId": "t1", "providerId": "p1", "modelId": "m",
		"systemPrompt": "be helpful", "prompt": "say hi",
		"maxSteps": 3, "progress": true,
		"deltaThreadId": "t1", "deltaMessageId": "m1",
	}, nil)

	if attempts != 1 {
		t.Fatalf("expected non-transient 401 failure not to retry, got %d attempts", attempts)
	}
	var end *subEvent
	for i := range events {
		if events[i].Type == "end" {
			end = &events[i]
		}
	}
	if end == nil || len(end.Error) == 0 || string(end.Error) == "null" {
		t.Fatalf("expected end event with error, got %+v", end)
	}
}
