package turns

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
)

// Per-request pruning of stale tool results and tool-call inputs.
//
// Mid-turn compaction (compaction.go / internal/compaction) only runs when the
// context crosses the auto-compact threshold. Between two compactions every
// historical tool result is re-sent verbatim on every step, which is where
// most of the prompt budget goes in long tool-heavy turns: in a measured Alma
// thread 82.8% of all characters were tool results (343k of 414k), and most of
// them were outputs the model never needs to read again. Tool-call arguments
// are re-sent on every step too (16.0% of the same turn; 262k chars of tool
// inputs in the full thread, of which 173k — 66.0% — is older than the last
// six calls).
//
// pruneStaleToolResults and pruneStaleToolInputs keep the most recent tool
// results / tool-call inputs intact and replace older, large ones with a short
// fixed placeholder, mirroring Anthropic's context editing
// (context_management.clear_tool_uses_20250919 and clear_tool_inputs) and
// Claude Code's clearing of old tool results. The other three knobs of that
// API are here too:
//
//   - trigger: only start pruning once the prompt reaches a share of the
//     model's context window. The share defaults to half of the auto-compact
//     threshold from the settings row (threshold 80% → 0.4, threshold 40% →
//     0.2), so pruning runs before compaction would;
//     ALMA_TOOL_PRUNE_TRIGGER_RATIO overrides it (0 = always). Measured on the
//     un-pruned list, which only grows within a turn, so once on it stays on
//     and the cached prefix does not flip-flop.
//   - clear_at_least: skip the edit when it would free fewer than N tokens
//     (ALMA_TOOL_PRUNE_CLEAR_AT_LEAST_TOKENS, default 0).
//   - exclude_tools: comma-separated tool names that are never pruned
//     (ALMA_TOOL_PRUNE_EXCLUDE_TOOLS, default none).
//
// Both rewrites are pure functions of the message list — no hidden state — so
// they are idempotent: running them twice yields the same messages. When the
// model appends a new tool result, only the one result at the keep boundary
// moves from verbatim to placeholder; everything before it stays byte-identical,
// so the provider's cached prompt prefix survives.
const (
	// toolPruneKeepRecent is how many of the most recent tool results (and,
	// separately, tool-call inputs) stay verbatim.
	toolPruneKeepRecent = 6
	// toolPruneMinChars is the minimum size of a tool output/input to be
	// worth replacing. Smaller ones are left alone: the placeholder has a
	// fixed cost and covering a tiny part saves nothing.
	toolPruneMinChars = 400
	// toolPruneTriggerRatio is the share of the context window at which
	// pruning starts (Anthropic's trigger.input_tokens, as a ratio because
	// Alma knows the window).
	toolPruneTriggerRatio = 0.5
	// toolPruneCharsPerToken turns the char counts here into the token unit
	// clear_at_least and the trigger use.
	toolPruneCharsPerToken = 4
)

// toolPrunePolicy is the tunable half of the pruning (Anthropic's trigger,
// keep, clear_at_least, exclude_tools). The zero value is not valid: build it
// with defaultToolPrunePolicy.
type toolPrunePolicy struct {
	KeepRecent         int
	MinChars           int
	ClearAtLeastTokens int
	TriggerRatio       float64
	ExcludeTools       map[string]bool
}

func defaultToolPrunePolicy() toolPrunePolicy {
	return toolPrunePolicy{
		KeepRecent:   toolPruneKeepRecent,
		MinChars:     toolPruneMinChars,
		TriggerRatio: toolPruneTriggerRatio,
	}
}

// toolPruneTriggerRatioFromSettings derives the trigger from the auto-compact
// threshold (percent of the context window; 80 when unset): pruning starts at
// half of it, so old results are cleared before compaction would fire.
func toolPruneTriggerRatioFromSettings(settings json.RawMessage) float64 {
	threshold := 80.0
	if len(settings) > 0 {
		var s struct {
			Threshold *float64 `json:"threshold"`
		}
		if json.Unmarshal(settings, &s) == nil && s.Threshold != nil && *s.Threshold > 0 {
			threshold = *s.Threshold
		}
	}
	return threshold / 100 / 2
}

