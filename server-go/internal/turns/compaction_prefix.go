package turns

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A view of the last prepared step, before SDK serialization. Keep references
// only for this stream. In particular a ToolSearch result can widen the NEXT
// request, but it must not change the tools of the prefix already sent.
type summaryPrefix struct {
	turn     *turn
	model    provider.LanguageModel
	system   *ai.Instructions
	messages []ai.ModelMessage
	active   []string
}

// A continuation or a steering edit may have changed the history. Only
// reuse a cut when it still denotes the very same messages.
func (s *summaryPrefix) matches(current []ai.ModelMessage, n int) bool {
	return s != nil && n > 0 && n <= len(current) && n <= len(s.messages) &&
		reflect.DeepEqual(current[:n], s.messages[:n])
}

func (t *turn) canUseSummaryPrefix() bool {
	p := t.p
	if !p.CompactSummaryInGo || p.Provider == nil || p.ProviderID == "" || p.ModelID == "" ||
		p.ACP != nil || p.Plugin != nil || p.CustomRaw || p.HermesToolMiddleware || p.IsGeminiTextModel ||
		p.UsesNativeContextManagement || p.ContextWindow == nil || !(*p.ContextWindow > 0) ||
		t.r.UsageTracking == nil {
		return false
	}
	if p.Provider.ID != "" && p.Provider.ID != p.ProviderID {
		return false
	}
	if p.Provider.Type != "openai" && (p.Provider.Type != "custom" || !slices.Contains([]string{"", "openai-chat", "openai-responses"}, p.Provider.APIFormat)) {
		return false
	}
	// A turn-specific override (including an endpoint override) need not
	// describe the same client as the DB row used for the summary.
	if sm := t.summaryModel; sm != nil && (sm.ProviderID != p.ProviderID || sm.ModelID != p.ModelID ||
		sm.Node != "" || sm.ACP != nil || !reflect.DeepEqual(sm.Provider, p.Provider)) {
		return false
	}
	return true
}

// Convert just the folded rows with the turn's converters. Reapply the saved
// contexts read-only: the fresh context belongs to the retained user, and
// writing it here would change the next turn. Leave ambiguous splits, image
// offloading and histories needing Node's conversion to the transcript.
func (t *turn) presendPrefix(ctx context.Context, pl *uiPlan, hist *jsonx.Object) *summaryPrefix {
	p := t.p
	if !t.canUseSummaryPrefix() || pl.request == nil || pl.keep.Split != nil || pl.keep.TurnUser != nil ||
		pl.foldAll || !p.PromptCacheInGo || t.r.Model == nil || ctx.Err() != nil {
		return nil
	}
	n := len(pl.toCompact)
	kept := pl.in.Messages[n:]
	// Each retained user contributes at least one model message. With only
	// the current user left the other cache marker is on the last old row.
	tail := countUsers(kept)
	if tail < 2 && !(tail == 1 && len(kept) == 1) {
		return nil
	}
	config := hist.Clone()
	config.Delete("messages")
	var h TurnHistoryRequest
	if json.Unmarshal(jsonx.Marshal(config), &h) != nil || h.Files {
		return nil
	}
	// presend already decoded the UI history. Avoid copying its entire
	// JSON again (notably the recent, possibly very large tool results).
	rows := make([]ai.UIMessage, 0, n)
	for _, row := range pl.toCompact {
		var m ai.UIMessage
		if json.Unmarshal(jsonx.Marshal(row), &m) != nil || m.Role == "" || m.Parts == nil {
			return nil
		}
		rows = append(rows, m)
	}
	msgs, err := convertHistoryMessages(&h, rows)
	if err != nil || messagesContainImages(msgs) {
		return nil
	}
	msgs = stripUnpersistedResponseItemIDs(msgs, statelessResponseProviderKeys(runnerProviderOptions(p)))
	if tc := p.TurnContexts; tc != nil {
		if len(tc.UserIDs) != countUsers(pl.in.Messages) {
			return nil
		}
		user := 0
		for _, row := range rows {
			if row.Role == "user" {
				if user >= len(tc.UserIDs) || row.ID == "" || row.ID != tc.UserIDs[user] {
					return nil
				}
				user++
			}
		}
		saved, err := readTurnContexts(ctx, t.r.DB(), p.ThreadID)
		if err != nil {
			return nil
		}
		i := 0
		for j := range msgs {
			if msgs[j].Role != "user" {
				continue
			}
			if i >= len(tc.UserIDs)-1 {
				return nil
			}
			if c, found := saved[tc.UserIDs[i]]; found {
				applyTurnContext(&msgs[j], c)
			}
			i++
		}
		if i != countUsers(pl.toCompact) {
			return nil
		}
	}
	msgs = applyCachingBeforeTail(msgs, p.EffectiveProviderType, tail)
	msgs = dropHollowAssistantModelMessages(msgs)
	stale := func(sig string) bool {
		return slices.Contains(p.StaleThinkingSignatures, sig) || TraceInGoEnabled() && goThinkingLedger.isStale(sig, t.systemHash())
	}
	msgs, _, disable := dropUnboundThinking(msgs, stale)
	if disable {
		return nil
	}
	model, err := t.r.Model(p, t.r.Fetch)
	if err != nil {
		return nil
	}
	var active []string
	if p.InitialActiveTools != nil {
		active = *p.InitialActiveTools
		// Step zero may activate Read for a tool-output archive. Work on
		// a scratch turn: preparing a summary must not activate real tools.
		scratch := &turn{p: p}
		if widened, _ := scratch.widenActiveTools(ai.PrepareStepOptions{Messages: msgs}); widened != nil {
			active = widened
		}
	} else if len(p.Tools) > 40 {
		return nil // no safe initial selection (PM-011)
	}
	return &summaryPrefix{t, model, ai.InstructionsMessages(buildSystemWithCacheControl(p.SystemPrompt, p.EffectiveProviderType)...), msgs, active}
}

