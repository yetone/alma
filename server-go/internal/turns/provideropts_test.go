package turns

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// TestProviderOptionsGolden replays electron/turn-provider-options.golden.test.ts:
// every request Node answered must get Node's answer byte for byte, and the
// cases marked fallback must go back to Node.
func TestProviderOptionsGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "provider_options_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name     string          `json:"name"`
		Fallback bool            `json:"fallback"`
		Req      json.RawMessage `json:"req"`
		Result   json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 500 {
		t.Fatalf("only %d golden rows", len(rows))
	}
	fallbacks := 0
	for _, row := range rows {
		var req TurnProviderOptionsRequest
		if err := json.Unmarshal(row.Req, &req); err != nil {
			t.Fatalf("%s: %v", row.Name, err)
		}
		got, err := ComputeProviderOptions(&req)
		if row.Fallback {
			fallbacks++
			if !errors.Is(err, errProviderOptionsNode) {
				t.Errorf("%s: Go answered instead of handing it to Node", row.Name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: Go handed it to Node", row.Name)
			continue
		}
		want, err := jsjson.Normalize(row.Result)
		if err != nil {
			t.Fatal(err)
		}
		if b := jsjson.MustMarshal(got); !bytes.Equal(b, want) {
			t.Errorf("%s\n got %s\nwant %s", row.Name, b, want)
		}
	}
	if fallbacks == 0 {
		t.Error("no fallback rows")
	}

	// The bridge answers {"result"} and {"fallback"}.
	for _, row := range []int{0, len(rows) - 1} {
		rec := httptest.NewRecorder()
		ServeProviderOptions(rec, httptest.NewRequest("POST", ProviderOptionsPath, bytes.NewReader(rows[row].Req)))
		body := rec.Body.String()
		if want := `{"fallback":`; rows[row].Fallback != strings.HasPrefix(body, want) || (!rows[row].Fallback && !strings.HasPrefix(body, `{"result":`)) {
			t.Errorf("bridge %s: %s", rows[row].Name, body)
		}
	}
}

func TestProviderOptionsChildEnv(t *testing.T) {
	t.Setenv("ALMA_NODE_TURN_PROVIDER_OPTIONS", "")
	env := ProviderOptionsChildEnv([]string{"A=1", ProviderOptionsEnv + "=old"}, "http://x")
	if strings.Join(env, ",") != "A=1,"+ProviderOptionsEnv+"=http://x" {
		t.Errorf("env %v", env)
	}
	t.Setenv("ALMA_NODE_TURN_PROVIDER_OPTIONS", "1")
	if env := ProviderOptionsChildEnv([]string{"A=1"}, "http://x"); strings.Join(env, ",") != "A=1" {
		t.Errorf("kill switch env %v", env)
	}
}

func TestProviderOptionsNone(t *testing.T) {
	levels := []string{"none", "high"}
	base := func(ptype, modelID string) TurnProviderOptionsRequest {
		var req TurnProviderOptionsRequest
		req.ThreadID = "thread-1"
		req.ProviderID = "p-" + ptype
		req.ModelID = modelID
		req.ModelSupportsReasoning = true
		req.Provider = &struct {
			Type            string          `json:"type"`
			BaseURL         string          `json:"baseURL"`
			APIFormat       string          `json:"apiFormat"`
			IsResponseAPI   bool            `json:"isResponseAPI"`
			Name            *string         `json:"name"`
			AvailableModels json.RawMessage `json:"availableModels"`
		}{Type: ptype}
		req.Reasoning.Levels = levels
		return req
	}
	off := "off"
	none := "none"
	low := "low"
	medium := "medium"
	po := func(t *testing.T, req *TurnProviderOptionsRequest) string {
		t.Helper()
		got, err := ComputeProviderOptions(req)
		if err != nil {
			t.Fatalf("ComputeProviderOptions: %v", err)
		}
		po, _ := got.Get("providerOptions")
		return jsjson.MarshalString(po)
	}

	// Off on a model that lists none sends reasoning_effort: "none" instead of
	// omitting the field (which lets the provider think by default).
	for _, tc := range []struct {
		name, ptype, model, format, want string
	}{
		{"openai", "openai", "gpt-5.1", "", `{"openai":{"promptCacheKey":"thread-1","reasoningEffort":"none","store":false,"include":["reasoning.encrypted_content"],"reasoningSummary":"auto"}}`},
		{"custom chat", "custom", "oc-go/hy4-flash", "openai-chat", `{"openai":{"reasoningEffort":"none"}}`},
		{"custom responses", "custom", "oc-go/hy4-flash", "openai-responses", `{"openai":{"promptCacheKey":"thread-1","reasoningEffort":"none","store":false,"forceReasoning":true,"systemMessageMode":"system"}}`},
		{"opencode-go chat", "opencode-go", "hy4-flash", "", `{"opencode-go":{"reasoningEffort":"none"}}`},
		{"opencode-go responses", "opencode-go", "gpt-5.2", "", `{"openai":{"store":false,"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","promptCacheKey":"thread-1","reasoningEffort":"none"}}`},
		{"openrouter", "openrouter", "openai/gpt-5.1", "", `{"openrouter":{"reasoning":{"effort":"none"}}}`},
		{"anthropic", "anthropic", "claude-opus-4-7", "", `{}`},
		{"google", "google", "gemini-3-flash", "", `{"google":{"safetySettings":[{"category":"HARM_CATEGORY_HATE_SPEECH","threshold":"OFF"},{"category":"HARM_CATEGORY_DANGEROUS_CONTENT","threshold":"OFF"},{"category":"HARM_CATEGORY_HARASSMENT","threshold":"OFF"},{"category":"HARM_CATEGORY_SEXUALLY_EXPLICIT","threshold":"OFF"}]}}`},
		{"deepseek", "deepseek", "deepseek-v4", "", `{"deepseek":{"thinking":{"type":"disabled"}}}`},
	} {
		req := base(tc.ptype, tc.model)
		if tc.format != "" {
			req.Provider.APIFormat = tc.format
		}
		req.Reasoning.Requested = &off
		if got := po(t, &req); got != tc.want {
			t.Errorf("%s off: got %s, want %s", tc.name, got, tc.want)
		}
	}

	// An explicit none is sent as none, not dropped as empty.
	req := base("custom", "oc-go/hy4-flash")
	req.Provider.APIFormat = "openai-chat"
	req.Reasoning.Requested = &none
	if got := po(t, &req); got != `{"openai":{"reasoningEffort":"none"}}` {
		t.Errorf("explicit none: %s", got)
	}
	// Off without none in the model's levels keeps omitting the field.
	req = base("custom", "oc-go/hy4-flash")
	req.Provider.APIFormat = "openai-chat"
	req.Reasoning.Levels = []string{"high"}
	req.Reasoning.Requested = &off
	if got := po(t, &req); got != `{"openai":{}}` {
		t.Errorf("off without none: %s", got)
	}
	// Low snaps to none when the model only lists none and high.
	req = base("custom", "oc-go/hy4-flash")
	req.Provider.APIFormat = "openai-chat"
	req.Reasoning.Requested = &low
	if got := po(t, &req); got != `{"openai":{"reasoningEffort":"none"}}` {
		t.Errorf("low snapped to none: %s", got)
	}
	// Medium snaps to high.
	req = base("custom", "oc-go/hy4-flash")
	req.Provider.APIFormat = "openai-chat"
	req.Reasoning.Requested = &medium
	if got := po(t, &req); got != `{"openai":{"reasoningEffort":"high"}}` {
		t.Errorf("medium snapped to high: %s", got)
	}
}

func TestProviderOptionsPersistent(t *testing.T) {
	persistent := "persistent"
	var req TurnProviderOptionsRequest
	req.ThreadID = "thread-1"
	req.ProviderID = "plug-openai"
	req.ModelID = "gpt-6.3-astra"
	req.IsPluginProvider = true
	req.PluginSdkType = "openai"
	req.PluginUsesResponsesAPI = true
	req.ModelSupportsReasoning = true
	req.Reasoning.Requested = &persistent
	req.Reasoning.Levels = []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

	got, err := ComputeProviderOptions(&req)
	if err != nil {
		t.Fatalf("ComputeProviderOptions persistent: %v", err)
	}
	if eff, _ := got.Get("effort"); eff != "persistent" {
		t.Fatalf("effort = %v, want persistent", eff)
	}
	po, _ := got.Get("providerOptions")
	if !strings.Contains(string(jsjson.MustMarshal(po)), `"reasoningEffort":"persistent"`) {
		t.Fatalf("providerOptions missing reasoningEffort persistent: %s", jsjson.MustMarshal(po))
	}

	// Snaps to highest listed level when the model does not advertise persistent.
	req.Reasoning.Levels = []string{"low", "medium", "high", "xhigh", "max"}
	got2, err := ComputeProviderOptions(&req)
	if err != nil {
		t.Fatalf("ComputeProviderOptions snap: %v", err)
	}
	if eff, _ := got2.Get("effort"); eff != "max" {
		t.Fatalf("snapped effort = %v, want max", eff)
	}

	// Budget / Anthropic / DeepSeek fallbacks never produce 0 or drop persistent.
	if b := thinkingBudget("persistent"); b != 262144 {
		t.Fatalf("thinkingBudget(persistent) = %v, want 262144", b)
	}
	if got := string(jsjson.MustMarshal(anthropicThinkingOptions("claude-opus-4-7", "persistent"))); !strings.Contains(got, `"effort":"max"`) {
		t.Fatalf("anthropic(persistent) = %s", got)
	}
	if got := string(jsjson.MustMarshal(deepSeekProviderOptions("persistent"))); !strings.Contains(got, `"reasoningEffort":"max"`) {
		t.Fatalf("deepseek(persistent) = %s", got)
	}
}
