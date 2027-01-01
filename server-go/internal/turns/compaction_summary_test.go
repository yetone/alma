package turns

import (
	"context"
	"database/sql"
	"errors"
	"iter"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// summaryModel answers each stream with the next scripted reply and keeps
// the calls' options.
type summaryModel struct {
	replies []summaryReply
	calls   []provider.CallOptions
}

type summaryReply struct {
	text, finish string
	err          error
}

func (m *summaryModel) Provider() string                                          { return "fake.chat" }
func (m *summaryModel) ModelID() string                                           { return "m1" }
func (m *summaryModel) SupportedURLs(context.Context) map[string][]*regexp.Regexp { return nil }
func (m *summaryModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	panic("not used")
}
func (m *summaryModel) DoStream(_ context.Context, o provider.CallOptions) (*provider.StreamResult, error) {
	r := m.replies[min(len(m.calls), len(m.replies)-1)]
	m.calls = append(m.calls, o)
	if r.err != nil {
		return nil, r.err
	}
	seq := iter.Seq[provider.StreamPart](func(yield func(provider.StreamPart) bool) {
		for _, p := range []provider.StreamPart{{Type: "stream-start"}, {Type: "text-start", ID: "1"}, {Type: "text-delta", ID: "1", Delta: r.text},
			{Type: "text-end", ID: "1"}, {Type: "finish", FinishReason: &provider.FinishReason{Unified: r.finish}}} {
			if !yield(p) {
				return
			}
		}
	})
	return &provider.StreamResult{Stream: seq}, nil
}

func promptText(o provider.CallOptions) (system, user string) {
	for _, m := range o.Prompt {
		if m.Role == provider.RoleSystem {
			system += m.System
			continue
		}
		for _, p := range m.Content {
			user += p.Text
		}
	}
	return
}

func TestGenerateSummaryText(t *testing.T) {
	req, ok := compaction.SummarizationRequest("U: hi", "")
	if !ok {
		t.Fatal("request")
	}
	ctx := context.Background()

	m := &summaryModel{replies: []summaryReply{{text: "<analysis>think</analysis>\n## Summary\nbody", finish: "stop"}}}
	got, err := generateSummaryText(ctx, m, req)
	if err != nil || got != "## Summary\nbody" || len(m.calls) != 1 {
		t.Fatalf("got %q %v after %d calls", got, err, len(m.calls))
	}
	if h := m.calls[0].Headers; h["x-alma-timeout-ms"] != "300000" || h["x-alma-retry-attempts"] != "0" {
		t.Fatalf("headers %v", h)
	}
	if system, user := promptText(m.calls[0]); user != req.Prompt || system != req.Instructions {
		t.Fatalf("prompt %q / %q", system, user)
	}

	// Cut off by the output limit: one retry on RetryRequest.
	retry := compaction.RetryRequest(req)
	m = &summaryModel{replies: []summaryReply{{text: "## Summary\npartial", finish: "length"}, {text: "## Summary\nshort", finish: "stop"}}}
	if got, err = generateSummaryText(ctx, m, req); err != nil || got != "## Summary\nshort" || len(m.calls) != 2 {
		t.Fatalf("retry: %q %v", got, err)
	}
	if system, user := promptText(m.calls[1]); user != retry.Prompt || system != retry.Instructions {
		t.Fatalf("retry prompt %q / %q", system, user)
	}
	// Both cut off: the retry's partial summary.
	m = &summaryModel{replies: []summaryReply{{text: "## a", finish: "length"}, {text: "## b", finish: "length"}}}
	if got, _ = generateSummaryText(ctx, m, req); got != "## b" {
		t.Fatalf("both cut: %q", got)
	}
	// Cut inside the analysis, then an empty retry: the retry's trimmed text.
	m = &summaryModel{replies: []summaryReply{{text: "<analysis>long", finish: "length"}, {text: "  \n", finish: "stop"}}}
	if got, _ = generateSummaryText(ctx, m, req); got != "" {
		t.Fatalf("empty: %q", got)
	}
	// A summary cut off, then a retry with nothing: the first summary.
	m = &summaryModel{replies: []summaryReply{{text: "## first", finish: "length"}, {text: "<analysis>x", finish: "length"}}}
	if got, _ = generateSummaryText(ctx, m, req); got != "## first" {
		t.Fatalf("first kept: %q", got)
	}
	// A failed call is the summary's error (result.text rejects, as the SDK's
	// NoOutputGeneratedError does in Node).
	m = &summaryModel{replies: []summaryReply{{err: errors.New("HTTP 500")}}}
	if _, err = generateSummaryText(ctx, m, req); err == nil || len(m.calls) != 1 {
		t.Fatalf("error %v", err)
	}
	// streamSummary sets MaxRetries: 0 so a retryable 5xx/timeout error does
	// NOT retry 2 more times inside ai.StreamText (3 x 5m = 15m hang).
	retryable := &provider.APICallError{StatusCode: 500, IsRetryable: true, Message: "HTTP 500"}
	m = &summaryModel{replies: []summaryReply{{err: retryable}, {text: "should not reach", finish: "stop"}}}
	if _, _, err = streamSummary(ctx, m, req.Instructions, req.Prompt); err == nil || len(m.calls) != 1 {
		t.Fatalf("expected MaxRetries=0 (1 call on retryable error), got %d calls, err=%v", len(m.calls), err)
	}
}

func TestCompactPlanFromAppliesSummaryOutputCap(t *testing.T) {
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT, api_key TEXT, base_url TEXT, custom_headers TEXT, use_max_completion_tokens INTEGER, is_response_api INTEGER, api_format TEXT, available_models TEXT)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO providers (id, name, api_key, base_url) VALUES ('p1', 'test', 'k', 'https://example.invalid/v1')`)
	if err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		name  string
		limit *float64
		want  int
	}{
		{"capped at 16384", f(65536), summaryOutputCap},
		{"lower model max kept", f(4096), 4096},
		{"unknown sends none", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capModel := &summaryCapModel{}
			r := &Runner{
				DB:    func() *sql.DB { return db },
				Fetch: func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") },
				UsageTracking: func(_ provider.LanguageModel, _, _ string, _ *string) provider.LanguageModel {
					return capModel
				},
			}
			in := &TurnStartInput{
				TargetTokenLimit:   20_000,
				KeepRecentMessages: 1,
				Summary: TurnStartSummaryModel{
					ProviderID:      "p1",
					ModelID:         "m1",
					Provider:        &nodebridge.TurnProvider{ID: "p1", Type: "custom", BaseURL: "https://example.invalid/v1", Enabled: true},
					MaxOutputTokens: tc.limit,
				},
			}
			_, sum, ok := r.planCompactFrom("th", in, nil, "[ManualCompact]")
			if !ok {
				t.Fatal("planCompactFrom refused")
			}
			req, ok := compaction.SummarizationRequest("U: hi", "")
			if !ok {
				t.Fatal("request")
			}
			if _, err := sum(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			if len(capModel.seen) != 1 {
				t.Fatalf("calls = %d", len(capModel.seen))
			}
			got := 0
			if capModel.seen[0] != nil {
				got = *capModel.seen[0]
			}
			if got != tc.want {
				t.Fatalf("maxOutputTokens = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestGenerateSummaryTextGapPass: a checkpoint-shaped summary gets the gap
// pass — kept identifiers under Hard facts, kept user lines under
// Constraints — and an unusable or failed gap call keeps it as written.
func TestGenerateSummaryTextGapPass(t *testing.T) {
	transcript := "USER:\n端口 `23017` 给 e2e 专用，分支 `x-v2`\n发版之前先在 mac2 上跑一遍 e2e\n好的继续"
	req, ok := compaction.SummarizationRequest(transcript, "")
	if !ok || req.Transcript != transcript {
		t.Fatal("request")
	}
	ctx := context.Background()
	note := "## Active work\n- **Original request:** Ship it.\n\n## Constraints\nNone\n\n## Decisions\nNone\n\n## Context\nNone"
	items := compaction.GapCandidates(transcript, note, "")
	var answer []string
	for n, it := range items {
		switch {
		case it.Value == "23017":
			answer = append(answer, strconv.Itoa(n+1)+": keep — e2e-only port `23017`, in use")
		case strings.Contains(it.Value, "mac2"):
			answer = append(answer, strconv.Itoa(n+1)+": keep —")
		default:
			answer = append(answer, strconv.Itoa(n+1)+": drop — an example, not work")
		}
	}
	m := &summaryModel{replies: []summaryReply{{text: note, finish: "stop"}, {text: strings.Join(answer, "\n"), finish: "stop"}}}
	got, err := generateSummaryText(ctx, m, req)
	if err != nil || len(m.calls) != 2 {
		t.Fatalf("%v after %d calls", err, len(m.calls))
	}
	if system, user := promptText(m.calls[1]); system != compaction.GapSystem || user != compaction.GapRequest(note, items) {
		t.Fatalf("gap prompt %q", user)
	}
	if !strings.Contains(got, "- **Hard facts (verbatim):**\n  - e2e-only port `23017`, in use") || strings.Contains(got, "x-v2") ||
		!strings.Contains(got, "## Constraints\n- \"发版之前先在 mac2 上跑一遍 e2e\"") || strings.Contains(got, "好的继续") {
		t.Fatalf("gap pass:\n%s", got)
	}

	m = &summaryModel{replies: []summaryReply{{text: note, finish: "stop"}, {text: "K1 D", finish: "stop"}}}
	if got, _ = generateSummaryText(ctx, m, req); got != note {
		t.Fatalf("unusable answer: %q", got)
	}
	m = &summaryModel{replies: []summaryReply{{text: note, finish: "stop"}, {err: errors.New("HTTP 500")}}}
	if got, err = generateSummaryText(ctx, m, req); err != nil || got != note {
		t.Fatalf("failed gap call: %q %v", got, err)
	}
	// No transcript (a caller-built request): no gap call.
	m = &summaryModel{replies: []summaryReply{{text: note, finish: "stop"}}}
	if got, _ = generateSummaryText(ctx, m, compaction.Request{Instructions: "I", Prompt: "P"}); got != note || len(m.calls) != 1 {
		t.Fatalf("no transcript: %d calls", len(m.calls))
	}
}

func TestMidTurnCompactionGoSummary(t *testing.T) {
	f := &fakeCompactBridge{}
	c := newMidTurnCompaction(f, compactPrepared(nil))
	c.startCall()
	var asked []compaction.Request
	reply := func(text string, err error) {
		c.summarize = func(_ context.Context, r compaction.Request) (string, error) {
			asked = append(asked, r)
			return text, err
		}
	}
	reply("go summary", nil)
	prev := "earlier"
	compacted := func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "compacted", Messages: []byte(`[{"role":"user","content":"s"}]`), State: r.State}
	}
	f.answers = append(f.answers, func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "summarize", SummaryID: "s1", FormattedMessages: "U: hi", PreviousSummary: &prev, State: r.State}
	}, compacted)
	msgs := []ai.ModelMessage{{Role: "user", Parts: []ai.ModelPart{{Type: "text", Text: "hi"}}}}
	out, _ := c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 1, Steps: []*ai.StepResult{{}}}, msgs, nil, func() {})
	if len(out) != 1 || len(f.reqs) != 2 {
		t.Fatalf("out %v, %d calls", out, len(f.reqs))
	}
	if !f.reqs[0].GoSummary || f.reqs[0].Summary != nil {
		t.Fatalf("first call %+v", f.reqs[0])
	}
	want, _ := compaction.SummarizationRequest("U: hi", prev)
	if s := f.reqs[1].Summary; s == nil || s.ID != "s1" || s.Text == nil || *s.Text != "go summary" || len(asked) != 1 || asked[0] != want {
		t.Fatalf("answer %+v, asked %v", f.reqs[1].Summary, asked)
	}

	// The call's failure goes back as an error; Node then falls back.
	reply("", errors.New("HTTP 500"))
	f.reqs = nil
	f.answers = append(f.answers, func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "summarize", SummaryID: "s2", FormattedMessages: "U: hi", State: r.State}
	}, compacted)
	c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 3, Steps: []*ai.StepResult{{}}}, msgs, nil, func() {})
	if s := f.reqs[1].Summary; s == nil || s.Error != "HTTP 500" || s.Text != nil {
		t.Fatalf("error answer %+v", s)
	}

	// A previous summary Go cannot clip as JS does: Node makes the call.
	f.reqs = nil
	asked = nil
	bad := strings.Repeat("a", compaction.MaxSummaryInputTextLength-1) + "\U0001F600" + "tail"
	f.answers = append(f.answers, func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "summarize", SummaryID: "s3", FormattedMessages: "U: hi", PreviousSummary: &bad, State: r.State}
	}, compacted)
	c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 5, Steps: []*ai.StepResult{{}}}, msgs, nil, func() {})
	if s := f.reqs[1].Summary; s == nil || !s.Node || len(asked) != 0 {
		t.Fatalf("node answer %+v", s)
	}

	// No summarizer: Go does not offer the call.
	c.summarize = nil
	f.reqs = nil
	f.answers = append(f.answers, func(r nodebridge.TurnCompactRequest) *nodebridge.TurnCompactResponse {
		return &nodebridge.TurnCompactResponse{Kind: "none", State: r.State}
	})
	c.step(context.Background(), ai.PrepareStepOptions{StepNumber: 7, Steps: []*ai.StepResult{{}}}, msgs, nil, func() {})
	if len(f.reqs) != 1 || f.reqs[0].GoSummary {
		t.Fatalf("plain call %+v", f.reqs)
	}
}

func TestCompactionSummarizerGate(t *testing.T) {
	r := New(nil, nil, nil)
	r.Fetch = func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }
	r.UsageTracking = func(m provider.LanguageModel, _, _ string, _ *string) provider.LanguageModel { return m }
	mk := func(mut func(*nodebridge.TurnPrepareResponse)) *turn {
		p := &nodebridge.TurnPrepareResponse{CompactSummaryInGo: true, ProviderID: "p1", ModelID: "m1", ThreadID: "th"}
		if mut != nil {
			mut(p)
		}
		return &turn{r: r, p: p}
	}
	if mk(nil).compactionSummarizer(nil) == nil {
		t.Fatal("eligible turn")
	}
	for name, mut := range map[string]func(*nodebridge.TurnPrepareResponse){
		"not the turn model": func(p *nodebridge.TurnPrepareResponse) { p.CompactSummaryInGo = false },
		"plugin":             func(p *nodebridge.TurnPrepareResponse) { p.Plugin = &nodebridge.TurnPlugin{} },
	} {
		if mk(mut).compactionSummarizer(nil) != nil {
			t.Fatalf("%s: Node makes the call", name)
		}
	}
	t.Setenv("ALMA_NODE_COMPACT_SUMMARY", "1")
	if mk(nil).compactionSummarizer(nil) != nil {
		t.Fatal("kill switch")
	}
}

func TestSummaryReasoningLimits(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`CREATE TABLE providers (id TEXT, name TEXT, api_format TEXT, is_response_api INTEGER, available_models TEXT);
        INSERT INTO providers VALUES ('p', 'gateway.chat', 'openai-chat', 0,
            '[{"id":"auto/gemini-4-neon","capabilities":{"reasoning":true,"reasoningLevels":["low","xhigh"]}},
              {"id":"strict","capabilities":{"reasoning":true}},
              {"id":"disabled","capabilities":{"reasoning":true,"reasoningLevels":["low"]},"capabilityOverrides":{"reasoning":false}},
              {"id":"responses","apiFormat":"openai-responses","capabilities":{"reasoning":true,"reasoningLevels":["low"]}}]')`)
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{DB: func() *sql.DB { return db }}
	p := &nodebridge.TurnProvider{ID: "p", Type: "custom"}
	req, ok := compaction.SummarizationRequest("USER:\nUse port `23017` for the test.", "")
	if !ok {
		t.Fatal("request")
	}
	note := "## Active work\n- **Original request:** Ship it.\n\n## Constraints\nNone\n\n## Decisions\nNone\n\n## Context\nNone"
	for _, tc := range []struct{ id, key string }{
		{"auto/gemini-4-neon", "gateway"}, {"responses", "openai"}, {"strict", ""}, {"disabled", ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m := &summaryModel{replies: []summaryReply{
				{text: "## Summary\npartial", finish: "length"},
				{text: note, finish: "stop"},
				{text: "1: keep — port `23017`", finish: "stop"},
			}}
			cap := float64(65536)
			ctx := r.withSummaryLimits(context.Background(), p, tc.id, &cap)
			if _, err := generateSummaryText(ctx, m, req); err != nil || len(m.calls) != 3 {
				t.Fatalf("summary: %v, calls=%d", err, len(m.calls))
			}
			for _, call := range m.calls {
				if call.MaxOutputTokens == nil || *call.MaxOutputTokens != summaryOutputCap {
					t.Fatal("output cap missing")
				}
				if tc.key == "" {
					if len(call.ProviderOptions) != 0 {
						t.Fatal("unexpected reasoning options")
					}
				} else if value, _ := call.ProviderOptions[tc.key].Get("reasoningEffort"); value != "low" {
					t.Fatalf("missing effort under %s", tc.key)
				}
			}
		})
	}
}