func countUsers(rows []any) int {
	n := 0
	for _, row := range rows {
		if uiRole(row) == "user" {
			n++
		}
	}
	return n
}

// Only complete, replayable tool exchanges are safe at a cut. Price one
// message at a time so a long history never needs a second JSON buffer.
func prefixTokens(messages []ai.ModelMessage) (int, bool) {
	pending := map[string]string{}
	seen := map[string]bool{}
	tokens := 0
	for _, m := range messages {
		if m.Role == "tool" && (len(pending) == 0 || len(m.Parts) == 0) {
			return 0, false
		}
		if len(pending) != 0 && m.Role != "tool" {
			return 0, false
		}
		for _, part := range m.Parts {
			id := part.ToolCallID
			switch part.Type {
			case "text", "reasoning":
				if m.Role == "tool" {
					return 0, false
				}
			case "tool-call":
				if m.Role != "assistant" || id == "" || seen[id] || part.ToolName == "" || provider.IsTrue(part.ProviderExecuted) {
					return 0, false
				}
				pending[id], seen[id] = part.ToolName, true
			case "tool-result":
				if m.Role != "tool" || pending[id] == "" || pending[id] != part.ToolName || part.Output == nil || part.Output.Type == "content" {
					return 0, false
				}
				delete(pending, id)
			default:
				return 0, false
			}
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return 0, false
		}
		tokens += max(estimateTextTokens(string(raw)), len(raw)/4) + 8
	}
	return tokens, len(messages) > 0 && len(pending) == 0
}

type prefixCallKey struct{}