// toolPrunePolicyFromSettings reads the optional knobs from the environment.
// Unset or malformed values keep the default (the trigger falls back to half
// the auto-compact threshold given by the settings row).
func toolPrunePolicyFromSettings(settings json.RawMessage) toolPrunePolicy {
	pol := defaultToolPrunePolicy()
	pol.TriggerRatio = toolPruneTriggerRatioFromSettings(settings)
	if v := strings.TrimSpace(os.Getenv("ALMA_TOOL_PRUNE_TRIGGER_RATIO")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			pol.TriggerRatio = f
		}
	}
	if v := strings.TrimSpace(os.Getenv("ALMA_TOOL_PRUNE_CLEAR_AT_LEAST_TOKENS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pol.ClearAtLeastTokens = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("ALMA_TOOL_PRUNE_EXCLUDE_TOOLS")); v != "" {
		pol.ExcludeTools = map[string]bool{}
		for _, name := range strings.Split(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				pol.ExcludeTools[name] = true
			}
		}
	}
	return pol
}

// estimateMessagesTokens is the token estimate of a message list, the same
// char-based estimate compaction uses.
func estimateMessagesTokens(messages []ai.ModelMessage) int {
	b, err := json.Marshal(messages)
	if err != nil {
		return 0
	}
	return acpsession.EstimateTokens(string(b))
}

// triggered reports whether the prompt is big enough for pruning to be worth
// it. fixedTokens is the part of the prompt that is not in messages (system
// prompt + active tool definitions) — the same quantity the thread metadata
// reports as fixedOverheadTokens. A ratio <= 0, or an unknown window, means
// always on.
func (pol toolPrunePolicy) triggered(messages []ai.ModelMessage, contextWindow float64, fixedTokens int) bool {
	if pol.TriggerRatio <= 0 || contextWindow <= 0 {
		return true
	}
	return float64(estimateMessagesTokens(messages)+fixedTokens) >= pol.TriggerRatio*contextWindow
}

// toolPruneNote is the placeholder that replaces a pruned tool result. It only
// depends on the tool name and the original size, so it is reproducible from
// the message list alone.
func toolPruneNote(toolName string, chars int) string {
	if toolName == "" {
		toolName = "tool"
	}
	return fmt.Sprintf("[Older %s output elided to save context: %d chars. Run the tool again for a current result.]", toolName, chars)
}

// toolResultText returns the textual payload of a tool-result output. Only
// string outputs are prunable; structured content (arrays, provider shapes)
// is left untouched to keep the rewrite safe.
func toolResultText(out *provider.ToolResultOutput) (string, bool) {
	if out == nil {
		return "", false
	}
	if s, ok := out.Value.(string); ok {
		return s, true
	}
	return "", false
}

// toolInputNote is the placeholder input that replaces a pruned tool call
// (Anthropic's context editing calls the same idea clear_tool_inputs). It is a
// valid JSON object for every provider.
func toolInputNote(chars int) map[string]any {
	return map[string]any{
		"_elided": fmt.Sprintf("older tool input elided to save context: %d chars", chars),
	}
}

// toolInputSize is the JSON size of a tool-call input, the same unit the
// provider will serialize.
func toolInputSize(input any) int {
	b, err := json.Marshal(input)
	if err != nil {
		return 0
	}
	return len(b)
}

type toolPartLoc struct{ msg, part int }

