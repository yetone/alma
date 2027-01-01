package turns

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
)

// go-bridge(compaction) C3: a Go turn makes its mid-turn compaction's
// summary call itself. Node still decides, formats the transcript and
// applies the result (prepareStepCompaction); when compactModelMessages
// reaches the call, /turn/compact answers "summarize" with
// buildSummarizationRequest's arguments, Go streams the request on the
// turn's own provider stack, and a second /turn/compact hands Node the
// summary. ALMA_NODE_COMPACT_SUMMARY=1 (or ALMA_NODE_COMPACT=1) leaves the
// call to Node.

// compactSummarizer is generateSummaryText on the turn's summary model.
type compactSummarizer func(ctx context.Context, req compaction.Request) (string, error)

// summaryRequestTimeoutMs is SUMMARY_REQUEST_TIMEOUT_MS, sent as
// streamSummary's x-alma-timeout-ms (with x-alma-retry-attempts: 0).
const summaryRequestTimeoutMs = "300000"

// compactionSummarizer is nil unless prepare found the summary model to be
// the turn's own DB-provider model (summaryIsTurnModel), which dbModel builds
// as getAIModel does; withUsageTracking's row comes from r.UsageTracking.
func (t *turn) compactionSummarizer(sink SSEDebugSink) compactSummarizer {
	p := t.p
	if !p.CompactSummaryInGo && t.nodeLess() {
		return t.nodeLessSummarizer()
	}
	if !p.CompactSummaryInGo || p.ACP != nil || p.Plugin != nil || t.r.Model == nil || t.r.UsageTracking == nil || t.r.Fetch == nil ||
		os.Getenv("ALMA_NODE_COMPACT_SUMMARY") == "1" || os.Getenv("ALMA_NODE_COMPACT") == "1" {
		return nil
	}
	r := t.r
	return func(ctx context.Context, req compaction.Request) (string, error) {
		m, err := r.Model(p, withSSE(r.Fetch, func() {}, sink))
		if err != nil {
			return "", err
		}
		if m == nil {
			return "", errors.New("compaction summary model is nil")
		}
		threadID := p.ThreadID
		ctx = r.withSummaryLimits(ctx, p.Provider, p.ModelID, p.MaxOutputTokens)
		return generateSummaryText(ctx, r.UsageTracking(m, "tool", p.ProviderID+":"+p.ModelID, &threadID), req)
	}
}

// nodeLessSummarizer is the summary call of a Node-less turn whose summary
// model (settings.chat.autoCompact.summaryModel) is not the turn's: no Node
// could make it, so it is made on the model the pre-send compaction builds
// (presendInGo's summary, planCompactFrom). nil: there is none.
func (t *turn) nodeLessSummarizer() compactSummarizer {
	sm := t.summaryModel
	r := t.r
	if sm == nil || sm.Provider == nil || sm.ProviderID == "" || sm.ModelID == "" || r.UsageTracking == nil || r.Fetch == nil ||
		os.Getenv("ALMA_NODE_COMPACT_SUMMARY") == "1" || os.Getenv("ALMA_NODE_COMPACT") == "1" {
		return nil
	}
	threadID := t.p.ThreadID
	maxOut := sm.MaxOutputTokens
	if maxOut == nil && sm.ProviderID == t.p.ProviderID && sm.ModelID == t.p.ModelID {
		maxOut = t.p.MaxOutputTokens
	}
	isACP := sm.ACP != nil
	return func(ctx context.Context, req compaction.Request) (string, error) {
		m, err := r.summaryModelFor(threadID, sm)
		if err != nil {
			return "", err
		}
		if m == nil {
			return "", errors.New("compaction summary model is nil")
		}
		tid := threadID
		if !isACP {
			ctx = r.withSummaryLimits(ctx, sm.Provider, sm.ModelID, maxOut)
		}
		return generateSummaryText(ctx, r.UsageTracking(m, "tool", sm.ProviderID+":"+sm.ModelID, &tid), req)
	}
}

// summaryOutputCap is summary-output-cap.ts SUMMARY_OUTPUT_CAP: the most a
// summary call may write, its analysis pass included.
const summaryOutputCap = 16384

type summaryOutputCapKey struct{}
type summaryReasoningKey struct{}