// try returns "" on an ordinary miss. The caller owns the original transcript
// and its retry policy. Cancellation must be checked before any fallback.
func (s *summaryPrefix) try(ctx context.Context, req compaction.Request, persisted string, n int, ratio float64) string {
	if s == nil || !s.turn.canUseSummaryPrefix() || ctx.Err() != nil || s.model == nil || n <= 0 || n > len(s.messages) {
		return ""
	}
	p := s.turn.p
	if s.model.ModelID() != p.ModelID || !(strings.HasSuffix(s.model.Provider(), ".chat") || strings.HasSuffix(s.model.Provider(), ".responses")) {
		return ""
	}
	opts := runnerProviderOptions(p)
	for _, o := range opts {
		if o == nil {
			continue
		}
		for _, k := range []string{
			"model", "stream", "instructions", "previousResponseId", "previous_response_id", "conversation",
			"contextManagement", "context_management", "tools", "tool_choice", "messages", "input",
			"max_tokens", "max_completion_tokens", "max_output_tokens", "maxCompletionTokens", "maxOutputTokens", "toolChoice",
		} {
			if o.Has(k) {
				return ""
			}
		}
	}
	instruction := req.Instructions + "\n\nUse only the preceding messages as the conversation. Do not continue the task or call tools."
	if req.PreviousSummary != "" {
		instruction += " The leading context summary is the previous note. Merge the subsequent messages into it and ignore archive metadata."
	}
	instruction += "\n" + persisted + compaction.IdentifierChecklist(req.Transcript)
	tokens, ok := prefixTokens(s.messages[:n])
	if !ok {
		return ""
	}
	system, err := json.Marshal(s.system)
	if err != nil || s.system == nil {
		return ""
	}
	tokens += estimateTextTokens(instruction) + estimateTextTokens(string(system)) + estimateTextTokens(string(p.ProviderOptions)) + 256
	// Build a schema-only catalog. Never pass Execute, validation callbacks,
	// repair, input hooks or hosted tools to the summarizer, even on a relay
	// that ignores tool_choice.
	tools := ai.NewToolSet()
	for _, def := range p.Tools {
		if s.active != nil && !slices.Contains(s.active, def.Name) {
			continue
		}
		if def.Type == "provider" {
			return ""
		}
		tools.Add(def.Name, toolSchema(def))
		tokens += estimateTextTokens(def.Description) + len(def.InputSchema)/3 + len(def.ProviderOptions)/3 + 32
	}
	out := summaryOutputCap
	limits := []*float64{p.CompactOutputLimit, p.MaxOutputTokens}
	if sm := s.turn.summaryModel; sm != nil {
		limits = append(limits, sm.MaxOutputTokens)
	}
	for _, limit := range limits {
		if limit != nil && *limit > 0 {
			out = min(out, int(*limit))
		}
	}
	if out <= 0 || !(float64(tokens)*math.Max(1, ratio)+float64(out) < *p.ContextWindow) {
		return ""
	}
	tid := p.ThreadID
	model := s.turn.r.UsageTracking(s.model, "tool", p.ProviderID+":"+p.ModelID, &tid)
	headers := turnHeaders(p)
	headers["x-alma-timeout-ms"], headers["x-alma-retry-attempts"] = summaryRequestTimeoutMs, "0"
	callCtx, cancel := context.WithTimeout(context.WithValue(ctx, prefixCallKey{}, true), 5*time.Minute)
	defer cancel()
	res := ai.StreamText(callCtx, ai.StreamTextOptions{
		Model: model, PromptOptions: ai.PromptOptions{Instructions: s.system, Messages: append(s.messages[:n:n], ai.UserMessage(instruction)), AllowSystemInMessages: true},
		Headers: headers, ProviderOptions: opts, Tools: tools, ToolChoice: &ai.ToolChoice{Type: "none"}, MaxRetries: intp(0),
		CallSettings: ai.CallSettings{MaxOutputTokens: &out},
	})
	for part := range res.FullStream() {
		if part.Type == "error" || part.Type == "abort" || strings.HasPrefix(part.Type, "tool-") {
			return ""
		}
	}
	finish, err := res.FinishReason()
	if err != nil || finish != "stop" || callCtx.Err() != nil {
		return ""
	}
	text, err := res.Text()
	body, _ := compaction.ExtractSummaryBody(text)
	if err != nil || !compaction.UsablePrefixCheckpoint(body) {
		return ""
	}
	return closeGaps(context.WithValue(ctx, summaryOutputCapKey{}, out), model, body, req.GapSource(), req.PreviousSummary)
}
