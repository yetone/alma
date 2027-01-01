package openai_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/openai"
)

// Replay of a tool call on a store=false Responses turn must carry the
// model's original function_call.arguments string, not the schema-validated
// object (which may gain defaults such as run_in_background:false or lose
// extra keys), while tool execution still runs on the validated input.
// See https://github.com/yetone/alma/issues/72.
func TestResponsesToolCallReplayKeepsOriginalArguments(t *testing.T) {
	const rawArgs = `{"description":"查看当前目录","command":"pwd"}`

	step1 := strings.Join([]string{
		`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":1741269019,"status":"in_progress","model":"gpt-5"}}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"Bash","arguments":"","status":"in_progress"}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":` + mustJSONString(rawArgs[:20]) + `}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":` + mustJSONString(rawArgs[20:]) + `}`,
		`data: {"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":` + mustJSONString(rawArgs) + `}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"Bash","arguments":` + mustJSONString(rawArgs) + `,"status":"completed"}}`,
		`data: {"type":"response.completed","response":{"incomplete_details":null,"usage":{"input_tokens":5,"output_tokens":7}}}`,
	}, "\n\n") + "\n\n"
	step2 := "data: {\"type\":\"response.completed\",\"response\":{\"incomplete_details\":null,\"usage\":{\"input_tokens\":5,\"output_tokens\":7}}}\n\n"

	var bodies [][]byte
	fetch := func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, b)
		sse := step1
		if len(bodies) > 1 {
			sse = step2
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(bytes.NewBufferString(sse)),
		}, nil
	}

	key := "test-key"
	p := openai.New(openai.Settings{
		APIKey: &key, BaseURL: "https://api.openai.test/v1", Fetch: fetch,
		Getenv: func(string) (string, bool) { return "", false },
	})

	var execInput any
	tools := ai.NewToolSet()
	tools.Add("Bash", &ai.Tool{
		InputSchema: &ai.Schema{
			JSONSchema: jsjson.Obj("type", "object", "properties", jsjson.Obj("command", jsjson.Obj("type", "string"))),
			// Mirror nativeValidate: fill the default run_in_background=false
			// and strip keys outside the schema.
			Validate: func(v any) (any, error) {
				o, ok := v.(*jsjson.Object)
				if !ok {
					return nil, fmt.Errorf("want object")
				}
				cmd, _ := o.Get("command")
				return jsjson.Obj("command", cmd, "run_in_background", false), nil
			},
		},
		Execute: func(input any, _ ai.ToolExecutionOptions) (any, error) {
			execInput = input
			return "ok", nil
		},
	})

	prompt := "run pwd"
	res := ai.StreamText(t.Context(), ai.StreamTextOptions{
		Model:           p.Responses("gpt-5"),
		PromptOptions:   ai.PromptOptions{Prompt: &prompt},
		Tools:           tools,
		StopWhen:        []ai.StopCondition{ai.StepCountIs(5)},
		ProviderOptions: providerOptionsStoreFalse(),
	})
	for range res.Stream() {
	}
	if err := res.Err(); err != nil {
		t.Fatalf("StreamText failed: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("expected 2 model requests, got %d", len(bodies))
	}

	// Execution uses the validated input (with the default applied).
	execObj, ok := execInput.(*jsjson.Object)
	if !ok {
		t.Fatalf("executed input type %T", execInput)
	}
	if v, _ := execObj.Get("run_in_background"); v != false {
		t.Errorf("executed input run_in_background = %v, want false", v)
	}

	// Replay to the model carries the model's original arguments verbatim.
	var body struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(bodies[1], &body); err != nil {
		t.Fatal(err)
	}
	var gotArgs string
	found := false
	for _, it := range body.Input {
		if it["type"] == "function_call" && it["call_id"] == "call_1" {
			found = true
			gotArgs, _ = it["arguments"].(string)
		}
	}
	if !found {
		t.Fatalf("second request has no function_call for call_1: %s", bodies[1])
	}
	if gotArgs != rawArgs {
		t.Fatalf("replayed function_call.arguments = %s, want original %s", gotArgs, rawArgs)
	}
}

func mustJSONString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func providerOptionsStoreFalse() map[string]*jsjson.Object {
	return map[string]*jsjson.Object{"openai": jsjson.Obj("store", false)}
}
