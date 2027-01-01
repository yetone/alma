package turns

// go-bridge(compaction) C5: the turn-start auto-compaction of
// prepareTurnRequest, in Go. Node keeps the decision (usage anchor, thrash
// state, churn guard), the started/compacted broadcasts and the persist;
// it hands Go, on the bridge socket, what compactContext gets:
//
//	{"type":"__alma_go","op":"compact_turnstart","reqId":"…","threadId":"…",
//	 "input":{"messages":[…],"systemPrompt":"…","targetTokenLimit":n,
//	          "keepRecentMessages":n,"summary":{"providerId","modelId","provider"},
//	          "archive":{"root","enabled"}}}
//
// Go answers compact_turnstart_ack {accepted} once it planned the call (no
// side effect yet: a refusal is Node's own compactContext), then
// compact_turnstart_done {result} with compactContext's result, its
// emergency fallbackCompaction when the summary saved nothing, or null when
// neither did (Node's compactionResult = null). ALMA_NODE_COMPACT_TURNSTART=1
// (or ALMA_NODE_COMPACT=1) refuses every call.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strconv"

	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// TurnStartInput is the frame's input.
type TurnStartInput struct {
	Messages           json.RawMessage              `json:"messages"`
	SystemPrompt       string                       `json:"systemPrompt"`
	TargetTokenLimit   float64                      `json:"targetTokenLimit"`
	KeepRecentMessages float64                      `json:"keepRecentMessages"`
	Summary            TurnStartSummaryModel        `json:"summary"`
	Archive            nodebridge.CompactionArchive `json:"archive"`
}

// TurnStartSummaryModel is the summary model: a DB provider whose
// getAIModel CompletionModel reproduces (Node admitted it), or (C9, Node
// set Node instead of Provider) a model only Node builds — a plugin or ACP
// provider, any goModelAdmission blocker — whose generateSummaryText Node
// makes on the object it registered under that id (NodeSummary).
type TurnStartSummaryModel struct {
	ProviderID string                   `json:"providerId"`
	ModelID    string                   `json:"modelId"`
	Provider   *nodebridge.TurnProvider `json:"provider"`
	Node       string                   `json:"node"`
	// AihubmixResponses (go-bridge(aihubmix admission)): getAIModel's
	// catalog answer for an aihubmix summary model.
	AihubmixResponses bool `json:"aihubmixResponses"`
	// ACP (G279c-2c): an ACP provider's agent session config; each summary
	// call runs in a session of its own on the Go ACP host.
	ACP *nodebridge.TurnACP `json:"acp,omitempty"`
	// MaxOutputTokens is the summary model's own output cap when known;
	// planCompactFrom passes it to withSummaryOutputCap (capped at summaryOutputCap).
	MaxOutputTokens *float64 `json:"maxOutputTokens,omitempty"`
}

// ACPSummaryHost is the Go ACP host's summary model (acphost.Host).
type ACPSummaryHost interface {
	SummaryModel(threadID, providerID, modelID string, a *nodebridge.TurnACP) provider.LanguageModel
}

// summaryModelFor is the summary model sm names, as getAIModel builds it
// for the thread, or acpSummaryModel for an ACP provider's.
func (r *Runner) summaryModelFor(threadID string, sm *TurnStartSummaryModel) (provider.LanguageModel, error) {
	if sm.ACP != nil {
		var h ACPHost
		if r.ACP != nil {
			h = r.ACP()
		}
		sh, ok := h.(ACPSummaryHost)
		if !ok {
			return nil, errors.New("an ACP summary model without the Go ACP host")
		}
		return sh.SummaryModel(threadID, sm.ProviderID, sm.ModelID, sm.ACP), nil
	}
	return r.dbModelWith(&nodebridge.TurnPrepareResponse{ThreadID: threadID, ProviderID: sm.ProviderID, ModelID: sm.ModelID, Provider: sm.Provider,
		AihubmixResponses: sm.AihubmixResponses}, r.Fetch, func(string, string) string { return "" })
}

// NodeSummaryEnabled is false under ALMA_NODE_COMPACT_CALLBACK=1 (or
// ALMA_NODE_COMPACT=1): a summary model only Node builds keeps the whole
// compaction in Node.
func NodeSummaryEnabled() bool {
	return os.Getenv("ALMA_NODE_COMPACT_CALLBACK") != "1" && os.Getenv("ALMA_NODE_COMPACT") != "1"
}

// CompactTurnStart plans one turn-start compaction; ok false hands it to
// Node. run makes the calls and returns the result (nil: Node's null).
func (r *Runner) CompactTurnStart(threadID string, raw json.RawMessage) (run func(ctx context.Context) any, ok bool) {
	if os.Getenv("ALMA_NODE_COMPACT_TURNSTART") == "1" || os.Getenv("ALMA_NODE_COMPACT") == "1" {
		return nil, false
	}
	ui, sum, ok := r.planCompactInput(threadID, raw, "[AutoCompact]")
	if !ok {
		return nil, false
	}
	plan, err := planUICompaction(ui)
	if err != nil {
		return nil, false
	}
	fallback, err := planUIFallback(ui, 1)
	if err != nil {
		return nil, false
	}
	return func(ctx context.Context) any {
		result := plan.run(ctx, sum)
		if ctx.Err() != nil {
			return nil
		}
		return turnStartOutcome(result, fallback)
	}, true
}

