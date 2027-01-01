package turns

// G32d2: a Node-less Task run's compaction, Go's whole. The run's compact
// call is createSubagentCompactionStep's step (tools/subagentCompaction.ts)
// with compactModelMessages (context-compactor.ts) as a subagent calls it:
// no archive thread, so no tool-output clearing, no archive written, no
// active-work file — the archive refs come from the compacted texts alone.
// The answer is {messages} or {} (the step goes out uncompacted).

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// subagentCompactRequest is subagentCompact's call (subagent.go).
type subagentCompactRequest struct {
	StepNumber    int               `json:"stepNumber"`
	Messages      []ai.ModelMessage `json:"messages"`
	Usage         ai.Usage          `json:"usage"`
	ToolMessages  []ai.ModelMessage `json:"toolMessages"`
	Force         bool              `json:"force,omitempty"`
	ContextWindow float64           `json:"contextWindow,omitempty"`
}

// subagentSummarizer writes the summary of one compaction.
type subagentSummarizer func(ctx context.Context, req compaction.Request) (string, error)

// subagentCompaction is compactModelMessages' result.
type subagentCompaction struct {
	messages                []any
	compactedCount          int
	originalTokens, compact int
}

// compactSubagentMessages is compactModelMessages with wireSafeBinary and no
// archive thread. nil, nil: nothing to compact (or the fallback is no
// smaller); an error is one Node's would throw before its try (the step's
// catch: uncompacted).
func compactSubagentMessages(ctx context.Context, messages []ai.ModelMessage, target, keepRecent float64,
	summarize subagentSummarizer, progress func(stage, msg string)) (*subagentCompaction, error) {
	raw, err := json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	parsed, err := jsonx.Parse(raw)
	if err != nil {
		return nil, err
	}
	all, _ := parsed.([]any)
	tokens := make([]int, len(all))
	sum := 0
	for i, m := range all {
		if tokens[i], err = estimateModelMessageTokens(m, true); err != nil {
			return nil, err
		}
		sum += tokens[i]
	}
	keepStart, _, err := compactSplit(all, tokens, keepRecent, target, nil, nil)
	if err != nil {
		return nil, err
	}
	if keepStart <= 0 {
		return nil, nil
	}
	toCompact, toKeep := all[:keepStart], all[keepStart:]
	objective, err := latestUserObjective(all)
	if err != nil {
		return nil, err
	}
	progress("preparing", "Preparing messages for summarization...")
	refs, ok := archiveRefsOfModelMessages(toCompact)
	if !ok {
		return nil, errEstimate{}
	}
	var active compaction.ActiveWorkState // loadActiveWorkState(undefined)

	estimate := func(m any) (int, error) { return estimateModelMessageTokens(m, true) }
	build := func(summary string) ([]any, int, int, error) {
		list := make([]any, 0, len(toKeep)+2)
		list = append(list, summaryModelMessage(summary), continuationModelMessage(objective, summary))
		list = append(list, toKeep...)
		return fitToolResultImages(list, target, estimate)
	}

	previous := ""
	failure := ""
	var out *subagentCompaction
	func() {
		prev, rest, err := extractPreviousSummary(toCompact, firstTextOfModelMessage)
		if err != nil {
			failure = err.Error()
			return
		}
		if prev != "" {
			prev = compaction.StripArchiveBlocks(prev)
		}
		previous = prev
		formatted, err := formatModelMessagesForSummary(rest, summaryInputTokenBudget(target, prev))
		if err != nil {
			failure = err.Error()
			return
		}
		full, err := formatModelMessagesForSummary(rest, 0)
		if err != nil {
			failure = err.Error()
			return
		}
		var summary string
		if prev != "" && jsonx.TrimJS(formatted) == "" {
			summary = prev
		} else {
			req, ok := compaction.SummarizationRequest(active.WithPersisted(formatted), prev)
			if !ok {
				failure = "summary request"
				return
			}
			req.Source = active.WithPersisted(full)
			if summary, err = summarize(context.WithoutCancel(ctx), req); err != nil {
				failure = err.Error()
				if failure == "" {
					failure = "Unknown error during compaction"
				}
				return
			}
		}
		if jsonx.TrimJS(summary) == "" {
			failure = "Generated summary is empty"
			return
		}
		trim, err := modelCheckpointTrimmer(toKeep, refs, objective, sum, target, estimate)
		if err != nil {
			failure = "estimate"
			return
		}
		summary = checkpointShape(summary, prev, full)
		summary = active.CompleteWithTrim(summary, prev, full, trim)
		summary = compaction.WithArchiveBlock(summary, refs)
		list, omitted, total, err := build(summary)
		if err != nil {
			failure = "estimate"
			return
		}
		images := ""
		if omitted > 0 {
			images = " and omitted " + strconv.Itoa(omitted) + " oversized inline image(s)"
		}
		progress("completed", "Compacted "+strconv.Itoa(len(toCompact))+" messages"+images)
		out = &subagentCompaction{messages: list, compactedCount: len(toCompact), originalTokens: sum, compact: total}
	}()
	if out != nil {
		return out, nil
	}
	log.Printf("[ContextCompactor] ModelMessage compaction failed: %s", failure)
	progress("error", "AI summary failed; applying deterministic safety fallback: "+failure)
	notice := compaction.WithArchiveBlock(active.Notice(compactionFallbackSummary, previous), refs)
	list, _, total, err := build(notice)
	if err != nil {
		return nil, err
	}
	if total >= sum {
		return nil, nil
	}
	return &subagentCompaction{messages: list, compactedCount: len(toCompact), originalTokens: sum, compact: total}, nil
}