// pruneStaleToolParts is the shared rewrite: collect every part matched by
// match, keep the last pol.KeepRecent, and replace older ones whose
// size(part) >= pol.MinChars via replace. Parts of an excluded tool are left
// alone. It returns a new slice and the chars saved; the input is not
// modified. When nothing is eligible it returns the input slice unchanged so
// callers can detect "no change".
func pruneStaleToolParts(messages []ai.ModelMessage, pol toolPrunePolicy, match func(*ai.ModelPart) bool, size func(*ai.ModelPart) int, replace func(*ai.ModelPart, int)) ([]ai.ModelMessage, int) {
	var locs []toolPartLoc
	for i := range messages {
		for j := range messages[i].Parts {
			if match(&messages[i].Parts[j]) {
				locs = append(locs, toolPartLoc{msg: i, part: j})
			}
		}
	}
	if len(locs) <= pol.KeepRecent {
		return messages, 0
	}
	cutoff := len(locs) - pol.KeepRecent

	var out []ai.ModelMessage
	copiedParts := map[int]bool{}
	saved := 0
	for _, l := range locs[:cutoff] {
		part := &messages[l.msg].Parts[l.part]
		if pol.ExcludeTools[part.ToolName] {
			continue
		}
		n := size(part)
		if n < pol.MinChars {
			continue
		}
		if out == nil {
			out = append([]ai.ModelMessage(nil), messages...)
		}
		if !copiedParts[l.msg] {
			out[l.msg].Parts = append([]ai.ModelPart(nil), messages[l.msg].Parts...)
			copiedParts[l.msg] = true
		}
		replace(&out[l.msg].Parts[l.part], n)
		saved += n - size(&out[l.msg].Parts[l.part])
	}
	if out == nil {
		return messages, 0
	}
	return out, saved
}

// pruneStaleToolResults rewrites the messages so that all but the most recent
// tool-result parts are replaced by a short placeholder.
func pruneStaleToolResults(messages []ai.ModelMessage) []ai.ModelMessage {
	out, _ := pruneStaleToolResultsWith(messages, defaultToolPrunePolicy())
	return out
}

func pruneStaleToolResultsWith(messages []ai.ModelMessage, pol toolPrunePolicy) ([]ai.ModelMessage, int) {
	return pruneStaleToolParts(messages, pol,
		func(p *ai.ModelPart) bool { return p.Type == "tool-result" && p.Output != nil },
		func(p *ai.ModelPart) int {
			text, ok := toolResultText(p.Output)
			if !ok {
				return 0
			}
			return len(text)
		},
		func(p *ai.ModelPart, n int) {
			replacement := *p.Output
			replacement.Type = "text"
			replacement.Value = toolPruneNote(p.ToolName, n)
			p.Output = &replacement
		})
}

// pruneStaleToolInputs keeps the most recent tool-call inputs verbatim and
// replaces older, large ones with a short map. It is the input-side
// counterpart of pruneStaleToolResults: same policy, same pure-function /
// idempotent guarantee.
func pruneStaleToolInputs(messages []ai.ModelMessage) []ai.ModelMessage {
	out, _ := pruneStaleToolInputsWith(messages, defaultToolPrunePolicy())
	return out
}

func pruneStaleToolInputsWith(messages []ai.ModelMessage, pol toolPrunePolicy) ([]ai.ModelMessage, int) {
	return pruneStaleToolParts(messages, pol,
		func(p *ai.ModelPart) bool { return p.Type == "tool-call" && p.Input != nil },
		func(p *ai.ModelPart) int { return toolInputSize(p.Input) },
		func(p *ai.ModelPart, n int) { p.Input = toolInputNote(n) })
}

// pruneStaleToolContext is the single entry the turn runner calls: it applies
// both prunes under the policy and enforces clear_at_least over the combined
// saving (Anthropic's clear_at_least counts the whole edit). When the saving
// is below the floor, the messages are returned unchanged.
func pruneStaleToolContext(messages []ai.ModelMessage, pol toolPrunePolicy) []ai.ModelMessage {
	out, saved := pruneStaleToolResultsWith(messages, pol)
	next, savedInputs := pruneStaleToolInputsWith(out, pol)
	saved += savedInputs
	if pol.ClearAtLeastTokens > 0 && saved/toolPruneCharsPerToken < pol.ClearAtLeastTokens {
		return messages
	}
	return next
}
