package turns

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestUsesAttemptCompletion(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name     string
		req      TurnAttemptCompletionRequest
		uses, ok bool
	}{
		{"gemini", TurnAttemptCompletionRequest{ModelID: "gemini-2.5-pro", ProviderType: str("google")}, true, true},
		{"upper case", TurnAttemptCompletionRequest{ModelID: "google/GEMINI-3-flash", ProviderType: str("openrouter")}, true, true},
		{"plugin", TurnAttemptCompletionRequest{ModelID: "gemini-x"}, true, true},
		{"image output", TurnAttemptCompletionRequest{ModelID: "gemini-2.5-flash-image", ProviderType: str("google"), ImageOutput: true}, false, true},
		{"acp", TurnAttemptCompletionRequest{ModelID: "gemini-cli", ProviderType: str("acp")}, false, true},
		{"claude", TurnAttemptCompletionRequest{ModelID: "claude-sonnet", ProviderType: str("anthropic")}, false, true},
		{"gemma", TurnAttemptCompletionRequest{ModelID: "gemma-3", ProviderType: str("google")}, false, true},
		{"non-ASCII", TurnAttemptCompletionRequest{ModelID: "GEMİNI", ProviderType: str("google")}, false, false},
	} {
		uses, ok := UsesAttemptCompletion(&c.req)
		if uses != c.uses || ok != c.ok {
			t.Errorf("%s: got %v/%v, want %v/%v", c.name, uses, ok, c.uses, c.ok)
		}
	}
}

func TestServeAttemptCompletion(t *testing.T) {
	for body, want := range map[string]string{
		`{"modelId":"gemini-2.5-pro","providerType":"google","imageOutput":false}`: `{"result":true}`,
		`{"modelId":"gemini-2.5-pro","providerType":null,"imageOutput":true}`:      `{"result":false}`,
		`{"modelId":"gemİni","providerType":null,"imageOutput":false}`:             `{"fallback":"turnattemptcompletion: non-ASCII model id"}`,
	} {
		rec := httptest.NewRecorder()
		ServeAttemptCompletion(rec, httptest.NewRequest("POST", AttemptCompletionPath, strings.NewReader(body)))
		if got := rec.Body.String(); got != want {
			t.Errorf("%s:\n got %s\nwant %s", body, got, want)
		}
	}
}

func TestAttemptCompletionChildEnv(t *testing.T) {
	t.Setenv("ALMA_NODE_TURN_ATTEMPT_COMPLETION", "")
	if env := AttemptCompletionChildEnv([]string{"A=1"}, "http://x"); len(env) != 2 || env[1] != AttemptCompletionEnv+"=http://x" {
		t.Fatalf("env %v", env)
	}
	t.Setenv("ALMA_NODE_TURN_ATTEMPT_COMPLETION", "1")
	if env := AttemptCompletionChildEnv([]string{"A=1", AttemptCompletionEnv + "=old"}, "http://x"); len(env) != 1 {
		t.Fatalf("kill switch env %v", env)
	}
}

// Request build R6: the runner's end of prepareTurnRequest's AttemptCompletion
// block — the decision, and the tool's push onto set initial active tools.
func TestApplyAttemptCompletionInGo(t *testing.T) {
	list := func(s ...string) *[]string { return &s }
	for _, c := range []struct {
		name   string
		body   string
		active *[]string
		gemini bool
		want   *[]string
		err    bool
	}{
		{"gemini pushes", `{"modelId":"gemini-2.5-pro","providerType":"google","imageOutput":false}`, list("Read", "Bash"), true, list("Read", "Bash", "AttemptCompletion"), false},
		{"gemini already active", `{"modelId":"gemini-2.5-pro","providerType":"custom","imageOutput":false}`, list("AttemptCompletion", "Read"), true, list("AttemptCompletion", "Read"), false},
		{"gemini all tools", `{"modelId":"GEMINI-3","providerType":null,"imageOutput":false}`, nil, true, nil, false},
		{"image output", `{"modelId":"gemini-2.5-flash-image","providerType":"google","imageOutput":true}`, list("Read"), false, list("Read"), false},
		{"claude", `{"modelId":"claude-sonnet","providerType":"anthropic","imageOutput":false}`, list("Read"), false, list("Read"), false},
		{"non-ASCII", `{"modelId":"GEMİNI","providerType":"google","imageOutput":false}`, list("Read"), false, list("Read"), true},
	} {
		p := nodebridge.TurnPrepareResponse{TurnID: "t", AttemptCompletionInGo: json.RawMessage(c.body), InitialActiveTools: c.active}
		err := applyAttemptCompletionInGo(&p)
		if (err != nil) != c.err {
			t.Fatalf("%s: err %v", c.name, err)
		}
		if p.IsGeminiTextModel != c.gemini || p.AttemptCompletionInGo != nil && !c.err {
			t.Fatalf("%s: gemini %v, left %s", c.name, p.IsGeminiTextModel, p.AttemptCompletionInGo)
		}
		if (p.InitialActiveTools == nil) != (c.want == nil) || c.want != nil && !slices.Equal(*p.InitialActiveTools, *c.want) {
			t.Fatalf("%s: active %v, want %v", c.name, p.InitialActiveTools, c.want)
		}
	}
}

func TestAttemptCompletionInRunnerChildEnv(t *testing.T) {
	for _, k := range []string{"ALMA_NODE_GEN_TOOL_CATALOG", "ALMA_NODE_TURN_ATTEMPT_COMPLETION", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Setenv(k, "")
	}
	stale := []string{"A=1", AttemptCompletionInRunnerEnv + "=1"}
	if got := AttemptCompletionInRunnerChildEnv(stale, true); !slices.Equal(got, []string{"A=1", AttemptCompletionInRunnerEnv + "=1"}) {
		t.Fatalf("on: %v", got)
	}
	if got := AttemptCompletionInRunnerChildEnv(stale, false); !slices.Equal(got, []string{"A=1"}) {
		t.Fatalf("node turns: %v", got)
	}
	for _, k := range []string{"ALMA_NODE_GEN_TOOL_CATALOG", "ALMA_NODE_TURN_ATTEMPT_COMPLETION", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Setenv(k, "1")
		if got := AttemptCompletionInRunnerChildEnv(stale, true); !slices.Equal(got, []string{"A=1"}) {
			t.Fatalf("%s=1: %v", k, got)
		}
		t.Setenv(k, "")
	}
}

func TestUsesAttemptCompletionExcludesGeminiWeb(t *testing.T) {
	pt := "gemini-web"
	uses, ok := UsesAttemptCompletion(&TurnAttemptCompletionRequest{ModelID: "gemini-web-carbon", ProviderType: &pt})
	if !ok || uses {
		t.Fatalf("gemini-web provider type must not use AttemptCompletion: uses=%v ok=%v", uses, ok)
	}
	gt := "google"
	uses, ok = UsesAttemptCompletion(&TurnAttemptCompletionRequest{ModelID: "gemini-web-carbon", ProviderType: &gt})
	if !ok || !uses {
		t.Fatalf("control: google provider with gemini model id still uses AttemptCompletion: %v %v", uses, ok)
	}
}
