package turns

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/ai/anthropic"
	"github.com/yetone/alma/server-go/ai/openai"
	"github.com/yetone/alma/server-go/ai/openaicompat"
	"github.com/yetone/alma/server-go/ai/openrouter"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func anthropicToolUseSSE(id, name, inputJSON string) string {
	ev := func(typ, data string) string { return "event: " + typ + "\ndata: " + data + "\n\n" }
	return ev("message_start", `{"type":"message_start","message":{"id":"msg_t","type":"message","role":"assistant","model":"claude-x","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`) +
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":`+jsonString(id)+`,"name":`+jsonString(name)+`,"input":{}}}`) +
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":`+jsonString(inputJSON)+`}}`) +
		ev("content_block_stop", `{"type":"content_block_stop","index":0}`) +
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`) +
		ev("message_stop", `{"type":"message_stop"}`)
}

// runSubWithModel posts a SubagentRequest to ServeSubagent using a custom model builder
// and returns the captured upstream request bodies plus the emitted NDJSON events.
func runSubWithModel(
	t *testing.T,
	responses []string,
	req map[string]any,
	buildModel func(srv *httptest.Server) (provider.LanguageModel, error),
	answer func(op string, raw json.RawMessage) any,
) ([]string, []subEvent) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		idx := step
		step++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if idx < len(responses) {
			_, _ = io.WriteString(w, responses[idx])
		}
	}))
	t.Cleanup(srv.Close)

	r := &Runner{Fetch: srv.Client().Do}
	r.SubagentModel = func(*SubagentRequest) (provider.LanguageModel, error) {
		return buildModel(srv)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(SubagentRunPath, r.ServeSubagent)
	mux.HandleFunc(SubagentReplyPath, r.ServeSubagentReply)
	gs := httptest.NewServer(mux)
	t.Cleanup(gs.Close)

	body, _ := json.Marshal(req)
	resp, err := http.Post(gs.URL+SubagentRunPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var events []subEvent
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev subEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("bad event %q: %v", line, err)
		}
		events = append(events, ev)
		if ev.Type == "call" && answer != nil {
			res, _ := json.Marshal(answer(ev.Op, ev.Req))
			rb, _ := json.Marshal(map[string]any{"runId": req["runId"], "callId": ev.CallID, "result": json.RawMessage(res)})
			go func() {
				r2, err := http.Post(gs.URL+SubagentReplyPath, "application/json", bytes.NewReader(rb))
				if err == nil {
					r2.Body.Close()
				}
			}()
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), bodies...), events
}

type anthropicWireBody struct {
	System   []map[string]any `json:"system"`
	Messages []struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	} `json:"messages"`
}

func hasEphemeralCacheControl(block map[string]any) bool {
	cc, ok := block["cache_control"].(map[string]any)
	return ok && cc["type"] == "ephemeral"
}

func msgHasEphemeralCacheControl(content []map[string]any) bool {
	for _, c := range content {
		if hasEphemeralCacheControl(c) {
			return true
		}
	}
	return false
}

// Regression for yetone/alma#1720: Go subagents running on Anthropic providers
// must attach cache_control breakpoints to system and recent messages on step 0
// and advance them across tool-call steps without exceeding Anthropic's 4-breakpoint limit.
func TestSubagentPromptCacheAnthropicMultiStep(t *testing.T) {
	apiKey := "sk-ant-test"
	bodies, events := runSubWithModel(
		t,
		[]string{
			anthropicToolUseSSE("toolu_1", "echo", `{"text":"one"}`),
			anthropicToolUseSSE("toolu_2", "echo", `{"text":"two"}`),
			anthropicSSE("all done"),
		},
		map[string]any{
			"runId": "sub-ant-1", "threadId": "t1", "providerId": "p-ant", "modelId": "claude-opus-5-6",
			// Omit effectiveProviderType to match agentExecutor.ts / go-task-run.ts / task_template.go.
			"provider":     map[string]any{"id": "p-ant", "type": "anthropic", "enabled": true},
			"systemPrompt": "You are an Explore subagent.",
			"prompt":       "find all prompt cache references",
			"tools":        []any{echoTool()},
			"maxSteps":     5,
		},
		func(srv *httptest.Server) (provider.LanguageModel, error) {
			base := srv.URL + "/v1"
			ap, err := anthropic.New(anthropic.Settings{APIKey: &apiKey, BaseURL: &base, Fetch: srv.Client().Do})
			if err != nil {
				return nil, err
			}
			return ap.LanguageModel("claude-opus-5-6"), nil
		},
		func(op string, raw json.RawMessage) any {
			switch op {
			case "validate":
				var v nodebridge.TurnValidateRequest
				_ = json.Unmarshal(raw, &v)
				return map[string]any{"success": true, "value": v.Input}
			case "tool":
				return map[string]any{"output": "ok"}
			}
			return map[string]any{}
		},
	)

	end := events[len(events)-1]
	if end.Type != "end" || len(end.Error) > 0 || end.Text != "all done" {
		t.Fatalf("end = %+v, error = %s", end, string(end.Error))
	}
	if len(bodies) != 3 {
		t.Fatalf("got %d requests, want 3", len(bodies))
	}

	// Step 0: system marked + initial user message marked.
	var step0 anthropicWireBody
	if err := json.Unmarshal([]byte(bodies[0]), &step0); err != nil {
		t.Fatalf("step 0 json: %v\n%s", err, bodies[0])
	}
	if len(step0.System) != 1 || !hasEphemeralCacheControl(step0.System[0]) {
		t.Fatalf("step 0 system missing cache_control: %s", bodies[0])
	}
	if len(step0.Messages) != 1 || !msgHasEphemeralCacheControl(step0.Messages[0].Content) {
		t.Fatalf("step 0 user message missing cache_control: %s", bodies[0])
	}
	if c := strings.Count(bodies[0], `"cache_control":{"type":"ephemeral"}`); c != 2 {
		t.Fatalf("step 0 cache_control count = %d, want 2\n%s", c, bodies[0])
	}

	// Step 1: system still marked; user[0] stripped; last 2 messages (assistant[1], tool_result[2]) marked.
	var step1 anthropicWireBody
	if err := json.Unmarshal([]byte(bodies[1]), &step1); err != nil {
		t.Fatalf("step 1 json: %v\n%s", err, bodies[1])
	}
	if len(step1.System) != 1 || !hasEphemeralCacheControl(step1.System[0]) {
		t.Fatalf("step 1 system missing cache_control: %s", bodies[1])
	}
	if len(step1.Messages) != 3 {
		t.Fatalf("step 1 messages = %d, want 3\n%s", len(step1.Messages), bodies[1])
	}
	if msgHasEphemeralCacheControl(step1.Messages[0].Content) {
		t.Fatalf("step 1 stale cache_control not stripped from messages[0]: %s", bodies[1])
	}
	if !msgHasEphemeralCacheControl(step1.Messages[1].Content) || !msgHasEphemeralCacheControl(step1.Messages[2].Content) {
		t.Fatalf("step 1 tail messages missing cache_control: %s", bodies[1])
	}
	if c := strings.Count(bodies[1], `"cache_control":{"type":"ephemeral"}`); c != 3 {
		t.Fatalf("step 1 cache_control count = %d, want 3\n%s", c, bodies[1])
	}

	// Step 2: system still marked; messages[0..2] stripped; messages[3..4] marked (total 3 <= 4).
	var step2 anthropicWireBody
	if err := json.Unmarshal([]byte(bodies[2]), &step2); err != nil {
		t.Fatalf("step 2 json: %v\n%s", err, bodies[2])
	}
	if len(step2.Messages) != 5 {
		t.Fatalf("step 2 messages = %d, want 5\n%s", len(step2.Messages), bodies[2])
	}
	for i := 0; i < 3; i++ {
		if msgHasEphemeralCacheControl(step2.Messages[i].Content) {
			t.Fatalf("step 2 stale cache_control left on messages[%d]: %s", i, bodies[2])
		}
	}
	if !msgHasEphemeralCacheControl(step2.Messages[3].Content) || !msgHasEphemeralCacheControl(step2.Messages[4].Content) {
		t.Fatalf("step 2 tail messages missing cache_control: %s", bodies[2])
	}
	if c := strings.Count(bodies[2], `"cache_control":{"type":"ephemeral"}`); c != 3 {
		t.Fatalf("step 2 cache_control count = %d, want 3\n%s", c, bodies[2])
	}
}

func TestSubagentPromptCacheAnthropicEdgeCases(t *testing.T) {
	apiKey := "sk-ant-test"
	buildAnthropic := func(srv *httptest.Server) (provider.LanguageModel, error) {
		base := srv.URL + "/v1"
		ap, err := anthropic.New(anthropic.Settings{APIKey: &apiKey, BaseURL: &base, Fetch: srv.Client().Do})
		if err != nil {
			return nil, err
		}
		return ap.LanguageModel("claude-sonnet-4-5"), nil
	}

	t.Run("system_info_split_stays_within_4_breakpoints", func(t *testing.T) {
		bodies, events := runSubWithModel(
			t,
			[]string{
				anthropicToolUseSSE("toolu_1", "echo", `{"text":"one"}`),
				anthropicSSE("done"),
			},
			map[string]any{
				"runId": "sub-ant-split", "threadId": "t1", "providerId": "p-ant", "modelId": "claude-sonnet-4-5",
				"provider":     map[string]any{"id": "p-ant", "type": "anthropic", "enabled": true},
				"systemPrompt": "Base identity\nSYSTEM INFO: os=windows\nExtra instructions",
				"prompt":       "go",
				"tools":        []any{echoTool()},
				"maxSteps":     4,
			},
			buildAnthropic,
			func(op string, raw json.RawMessage) any {
				if op == "validate" {
					var v nodebridge.TurnValidateRequest
					_ = json.Unmarshal(raw, &v)
					return map[string]any{"success": true, "value": v.Input}
				}
				return map[string]any{"output": "ok"}
			},
		)
		if end := events[len(events)-1]; end.Type != "end" || len(end.Error) > 0 {
			t.Fatalf("end = %+v, error = %s", end, string(end.Error))
		}
		var step1 anthropicWireBody
		if err := json.Unmarshal([]byte(bodies[1]), &step1); err != nil {
			t.Fatal(err)
		}
		if len(step1.System) != 2 || !hasEphemeralCacheControl(step1.System[0]) || !hasEphemeralCacheControl(step1.System[1]) {
			t.Fatalf("expected 2 cached system blocks, got %s", bodies[1])
		}
		if c := strings.Count(bodies[1], `"cache_control":{"type":"ephemeral"}`); c != 4 {
			t.Fatalf("step 1 total cache_control count = %d, want 4\n%s", c, bodies[1])
		}
	})

	t.Run("empty_system_prompt_omits_system_and_caches_message", func(t *testing.T) {
		bodies, events := runSubWithModel(
			t,
			[]string{anthropicSSE("done")},
			map[string]any{
				"runId": "sub-ant-empty-sys", "threadId": "t1", "providerId": "p-ant", "modelId": "claude-sonnet-4-5",
				"provider":     map[string]any{"id": "p-ant", "type": "anthropic", "enabled": true},
				"systemPrompt": "   ",
				"prompt":       "hello",
				"maxSteps":     2,
			},
			buildAnthropic,
			nil,
		)
		if end := events[len(events)-1]; end.Type != "end" || len(end.Error) > 0 {
			t.Fatalf("end = %+v, error = %s", end, string(end.Error))
		}
		var step0 anthropicWireBody
		if err := json.Unmarshal([]byte(bodies[0]), &step0); err != nil {
			t.Fatal(err)
		}
		if len(step0.System) != 0 {
			t.Fatalf("expected empty system omitted, got %s", bodies[0])
		}
		if len(step0.Messages) != 1 || !msgHasEphemeralCacheControl(step0.Messages[0].Content) {
			t.Fatalf("expected user message cached, got %s", bodies[0])
		}
	})
}

func TestSubagentPromptCacheOpenRouter(t *testing.T) {
	apiKey := "sk-or-test"
	bodies, events := runSubWithModel(
		t,
		[]string{
			chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"echo","arguments":"{\"text\":\"hi\"}"}}]}`, "") +
				chunk(`{}`, "tool_calls") + "data: [DONE]\n\n",
			chunk(`{"role":"assistant","content":"done"}`, "") +
				chunk(`{}`, "stop") + "data: [DONE]\n\n",
		},
		map[string]any{
			"runId": "sub-or-1", "threadId": "t1", "providerId": "p-or", "modelId": "anthropic/claude-sonnet-4",
			"provider":     map[string]any{"id": "p-or", "type": "openrouter", "enabled": true},
			"systemPrompt": "You are an Explore subagent.",
			"prompt":       "check repo",
			"tools":        []any{echoTool()},
			"maxSteps":     4,
		},
		func(srv *httptest.Server) (provider.LanguageModel, error) {
			return openrouter.New(openrouter.Settings{APIKey: &apiKey, BaseURL: srv.URL, Fetch: srv.Client().Do}).
				Chat("anthropic/claude-sonnet-4", openrouter.ChatSettings{}), nil
		},
		func(op string, raw json.RawMessage) any {
			if op == "validate" {
				var v nodebridge.TurnValidateRequest
				_ = json.Unmarshal(raw, &v)
				return map[string]any{"success": true, "value": v.Input}
			}
			return map[string]any{"output": "ok"}
		},
	)

	if end := events[len(events)-1]; end.Type != "end" || len(end.Error) > 0 || end.Text != "done" {
		t.Fatalf("end = %+v, error = %s", end, string(end.Error))
	}
	if len(bodies) != 2 {
		t.Fatalf("got %d requests, want 2", len(bodies))
	}
	if c := strings.Count(bodies[0], `"cache_control":{"type":"ephemeral"}`); c != 2 {
		t.Fatalf("openrouter step 0 cache_control count = %d, want 2\n%s", c, bodies[0])
	}
	// Step 1: system + tool result marked, initial user message marker stripped.
	if c := strings.Count(bodies[1], `"cache_control":{"type":"ephemeral"}`); c < 2 {
		t.Fatalf("openrouter step 1 missing cache_control markers: %s", bodies[1])
	}
	if strings.Contains(bodies[1], `"text":"check repo","cache_control"`) {
		t.Fatalf("openrouter step 1 stale cache_control not stripped from user message: %s", bodies[1])
	}
}