// archiveRefsOfModelMessages is archiveCompactedMessages without a thread:
// the refs the compacted messages' texts already carry.
func archiveRefsOfModelMessages(msgs []any) ([]compaction.ArchiveRef, bool) {
	var texts []string
	for _, m := range msgs {
		o, _ := jsonx.AsObject(m)
		if o == nil {
			return nil, false
		}
		switch ct := o.Val("content").(type) {
		case string:
			texts = append(texts, ct)
		case []any:
			for _, part := range ct {
				p, ok := jsonx.AsObject(part)
				if !ok || p.Val("type") != "text" {
					if part == nil {
						return nil, false
					}
					continue
				}
				switch t := p.Val("text").(type) {
				case nil:
					texts = append(texts, "")
				case string:
					texts = append(texts, t)
				default:
					return nil, false
				}
			}
		}
	}
	return compaction.ParseArchiveRefs(strings.Join(texts, "\n"))
}

// compact is the run's compact call: createSubagentCompactionStep's step.
func (b localTaskSide) compact(ctx context.Context, taskID string, raw json.RawMessage) (json.RawMessage, error) {
	run := b.run(taskID)
	none := json.RawMessage(`{}`)
	if run == nil || run.request == nil || run.request.CompactGate == nil {
		return none, nil
	}
	var req subagentCompactRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	in := run.request
	effGate := *in.CompactGate
	if req.ContextWindow > 0 && !math.IsNaN(req.ContextWindow) && (effGate.ContextWindow <= 0 || req.ContextWindow < effGate.ContextWindow) {
		effGate.ContextWindow = req.ContextWindow
	}
	g := &effGate
	tag := "[Agent:AutoCompact " + taskID + "]"
	if !req.Force && req.StepNumber == 0 {
		return none, nil
	}
	gate := g.toCompactGate()
	if gate == nil {
		th := g.Threshold
		if th == 0 || math.IsNaN(th) {
			th = 80
		}
		gate = &compactGate{contextWindow: g.ContextWindow, threshold: th, outputLimit: g.OutputLimit, wireSafe: true}
	}
	if !req.Force {
		run.mu.Lock()
		last := run.lastCompactionStep
		suspendedNow := run.compactThrash.verify(taskID, gate, req.StepNumber, req.Usage)
		suspended := run.compactThrash.suspended
		run.mu.Unlock()
		if suspendedNow || (last != nil && req.StepNumber-*last < minStepsBetweenCompactions) {
			return none, nil
		}
		v, ok := gate.decideFull(req.Usage, req.ToolMessages, req.Messages, g.Overhead)
		if !ok {
			log.Printf("%s Step %d: compaction failed, sending uncompacted messages: the step's tokens could not be estimated", tag, req.StepNumber)
			return none, nil
		}
		if suspended {
			run.mu.Lock()
			allowed := run.compactThrash.allow(taskID, gate, req.StepNumber, v.current, true)
			run.mu.Unlock()
			if !allowed {
				return none, nil
			}
		}
		heuristic, err := estimateToolMessagesTokens(req.Messages, true)
		if err != nil {
			return none, nil
		}
		previous := 0.0
		if v.known {
			previous = v.measured
			log.Printf("%s Step %d: previous request measured %s tokens (in=%s, cacheRead=%s, out=%s) of %s",
				tag, req.StepNumber, gateNum(v.measured), gateNum(v.in), gateNum(v.cacheRead), gateNum(v.out), gateNum(g.ContextWindow))
		}
		if !v.compact {
			return none, nil
		}
		log.Printf("%s Step %d: current=%s (heuristic %s), previous=%s, trigger=%s, contextWindow=%s; compacting %d messages...",
			tag, req.StepNumber, gateNum(v.current), gateNum(float64(heuristic)+g.Overhead+50), gateNum(previous), gateNum(v.trigger), gateNum(g.ContextWindow), len(req.Messages))

		summarize := b.subagentSummarizer(in)
		if summarize == nil {
			log.Printf("%s Step %d: compaction failed, sending uncompacted messages: the summary model is not the subagent's", tag, req.StepNumber)
			return none, nil
		}
		keep := 4.0
		if g.KeepRecent != nil && *g.KeepRecent != 0 && !math.IsNaN(*g.KeepRecent) {
			keep = *g.KeepRecent
		}
		keep = math.Max(keep, 2)
		toolTokens, err := estimateToolMessagesTokens(req.ToolMessages, true)
		if err != nil {
			return none, nil
		}
		res, err := compactSubagentMessages(ctx, req.Messages, subagentCompactTarget(g, v.measured, heuristic, toolTokens), keep, summarize,
			func(stage, msg string) { log.Printf("%s %s: %s", tag, stage, msg) })
		if err != nil {
			log.Printf("%s Step %d: compaction failed, sending uncompacted messages: %v", tag, req.StepNumber, err)
			return none, nil
		}
		if res == nil {
			log.Printf("%s Step %d: nothing to compact", tag, req.StepNumber)
			return none, nil
		}
		step := req.StepNumber
		run.mu.Lock()
		run.lastCompactionStep = &step
		run.compactThrash.noteCompacted()
		run.mu.Unlock()
		log.Printf("%s Step %d: compacted %d of %d messages (%d -> %d estimated tokens, %d messages sent)",
			tag, req.StepNumber, res.compactedCount, len(req.Messages), res.originalTokens, res.compact, len(res.messages))
		resp := jsonx.NewRecord(1)
		resp.Set("messages", res.messages)
		return json.RawMessage(jsonx.Marshal(resp)), nil
	}

	// Reactive forced compaction after a provider context-length refusal:
	// bypass cooldown/thrash suspension and clamp target below the rejected window.
	heuristic, err := estimateToolMessagesTokens(req.Messages, true)
	if err != nil {
		return none, nil
	}
	toolTokens, err := estimateToolMessagesTokens(req.ToolMessages, true)
	if err != nil {
		toolTokens = 0
	}
	measured, _ := subagentUsageMeasured(req.Usage)
	target := subagentCompactTarget(g, measured, heuristic, toolTokens)
	if req.ContextWindow > 0 && !math.IsNaN(req.ContextWindow) {
		if capTarget := math.Max(4000, math.Floor(req.ContextWindow*0.65)-g.Overhead); capTarget < target {
			target = capTarget
		}
	}
	log.Printf("%s Step %d: reactive compaction after context-length refusal (heuristic=%s, target=%s, contextWindow=%s; compacting %d messages)...",
		tag, req.StepNumber, gateNum(float64(heuristic)+g.Overhead+50), gateNum(target), gateNum(g.ContextWindow), len(req.Messages))
	summarize := b.subagentSummarizer(in)
	if summarize == nil {
		log.Printf("%s Step %d: reactive compaction failed: the summary model is not the subagent's", tag, req.StepNumber)
		return none, nil
	}
	keep := 4.0
	if g.KeepRecent != nil && *g.KeepRecent != 0 && !math.IsNaN(*g.KeepRecent) {
		keep = *g.KeepRecent
	}
	keep = math.Max(keep, 2)
	res, err := compactSubagentMessages(ctx, req.Messages, target, keep, summarize,
		func(stage, msg string) { log.Printf("%s %s: %s", tag, stage, msg) })
	if err == nil && res == nil && keep > 1 {
		res, err = compactSubagentMessages(ctx, req.Messages, target, 1, summarize,
			func(stage, msg string) { log.Printf("%s %s: %s", tag, stage, msg) })
	}
	if err != nil {
		log.Printf("%s Step %d: reactive compaction failed: %v", tag, req.StepNumber, err)
		return none, nil
	}
	if res == nil {
		log.Printf("%s Step %d: reactive compaction found nothing to compact", tag, req.StepNumber)
		return none, nil
	}
	step := req.StepNumber
	run.mu.Lock()
	run.lastCompactionStep = &step
	run.compactThrash = subagentCompactThrash{}
	run.compactThrash.noteCompacted()
	run.mu.Unlock()
	log.Printf("%s Step %d: reactively compacted %d of %d messages (%d -> %d estimated tokens, %d messages sent)",
		tag, req.StepNumber, res.compactedCount, len(req.Messages), res.originalTokens, res.compact, len(res.messages))
	resp := jsonx.NewRecord(1)
	resp.Set("messages", res.messages)
	return json.RawMessage(jsonx.Marshal(resp)), nil
}

