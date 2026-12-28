package toolgen

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// G354: an opencode-go tool model is built in Go, in the format the model
// is served in, with Node's thinking-off and minimal-reasoning rules.
func TestG354OpenCodeGoToolModel(t *testing.T) {
	var mu sync.Mutex
	var path, body, ua, session, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		path, body, ua, session = r.URL.Path, string(b), r.Header.Get("User-Agent"), r.Header.Get("X-Opencode-Session")
		auth = r.Header.Get("Authorization") + r.Header.Get("X-Api-Key") + r.Header.Get("X-Goog-Api-Key")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/responses"):
			_, _ = io.WriteString(w, `{"id":"r","created_at":1,"model":"m","output":[{"type":"message","id":"msg","role":"assistant","content":[{"type":"output_text","text":"oa","annotations":[]}]}],"usage":{"input_tokens":4,"output_tokens":1}}`)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"c","content":[{"type":"text","text":"an"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`)
		case strings.Contains(r.URL.Path, ":generateContent"):
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"go"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`)
		default:
			_, _ = io.WriteString(w, chatOK)
		}
	}))
	t.Cleanup(srv.Close)
	s, db := newService(t)
	add(t, db, "oc", "opencode-go", "sk-oc", srv.URL+"/zen/go/v1/", nil,
		`available_models = '[{"id":"kimi-k3","capabilities":{"reasoning":true,"reasoningLevels":["minimal","low","high"]}},{"id":"deepseek-v4"}]'`)
	ctx := context.Background()
	call := func(model string, u Usage, wantText, wantPath string) string {
		t.Helper()
		text, ok, err := s.Text(ctx, "oc", model, "S", "q", u)
		mu.Lock()
		defer mu.Unlock()
		if err != nil || !ok || text != wantText || path != wantPath {
			t.Fatalf("%s: %q %v %v at %s", model, text, ok, err, path)
		}
		if ua != "Alma-Desktop/1.0" || !strings.HasPrefix(session, "alma-") || len(session) != len("alma-")+36 || !strings.Contains(auth, "sk-oc") {
			t.Fatalf("%s: ua %q session %q", model, ua, session)
		}
		return body
	}

	// DeepSeek over chat: a tool call runs without thinking, other purposes as asked.
	if b := call("deepseek-v4", Usage{}, "  rewritten  ", "/zen/go/v1/chat/completions"); !strings.Contains(b, `"thinking":{"type":"disabled"}`) {
		t.Error("tool", b)
	}
	if b := call("deepseek-v4", Usage{Purpose: "title"}, "  rewritten  ", "/zen/go/v1/chat/completions"); strings.Contains(b, "thinking") {
		t.Error("title", b)
	}
	// A reasoning model listed with levels asks for its lowest at or above low.
	if b := call("kimi-k3", Usage{MinReasoning: true}, "  rewritten  ", "/zen/go/v1/chat/completions"); !strings.Contains(b, `"reasoning_effort":"low"`) {
		t.Error("kimi", b)
	}
	if b := call("kimi-k3", Usage{}, "  rewritten  ", "/zen/go/v1/chat/completions"); strings.Contains(b, "reasoning") {
		t.Error("kimi plain", b)
	}
	if b := call("gpt-5.5", Usage{MinReasoning: true}, "oa", "/zen/go/v1/responses"); !strings.Contains(b, `"reasoning":{"effort":"low"}`) {
		t.Error("gpt", b)
	}
	if b := call("claude-sonnet-5", Usage{MinReasoning: true}, "an", "/zen/go/v1/messages"); strings.Contains(b, "thinking") {
		t.Error("claude", b)
	}
	if r := auxRows(t, db); len(r) != 6 || !strings.HasPrefix(r[0], "tool|oc:deepseek-v4|oc|") || !strings.HasPrefix(r[1], "title|") {
		t.Fatal(r)
	}
}

func TestG354OpenCodeGoAuxReasoning(t *testing.T) {
	reasoning := &modelEntry{reasoning: true}
	for _, c := range []struct {
		model string
		entry *modelEntry
		want  string
	}{
		{"gemini-3-pro", reasoning, `{"google":{"thinkingConfig":{"thinkingLevel":"low","includeThoughts":false}}}`},
		{"gemini-2.5-pro", reasoning, `{"google":{"thinkingConfig":{"thinkingBudget":128,"includeThoughts":false}}}`},
		{"gemini-2.5-flash", reasoning, `{"google":{"thinkingConfig":{"thinkingBudget":0,"includeThoughts":false}}}`},
		{"gemini-2.0-flash", reasoning, `null`},
		{"claude-opus-5", reasoning, `null`},
		{"deepseek-v4", reasoning, `{"opencode-go":{"thinking":{"type":"disabled"}}}`},
		{"glm-5", reasoning, `{"opencode-go":{"reasoningEffort":"low"}}`},
		{"hy4-flash", &modelEntry{reasoning: true, levels: []string{"none", "high"}}, `{"opencode-go":{"reasoningEffort":"none"}}`},
		{"glm-5", nil, `null`},
		{"gpt-5.5", nil, `{"openai":{"reasoningEffort":"low","reasoningSummary":null`},
	} {
		got := optsJSON(t, openCodeGoAuxReasoning(c.model, `[]`, c.entry, ""))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %s, want %s", c.model, got, c.want)
		}
	}
}
