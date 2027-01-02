package turns

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/openai"
	"github.com/yetone/alma/server-go/ai/openaicompat"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

const prefixNote = "## Active work\n- **Original request:** keep working\n- **First next action:** verify\n## Constraints\nNone\n## Decisions\nNone\n## Context\nNone"

func prefixFixture(t *testing.T, responses bool, l *llm) (*turn, *summaryPrefix) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(l.handler))
	t.Cleanup(srv.Close)
	tt, _, _, _ := nodeLessCompactTurn(t, func(p *nodebridge.TurnPrepareResponse) {
		p.Provider = &nodebridge.TurnProvider{ID: "p", Type: "custom", BaseURL: srv.URL, APIFormat: "openai-chat"}
		p.SystemPrompt, p.ModelID, p.EffectiveProviderType, p.PromptCacheInGo = "stable system", "gpt-6.3-astra", "custom", true
		if responses {
			p.Provider.APIFormat = "openai-responses"
			p.ProviderOptions = json.RawMessage(`{"openai":{"store":false,"promptCacheKey":"branch-root"}}`)
		}
		for _, name := range []string{"Grep", "Read", "Bash"} {
			p.Tools = append(p.Tools, nodebridge.TurnTool{Name: name, Type: "function", Description: "Do " + name, InputSchema: json.RawMessage(`{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"number"}}}`)})
		}
	})
	tt.r.Bridge = newFakeBridge()
	tt.r.Fetch = srv.Client().Do
	tt.r.Model = func(p *nodebridge.TurnPrepareResponse, fetch providerutils.FetchFunc) (provider.LanguageModel, error) {
		if responses {
			key := "mock"
			return ResponsesModel(openai.Settings{BaseURL: srv.URL, APIKey: &key, Fetch: fetch}, p.ModelID), nil
		}
		return openaicompat.New(openaicompat.Settings{Name: "relay", BaseURL: srv.URL, IncludeUsage: true, Fetch: rawStreamUsageFallback(CacheControlFallback(RefusedParams(p.ModelID, fetch)))}).ChatModel(p.ModelID), nil
	}
	m, _ := tt.r.Model(tt.p, tt.r.Fetch)
	msgs := []ai.ModelMessage{ai.UserMessage("old request")}
	for _, id := range []string{"one", "two"} {
		msgs = append(msgs, ai.ModelMessage{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolName: "Bash", ToolCallID: id, Input: map[string]any{"z": "<x>", "a": 1}}}},
			ai.ModelMessage{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolName: "Bash", ToolCallID: id, Output: &provider.ToolResultOutput{Type: "text", Value: "cache_control inside " + id}}}})
	}
	msgs = append(msgs, ai.UserMessage("RECENT-A"), ai.AssistantMessage("recent reply"), ai.UserMessage("RECENT-B"))
	return tt, &summaryPrefix{tt, m, ai.InstructionsMessages(buildSystemWithCacheControl(tt.p.SystemPrompt, "custom")...), applyCaching(msgs, "custom"), *tt.p.InitialActiveTools}
}

func prefixReply(responses bool, note string) func(http.ResponseWriter, http.Flusher) {
	data, _ := json.Marshal(note)
	if !responses {
		return sse(chunk(`{"role":"assistant","content":`+string(data)+`}`, ""), chunk("{}", "stop"))
	}
	return sse("data: "+`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`+"\n\n",
		"data: "+`{"type":"response.output_text.delta","content_index":0,"delta":`+string(data)+`,"item_id":"msg_1","output_index":0}`+"\n\n",
		"data: "+`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[]}}`+"\n\n",
		"data: "+`{"type":"response.completed","response":{"id":"resp_1","created_at":1,"model":"gpt-6.3-astra","object":"response","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`+"\n\n")
}