// subagentSummarizer is the run's summaryModel: the settings' summary model
// when it is the subagent's own, else the subagent's model; nil when the
// settings name another model (Go does not build it here; G32e keeps such a
// run on Node).
func (b localTaskSide) subagentSummarizer(in *SubagentRequest) subagentSummarizer {
	t := b.t
	if sm := autoCompactSummaryModel(t.p.AutoCompactSettings); sm != "" && sm != in.ProviderID+":"+in.ModelID {
		return nil
	}
	r := t.r
	if r.SubagentSummarize != nil {
		return r.SubagentSummarize
	}
	return func(ctx context.Context, req compaction.Request) (string, error) {
		m, err := r.subagentModel(in)
		if err != nil {
			return "", err
		}
		if m == nil {
			return "", errors.New("subagent compaction summary model is nil")
		}
		if r.UsageTracking != nil {
			threadID := in.ThreadID
			m = r.UsageTracking(m, "tool", in.ProviderID+":"+in.ModelID, &threadID)
		}
		ctx = r.withSummaryLimits(ctx, in.Provider, in.ModelID, nil)
		return generateSummaryText(ctx, m, req)
	}
}

// autoCompactSummaryModel is autoCompactSettings.summaryModel when a string.
func autoCompactSummaryModel(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s struct {
		SummaryModel any `json:"summaryModel"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	v, _ := s.SummaryModel.(string)
	return v
}
