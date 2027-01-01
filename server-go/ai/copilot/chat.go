package copilot

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/openaicompat"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

// ChatModel is the fork's OpenAICompatibleChatLanguageModel.
type ChatModel struct {
	modelID string
	cfg     config
}

var _ provider.LanguageModel = (*ChatModel)(nil)

// Provider implements provider.LanguageModel.
func (m *ChatModel) Provider() string { return m.cfg.provider }

// ModelID implements provider.LanguageModel.
func (m *ChatModel) ModelID() string { return m.modelID }

// SupportedURLs implements provider.LanguageModel (none: the fork sets no
// supportedUrls).
func (m *ChatModel) SupportedURLs(context.Context) map[string][]*regexp.Regexp {
	return map[string][]*regexp.Regexp{}
}

func (m *ChatModel) optionsName() string {
	return strings.TrimSpace(strings.Split(m.cfg.provider, ".")[0])
}

// chatOptionKeys is openaiCompatibleProviderOptions.shape.
var chatOptionKeys = map[string]string{"user": "string", "reasoningEffort": "string", "textVerbosity": "string", "thinking_budget": "number"}

// parseChatOptions is parseProviderOptions(openaiCompatibleProviderOptions)
// for one provider key, merged into out (Object.assign).
func parseChatOptions(po provider.ProviderOptions, name string, out map[string]any) error {
	o := po.Get(name)
	if o == nil {
		return nil
	}
	for k, typ := range chatOptionKeys {
		v, ok := o.Get(k)
		if !ok || jsjson.IsUndefined(v) {
			continue
		}
		valid := false
		switch typ {
		case "string":
			_, valid = v.(string)
		case "number":
			_, valid = v.(float64)
		}
		if !valid {
			return provider.InvalidArgumentError("providerOptions", "invalid "+name+" provider options")
		}
		out[k] = v
	}
	return nil
}

func optOrUndef(o map[string]any, k string) any {
	if v, ok := o[k]; ok {
		return v
	}
	return jsjson.Undefined
}

func (m *ChatModel) getArgs(opts provider.CallOptions) (*jsjson.Object, []provider.Warning, error) {
	warnings := []provider.Warning{}
	name := m.optionsName()
	co := map[string]any{}
	if err := parseChatOptions(opts.ProviderOptions, "copilot", co); err != nil {
		return nil, nil, err
	}
	if err := parseChatOptions(opts.ProviderOptions, name, co); err != nil {
		return nil, nil, err
	}
	if opts.TopK != nil {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "topK"})
	}
	rf := opts.ResponseFormat
	if rf != nil && rf.Type == "json" && rf.Schema != nil {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "responseFormat", Details: "JSON response format schema is only supported with structuredOutputs"})
	}
	tools, toolChoice, toolWarnings, err := prepareChatTools(opts.Tools, opts.ToolChoice)
	if err != nil {
		return nil, nil, err
	}
	var responseFormat any = jsjson.Undefined
	if rf != nil && rf.Type == "json" {
		responseFormat = jsjson.Obj("type", "json_object")
	}
	var stop any = jsjson.Undefined
	if opts.StopSequences != nil {
		stop = opts.StopSequences
	}
	args := providerutils.ObjU(
		"model", m.modelID,
		"user", optOrUndef(co, "user"),
		"max_tokens", providerutils.OrUndef(opts.MaxOutputTokens),
		"temperature", providerutils.OrUndef(opts.Temperature),
		"top_p", providerutils.OrUndef(opts.TopP),
		"frequency_penalty", providerutils.OrUndef(opts.FrequencyPenalty),
		"presence_penalty", providerutils.OrUndef(opts.PresencePenalty),
		"response_format", responseFormat,
		"stop", stop,
		"seed", providerutils.OrUndef(opts.Seed),
	)
	if extra := opts.ProviderOptions.Get(name); extra != nil {
		for _, k := range extra.Keys() {
			if _, known := chatOptionKeys[k]; known {
				continue
			}
			v, _ := extra.Get(k)
			args.Set(k, v)
		}
	}
	msgs, err := convertChatMessages(opts.Prompt)
	if err != nil {
		return nil, nil, err
	}
	args.Set("reasoning_effort", optOrUndef(co, "reasoningEffort"))
	args.Set("verbosity", optOrUndef(co, "textVerbosity"))
	args.Set("messages", msgs)
	args.Set("tools", tools)
	args.Set("tool_choice", toolChoice)
	args.Set("thinking_budget", optOrUndef(co, "thinking_budget"))
	return args, append(warnings, toolWarnings...), nil
}

