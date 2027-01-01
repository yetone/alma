package turns

import (
	"context"
	"errors"
	"log"
	"math"
	"os"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/nodebridge"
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
		ctx = withSummaryOutputCap(ctx, p.MaxOutputTokens)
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
			ctx = withSummaryOutputCap(ctx, maxOut)
		}
		return generateSummaryText(ctx, r.UsageTracking(m, "tool", sm.ProviderID+":"+sm.ModelID, &tid), req)
	}
}

// summaryOutputCap is summary-output-cap.ts SUMMARY_OUTPUT_CAP: the most a
// summary call may write, its analysis pass included.
const summaryOutputCap = 16384

type summaryOutputCapKey struct{}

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
	if n, ok := ctx.Value(summaryOutputCapKey{}).(int); ok && n > 0 {
		opts.CallSettings.MaxOutputTokens = &n
	}
	var streamErr any
	opts.OnError = func(err any) {
		if streamErr == nil {
			streamErr = err
		}
	}
	res := ai.StreamText(ctx, opts)
	text, err := res.Text()
	if err != nil {
		return "", "", err
	}
	finish, _ := res.FinishReason()
	// A stream that failed part way (an SSE error frame, a truncated body)
	// still resolves Text() with whatever arrived and finish reason "error":
	// the SDK keeps partial output. A failed summary must not be accepted,
	// or compaction replaces the turns with the truncated text (#548). The
	// caller retries on the error and, if that fails too, leaves the
	// conversation as it was.
	if finish == provider.FinishError {
		msg := "summary stream failed"
		if streamErr != nil {
			msg += ": " + provider.GetErrorMessage(streamErr)
		}
		return "", "", errors.New(msg)
	}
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