func TestAutoCompactWirePrefix(t *testing.T) {
	for _, client := range []string{"custom-chat", "openai-chat", "responses"} {
		t.Run(client, func(t *testing.T) {
			responses := client == "responses"
			l := &llm{script: []func(http.ResponseWriter, http.Flusher){prefixReply(responses, "ok"), prefixReply(responses, prefixNote), prefixReply(responses, prefixNote)}}
			tt, s := prefixFixture(t, responses, l)
			s.messages[0].Content = "old request " + strings.Repeat("words ", 800)
			if client == "openai-chat" {
				tt.p.Provider.Type = "openai"
				tt.p.ProviderOptions = json.RawMessage(`{"openai":{"promptCacheKey":"branch-root"}}`)
				key := "mock"
				s.model = openai.New(openai.Settings{BaseURL: tt.p.Provider.BaseURL, APIKey: &key, Fetch: tt.r.Fetch}).Chat(tt.p.ModelID)
			}
			normal := ai.StreamText(tt.ctx, ai.StreamTextOptions{Model: s.model, PromptOptions: ai.PromptOptions{Instructions: s.system, Messages: s.messages},
				Tools: tt.toolSet(), ActiveTools: s.active, ProviderOptions: runnerProviderOptions(tt.p), MaxRetries: intp(0)})
			if _, err := normal.Text(); err != nil {
				t.Fatal(err)
			}
			old, err := json.Marshal(s.messages[:5])
			if err != nil {
				t.Fatal(err)
			}
			folded, err := jsonx.Parse(old)
			if err != nil {
				t.Fatal(err)
			}
			transcript, err := formatModelMessagesForSummary(folded.([]any), 0)
			if err != nil {
				t.Fatal(err)
			}
			req, _ := compaction.SummarizationRequest(transcript, "")
			if got := s.try(tt.ctx, req, "", 5, 1); !strings.Contains(got, "keep working") {
				t.Fatalf("prefix summary rejected: %q (%d requests)", got, len(l.bodies))
			}
			// Control: the original transcript call on the same folded messages.
			if _, _, err := streamSummary(withSummaryOutputCap(tt.ctx, tt.p.CompactOutputLimit), s.model, req.Instructions, req.Prompt); err != nil {
				t.Fatal(err)
			}
			var a, b, legacy struct {
				Messages, Input []json.RawMessage
				Tools           json.RawMessage
				Key             string `json:"prompt_cache_key"`
				Choice          string `json:"tool_choice"`
			}
			if json.Unmarshal([]byte(l.bodies[0]), &a) != nil || json.Unmarshal([]byte(l.bodies[1]), &b) != nil {
				t.Fatal("invalid body")
			}
			if len(l.bodies) != 3 || json.Unmarshal([]byte(l.bodies[2]), &legacy) != nil {
				t.Fatal("missing transcript control")
			}
			if responses {
				a.Messages, b.Messages, legacy.Messages = a.Input, b.Input, legacy.Input
			}
			if len(legacy.Messages) != 2 || legacy.Tools != nil || legacy.Key != "" || !strings.Contains(l.bodies[2], "<conversation>") || strings.Contains(l.bodies[2], "RECENT-") {
				t.Fatal("expected the old system + flattened transcript")
			}
			var limits map[string]any
			if json.Unmarshal([]byte(l.bodies[1]), &limits) != nil || (limits["max_output_tokens"] != 8000.0 && limits["max_tokens"] != 8000.0 && limits["max_completion_tokens"] != 8000.0) {
				t.Fatal("missing summary output reserve")
			}
			if b.Choice != "none" || !bytes.Equal(a.Tools, b.Tools) || a.Key != b.Key || client != "custom-chat" && a.Key != "branch-root" || client == "custom-chat" && a.Key != "" || len(b.Messages) != 7 {
				t.Fatalf("wire mismatch: %s", l.bodies[1])
			}
			if !bytes.Contains(b.Tools, []byte("Grep")) || strings.Index(string(b.Tools), "Grep") > strings.Index(string(b.Tools), "Bash") || bytes.Contains(b.Tools, []byte("Read")) || !bytes.Contains(b.Tools, []byte("Bash")) {
				t.Fatalf("tools %s", b.Tools)
			}
			for i, raw := range b.Messages[:6] {
				var x, y any
				if json.Unmarshal(raw, &x) != nil || json.Unmarshal(a.Messages[i], &y) != nil || !reflect.DeepEqual(x, y) {
					t.Fatalf("fields differ at %d", i)
				}
				if !bytes.Equal(raw, a.Messages[i]) {
					t.Fatalf("raw message %d changed", i)
				}
			}
			if strings.Contains(l.bodies[1], "RECENT-") || !strings.Contains(string(b.Messages[6]), "## Active work") || !strings.Contains(string(b.Messages[0]), "stable system") {
				t.Fatal("wrong cut or instruction")
			}
			t.Logf("6 raw messages and tools match; whole-body common prefix: legacy %d bytes, prepared %d bytes",
				len(commonWirePrefix(l.bodies[0], l.bodies[2])), len(commonWirePrefix(l.bodies[0], l.bodies[1])))
		})
	}
}