// prepareChatTools is chat/openai-compatible-prepare-tools.ts.
func prepareChatTools(tools []provider.Tool, choice *provider.ToolChoice) (any, any, []provider.Warning, error) {
	warnings := []provider.Warning{}
	if len(tools) == 0 {
		return jsjson.Undefined, jsjson.Undefined, warnings, nil
	}
	out := []any{}
	for _, t := range tools {
		if t.Type == "provider" {
			warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "tool type: provider"})
			continue
		}
		var params any = jsjson.Undefined
		if t.InputSchema != nil {
			params = t.InputSchema
		}
		out = append(out, providerutils.ObjU("type", "function", "function",
			providerutils.ObjU("name", t.Name, "description", providerutils.OrUndef(t.Description), "parameters", params)))
	}
	if choice == nil {
		return out, jsjson.Undefined, warnings, nil
	}
	switch choice.Type {
	case "auto", "none", "required":
		return out, choice.Type, warnings, nil
	case "tool":
		return out, jsjson.Obj("type", "function", "function", jsjson.Obj("name", choice.ToolName)), warnings, nil
	}
	return nil, nil, nil, provider.NewUnsupportedFunctionalityError("tool choice type: "+choice.Type, "")
}

// stripChatUsage is openaiCompatibleTokenUsageSchema's output.
func stripChatUsage(u any) any {
	if robj(u) == nil {
		return u
	}
	o := pick(u, "prompt_tokens", "completion_tokens", "total_tokens", "prompt_tokens_details", "completion_tokens_details").(*jsjson.Object)
	if d, ok := o.Get("prompt_tokens_details"); ok && robj(d) != nil {
		o.Set("prompt_tokens_details", pick(d, "cached_tokens"))
	}
	if d, ok := o.Get("completion_tokens_details"); ok && robj(d) != nil {
		o.Set("completion_tokens_details", pick(d, "reasoning_tokens", "accepted_prediction_tokens", "rejected_prediction_tokens"))
	}
	return o
}

func predictionTokens(pm provider.ProviderMetadata, key string, details any) {
	target := pm[key]
	if target == nil {
		target = jsjson.NewObject()
		pm[key] = target
	}
	if v := rget(details, "accepted_prediction_tokens"); v != nil {
		target.Set("acceptedPredictionTokens", v)
	}
	if v := rget(details, "rejected_prediction_tokens"); v != nil {
		target.Set("rejectedPredictionTokens", v)
	}
}