// planCompactInput reads a compactContext call Node handed over (the
// turn-start frame's input, the manual route's body) and builds its
// summary model; ok false hands it to Node.
func (r *Runner) planCompactInput(threadID string, raw json.RawMessage, logPrefix string) (*UICompactInput, uiSummarizer, bool) {
	var in TurnStartInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, nil, false
	}
	mv, err := jsonx.Parse(in.Messages)
	if err != nil {
		return nil, nil, false
	}
	msgs, isArr := mv.([]any)
	if !isArr {
		return nil, nil, false
	}
	return r.planCompactFrom(threadID, &in, msgs, logPrefix)
}

// planCompactFrom is planCompactInput on a read input whose messages are
// msgs (in.Messages is not read).
func (r *Runner) planCompactFrom(threadID string, in *TurnStartInput, msgs []any, logPrefix string) (*UICompactInput, uiSummarizer, bool) {
	if in.Summary.ProviderID == "" || in.Summary.ModelID == "" {
		return nil, nil, false
	}
	sm := in.Summary
	viaNode := sm.Provider == nil && sm.Node != ""
	if viaNode && sm.ACP == nil && r.ACPSummary != nil && r.UsageTracking != nil {
		// G279c-2c: an ACP summary model Node lent is the Go ACP host's.
		a, why := r.ACPSummary(context.Background(), threadID, sm.ProviderID, sm.ModelID, logPrefix == "[ManualCompact]")
		if a != nil {
			sm.ACP, sm.Node, viaNode = a, "", false
		} else if why != "" {
			log.Printf("%s thread %s: Node makes the ACP summary call (%s)", logPrefix, threadID, why)
		}
	}
	if viaNode && (r.NodeSummary == nil || !NodeSummaryEnabled()) ||
		!viaNode && (r.UsageTracking == nil || sm.ACP == nil && (sm.Provider == nil || r.Fetch == nil)) {
		return nil, nil, false
	}
	if in.Archive.Enabled && in.Archive.Root == "" {
		return nil, nil, false
	}
	ui := &UICompactInput{
		Messages: msgs, SystemPrompt: in.SystemPrompt, Target: in.TargetTokenLimit, KeepTurns: in.KeepRecentMessages,
		ThreadID: threadID, Archive: in.Archive, LogPrefix: logPrefix,
	}
	if viaNode {
		// C9: Node's own model object (usage tracking included, as Node
		// built it); the rest of compactContext stays here.
		id := sm.Node
		log.Printf("[compactcallback] thread %s: Go compacts, Node makes the summary call (%s:%s)", threadID, sm.ProviderID, sm.ModelID)
		return ui, func(ctx context.Context, req compaction.Request) (string, error) {
			// Node reads transcript only for its gap pass.
			return r.NodeSummary(ctx, id, req.Instructions, req.Prompt, req.GapSource(), req.PreviousSummary)
		}, true
	}
	// go-bridge(session admission): Node builds a summary model with the
	// thread (getAIModel's threadId: opencode-go's and claude-subscription's session).
	m, err := r.summaryModelFor(threadID, &sm)
	if err != nil || m == nil {
		log.Printf("%s thread %s: summary model: %v — Node compacts", logPrefix, threadID, err)
		return nil, nil, false
	}
	tid := threadID
	model := r.UsageTracking(m, "tool", sm.ProviderID+":"+sm.ModelID, &tid)
	maxOut := sm.MaxOutputTokens
	isACP := sm.ACP != nil
	return ui, func(ctx context.Context, req compaction.Request) (string, error) {
		if !isACP {
			ctx = withSummaryOutputCap(ctx, maxOut)
		}
		return generateSummaryText(ctx, model, req)
	}, true
}

// turnStartOutcome is prepareTurnRequest's handling of compactContext's
// result: an ineffective summary falls back to emergency truncation.
func turnStartOutcome(res *UICompactResult, fallback *uiFallback) *UICompactResult {
	if !res.Success || res.CompactedMessageCount == 0 {
		return res
	}
	if res.OriginalTokenCount-res.CompactedTokenCount > 0 {
		log.Printf("[AutoCompact] Prepared summary for %d messages. Tokens: %d -> %d", res.CompactedMessageCount, res.OriginalTokenCount, res.CompactedTokenCount)
		return res
	}
	log.Printf("[AutoCompact] Ignoring ineffective compaction (saved=%d, tokens=%d -> %d)", res.OriginalTokenCount-res.CompactedTokenCount, res.OriginalTokenCount, res.CompactedTokenCount)
	em := fallback.run()
	saved := em.OriginalTokenCount - em.CompactedTokenCount
	if em.CompactedMessageCount > 0 && saved > 0 {
		log.Printf("[AutoCompact] Emergency truncation compacted %d messages (saved=%s)", em.CompactedMessageCount, strconv.Itoa(saved))
		return em
	}
	log.Printf("[AutoCompact] Compaction skipped: no token reduction possible")
	return nil
}