func commonWirePrefix(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return a[:i]
}

func TestAutoCompactPrefixFallback(t *testing.T) {
	for _, kind := range []string{"rejected", "invalid", "tool", "cancel", "different", "route", "disabled", "native", "unsafe", "headings", "budget", "multimodal", "orphan"} {
		t.Run(kind, func(t *testing.T) {
			l := &llm{}
			tt, s := prefixFixture(t, false, l)
			first := prefixReply(false, "I'll get to work!")
			count := 5
			expectAttempt := true
			switch kind {
			case "rejected":
				first = func(w http.ResponseWriter, _ http.Flusher) {
					http.Error(w, "does not support parameters: ['tool_choice']", 400)
				}
			case "tool":
				first = sse(chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"forbidden","type":"function","function":{"name":"Bash","arguments":"{}"}}]}`, ""), chunk("{}", "tool_calls"))
			case "cancel":
				first = func(_ http.ResponseWriter, _ http.Flusher) { tt.cancel() }
			case "invalid":
			case "headings":
				first = prefixReply(false, "## Active work\n## Constraints\n## Decisions\n## Context")
			case "different":
				tt.summaryModel = &TurnStartSummaryModel{ProviderID: "p", ModelID: "other", Provider: tt.p.Provider}
				expectAttempt = false
			case "native":
				tt.p.UsesNativeContextManagement = true
				expectAttempt = false
			case "unsafe":
				tt.p.ProviderOptions = json.RawMessage(`{"relay":{"tool_choice":"required"}}`)
				expectAttempt = false
			case "disabled":
				tt.p.CompactSummaryInGo = false
				expectAttempt = false
			case "route":
				tt.summaryModel = &TurnStartSummaryModel{ProviderID: "p", ModelID: tt.p.ModelID, Provider: &nodebridge.TurnProvider{Type: "custom", BaseURL: "other"}}
				expectAttempt = false
			case "budget":
				*tt.p.ContextWindow = 8300
				expectAttempt = false
			case "multimodal":
				s.messages[0].Parts = []ai.ModelPart{{Type: "image", Data: "abc"}}
				expectAttempt = false
			case "orphan":
				count = 4
				expectAttempt = false
			}
			if expectAttempt {
				l.script = append(l.script, first)
			}
			l.script = append(l.script, prefixReply(false, "legacy summary"))
			c := midTurnCompaction{prefix: s, summarize: func(ctx context.Context, r compaction.Request) (string, error) {
				return generateSummaryText(ctx, s.model, r)
			}}
			answer := c.answerSummary(tt.ctx, &nodebridge.TurnCompactResponse{PrefixCount: count, FormattedMessages: "old transcript"})
			l.mu.Lock()
			defer l.mu.Unlock()
			if len(tt.r.Bridge.(*fakeBridge).tools) != 0 || len(tt.r.Bridge.(*fakeBridge).validates) != 0 {
				t.Fatal("tool callback ran")
			}
			if kind == "cancel" {
				if len(l.bodies) != 1 || !answer.Cancelled || answer.Error == "" {
					t.Fatalf("cancel retried: %+v", answer)
				}
				return
			}
			want := 1
			if expectAttempt {
				want++
			}
			if len(l.bodies) != want || answer.Text == nil || *answer.Text != "legacy summary" || !strings.Contains(l.bodies[want-1], "old transcript") || strings.Contains(l.bodies[want-1], `"tools":`) {
				t.Fatalf("expected transcript fallback; %d calls, %+v", len(l.bodies), answer)
			}
		})
	}
}

func TestAutoCompactPresendPrefix(t *testing.T) {
	l := &llm{script: []func(http.ResponseWriter, http.Flusher){prefixReply(true, prefixNote)}}
	tt, _ := prefixFixture(t, true, l)
	db, ui, _ := rowsHistory(t, 4, "")
	if _, err := db.Exec(`CREATE TABLE turn_contexts (message_id TEXT, thread_id TEXT, memory TEXT, dynamic TEXT);
		INSERT INTO turn_contexts VALUES ('u0','th','saved memory','saved dynamic')`); err != nil {
		t.Fatal(err)
	}
	tt.r.DB = func() *sql.DB { return db }
	tt.p.TurnContexts = &nodebridge.TurnContextsWire{UserIDs: []string{"u0", "u1", "u2", "u3", "u4"}, Memory: "never persist"}
	tt.summaryModel = &TurnStartSummaryModel{ProviderID: tt.p.ProviderID, ModelID: tt.p.ModelID, Provider: tt.p.Provider}
	hist := jsonx.NewObject()
	hist.Set("messages", ui)
	pl, err := planUICompaction(&UICompactInput{Messages: ui, Target: 50000, KeepTurns: 2, SystemPrompt: tt.p.SystemPrompt})
	if err != nil {
		t.Fatal(err)
	}
	s := tt.presendPrefix(tt.ctx, pl, hist)
	if s == nil || len(s.messages) != 6 {
		t.Fatal("prefix unavailable or wrong keep boundary")
	}
	if got := s.try(tt.ctx, *pl.request, "", len(s.messages), 1); !strings.Contains(got, "keep working") {
		t.Fatal("prefix failed")
	}
	raw := l.bodies[0]
	for _, v := range []string{"saved memory", "saved dynamic", "stable system", "branch-root", "Ask 2.", "Answer 2."} {
		if !strings.Contains(raw, v) {
			t.Fatalf("lost %q", v)
		}
	}
	for _, v := range []string{"never persist", "Ask 3.", "Answer 3.", "Ask 4."} {
		if strings.Contains(raw, v) {
			t.Fatalf("leaked retained content %q", v)
		}
	}
	var n int
	if db.QueryRow("SELECT COUNT(*) FROM turn_contexts").Scan(&n) != nil || n != 1 {
		t.Fatal("prefix wrote a turn context")
	}
}

func TestAutoCompactStepPrefix(t *testing.T) {
	l := &llm{script: []func(http.ResponseWriter, http.Flusher){prefixReply(false, prefixNote)}}
	tt, s := prefixFixture(t, false, l)
	tt.r.Bridge = &downNodeBridge{noNodeBridge: noNodeBridge{t}}
	tt.p.AutoCompactSettings = json.RawMessage(`{"enabled":true,"threshold":50,"keepRecentMessages":2}`)
	s.messages[0].Content = strings.Repeat("old request ", 1500)
	c := tt.newCompaction(nil, nil)
	c.startCall()
	c.prefix = s
	out, _ := c.step(tt.ctx, overWindowStep(2), s.messages, []string{"Grep", "Bash", "Read"}, func() {})
	if len(out) == 0 || len(l.bodies) == 0 {
		t.Fatal("step not compacted")
	}
	var body struct {
		Tools    []struct{ Function struct{ Name string } }
		Messages []json.RawMessage
	}
	if err := json.Unmarshal([]byte(l.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 2 || body.Tools[0].Function.Name != "Grep" || body.Tools[1].Function.Name != "Bash" || len(body.Messages) != 7 {
		t.Fatalf("wrong step prefix: %d tools, %d messages", len(body.Tools), len(body.Messages))
	}
	if strings.Contains(l.bodies[0], "RECENT-") || !strings.Contains(string(c.liveCompaction()), "keep working") {
		t.Fatal("lost checkpoint or included retained rows")
	}
}

// Exercise runner.PrepareStep (including its marker refresh) instead of
// supplying the previous request to the compactor manually.
type prefixBridge struct{ *fakeBridge }

func (b prefixBridge) TurnCompact(_ context.Context, req nodebridge.TurnCompactRequest) (*nodebridge.TurnCompactResponse, error) {
	return &nodebridge.TurnCompactResponse{Kind: "need-messages", State: req.State}, nil
}

func TestRunToolLoopAutoCompactPrefix(t *testing.T) {
	b := newFakeBridge()
	b.setup = func(r *Runner) {
		r.Bridge = prefixBridge{b}
		r.UsageTracking = func(m provider.LanguageModel, _, _ string, _ *string) provider.LanguageModel { return m }
	}
	call := func(id string, usage string) func(http.ResponseWriter, http.Flusher) {
		return sse(chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"`+id+`","type":"function","function":{"name":"echo","arguments":"{}"}}]}`, ""), chunk("{}", "tool_calls"), usage)
	}
	big := strings.Replace(usageChunk, `"prompt_tokens":5`, `"prompt_tokens":85000`, 1)
	l := &llm{script: []func(http.ResponseWriter, http.Flusher){call("a", usageChunk), call("b", big), prefixReply(false, prefixNote), prefixReply(false, "done")}}
	_, fin := startTurn(t, l, b, &fakeThreads{}, func(p map[string]any) {
		p["provider"] = map[string]any{"id": "p1", "type": "custom", "apiFormat": "openai-chat"}
		p["promptCacheInGo"], p["effectiveProviderType"] = true, "custom"
		p["contextWindow"], p["compactOutputLimit"], p["hasSummaryModel"], p["compactSummaryInGo"] = 100000, 8000, true, true
		p["compactionArchive"] = map[string]any{"enabled": false}
		p["autoCompactSettings"] = map[string]any{"enabled": true, "threshold": 50, "keepRecentMessages": 2}
		p["compactOverhead"] = map[string]any{"systemPromptTokens": 10, "tools": [][]any{{"echo", 100, 0}}}
		p["tools"] = []nodebridge.TurnTool{{Name: "echo", Type: "function", InputSchema: json.RawMessage(`{"type":"object"}`)}}
		p["modelMessages"] = []ai.ModelMessage{ai.UserMessage(strings.Repeat("old history ", 1000)), ai.AssistantMessage("old reply"), ai.UserMessage("retained one"), ai.AssistantMessage("recent"), ai.UserMessage("retained two")}
	})
	if fin.Outcome == nil || len(l.bodies) != 4 {
		t.Fatalf("outcome %v, err %v, %d calls", fin.Outcome != nil, fin.Error, len(l.bodies))
	}
	var before, summary struct {
		Messages []json.RawMessage
		Tools    json.RawMessage
		Choice   string `json:"tool_choice"`
	}
	if json.Unmarshal([]byte(l.bodies[1]), &before) != nil || json.Unmarshal([]byte(l.bodies[2]), &summary) != nil {
		t.Fatal("invalid body")
	}
	if len(summary.Messages) != 4 || summary.Choice != "none" || !reflect.DeepEqual(summary.Messages[:3], before.Messages[:3]) || !bytes.Equal(before.Tools, summary.Tools) {
		t.Fatalf("not a prefix: %d messages, choice %q", len(summary.Messages), summary.Choice)
	}
	if len(b.tools) != 2 || strings.Contains(l.bodies[2], "retained") || !strings.Contains(l.bodies[3], "keep working") || strings.Contains(l.bodies[3], strings.Repeat("old history ", 500)) {
		t.Fatal("unexpected tool or continuation")
	}
}