// DoGenerate implements provider.LanguageModel.
func (m *ChatModel) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	args, warnings, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	r, err := post(ctx, m.cfg, "/chat/completions", opts, args)
	if err != nil {
		return nil, err
	}
	var discard json.RawMessage
	raw, err := providerutils.ReadJSONResponse(r.resp, r.url, args, &discard)
	if err != nil {
		return nil, err
	}
	choices := rarr(rget(raw, "choices"))
	if len(choices) == 0 {
		return nil, provider.NewError("TypeError", "Cannot read properties of undefined (reading 'message')", nil)
	}
	choice := choices[0]
	msg := rget(choice, "message")
	opaque := ""
	if o := rstr(rget(msg, "reasoning_opaque")); o != nil {
		opaque = *o
	}
	content := []provider.Content{}
	if t := rstr(rget(msg, "content")); t != nil && *t != "" {
		content = append(content, provider.Content{Type: provider.ContentText, Text: *t, ProviderMetadata: copilotPM(opaque)})
	}
	if t := rstr(rget(msg, "reasoning_text")); t != nil && *t != "" {
		content = append(content, provider.Content{Type: provider.ContentReasoning, Text: *t, ProviderMetadata: copilotPM(opaque)})
	}
	for _, tc := range rarr(rget(msg, "tool_calls")) {
		id := rstr(rget(tc, "id"))
		callID := ""
		if id != nil {
			callID = *id
		} else {
			callID = m.cfg.genID()
		}
		fn := rget(tc, "function")
		content = append(content, provider.Content{
			Type: provider.StreamToolCall, ToolCallID: callID,
			ToolName: deref(rstr(rget(fn, "name"))), Input: deref(rstr(rget(fn, "arguments"))),
			ProviderMetadata: copilotPM(opaque),
		})
	}
	name := m.optionsName()
	pm := provider.ProviderMetadata{name: jsjson.NewObject()}
	usage := stripChatUsage(rget(raw, "usage"))
	predictionTokens(pm, name, rget(usage, "completion_tokens_details"))
	fr := rstr(rget(choice, "finish_reason"))
	var rawUsage any
	if !rnull(usage) {
		rawUsage = usage
	}
	return &provider.GenerateResult{
		Content:      content,
		FinishReason: provider.FinishReason{Unified: openaicompat.MapFinishReason(fr).Unified, Raw: deref(fr)},
		Usage: provider.Usage{
			InputTokens: provider.InputTokens{
				Total:     rint(rget(usage, "prompt_tokens")),
				CacheRead: rint(rpath(usage, "prompt_tokens_details", "cached_tokens")),
			},
			OutputTokens: provider.OutputTokens{
				Total:     rint(rget(usage, "completion_tokens")),
				Reasoning: rint(rpath(usage, "completion_tokens_details", "reasoning_tokens")),
			},
			Raw: rawUsage,
		},
		ProviderMetadata: pm,
		Request:          &provider.RequestInfo{Body: jsjson.MarshalString(args)},
		Response: &provider.ResponseInfo{
			ID: deref(rstr(rget(raw, "id"))), ModelID: deref(rstr(rget(raw, "model"))),
			Timestamp: timestamp(rnum(rget(raw, "created"))), Headers: r.headers, Body: raw,
		},
		Warnings: warnings,
	}, nil
}

type streamCall struct {
	id, name, args string
	finished       bool
}

