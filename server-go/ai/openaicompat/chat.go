package openaicompat

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

// ChatModel is OpenAICompatibleChatLanguageModel.
type ChatModel struct {
	modelID  string
	provider string
	cfg      Settings
	url      func(path string) string
	headers  func() map[string]string
	genID    providerutils.IDGenerator
}

var _ provider.LanguageModel = (*ChatModel)(nil)

// Provider implements provider.LanguageModel.
func (m *ChatModel) Provider() string { return m.provider }

// ModelID implements provider.LanguageModel.
func (m *ChatModel) ModelID() string { return m.modelID }

func (m *ChatModel) optionsName() string {
	return strings.TrimSpace(strings.Split(m.provider, ".")[0])
}

var camelRe = regexp.MustCompile(`[_-]([a-z])`)

// ToCamelCase mirrors toCamelCase.
func ToCamelCase(s string) string {
	return camelRe.ReplaceAllStringFunc(s, func(g string) string { return strings.ToUpper(g[1:]) })
}

var compatOptionKeys = map[string]bool{"user": true, "reasoningEffort": true, "textVerbosity": true, "strictJsonSchema": true}

type compatOptions struct {
	user, reasoningEffort, textVerbosity any
	strictJSONSchema                     any
}

func (m *ChatModel) getArgs(opts provider.CallOptions) (*jsjson.Object, []provider.Warning, string, error) {
	warnings := []provider.Warning{}
	po := opts.ProviderOptions
	name := m.optionsName()
	camel := ToCamelCase(name)
	if po.Get("openai-compatible") != nil {
		warnings = append(warnings, provider.Warning{Type: "deprecated", Setting: "providerOptions key 'openai-compatible'", Message: "Use 'openaiCompatible' instead."})
	}
	if camel != name && po.Get(name) != nil {
		warnings = append(warnings, provider.Warning{Type: "deprecated", Setting: "providerOptions key '" + name + "'", Message: "Use '" + camel + "' instead."})
	}
	co := compatOptions{user: jsjson.Undefined, reasoningEffort: jsjson.Undefined, textVerbosity: jsjson.Undefined, strictJSONSchema: jsjson.Undefined}
	for _, key := range []string{"openai-compatible", "openaiCompatible", name, camel} {
		o := po.Get(key)
		if o == nil {
			continue
		}
		if v, ok := o.Get("user"); ok {
			co.user = v
		}
		if v, ok := o.Get("reasoningEffort"); ok {
			co.reasoningEffort = v
		}
		if v, ok := o.Get("textVerbosity"); ok {
			co.textVerbosity = v
		}
		if v, ok := o.Get("strictJsonSchema"); ok {
			co.strictJSONSchema = v
		}
	}
	strict := co.strictJSONSchema
	if providerutils.RawIsNull(strict) {
		strict = true
	}
	if opts.TopK != nil {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "topK"})
	}
	rf := opts.ResponseFormat
	if rf != nil && rf.Type == "json" && rf.Schema != nil && !m.cfg.SupportsStructuredOutputs {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "responseFormat", Details: "JSON response format schema is only supported with structuredOutputs"})
	}
	tools, toolChoice, toolWarnings, err := prepareTools(opts.Tools, opts.ToolChoice)
	if err != nil {
		return nil, nil, "", err
	}
	metadataKey := name
	if camel != name && po.Get(camel) != nil {
		metadataKey = camel
	}
	var responseFormat any = jsjson.Undefined
	if rf != nil && rf.Type == "json" {
		if m.cfg.SupportsStructuredOutputs && rf.Schema != nil {
			n := rf.Name
			if n == "" {
				n = "response"
			}
			responseFormat = providerutils.ObjU("type", "json_schema", "json_schema",
				providerutils.ObjU("schema", rf.Schema, "strict", strict, "name", n, "description", providerutils.StrOrUndef(rf.Description)))
		} else {
			responseFormat = jsjson.Obj("type", "json_object")
		}
	}
	var stop any = jsjson.Undefined
	if opts.StopSequences != nil {
		stop = opts.StopSequences
	}
	args := providerutils.ObjU(
		"model", m.modelID,
		"user", co.user,
		"max_tokens", providerutils.OrUndef(opts.MaxOutputTokens),
		"temperature", providerutils.OrUndef(opts.Temperature),
		"top_p", providerutils.OrUndef(opts.TopP),
		"frequency_penalty", providerutils.OrUndef(opts.FrequencyPenalty),
		"presence_penalty", providerutils.OrUndef(opts.PresencePenalty),
		"response_format", responseFormat,
		"stop", stop,
		"seed", providerutils.OrUndef(opts.Seed),
	)
	extra := jsjson.NewObject()
	providerutils.Spread(extra, po.Get(name))
	providerutils.Spread(extra, po.Get(camel))
	for _, k := range extra.Keys() {
		if compatOptionKeys[k] {
			continue
		}
		v, _ := extra.Get(k)
		args.Set(k, v)
	}
	reasoningEffort := co.reasoningEffort
	if providerutils.RawIsNull(reasoningEffort) {
		reasoningEffort = jsjson.Undefined
		if providerutils.IsCustomReasoning(opts.Reasoning) && opts.Reasoning != "none" {
			reasoningEffort = opts.Reasoning
		}
	}
	msgs, err := convertMessages(opts.Prompt)
	if err != nil {
		return nil, nil, "", err
	}
	args.Set("reasoning_effort", reasoningEffort)
	args.Set("verbosity", co.textVerbosity)
	args.Set("messages", msgs)
	args.Set("tools", tools)
	args.Set("tool_choice", toolChoice)
	return args, append(warnings, toolWarnings...), metadataKey, nil
}

