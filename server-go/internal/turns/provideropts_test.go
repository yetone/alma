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

// #1497: Off on a custom openai-chat gateway (Magpie's auto routing group)
// sends OpenAI's reasoning_effort "none", not a vendor thinking switch; the
// direct DeepSeek provider keeps thinking:{type:"disabled"}.
func TestProviderOptionsCustomChatOff(t *testing.T) {
	var req TurnProviderOptionsRequest
	if err := json.Unmarshal([]byte(`{
		"threadId":"thread-1","providerId":"p-custom","modelId":"auto/deepseek-v4.1-flash",
		"provider":{"type":"custom","apiFormat":"openai-chat","name":"Magpie"},
		"modelSupportsReasoning":true,"reasoning":{"requested":"off"}
	}`), &req); err != nil {
		t.Fatal(err)
	}
	got, err := ComputeProviderOptions(&req)
	if err != nil {
		t.Fatalf("ComputeProviderOptions: %v", err)
	}
	po, _ := got.Get("providerOptions")
	if s := string(jsjson.MustMarshal(po)); !strings.Contains(s, `"Magpie":{"reasoningEffort":"none"}`) || strings.Contains(s, `"thinking"`) {
		t.Fatalf("custom openai-chat Off: %s", s)
	}

	var ds TurnProviderOptionsRequest
	if err := json.Unmarshal([]byte(`{
		"threadId":"thread-1","providerId":"p-deepseek","modelId":"deepseek-v4.1-flash",
		"provider":{"type":"deepseek"},"modelSupportsReasoning":true,"reasoning":{"requested":"off"}
	}`), &ds); err != nil {
		t.Fatal(err)
	}
	got, err = ComputeProviderOptions(&ds)
	if err != nil {
		t.Fatalf("ComputeProviderOptions deepseek: %v", err)
	}
	po, _ = got.Get("providerOptions")
	if s := string(jsjson.MustMarshal(po)); !strings.Contains(s, `"deepseek":{"thinking":{"type":"disabled"}}`) {
		t.Fatalf("direct DeepSeek Off: %s", s)
	}
}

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
