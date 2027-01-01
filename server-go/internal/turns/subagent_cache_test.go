package turns

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/ai/anthropic"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/openai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// subagentWire runs one subagent against an upstream that answers each
// request with reply(step) and returns the request bodies it got.
func subagentWire(t *testing.T, in *SubagentRequest, model func(url string) provider.LanguageModel, reply func(step int) string) []map[string]any {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		bodies = append(bodies, b)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, reply(n))
	}))
	defer srv.Close()
	r := &Runner{SubagentModel: func(*SubagentRequest) (provider.LanguageModel, error) { return model(srv.URL), nil }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.runSubagent(ctx, cancel, &cacheWireRun{}, in)
	return bodies
}

// cacheWireRun answers every tool call with one line.
type cacheWireRun struct{}

func (*cacheWireRun) emit(*jsjson.Object) {}

func (*cacheWireRun) call(_ context.Context, op string, req any) (json.RawMessage, error) {
	if op != "validate" {
		return json.RawMessage(`{"output":"echoed"}`), nil
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var v nodebridge.TurnValidateRequest
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"success": true, "value": v.Input})
}

func sseData(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		var v struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &v)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", v.Type, e)
	}
	return b.String()
}

func responsesStep(n int) string {
	rs := fmt.Sprintf(`{"type":"reasoning","id":"rs_%d","summary":[],"encrypted_content":"ENC%d"}`, n, n)
	item := fmt.Sprintf(`{"type":"function_call","id":"fc_%d","call_id":"call_%d","name":"echo","arguments":"{\"text\":\"hi\"}","status":"completed"}`, n, n)
	if n == 4 {
		item = `{"type":"message","id":"msg_4","role":"assistant","status":"completed","content":[{"type":"output_text","text":"done","annotations":[]}]}`
	}
	return sseData(
		fmt.Sprintf(`{"type":"response.created","response":{"id":"resp_%d","created_at":1,"model":"m"}}`, n),
		fmt.Sprintf(`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_%d","summary":[],"encrypted_content":null}}`, n),
		`{"type":"response.output_item.done","output_index":0,"item":`+rs+`}`,
		`{"type":"response.output_item.added","output_index":1,"item":`+item+`}`,
		`{"type":"response.output_item.done","output_index":1,"item":`+item+`}`,
		`{"type":"response.completed","response":{"id":"resp","usage":{"input_tokens":10,"output_tokens":2}}}`)
}

func messagesStep(n int) string {
	block, stop := fmt.Sprintf(`{"type":"tool_use","id":"toolu_%d","name":"echo","input":{}}`, n), "tool_use"
	delta := `{"type":"input_json_delta","partial_json":"{\"text\":\"hi\"}"}`
	if n == 4 {
		block, stop, delta = `{"type":"text","text":""}`, "end_turn", `{"type":"text_delta","text":"done"}`
	}
	return sseData(
		`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":`+block+`}`,
		`{"type":"content_block_delta","index":0,"delta":`+delta+`}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"`+stop+`","stop_sequence":null},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`)
}