func TestSubagentPromptCacheNonAnthropicUnchanged(t *testing.T) {
	t.Run("custom_openaicompat_even_with_anthropic_in_name", func(t *testing.T) {
		bodies, events := runSubWithModel(
			t,
			[]string{
				chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"echo","arguments":"{\"text\":\"hi\"}"}}]}`, "") +
					chunk(`{}`, "tool_calls") + "data: [DONE]\n\n",
				chunk(`{"role":"assistant","content":"done"}`, "") +
					chunk(`{}`, "stop") + "data: [DONE]\n\n",
			},
			map[string]any{
				"runId": "sub-custom-1", "threadId": "t1", "providerId": "p-custom", "modelId": "gpt-4o",
				"provider":     map[string]any{"id": "p-custom", "name": "Anthropic Proxy", "type": "custom", "enabled": true},
				"systemPrompt": "You are a subagent.",
				"prompt":       "check",
				"tools":        []any{echoTool()},
				"maxSteps":     4,
			},
			func(srv *httptest.Server) (provider.LanguageModel, error) {
				return openaicompat.New(openaicompat.Settings{Name: "Anthropic Proxy", BaseURL: srv.URL, APIKey: "k", Fetch: srv.Client().Do}).ChatModel("gpt-4o"), nil
			},
			func(op string, raw json.RawMessage) any {
				if op == "validate" {
					var v nodebridge.TurnValidateRequest
					_ = json.Unmarshal(raw, &v)
					return map[string]any{"success": true, "value": v.Input}
				}
				return map[string]any{"output": "ok"}
			},
		)
		if end := events[len(events)-1]; end.Type != "end" || len(end.Error) > 0 || end.Text != "done" {
			t.Fatalf("end = %+v, error = %s", end, string(end.Error))
		}
		for i, body := range bodies {
			if strings.Contains(body, "cache_control") {
				t.Fatalf("step %d unexpectedly contains cache_control for non-Anthropic openaicompat provider:\n%s", i, body)
			}
		}
	})

	t.Run("openai_responses_unchanged", func(t *testing.T) {
		apiKey := "sk-openai-test"
		responsesSSE := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-5\"}}\n\n" +
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"ok\"}\n\n" +
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n"
		bodies, events := runSubWithModel(
			t,
			[]string{responsesSSE},
			map[string]any{
				"runId": "sub-oai-1", "threadId": "t1", "providerId": "p-oai", "modelId": "gpt-5",
				"provider":     map[string]any{"id": "p-oai", "type": "openai", "enabled": true},
				"systemPrompt": "You are a subagent.",
				"prompt":       "hello",
				"maxSteps":     2,
			},
			func(srv *httptest.Server) (provider.LanguageModel, error) {
				return openai.New(openai.Settings{APIKey: &apiKey, BaseURL: srv.URL, Fetch: srv.Client().Do}).Responses("gpt-5"), nil
			},
			nil,
		)
		if end := events[len(events)-1]; end.Type != "end" || len(end.Error) > 0 || end.Text != "ok" {
			t.Fatalf("end = %+v, error = %s", end, string(end.Error))
		}
		if len(bodies) != 1 || strings.Contains(bodies[0], "cache_control") {
			t.Fatalf("unexpected openai request body: %v", bodies)
		}
	})
}

func TestSubagentCacheProviderType(t *testing.T) {
	modelWith := func(prov string) provider.LanguageModel {
		switch prov {
		case "anthropic.messages":
			k := "k"
			ap, _ := anthropic.New(anthropic.Settings{APIKey: &k})
			return ap.LanguageModel("claude")
		case "openrouter":
			k := "k"
			return openrouter.New(openrouter.Settings{APIKey: &k}).Chat("anthropic/claude", openrouter.ChatSettings{})
		case "openai.responses":
			k := "k"
			return openai.New(openai.Settings{APIKey: &k}).Responses("gpt-5")
		case "Anthropic Proxy.chat":
			return openaicompat.New(openaicompat.Settings{Name: "Anthropic Proxy", BaseURL: "http://example.test", APIKey: "k"}).ChatModel("m")
		}
		return nil
	}

	cases := []struct {
		name  string
		in    *SubagentRequest
		model provider.LanguageModel
		want  string
	}{
		{"anthropic model without effectiveProviderType", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "anthropic"}}, modelWith("anthropic.messages"), "anthropic"},
		{"custom anthropic format model", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "custom"}}, modelWith("anthropic.messages"), "anthropic"},
		{"kimi-coding-plan anthropic model", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "kimi-coding-plan"}}, modelWith("anthropic.messages"), "anthropic"},
		{"openrouter model", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "openrouter"}}, modelWith("openrouter"), "openrouter"},
		{"bedrock via effectiveProviderType", &SubagentRequest{EffectiveProviderType: "bedrock"}, nil, "bedrock"},
		{"custom openaicompat named Anthropic Proxy", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "custom"}}, modelWith("Anthropic Proxy.chat"), ""},
		{"openai responses", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "openai"}}, modelWith("openai.responses"), ""},
		{"google", &SubagentRequest{Provider: &nodebridge.TurnProvider{Type: "google"}}, nil, ""},
		{"nil request and model", nil, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := subagentCacheProviderType(tc.in, tc.model); got != tc.want {
				t.Fatalf("subagentCacheProviderType() = %q, want %q", got, tc.want)
			}
		})
	}
}