func (m *ChatModel) transform(args *jsjson.Object) *jsjson.Object {
	if m.cfg.TransformRequestBody != nil {
		if out := m.cfg.TransformRequestBody(args); out != nil {
			return out
		}
	}
	return args
}

// ErrorHandler parses {error:{message,type?,param?,code?}} bodies.
var ErrorHandler = providerutils.JSONErrorHandler(parseErrorBody, nil)

func parseErrorBody(body []byte) (any, string, bool) {
	v, err := jsjson.Decode(body)
	if err != nil {
		return nil, "", false
	}
	e := providerutils.RawGet(v, "error")
	msg, ok := providerutils.RawString(providerutils.RawGet(e, "message"))
	if !ok {
		return nil, "", false
	}
	return jsjson.Obj("error", stripError(e)), msg, true
}

func stripError(e any) any { return providerutils.RawPick(e, "message", "type", "param", "code") }

// MapFinishReason is mapOpenAICompatibleFinishReason.
func MapFinishReason(r *string) provider.FinishReason {
	if r == nil {
		return provider.FinishReason{Unified: provider.FinishOther}
	}
	u := provider.FinishOther
	switch *r {
	case "stop":
		u = provider.FinishStop
	case "length":
		u = provider.FinishLength
	case "content_filter":
		u = provider.FinishContentFilter
	case "function_call", "tool_calls":
		u = provider.FinishToolCalls
	}
	return provider.FinishReason{Unified: u, Raw: *r}
}

// StripUsage applies the usage schema (nested detail objects keep only the
// known keys).
func StripUsage(u any) any {
	o, ok := u.(*jsjson.Object)
	if !ok || o == nil {
		return u
	}
	c := o.Clone()
	if d, ok := c.Get("prompt_tokens_details"); ok {
		c.Set("prompt_tokens_details", providerutils.RawPick(d, "cached_tokens"))
	}
	if d, ok := c.Get("completion_tokens_details"); ok {
		c.Set("completion_tokens_details", providerutils.RawPick(d, "reasoning_tokens", "accepted_prediction_tokens", "rejected_prediction_tokens"))
	}
	return c
}

// ConvertUsage is convertOpenAICompatibleChatUsage over a raw usage value.
func ConvertUsage(u any) provider.Usage {
	if providerutils.RawIsNull(u) {
		return provider.Usage{}
	}
	or0 := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	prompt := or0(providerutils.RawInt(providerutils.RawGet(u, "prompt_tokens")))
	completion := or0(providerutils.RawInt(providerutils.RawGet(u, "completion_tokens")))
	cached := or0(providerutils.RawInt(providerutils.RawPath(u, "prompt_tokens_details", "cached_tokens")))
	reasoning := or0(providerutils.RawInt(providerutils.RawPath(u, "completion_tokens_details", "reasoning_tokens")))
	return provider.Usage{
		InputTokens:  provider.InputTokens{Total: provider.Int(prompt), NoCache: provider.Int(prompt - cached), CacheRead: provider.Int(cached)},
		OutputTokens: provider.OutputTokens{Total: provider.Int(completion), Text: provider.Int(completion - reasoning), Reasoning: provider.Int(reasoning)},
		Raw:          u,
	}
}

