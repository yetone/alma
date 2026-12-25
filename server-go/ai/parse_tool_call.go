package ai

import (
	"context"
	"errors"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// RepairToolCallOptions is passed to a RepairToolCallFunc.
type RepairToolCallOptions struct {
	Ctx          context.Context
	ToolCall     provider.StreamPart // type tool-call
	Tools        *ToolSet
	InputSchema  func(toolName string) any
	Instructions *Instructions
	Messages     []ModelMessage
	Error        error // NoSuchToolError or InvalidToolInputError
}

// RepairToolCallFunc is experimental_repairToolCall; a nil result means
// the call is not repaired.
type RepairToolCallFunc func(opts RepairToolCallOptions) (*provider.StreamPart, error)

func safeParseJSON(text string) (any, error) {
	v, err := jsjson.DecodeString(text)
	if err != nil {
		return nil, &provider.JSONParseError{Text: text, Cause: err}
	}
	return v, nil
}

// parseToolCall mirrors parseToolCall: it never fails, invalid calls come
// back with Invalid set.
func parseToolCall(ctx context.Context, tc provider.StreamPart, tools *ToolSet, repair RepairToolCallFunc,
	instructions *Instructions, messages []ModelMessage) StreamPart {
	out, err := func() (StreamPart, error) {
		if tools == nil {
			if provider.IsTrue(tc.ProviderExecuted) && provider.IsTrue(tc.Dynamic) {
				return parseProviderExecutedDynamic(tc)
			}
			return StreamPart{}, &NoSuchToolError{ToolName: tc.ToolName}
		}
		p, err := doParseToolCall(tc, tools)
		if err == nil {
			return p, nil
		}
		var nst *NoSuchToolError
		var iti *InvalidToolInputError
		if repair == nil || !(errors.As(err, &nst) || errors.As(err, &iti)) {
			return StreamPart{}, err
		}
		repaired, rerr := repair(RepairToolCallOptions{
			Ctx: ctx, ToolCall: tc, Tools: tools,
			InputSchema: func(name string) any {
				if t := tools.Get(name); t != nil {
					return t.InputSchema.JSONSchemaValue()
				}
				return (*Schema)(nil).JSONSchemaValue()
			},
			Instructions: instructions, Messages: messages, Error: err,
		})
		if rerr != nil {
			return StreamPart{}, &ToolCallRepairError{Cause: rerr, OriginalError: err}
		}
		if repaired == nil {
			return StreamPart{}, err
		}
		return doParseToolCall(*repaired, tools)
	}()
	if err == nil {
		return out
	}
	var input any = tc.Input
	if v, perr := safeParseJSON(tc.Input); perr == nil {
		input = v
	}
	tool := tools.Get(tc.ToolName)
	p := StreamPart{Type: "tool-call", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: input,
		Dynamic: provider.Bool(true), Invalid: true, Error: err, ProviderExecuted: tc.ProviderExecuted,
		ProviderMetadata: tc.ProviderMetadata}
	if tool != nil {
		p.Title = tool.Title
		p.ToolMetadata = tool.Metadata
	}
	return p
}

func parseProviderExecutedDynamic(tc provider.StreamPart) (StreamPart, error) {
	var v any = jsjson.NewObject()
	if strings.TrimSpace(tc.Input) != "" {
		pv, err := safeParseJSON(tc.Input)
		if err != nil {
			return StreamPart{}, &InvalidToolInputError{ToolName: tc.ToolName, ToolInput: tc.Input, Cause: err}
		}
		v = pv
	}
	return StreamPart{Type: "tool-call", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: v,
		ProviderExecuted: provider.Bool(true), Dynamic: provider.Bool(true), ProviderMetadata: tc.ProviderMetadata}, nil
}

func doParseToolCall(tc provider.StreamPart, tools *ToolSet) (StreamPart, error) {
	tool := tools.Get(tc.ToolName)
	if tool == nil {
		if provider.IsTrue(tc.ProviderExecuted) && provider.IsTrue(tc.Dynamic) {
			return parseProviderExecutedDynamic(tc)
		}
		return StreamPart{}, &NoSuchToolError{ToolName: tc.ToolName, AvailableTools: nonNil(tools.Names())}
	}
	var value any
	var err error
	if strings.TrimSpace(tc.Input) == "" {
		value, err = tool.InputSchema.ValidateValue(jsjson.NewObject())
	} else {
		value, err = safeParseJSON(tc.Input)
		if err == nil {
			value, err = tool.InputSchema.ValidateValue(value)
		}
	}
	if err != nil {
		return StreamPart{}, &InvalidToolInputError{ToolName: tc.ToolName, ToolInput: tc.Input, Cause: err}
	}
	p := StreamPart{Type: "tool-call", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: value,
		ProviderExecuted: tc.ProviderExecuted, ProviderMetadata: tc.ProviderMetadata, ToolMetadata: tool.Metadata,
		Title: tool.Title}
	if strings.TrimSpace(tc.Input) != "" {
		p.RawInput = tc.Input
	}
	if tool.IsDynamic() {
		p.Dynamic = provider.Bool(true)
	}
	return p, nil
}