// DoStream implements provider.LanguageModel.
func (m *ChatModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	args, warnings, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	body := args.Clone()
	body.Set("stream", true)
	body.Set("stream_options", jsjson.Undefined)
	r, err := post(ctx, m.cfg, "/chat/completions", opts, body)
	if err != nil {
		return nil, err
	}
	name := m.optionsName()
	seq := func(yield func(provider.StreamPart) bool) {
		defer r.resp.Body.Close()
		var buf []provider.StreamPart
		emit := func(p provider.StreamPart) { buf = append(buf, p) }
		drain := func() bool {
			for _, p := range buf {
				if !yield(p) {
					return false
				}
			}
			buf = buf[:0]
			return true
		}
		// fail is a throw inside the TS transform: the stream errors.
		fail := func(err error) {
			emit(provider.StreamPart{Type: provider.StreamError, Error: err})
			drain()
		}
		calls := map[int]*streamCall{}
		finish := provider.FinishReason{Unified: provider.FinishOther}
		var promptTokens, completionTokens, totalTokens, reasoningTokens, cachedTokens *int
		var accepted, rejected any
		first, activeReasoning, activeText := true, false, false
		opaque := ""
		emit(provider.StreamPart{Type: provider.StreamStreamStart, Warnings: warnings})
		for ev := range providerutils.ParseJSONEventStream[json.RawMessage](r.resp.Body) {
			if opts.IncludeRawChunks {
				emit(provider.StreamPart{Type: provider.StreamRaw, RawValue: ev.RawValue})
			}
			if ev.Err != nil {
				finish = provider.FinishReason{Unified: provider.FinishError}
				emit(provider.StreamPart{Type: provider.StreamError, Error: ev.Err})
				if !drain() {
					return
				}
				continue
			}
			v := ev.RawValue
			if _, isArr := rget(v, "choices").([]any); !isArr {
				finish = provider.FinishReason{Unified: provider.FinishError}
				if msg := rstr(rpath(v, "error", "message")); msg != nil {
					emit(provider.StreamPart{Type: provider.StreamError, Error: *msg})
				} else {
					emit(provider.StreamPart{Type: provider.StreamError, Error: &provider.TypeValidationError{Value: v}})
				}
				if !drain() {
					return
				}
				continue
			}
			if first {
				first = false
				emit(provider.StreamPart{Type: provider.StreamResponseMetadata, ID: deref(rstr(rget(v, "id"))), ModelID: deref(rstr(rget(v, "model"))), Timestamp: timestamp(rnum(rget(v, "created")))})
			}
			if u := rget(v, "usage"); !rnull(u) {
				promptTokens = rint(rget(u, "prompt_tokens"))
				completionTokens = rint(rget(u, "completion_tokens"))
				totalTokens = rint(rget(u, "total_tokens"))
				cd := rget(u, "completion_tokens_details")
				if x := rint(rget(cd, "reasoning_tokens")); x != nil {
					reasoningTokens = x
				}
				if x := rget(cd, "accepted_prediction_tokens"); x != nil {
					accepted = x
				}
				if x := rget(cd, "rejected_prediction_tokens"); x != nil {
					rejected = x
				}
				if x := rint(rpath(u, "prompt_tokens_details", "cached_tokens")); x != nil {
					cachedTokens = x
				}
			}
			choice := rarr(rget(v, "choices"))
			var c0 any
			if len(choice) > 0 {
				c0 = choice[0]
			}
			if fr := rstr(rget(c0, "finish_reason")); fr != nil {
				finish = provider.FinishReason{Unified: openaicompat.MapFinishReason(fr).Unified, Raw: *fr}
			}
			delta := rget(c0, "delta")
			if rnull(delta) {
				if !drain() {
					return
				}
				continue
			}
			if o := rstr(rget(delta, "reasoning_opaque")); o != nil && *o != "" {
				if opaque != "" {
					fail(provider.NewInvalidResponseDataError(pick(delta, "role", "content", "reasoning_text", "reasoning_opaque", "tool_calls"),
						"Multiple reasoning_opaque values received in a single response. Only one thinking part per response is supported."))
					return
				}
				opaque = *o
			}
			if rc := rstr(rget(delta, "reasoning_text")); rc != nil && *rc != "" {
				if !activeReasoning {
					emit(provider.StreamPart{Type: provider.StreamReasoningStart, ID: "reasoning-0"})
					activeReasoning = true
				}
				emit(provider.StreamPart{Type: provider.StreamReasoningDelta, ID: "reasoning-0", Delta: *rc})
			}
			if t := rstr(rget(delta, "content")); t != nil && *t != "" {
				if activeReasoning && !activeText {
					emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0", ProviderMetadata: copilotPM(opaque)})
					activeReasoning = false
				}
				if !activeText {
					emit(provider.StreamPart{Type: provider.StreamTextStart, ID: "txt-0", ProviderMetadata: copilotPM(opaque)})
					activeText = true
				}
				emit(provider.StreamPart{Type: provider.StreamTextDelta, ID: "txt-0", Delta: *t})
			}
			// !rnull → len > 0: a delta that serializes an empty "tool_calls": []
			// is not null, and ending reasoning there split one thought into a
			// part per token. (GitHub: #851)
			if tcs := rget(delta, "tool_calls"); !rnull(tcs) && len(rarr(tcs)) > 0 {
				if activeReasoning {
					emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0", ProviderMetadata: copilotPM(opaque)})
					activeReasoning = false
				}
				for _, tcd := range rarr(tcs) {
					idx := 0
					if n := rint(rget(tcd, "index")); n != nil {
						idx = *n
					}
					fn := rget(tcd, "function")
					argDelta := rstr(rget(fn, "arguments"))
					tc := calls[idx]
					if tc == nil {
						id := rstr(rget(tcd, "id"))
						if id == nil {
							fail(provider.NewInvalidResponseDataError(tcd, "Expected 'id' to be a string."))
							return
						}
						fname := rstr(rget(fn, "name"))
						if fname == nil {
							fail(provider.NewInvalidResponseDataError(tcd, "Expected 'function.name' to be a string."))
							return
						}
						emit(provider.StreamPart{Type: provider.StreamToolInputStart, ID: *id, ToolName: *fname})
						tc = &streamCall{id: *id, name: *fname, args: deref(argDelta)}
						calls[idx] = tc
						if tc.args != "" {
							emit(provider.StreamPart{Type: provider.StreamToolInputDelta, ID: tc.id, Delta: tc.args})
						}
						if providerutils.IsParsableJSON(tc.args) {
							emit(provider.StreamPart{Type: provider.StreamToolInputEnd, ID: tc.id})
							emit(provider.StreamPart{Type: provider.StreamToolCall, ToolCallID: tc.id, ToolName: tc.name, Input: tc.args, ProviderMetadata: copilotPM(opaque)})
							tc.finished = true
						}
						continue
					}
					if tc.finished {
						continue
					}
					if argDelta != nil {
						tc.args += *argDelta
					}
					emit(provider.StreamPart{Type: provider.StreamToolInputDelta, ID: tc.id, Delta: deref(argDelta)})
					if providerutils.IsParsableJSON(tc.args) {
						emit(provider.StreamPart{Type: provider.StreamToolInputEnd, ID: tc.id})
						emit(provider.StreamPart{Type: provider.StreamToolCall, ToolCallID: tc.id, ToolName: tc.name, Input: tc.args, ProviderMetadata: copilotPM(opaque)})
						tc.finished = true
					}
				}
			}
			if !drain() {
				return
			}
		}
		if activeReasoning {
			emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0", ProviderMetadata: copilotPM(opaque)})
		}
		if activeText {
			emit(provider.StreamPart{Type: provider.StreamTextEnd, ID: "txt-0"})
		}
		idxs := make([]int, 0, len(calls))
		for i := range calls {
			idxs = append(idxs, i)
		}
		sort.Ints(idxs)
		for _, i := range idxs {
			tc := calls[i]
			if tc.finished {
				continue
			}
			emit(provider.StreamPart{Type: provider.StreamToolInputEnd, ID: tc.id})
			emit(provider.StreamPart{Type: provider.StreamToolCall, ToolCallID: tc.id, ToolName: tc.name, Input: tc.args})
		}
		pm := provider.ProviderMetadata{name: jsjson.NewObject()}
		if opaque != "" {
			pm["copilot"] = jsjson.Obj("reasoningOpaque", opaque)
		}
		predictionTokens(pm, name, jsjson.Obj("accepted_prediction_tokens", accepted, "rejected_prediction_tokens", rejected))
		var noCache *int
		if promptTokens != nil && cachedTokens != nil {
			noCache = provider.Int(*promptTokens - *cachedTokens)
		}
		u := provider.Usage{
			InputTokens:  provider.InputTokens{Total: promptTokens, NoCache: noCache, CacheRead: cachedTokens},
			OutputTokens: provider.OutputTokens{Total: completionTokens, Reasoning: reasoningTokens},
			Raw:          jsjson.Obj("prompt_tokens", intOrNull(promptTokens), "completion_tokens", intOrNull(completionTokens), "total_tokens", intOrNull(totalTokens)),
		}
		emit(provider.StreamPart{Type: provider.StreamFinish, FinishReason: &finish, Usage: &u, ProviderMetadata: pm})
		drain()
	}
	return &provider.StreamResult{Stream: seq, Request: &provider.RequestInfo{Body: body}, Response: &provider.ResponseInfo{Headers: r.headers}}, nil
}