func (m *ChatModel) convertUsage(u any) provider.Usage {
	if m.cfg.ConvertUsage != nil {
		return m.cfg.ConvertUsage(u)
	}
	return ConvertUsage(u)
}

func timestamp(created *float64) *time.Time {
	if created == nil {
		return nil
	}
	t := time.UnixMilli(int64(*created * 1000)).UTC()
	return &t
}

type toolCallResp struct {
	ID       *string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent *providerutils.ToolCallExtraContent `json:"extra_content"`
}

// OpenAI-compatible gateways can send a string or ordered text and reasoning
// blocks in both message.content and delta.content.
type chatContent []provider.Content

func (c *chatContent) UnmarshalJSON(data []byte) error {
	*c = nil
	if data[0] != '[' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		if text != "" {
			*c = append(*c, provider.Content{Type: provider.ContentText, Text: text})
		}
		return nil
	}
	parts, err := jsjson.Decode(data)
	if err != nil {
		return err
	}
	for _, part := range parts.([]any) {
		kind, _ := providerutils.RawGet(part, "type").(string)
		text, _ := providerutils.RawGet(part, "text").(string)
		switch kind {
		case provider.ContentText:
		case provider.ContentReasoning:
			if text == "" {
				summary, _ := providerutils.RawGet(part, "summary").([]any)
				var b strings.Builder
				for _, item := range summary {
					if providerutils.RawGet(item, "type") == "summary_text" {
						t, _ := providerutils.RawGet(item, "text").(string)
						b.WriteString(t)
					}
				}
				text = b.String()
			}
		default:
			continue
		}
		if text != "" {
			*c = append(*c, provider.Content{Type: kind, Text: text})
		}
	}
	return nil
}