func cacheRunRequest(ptype, options string) *SubagentRequest {
	return &SubagentRequest{RunID: "task-1", ThreadID: "t1", ProviderID: "p1", ModelID: "auto/some-model", Provider: &nodebridge.TurnProvider{ID: "p1", Type: ptype},
		SystemPrompt: "be a subagent", Prompt: "do it", MaxSteps: 50, ProviderOptions: json.RawMessage(options),
		Tools: []nodebridge.TurnTool{{Name: "echo", Description: "echo", InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`)}}}
}

// Over the Responses API every step names the run's cache key and resends the
// reasoning itself; a reference to it is lost where nothing is stored.
func TestSubagentResponsesStepsAreCachedAndReplayed(t *testing.T) {
	key := "k"
	bodies := subagentWire(t, cacheRunRequest("custom", `{"openai":{"store":false,"forceReasoning":true,"systemMessageMode":"system"}}`),
		func(url string) provider.LanguageModel {
			return openai.New(openai.Settings{APIKey: &key, BaseURL: url}).Responses("auto/some-model")
		}, responsesStep)
	if len(bodies) != 4 {
		t.Fatalf("%d requests", len(bodies))
	}
	for i, b := range bodies {
		if b["prompt_cache_key"] != "task-1" || b["store"] != false {
			t.Errorf("step %d: key %v store %v", i, b["prompt_cache_key"], b["store"])
		}
		raw, _ := json.Marshal(b["input"])
		if strings.Contains(string(raw), "item_reference") || strings.Count(string(raw), `"encrypted_content":"ENC`) != i {
			t.Errorf("step %d input: %s", i, raw)
		}
		if inc, _ := json.Marshal(b["include"]); !strings.Contains(string(inc), "reasoning.encrypted_content") {
			t.Errorf("step %d include: %s", i, inc)
		}
	}
}

// Over the Messages API the system prompt and each step's last two messages
// carry the cache breakpoint, never more than the four Anthropic takes.
func TestSubagentMessagesStepsCarryCacheMarkers(t *testing.T) {
	key := "k"
	for _, maxSteps := range []int{50, 4} { // 4: the last step is the final report
		in := cacheRunRequest("anthropic", "")
		in.MaxSteps = maxSteps
		bodies := subagentWire(t, in, func(url string) provider.LanguageModel {
			p, err := anthropic.New(anthropic.Settings{APIKey: &key, BaseURL: &url})
			if err != nil {
				t.Fatal(err)
			}
			return p.LanguageModel("claude-opus-5-6")
		}, messagesStep)
		if len(bodies) != 4 {
			t.Fatalf("%d requests", len(bodies))
		}
		for i, b := range bodies {
			raw, _ := json.Marshal(b)
			if n := strings.Count(string(raw), `"cache_control"`); n < 2 || n > 4 {
				t.Errorf("step %d: %d breakpoints", i, n)
			}
			if sys, _ := json.Marshal(b["system"]); !strings.Contains(string(sys), `"cache_control"`) {
				t.Errorf("step %d: system %s", i, sys)
			}
			msgs, _ := b["messages"].([]any)
			// The final report's note joins the tool result's user message:
			// both of its blocks are marked.
			tail := 2
			if last, _ := json.Marshal(msgs[len(msgs)-1]); strings.Contains(string(last), "You have reached the step limit") {
				tail = 1
				if strings.Count(string(last), `"cache_control"`) != 2 {
					t.Errorf("step %d: last message %s", i, last)
				}
			}
			for j, m := range msgs {
				one, _ := json.Marshal(m)
				if got, want := strings.Contains(string(one), `"cache_control"`), j >= len(msgs)-tail; got != want {
					t.Errorf("step %d message %d of %d: marked %v", i, j, len(msgs), got)
				}
			}
		}
	}
}

func TestSubagentTakesTheTurnsReplayOptions(t *testing.T) {
	turnOf := func(ptype, po string) *turn {
		return &turn{p: &nodebridge.TurnPrepareResponse{ProviderID: "p1", ModelID: "m1", Provider: &nodebridge.TurnProvider{Type: ptype}, ProviderOptions: json.RawMessage(po)}}
	}
	const main = `{"openai":{"reasoningEffort":"high","promptCacheKey":"t1","store":false,"forceReasoning":true,"systemMessageMode":"system"}}`
	same := jsjson.Obj("providerId", "p1", "modelId", "m1")
	got, _ := jsjson.Marshal(turnOf("custom", main).subagentReplayOptions(same))
	if string(got) != `{"openai":{"store":false,"forceReasoning":true,"systemMessageMode":"system"}}` {
		t.Fatalf("replay options %s", got)
	}
	own := jsjson.Obj("providerId", "p1", "modelId", "m1", "providerOptions", jsjson.Obj("openai", jsjson.Obj("reasoningEffort", "low")))
	got, _ = jsjson.Marshal(turnOf("custom", main).subagentReplayOptions(own))
	if !strings.Contains(string(got), `"reasoningEffort":"low"`) || !strings.Contains(string(got), `"store":false`) {
		t.Fatalf("the run's own options: %s", got)
	}
	for name, o := range map[string]*jsjson.Object{
		"another model":  turnOf("custom", main).subagentReplayOptions(jsjson.Obj("providerId", "p1", "modelId", "m2")),
		"chat format":    turnOf("custom", `{"openai":{"reasoningEffort":"high"}}`).subagentReplayOptions(same),
		"other provider": turnOf("openai", main).subagentReplayOptions(same),
	} {
		if o != nil {
			t.Errorf("%s: %v", name, o)
		}
	}
}

func TestSubagentCacheKeyOnlyWhereATurnSendsOne(t *testing.T) {
	key := "k"
	p := openai.New(openai.Settings{APIKey: &key})
	// dbModelWith wraps every model it builds.
	wrapped := withHostedProviderTools(withUniversalMultimodalInput(p.Responses("m")), nil)
	for _, c := range []struct {
		ptype string
		model provider.LanguageModel
		want  bool
	}{
		{"openai", wrapped, true}, {"custom", wrapped, true}, {"opencode-go", wrapped, true}, {"copilot", wrapped, true},
		{"custom", p.Chat("m"), false}, {"volcengine", wrapped, false}, {"deepseek", wrapped, false},
	} {
		po := withSubagentCacheKey(cacheRunRequest(c.ptype, ""), c.model, nil)
		var got any
		if po["openai"] != nil {
			got, _ = po["openai"].Get("promptCacheKey")
		}
		if (got == "task-1") != c.want {
			t.Errorf("%s over %s: %v", c.ptype, c.model.Provider(), po)
		}
	}
}