// Resolve the summary model's own capabilities once per compaction. The
// same options apply to the first call, a length retry and the gap pass.
func (r *Runner) withSummaryLimits(ctx context.Context, p *nodebridge.TurnProvider, modelID string, maxOut *float64) context.Context {
	ctx = withSummaryOutputCap(ctx, maxOut)
	if p == nil || r.DB == nil || (p.Type != "custom" && p.Type != "openai" && p.Type != "google") {
		return ctx
	}
	db := r.DB()
	if db == nil {
		return ctx
	}
	var name, available, format sql.NullString
	var responses sql.NullBool
	err := db.QueryRowContext(ctx, `SELECT name, available_models, api_format, is_response_api FROM providers WHERE id=?`, p.ID).Scan(&name, &available, &format, &responses)
	if err != nil {
		return ctx
	}
	entry, _ := rawModelEntry(modelID, available.String)
	supports, levels := providers.StoredReasoning(entry)
	if !supports {
		return ctx
	}
	opts := provider.ProviderOptions{}
	switch p.Type {
	case "google":
		if major, _, _, ok := parseGeminiVersion(modelID); !ok || major < 3 {
			return ctx
		}
		opts["google"] = jsjson.Obj("thinkingConfig", jsjson.Obj("thinkingLevel", "low", "includeThoughts", false))
	case "custom":
		// A strict compatible gateway may reject unknown request fields.
		if !slices.Contains(levels, "low") {
			return ctx
		}
		switch providers.CustomAPIFormat(format.String, responses.Bool, available.String, modelID) {
		case "openai-chat":
			key, _, _ := strings.Cut(name.String, ".")
			if key = jsTrim(key); key == "" {
				return ctx
			}
			opts[key] = jsjson.Obj("reasoningEffort", "low")
		case "openai-responses":
			opts["openai"] = summaryResponsesOptions(modelID, "low")
		default:
			return ctx
		}
	case "openai":
		opts["openai"] = summaryResponsesOptions(modelID, snapReasoningLevel("low", levels))
	}
	return context.WithValue(ctx, summaryReasoningKey{}, opts)
}

func summaryResponsesOptions(modelID, effort string) *jsjson.Object {
	options := forcedResponsesReasoningOptions(modelID)
	options.Set("reasoningEffort", effort)
	options.Set("reasoningSummary", nil)
	return options
}

// withSummaryOutputCap is withSummaryOutputCap: the summary calls made with
// ctx send maxOutputTokens, summaryOutputCap or the model's own limit when
// lower (a provider may reject more). Without one a slow reasoning model
// wrote until the 5-minute timeout lost the compaction (Discord: Wakkana).
// An unknown limit sends none, as before.
func withSummaryOutputCap(ctx context.Context, modelMax *float64) context.Context {
	if modelMax == nil || math.IsNaN(*modelMax) || *modelMax <= 0 {
		return ctx
	}
	return context.WithValue(ctx, summaryOutputCapKey{}, int(math.Min(*modelMax, summaryOutputCap)))
}

// streamSummary is context-compactor.ts streamSummary: the text and the
// finish reason of one summariser call.
func streamSummary(ctx context.Context, m provider.LanguageModel, instructions, prompt string) (string, string, error) {
	opts := ai.StreamTextOptions{
		Model:         m,
		PromptOptions: ai.PromptOptions{Instructions: ai.InstructionsText(instructions), Prompt: &prompt},
		Headers:       map[string]string{"x-alma-timeout-ms": summaryRequestTimeoutMs, "x-alma-retry-attempts": "0"},
		MaxRetries:    intp(0),
	}
	opts.ProviderOptions, _ = ctx.Value(summaryReasoningKey{}).(provider.ProviderOptions)
	if n, ok := ctx.Value(summaryOutputCapKey{}).(int); ok && n > 0 {
		opts.CallSettings.MaxOutputTokens = &n
	}
	res := ai.StreamText(ctx, opts)
	text, err := res.Text()
	if err != nil {
		return "", "", err
	}
	finish, _ := res.FinishReason()
	return text, finish, nil
}

// generateSummaryText is context-compactor.ts generateSummaryText: the
// summary of req, its gaps closed when req carries a transcript.
func generateSummaryText(ctx context.Context, m provider.LanguageModel, req compaction.Request) (string, error) {
	summary, err := generateSummaryBody(ctx, m, req)
	if err != nil || req.Transcript == "" {
		return summary, err
	}
	return closeGaps(ctx, m, summary, req.GapSource(), req.PreviousSummary), nil
}