type chatResponse struct {
	ID      *string  `json:"id"`
	Created *float64 `json:"created"`
	Model   *string  `json:"model"`
	Choices []struct {
		Message struct {
			Content          chatContent    `json:"content"`
			ReasoningContent *string        `json:"reasoning_content"`
			Reasoning        *string        `json:"reasoning"`
			ToolCalls        []toolCallResp `json:"tool_calls"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func (m *ChatModel) post(ctx context.Context, opts provider.CallOptions, body *jsjson.Object) (*providerutilsResp, error) {
	url := m.url("/chat/completions")
	resp, headers, err := providerutils.PostJSON(ctx, providerutils.PostJSONOptions{
		URL: url, Headers: providerutils.CombineHeaders(m.headers(), opts.Headers), Body: body,
		Fetch: m.cfg.Fetch, OnError: ErrorHandler,
	})
	if err != nil {
		return nil, err
	}
	return &providerutilsResp{resp: resp, headers: headers, url: url}, nil
}

// DoGenerate implements provider.LanguageModel.
func (m *ChatModel) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	args, warnings, metadataKey, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	body := m.transform(args)
	r, err := m.post(ctx, opts, body)
	if err != nil {
		return nil, err
	}
	var res chatResponse
	raw, err := providerutils.ReadJSONResponse(r.resp, r.url, body, &res)
	if err != nil {
		return nil, err
	}
	if len(res.Choices) == 0 {
		return nil, provider.NewError("AI_TypeValidationError", "Type validation failed: choices[0] is missing", nil)
	}
	choice := res.Choices[0]
	content := append([]provider.Content{}, choice.Message.Content...)
	reasoning := choice.Message.ReasoningContent
	if reasoning == nil {
		reasoning = choice.Message.Reasoning
	}
	if reasoning != nil && *reasoning != "" {
		content = append(content, provider.Content{Type: provider.ContentReasoning, Text: *reasoning})
	}
	for _, tc := range choice.Message.ToolCalls {
		id := ""
		if tc.ID != nil {
			id = *tc.ID
		} else {
			id = m.genID()
		}
		c := provider.Content{Type: provider.StreamToolCall, ToolCallID: id, ToolName: tc.Function.Name, Input: tc.Function.Arguments}
		if sig := tc.ExtraContent.ThoughtSignature(); sig != "" {
			c.ProviderMetadata = provider.ProviderMetadata{metadataKey: jsjson.Obj("thoughtSignature", sig)}
		}
		content = append(content, c)
	}
	pm := provider.ProviderMetadata{metadataKey: jsjson.NewObject()}
	if m.cfg.MetadataExtractor != nil {
		for k, v := range m.cfg.MetadataExtractor.ExtractMetadata(raw) {
			pm[k] = v
		}
	}
	usage := providerutils.RawGet(raw, "usage")
	addPredictionTokens(pm, metadataKey, usage)
	return &provider.GenerateResult{
		Content:          content,
		FinishReason:     MapFinishReason(choice.FinishReason),
		Usage:            m.convertUsage(StripUsage(usage)),
		ProviderMetadata: pm,
		Request:          &provider.RequestInfo{Body: jsjson.MarshalString(body)},
		Response: &provider.ResponseInfo{
			ID: deref(res.ID), ModelID: deref(res.Model), Timestamp: timestamp(res.Created),
			Headers: r.headers, Body: raw,
		},
		Warnings: warnings,
	}, nil
}

func addPredictionTokens(pm provider.ProviderMetadata, key string, usage any) {
	d := providerutils.RawGet(usage, "completion_tokens_details")
	target := pm[key]
	if target == nil {
		target = jsjson.NewObject()
		pm[key] = target
	}
	if v := providerutils.RawGet(d, "accepted_prediction_tokens"); v != nil {
		target.Set("acceptedPredictionTokens", v)
	}
	if v := providerutils.RawGet(d, "rejected_prediction_tokens"); v != nil {
		target.Set("rejectedPredictionTokens", v)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type chunkDelta struct {
	Content          chatContent                   `json:"content"`
	ReasoningContent *string                       `json:"reasoning_content"`
	Reasoning        *string                       `json:"reasoning"`
	ToolCalls        []providerutils.ToolCallDelta `json:"tool_calls"`
}

type chatChunk struct {
	ID      *string  `json:"id"`
	Created *float64 `json:"created"`
	Model   *string  `json:"model"`
	Choices []struct {
		Delta        *chunkDelta `json:"delta"`
		FinishReason *string     `json:"finish_reason"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
}

// DoStream implements provider.LanguageModel.
func (m *ChatModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	args, warnings, metadataKey, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	sargs := args.Clone()
	sargs.Set("stream", true)
	if m.cfg.IncludeUsage {
		sargs.Set("stream_options", jsjson.Obj("include_usage", true))
	} else {
		sargs.Set("stream_options", jsjson.Undefined)
	}
	body := m.transform(sargs)
	var extractor StreamMetadataExtractor
	if m.cfg.MetadataExtractor != nil {
		extractor = m.cfg.MetadataExtractor.CreateStreamExtractor()
	}
	r, err := m.post(ctx, opts, body)
	if err != nil {
		return nil, err
	}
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
		tracker := &providerutils.StreamingToolCallTracker{
			Emit: emit, GenerateID: m.genID,
			ExtractMetadata: func(d providerutils.ToolCallDelta) provider.ProviderMetadata {
				if sig := d.ExtraContent.ThoughtSignature(); sig != "" {
					return provider.ProviderMetadata{metadataKey: jsjson.Obj("thoughtSignature", sig)}
				}
				return nil
			},
		}
		type pendingCall struct {
			id    *string
			args  string
			extra *providerutils.ToolCallExtraContent
		}
		pending := map[int]*pendingCall{}
		var pendingOrder []int
		forwarded := map[int]bool{}
		processToolCall := func(d providerutils.ToolCallDelta) error {
			if d.Index == nil || forwarded[*d.Index] {
				return tracker.ProcessDelta(d)
			}
			idx := *d.Index
			p := pending[idx]
			if p == nil {
				p = &pendingCall{id: d.ID, extra: d.ExtraContent}
				pending[idx] = p
				pendingOrder = append(pendingOrder, idx)
			} else {
				if (p.id == nil || *p.id == "") && d.ID != nil && *d.ID != "" {
					p.id = d.ID
				}
				if p.extra == nil && d.ExtraContent != nil {
					p.extra = d.ExtraContent
				}
			}
			if d.Function != nil && d.Function.Arguments != nil {
				p.args += *d.Function.Arguments
			}
			if d.Function != nil && d.Function.Name != nil && *d.Function.Name != "" {
				a := p.args
				fwd := providerutils.ToolCallDelta{Index: provider.Int(idx), ID: p.id, Function: &providerutils.ToolCallDeltaFunction{Name: d.Function.Name, Arguments: &a}, ExtraContent: p.extra}
				err := tracker.ProcessDelta(fwd)
				delete(pending, idx)
				for i, x := range pendingOrder {
					if x == idx {
						pendingOrder = append(pendingOrder[:i:i], pendingOrder[i+1:]...)
						break
					}
				}
				forwarded[idx] = true
				return err
			}
			return nil
		}
		finish := provider.FinishReason{Unified: provider.FinishOther}
		var usage any
		first, activeReasoning, activeText := true, false, false
		emit(provider.StreamPart{Type: provider.StreamStreamStart, Warnings: warnings})
		for ev := range providerutils.ParseJSONEventStream[chatChunk](r.resp.Body) {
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
			if extractor != nil {
				extractor.ProcessChunk(ev.RawValue)
			}
			if o, ok := ev.RawValue.(*jsjson.Object); ok && o.Has("error") {
				finish = provider.FinishReason{Unified: provider.FinishError}
				e, _ := o.Get("error")
				if _, hasChoices := o.Get("choices"); !hasChoices {
					e = stripError(e)
				}
				emit(provider.StreamPart{Type: provider.StreamError, Error: e})
				if !drain() {
					return
				}
				continue
			}
			v := ev.Value
			if first {
				first = false
				emit(provider.StreamPart{Type: provider.StreamResponseMetadata, ID: deref(v.ID), ModelID: deref(v.Model), Timestamp: timestamp(v.Created)})
			}
			if u := providerutils.RawGet(ev.RawValue, "usage"); u != nil {
				usage = u
			}
			if len(v.Choices) > 0 {
				choice := v.Choices[0]
				if choice.FinishReason != nil {
					finish = MapFinishReason(choice.FinishReason)
				}
				if d := choice.Delta; d != nil {
					rc := d.ReasoningContent
					if rc == nil {
						rc = d.Reasoning
					}
					emitReasoning := func(text string) {
						if !activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningStart, ID: "reasoning-0"})
							activeReasoning = true
						}
						emit(provider.StreamPart{Type: provider.StreamReasoningDelta, ID: "reasoning-0", Delta: text})
					}
					if rc != nil && *rc != "" {
						emitReasoning(*rc)
					}
					for _, part := range d.Content {
						if part.Type == provider.ContentReasoning {
							emitReasoning(part.Text)
							continue
						}
						if activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0"})
							activeReasoning = false
						}
						if !activeText {
							emit(provider.StreamPart{Type: provider.StreamTextStart, ID: "txt-0"})
							activeText = true
						}
						emit(provider.StreamPart{Type: provider.StreamTextDelta, ID: "txt-0", Delta: part.Text})
					}
					if d.ToolCalls != nil {
						if activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0"})
							activeReasoning = false
						}
						for _, tc := range d.ToolCalls {
							if err := processToolCall(tc); err != nil {
								// TS errors the whole stream here.
								emit(provider.StreamPart{Type: provider.StreamError, Error: err})
								drain()
								return
							}
						}
					}
				}
			}
			if !drain() {
				return
			}
		}
		if activeReasoning {
			emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0"})
		}
		if activeText {
			emit(provider.StreamPart{Type: provider.StreamTextEnd, ID: "txt-0"})
		}
		for _, idx := range pendingOrder {
			p := pending[idx]
			a := p.args
			if err := tracker.ProcessDelta(providerutils.ToolCallDelta{Index: provider.Int(idx), ID: p.id, Function: &providerutils.ToolCallDeltaFunction{Arguments: &a}}); err != nil {
				emit(provider.StreamPart{Type: provider.StreamError, Error: err})
				drain()
				return
			}
		}
		tracker.Flush()
		pm := provider.ProviderMetadata{metadataKey: jsjson.NewObject()}
		if extractor != nil {
			for k, v := range extractor.BuildMetadata() {
				pm[k] = v
			}
		}
		stripped := StripUsage(usage)
		addPredictionTokens(pm, metadataKey, stripped)
		u := m.convertUsage(stripped)
		emit(provider.StreamPart{Type: provider.StreamFinish, FinishReason: &finish, Usage: &u, ProviderMetadata: pm})
		drain()
	}
	return &provider.StreamResult{Stream: seq, Request: &provider.RequestInfo{Body: body}, Response: &provider.ResponseInfo{Headers: r.headers}}, nil
}
