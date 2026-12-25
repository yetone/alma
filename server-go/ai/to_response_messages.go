package ai

import (
	"sort"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// toJSONValue maps a Go value onto what JSON.stringify would see: errors
// become {} (JS Error has no enumerable own properties).
func toJSONValue(v any) any {
	if v == nil || jsjson.IsUndefined(v) {
		return nil
	}
	if _, ok := v.(error); ok {
		return jsjson.NewObject()
	}
	return v
}

// createToolModelOutput mirrors createToolModelOutput.
func createToolModelOutput(toolCallID string, input, output any, tool *Tool, errorMode string) (provider.ToolResultOutput, error) {
	switch errorMode {
	case "text":
		return provider.ToolResultOutput{Type: "error-text", Value: provider.GetErrorMessage(output)}, nil
	case "json":
		return provider.ToolResultOutput{Type: "error-json", Value: toJSONValue(output)}, nil
	}
	if tool != nil && tool.ToModelOutput != nil {
		return tool.ToModelOutput(ToModelOutputOptions{ToolCallID: toolCallID, Input: input, Output: output})
	}
	if s, ok := output.(string); ok {
		return provider.ToolResultOutput{Type: "text", Value: s}, nil
	}
	return provider.ToolResultOutput{Type: "json", Value: toJSONValue(output)}, nil
}

// toResponseMessages mirrors toResponseMessages.
func toResponseMessages(content []StreamPart, tools *ToolSet) ([]ModelMessage, error) {
	var msgs []ModelMessage
	order := map[string]int{}
	var ac []ModelPart
	for _, p := range content {
		if p.Type == "source" {
			continue
		}
		if (p.Type == "tool-result" || p.Type == "tool-error") && !provider.IsTrue(p.ProviderExecuted) {
			continue
		}
		if p.Type == "text" && p.Text == "" {
			continue
		}
		switch p.Type {
		case "text", "reasoning":
			ac = append(ac, ModelPart{Type: p.Type, Text: p.Text, ProviderOptions: p.ProviderMetadata})
		case "custom":
			ac = append(ac, ModelPart{Type: "custom", Kind: p.Kind, ProviderOptions: p.ProviderMetadata})
		case "file", "reasoning-file":
			ac = append(ac, ModelPart{Type: p.Type, Data: p.File.Base64, MediaType: p.File.MediaType, ProviderOptions: p.ProviderMetadata})
		case "tool-call":
			if _, ok := order[p.ToolCallID]; !ok {
				order[p.ToolCallID] = len(order)
			}
			input := p.Input
			rawInput := p.RawInput
			if p.Invalid {
				rawInput = ""
				if !isJSObject(input) {
					input = jsjson.NewObject()
				}
			}
			ac = append(ac, ModelPart{Type: "tool-call", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: input,
				RawInput: rawInput, ProviderExecuted: p.ProviderExecuted, ProviderOptions: p.ProviderMetadata})
		case "tool-result", "tool-error":
			out, mode := p.Output, "none"
			if p.Type == "tool-error" {
				out, mode = p.Error, "json"
			}
			o, err := createToolModelOutput(p.ToolCallID, p.Input, out, tools.Get(p.ToolName), mode)
			if err != nil {
				return nil, err
			}
			ac = append(ac, ModelPart{Type: "tool-result", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Output: &o,
				ProviderOptions: p.ProviderMetadata})
		case "tool-approval-request":
			ac = append(ac, ModelPart{Type: "tool-approval-request", ApprovalID: p.ApprovalID, ToolCallID: p.ToolCall.ToolCallID,
				IsAutomatic: p.IsAutomatic, Signature: p.Signature})
		}
	}
	if len(ac) > 0 {
		msgs = append(msgs, ModelMessage{Role: "assistant", Parts: ac})
	}
	var tc []ModelPart
	for _, p := range content {
		switch p.Type {
		case "tool-approval-response":
			tc = append(tc, ModelPart{Type: "tool-approval-response", ApprovalID: p.ApprovalID, Approved: provider.IsTrue(p.Approved),
				Reason: p.Reason, ProviderExecuted: p.ProviderExecuted})
			if p.Approved != nil && !*p.Approved {
				tc = append(tc, ModelPart{Type: "tool-result", ToolCallID: p.ToolCall.ToolCallID, ToolName: p.ToolCall.ToolName,
					Output: &provider.ToolResultOutput{Type: "execution-denied", Reason: p.Reason}})
			}
		case "tool-result", "tool-error":
			if provider.IsTrue(p.ProviderExecuted) {
				continue
			}
			out, mode := p.Output, "none"
			if p.Type == "tool-error" {
				out, mode = p.Error, "text"
			}
			o, err := createToolModelOutput(p.ToolCallID, p.Input, out, tools.Get(p.ToolName), mode)
			if err != nil {
				return nil, err
			}
			tc = append(tc, ModelPart{Type: "tool-result", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Output: &o,
				ProviderOptions: p.ProviderMetadata})
		}
	}
	if len(tc) > 0 {
		msgs = append(msgs, ModelMessage{Role: "tool", Parts: sortToolResults(tc, order)})
	}
	return msgs, nil
}

func isJSObject(v any) bool {
	switch v.(type) {
	case nil, *jsjson.Object, []any, map[string]any:
		return true // typeof null === 'object'
	}
	return false
}

func sortToolResults(parts []ModelPart, order map[string]int) []ModelPart {
	type ix struct {
		p ModelPart
		i int
	}
	var rs []ix
	for _, p := range parts {
		if p.Type == "tool-result" {
			rs = append(rs, ix{p, len(rs)})
		}
	}
	sort.SliceStable(rs, func(a, b int) bool {
		ao, aok := order[rs[a].p.ToolCallID]
		bo, bok := order[rs[b].p.ToolCallID]
		switch {
		case !aok && !bok:
			return rs[a].i < rs[b].i
		case !aok:
			return false
		case !bok:
			return true
		}
		if ao != bo {
			return ao < bo
		}
		return rs[a].i < rs[b].i
	})
	out := make([]ModelPart, len(parts))
	k := 0
	for i, p := range parts {
		if p.Type == "tool-result" {
			out[i] = rs[k].p
			k++
		} else {
			out[i] = p
		}
	}
	return out
}

// StopCondition decides whether the multi-step loop stops.
type StopCondition func(steps []*StepResult) bool

// IsStepCount stops after n steps.
func IsStepCount(n int) StopCondition { return func(s []*StepResult) bool { return len(s) == n } }

// StepCountIs is the ai v5 alias of IsStepCount.
func StepCountIs(n int) StopCondition { return IsStepCount(n) }

// IsLoopFinished never stops.
func IsLoopFinished() StopCondition { return func([]*StepResult) bool { return false } }

// HasToolCall stops when the last step called one of the named tools.
func HasToolCall(names ...string) StopCondition {
	return func(s []*StepResult) bool {
		if len(s) == 0 {
			return false
		}
		for _, tc := range s[len(s)-1].ToolCalls() {
			for _, n := range names {
				if tc.ToolName == n {
					return true
				}
			}
		}
		return false
	}
}

func isStopConditionMet(conds []StopCondition, steps []*StepResult) bool {
	met := false
	for _, c := range conds {
		if c(steps) {
			met = true
		}
	}
	return met
}