// closeGaps is context-compactor.ts closeGaps: the gap pass on a
// checkpoint-shaped summary; a failed or unusable gap call keeps it plus
// the hard facts found by pattern (compaction.GapBackstop).
func closeGaps(ctx context.Context, m provider.LanguageModel, written, transcript, previous string) string {
	if compaction.Trim(written) == "" || !compaction.IsCheckpoint(written) {
		return written
	}
	// Identifiers written bare go in code spans first: the next merge only
	// sees code spans and URLs.
	summary := compaction.MarkIdentifiers(written, transcript, previous)
	items := compaction.GapCandidates(transcript, summary, previous)
	if len(items) == 0 {
		return summary
	}
	backstop := func() string {
		facts := compaction.GapBackstop(items, transcript, previous)
		if len(facts) == 0 {
			return summary
		}
		out, _ := compaction.FinalizeSummaryWith(summary, "", facts, nil)
		return out
	}
	text, _, err := streamSummary(ctx, m, compaction.GapSystem, compaction.GapRequest(summary, items))
	if err != nil {
		log.Printf("[ContextCompactor] Gap pass failed (%v); keeping the summary and the pattern-found facts", err)
		return backstop()
	}
	facts, rules, ok := compaction.GapVerdict(items, text, summary, previous+"\n"+transcript)
	if !ok {
		log.Printf("[ContextCompactor] Gap pass answer unusable (%d items); keeping the summary and the pattern-found facts", len(items))
		return backstop()
	}
	if len(facts) == 0 && len(rules) == 0 {
		return summary
	}
	log.Printf("[ContextCompactor] Gap pass: %d items left out, kept %d fact(s) and %d rule(s)", len(items), len(facts), len(rules))
	out, _ := compaction.FinalizeSummaryWith(summary, "", facts, rules)
	return out
}

// generateSummaryBody is context-compactor.ts generateSummaryBody: one
// retry without the analysis pass when the output limit cut the reply.
func generateSummaryBody(ctx context.Context, m provider.LanguageModel, req compaction.Request) (string, error) {
	text, finish, err := streamSummary(ctx, m, req.Instructions, req.Prompt)
	if err != nil {
		return "", err
	}
	first, _ := compaction.ExtractSummaryBody(text)
	if first != "" && finish != "length" {
		return first, nil
	}
	if first != "" {
		log.Printf("[ContextCompactor] Summarizer output was cut off by the model output limit; retrying with a hard length cap")
	} else {
		log.Printf("[ContextCompactor] Summarizer hit its output limit before writing the summary; retrying without the analysis pass")
	}
	retry := compaction.RetryRequest(req)
	text, finish, err = streamSummary(ctx, m, retry.Instructions, retry.Prompt)
	if err != nil {
		return "", err
	}
	second, _ := compaction.ExtractSummaryBody(text)
	if second != "" && finish != "length" {
		return second, nil
	}
	if second != "" {
		log.Printf("[ContextCompactor] Summarizer retry was cut off as well; keeping the partial summary")
		return second, nil
	}
	if first != "" {
		return first, nil
	}
	return compaction.Trim(text), nil
}

// answerSummary makes the call a "summarize" asks for and builds Node's
// answer: the summary, the call's error, or Node (the request has a shape
// Go cannot build as JS does).
func (c *midTurnCompaction) answerSummary(ctx context.Context, resp *nodebridge.TurnCompactResponse) *nodebridge.TurnCompactSummary {
	out := &nodebridge.TurnCompactSummary{ID: resp.SummaryID}
	prev := ""
	if resp.PreviousSummary != nil {
		prev = *resp.PreviousSummary
	}
	req, ok := compaction.SummarizationRequest(resp.FormattedMessages, prev)
	if !ok {
		out.Node = true
		return out
	}
	req.Source = resp.Source
	// streamSummary passes no abortSignal: a stopped turn's summary call
	// runs to its end, as Node's does.
	text, err := c.summarize(context.WithoutCancel(ctx), req)
	if err != nil {
		log.Printf("[AutoCompact:prepareStep] go turn %s: summary call failed: %v", c.turnID, err)
		out.Error = err.Error()
		if out.Error == "" {
			out.Error = "summary call failed"
		}
		return out
	}
	out.Text = &text
	return out
}

// checkpointShape is context-compactor.ts checkpointShape: FinalizeSummary,
// logged when it had to put hard facts back.
func checkpointShape(summary, previous, transcript string) string {
	out, restored := compaction.FinalizeSummaryWithTranscript(summary, previous, transcript, nil, nil)
	if restored > 0 {
		log.Printf("[ContextCompactor] Summary dropped %d Constraints/Facts line(s) of the previous one; restored", restored)
	}
	return out
}
