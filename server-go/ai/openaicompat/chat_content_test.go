package openaicompat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yetone/alma/server-go/ai/provider"
)

func TestChatContentParts(t *testing.T) {
	const blocks = `[{"type":"reasoning","summary":[{"type":"summary_text","text":"a"},{"type":"summary_text","text":"b"}]},{"type":"image","text":"skip"},{"type":"reasoning","text":"c"},{"type":"text","text":"answer"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", blocks)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"!\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s},"finish_reason":"stop"}]}`, blocks)
	}))
	defer srv.Close()
	m := New(Settings{Name: "qwen", BaseURL: srv.URL, APIKey: "test"}).ChatModel("qwen")
	opts := provider.CallOptions{Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}}}
	t.Run("generate", func(t *testing.T) {
		res, err := m.DoGenerate(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range res.Content {
			got = append(got, p.Type+":"+p.Text)
		}
		if !slices.Equal(got, []string{"reasoning:ab", "reasoning:c", "text:answer"}) {
			t.Fatal(got)
		}
	})
	t.Run("stream", func(t *testing.T) {
		res, err := m.DoStream(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for p := range res.Stream {
			switch p.Type {
			case provider.StreamError:
				t.Fatal(p.Error)
			case provider.StreamTextStart, provider.StreamTextEnd, provider.StreamReasoningStart, provider.StreamReasoningEnd:
				got = append(got, p.Type)
			case provider.StreamReasoningDelta, provider.StreamTextDelta:
				got = append(got, p.Type+":"+p.Delta)
			}
		}
		want := []string{"reasoning-start", "reasoning-delta:ab", "reasoning-delta:c", "reasoning-end", "text-start", "text-delta:answer", "text-delta:!", "text-end"}
		if !slices.Equal(got, want) {
			t.Fatal(got)
		}
	})
}
