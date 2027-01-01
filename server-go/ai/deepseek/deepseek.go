// Package deepseek ports @ai-sdk/deepseek 3.0.11 (createDeepSeek and the
// DeepSeek chat model).
package deepseek

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/openaicompat"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

// Version is the @ai-sdk/deepseek version mirrored here.
const Version = "3.0.11"

// DefaultBaseURL is the DeepSeek API base URL.
const DefaultBaseURL = "https://api.deepseek.com"

// Settings are the createDeepSeek options.
type Settings struct {
	// APIKey; nil reads DEEPSEEK_API_KEY.
	APIKey  *string
	BaseURL string
	Headers map[string]string
	Fetch   providerutils.FetchFunc
	// Getenv looks up environment variables (default os.LookupEnv).
	Getenv func(string) (string, bool)
	// GenerateID makes ids for tool calls without one.
	GenerateID providerutils.IDGenerator
	// UserImages sends a user message's images as OpenAI-compatible
	// image_url parts. Alma's own addition: @ai-sdk/deepseek (false) keeps
	// only the text, so an image pasted for a DeepSeek model the user
	// marked as seeing images was dropped without a word. (Discord: 琪露诺)
	UserImages bool
}

// Provider is the createDeepSeek result.
type Provider struct {
	s       Settings
	baseURL string
}

// New is createDeepSeek.
func New(s Settings) *Provider {
	b := s.BaseURL
	if b == "" {
		b = DefaultBaseURL
	}
	if s.Getenv == nil {
		s.Getenv = os.LookupEnv
	}
	if s.GenerateID == nil {
		s.GenerateID = providerutils.GenerateID
	}
	return &Provider{s: s, baseURL: providerutils.WithoutTrailingSlash(b)}
}

func (p *Provider) headers() (map[string]string, error) {
	key, err := providerutils.LoadAPIKey(p.s.APIKey, "DEEPSEEK_API_KEY", "apiKey", "DeepSeek API key", p.s.Getenv)
	if err != nil {
		return nil, err
	}
	h := map[string]string{"Authorization": "Bearer " + key}
	h = providerutils.CombineHeaders(h, p.s.Headers)
	return providerutils.WithUserAgentSuffix(h, "ai-sdk/deepseek/"+Version), nil
}

// LanguageModel returns the chat model (provider(modelId)).
func (p *Provider) LanguageModel(modelID string) provider.LanguageModel { return p.Chat(modelID) }

// Chat returns a DeepSeek chat model.
func (p *Provider) Chat(modelID string) *ChatModel {
	return &ChatModel{modelID: modelID, p: p}
}

// ChatModel is DeepSeekChatLanguageModel.
type ChatModel struct {
	modelID string
	p       *Provider
}

var _ provider.LanguageModel = (*ChatModel)(nil)

// Provider implements provider.LanguageModel.
func (m *ChatModel) Provider() string { return "deepseek.chat" }

// ModelID implements provider.LanguageModel.
func (m *ChatModel) ModelID() string { return m.modelID }

// SupportedURLs implements provider.LanguageModel (none).
func (m *ChatModel) SupportedURLs(context.Context) map[string][]*regexp.Regexp {
	return map[string][]*regexp.Regexp{}
}

const optionsName = "deepseek"

func convertMessages(prompt provider.Prompt, rf *provider.ResponseFormat, modelID string, userImages bool) ([]any, []provider.Warning) {
	isV4 := strings.Contains(modelID, "deepseek-v4")
	msgs := []any{}
	warnings := []provider.Warning{}
	if rf != nil && rf.Type == "json" {
		if rf.Schema == nil {
			msgs = append(msgs, jsjson.Obj("role", "system", "content", "Return JSON."))
		} else {
			msgs = append(msgs, jsjson.Obj("role", "system", "content", "Return JSON that conforms to the following schema: "+jsjson.MarshalString(rf.Schema)))
			warnings = append(warnings, provider.Warning{Type: "compatibility", Feature: "responseFormat JSON schema", Details: "JSON response schema is injected into the system message."})
		}
	}
	lastUser := -1
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role == provider.RoleUser {
			lastUser = i
			break
		}
	}
	for index, m := range prompt {
		switch m.Role {
		case provider.RoleSystem:
			msgs = append(msgs, jsjson.Obj("role", "system", "content", m.System))
		case provider.RoleUser:
			// With UserImages a message with images goes out in the
			// OpenAI-compatible parts form; one without keeps the plain
			// string, as @ai-sdk/deepseek sends every user message.
			text := ""
			var parts []any
			hasImage := false
			for _, p := range m.Content {
				switch {
				case p.Type == provider.PartText:
					text += p.Text
					parts = append(parts, jsjson.Obj("type", "text", "text", p.Text))
				case userImages && p.Type == provider.PartFile && providerutils.TopLevelMediaType(p.MediaType) == "image" &&
					(p.Data.Type == "url" || p.Data.Type == "data"):
					u := p.Data.URL
					if p.Data.Type == "data" {
						mt, err := providerutils.ResolveFullMediaType(p)
						if err != nil {
							warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "user message image: " + err.Error()})
							continue
						}
						u = "data:" + mt + ";base64," + p.Data.Data
					}
					parts = append(parts, jsjson.Obj("type", "image_url", "image_url", jsjson.Obj("url", u)))
					hasImage = true
				default:
					warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "user message part type: " + p.Type})
				}
			}
			if hasImage {
				msgs = append(msgs, jsjson.Obj("role", "user", "content", parts))
			} else {
				msgs = append(msgs, jsjson.Obj("role", "user", "content", text))
			}
		case provider.RoleAssistant:
			text := ""
			var reasoning *string
			var calls []any
			for _, p := range m.Content {
				switch p.Type {
				case provider.PartText:
					text += p.Text
				case provider.PartReasoning:
					if index <= lastUser && !isV4 {
						continue
					}
					if reasoning == nil {
						r := p.Text
						reasoning = &r
					} else {
						*reasoning += p.Text
					}
				case provider.PartToolCall:
					calls = append(calls, jsjson.Obj("id", p.ToolCallID, "type", "function",
						"function", jsjson.Obj("name", p.ToolName, "arguments", jsjson.MarshalString(p.Input))))
				}
			}
			var rc any = jsjson.Undefined
			if reasoning != nil {
				rc = *reasoning
			} else if isV4 {
				rc = ""
			}
			var tc any = jsjson.Undefined
			if len(calls) > 0 {
				tc = calls
			}
			msgs = append(msgs, providerutils.ObjU("role", "assistant", "content", text, "reasoning_content", rc, "tool_calls", tc))
		case provider.RoleTool:
			for _, p := range m.Content {
				if p.Type == provider.PartToolApprovalResponse {
					continue
				}
				msgs = append(msgs, providerutils.ObjU("role", "tool", "tool_call_id", p.ToolCallID, "content", openaicompat.ToolOutputContent(p.Output, "Tool call execution denied.")))
			}
		default:
			warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "message role: " + m.Role})
		}
	}
	return msgs, warnings
}

func prepareTools(tools []provider.Tool, choice *provider.ToolChoice) (any, any, []provider.Warning) {
	warnings := []provider.Warning{}
	if tools == nil {
		return jsjson.Undefined, jsjson.Undefined, warnings
	}
	out := []any{}
	for _, t := range tools {
		if t.Type == "provider" {
			warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "provider-defined tool " + t.ID})
			continue
		}
		var params any = jsjson.Undefined
		if t.InputSchema != nil {
			params = t.InputSchema
		}
		fn := providerutils.ObjU("name", t.Name, "description", providerutils.OrUndef(t.Description), "parameters", params)
		if t.Strict != nil {
			fn.Set("strict", *t.Strict)
		}
		out = append(out, providerutils.ObjU("type", "function", "function", fn))
	}
	if choice == nil {
		return out, jsjson.Undefined, warnings
	}
	switch choice.Type {
	case "auto", "none", "required":
		return out, choice.Type, warnings
	case "tool":
		return out, jsjson.Obj("type", "function", "function", jsjson.Obj("name", choice.ToolName)), warnings
	}
	return out, jsjson.Undefined, append(warnings, provider.Warning{Type: "unsupported", Feature: "tool choice type: " + choice.Type})
}

func (m *ChatModel) getArgs(opts provider.CallOptions) (*jsjson.Object, []provider.Warning) {
	po := opts.ProviderOptions.Get(optionsName)
	msgs, warnings := convertMessages(opts.Prompt, opts.ResponseFormat, m.modelID, m.p.s.UserImages)
	if opts.TopK != nil {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "topK"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, provider.Warning{Type: "unsupported", Feature: "seed"})
	}
	tools, toolChoice, toolWarnings := prepareTools(opts.Tools, opts.ToolChoice)
	var thinking *jsjson.Object
	thinkingType := ""
	if t, _ := providerutils.RawGet(po, "thinking").(*jsjson.Object); t != nil {
		if s, ok := providerutils.RawString(providerutils.RawGet(t, "type")); ok {
			thinkingType = s
		}
	}
	if thinkingType != "" {
		thinking = jsjson.Obj("type", thinkingType)
	} else if providerutils.IsCustomReasoning(opts.Reasoning) {
		thinkingType = "enabled"
		if opts.Reasoning == "none" {
			thinkingType = "disabled"
		}
		thinking = jsjson.Obj("type", thinkingType)
	}
	var effort any
	if s, ok := providerutils.RawString(providerutils.RawGet(po, "reasoningEffort")); ok {
		effort = s
	} else if providerutils.IsCustomReasoning(opts.Reasoning) && opts.Reasoning != "none" {
		if e := providerutils.MapReasoningToProviderEffort(opts.Reasoning, map[string]string{
			"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "max",
		}, &warnings); e != "" {
			effort = e
		}
	}
	var responseFormat any = jsjson.Undefined
	if rf := opts.ResponseFormat; rf != nil && rf.Type == "json" {
		responseFormat = jsjson.Obj("type", "json_object")
	}
	var stop any = jsjson.Undefined
	if opts.StopSequences != nil {
		stop = opts.StopSequences
	}
	var th any = jsjson.Undefined
	if thinking != nil {
		th = thinking
	}
	args := providerutils.ObjU(
		"model", m.modelID,
		"max_tokens", providerutils.OrUndef(opts.MaxOutputTokens),
		"temperature", providerutils.OrUndef(opts.Temperature),
		"top_p", providerutils.OrUndef(opts.TopP),
		"frequency_penalty", providerutils.OrUndef(opts.FrequencyPenalty),
		"presence_penalty", providerutils.OrUndef(opts.PresencePenalty),
		"response_format", responseFormat,
		"stop", stop,
		"messages", msgs,
		"tools", tools,
		"tool_choice", toolChoice,
		"thinking", th,
	)
	if thinkingType != "disabled" && effort != nil {
		args.Set("reasoning_effort", effort)
	}
	return args, append(warnings, toolWarnings...)
}

// MapFinishReason is mapDeepSeekFinishReason.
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
	case "tool_calls":
		u = provider.FinishToolCalls
	case "insufficient_system_resource":
		u = provider.FinishError
	}
	return provider.FinishReason{Unified: u, Raw: *r}
}

// stripUsage applies the strict usage schema.
func stripUsage(u any) any {
	o, ok := u.(*jsjson.Object)
	if !ok || o == nil {
		return u
	}
	out := providerutils.RawPick(o, "prompt_tokens", "completion_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "total_tokens", "completion_tokens_details").(*jsjson.Object)
	if d, ok := out.Get("completion_tokens_details"); ok {
		out.Set("completion_tokens_details", providerutils.RawPick(d, "reasoning_tokens"))
	}
	return out
}

// ConvertUsage is convertDeepSeekUsage over a raw usage value.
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
	cached := or0(providerutils.RawInt(providerutils.RawGet(u, "prompt_cache_hit_tokens")))
	reasoning := or0(providerutils.RawInt(providerutils.RawPath(u, "completion_tokens_details", "reasoning_tokens")))
	return provider.Usage{
		InputTokens:  provider.InputTokens{Total: provider.Int(prompt), NoCache: provider.Int(prompt - cached), CacheRead: provider.Int(cached)},
		OutputTokens: provider.OutputTokens{Total: provider.Int(completion), Text: provider.Int(completion - reasoning), Reasoning: provider.Int(reasoning)},
		Raw:          u,
	}
}

var errorHandler = providerutils.JSONErrorHandler(func(body []byte) (any, string, bool) {
	v, err := jsjson.Decode(body)
	if err != nil {
		return nil, "", false
	}
	e := providerutils.RawGet(v, "error")
	msg, ok := providerutils.RawString(providerutils.RawGet(e, "message"))
	if !ok {
		return nil, "", false
	}
	return jsjson.Obj("error", providerutils.RawPick(e, "message", "type", "param", "code")), msg, true
}, nil)

type httpResult struct {
	resp    *http.Response
	headers map[string]string
	url     string
}

func (m *ChatModel) do(ctx context.Context, opts provider.CallOptions, body *jsjson.Object) (*httpResult, error) {
	h, err := m.p.headers()
	if err != nil {
		return nil, err
	}
	url := m.p.baseURL + "/chat/completions"
	resp, headers, err := providerutils.PostJSON(ctx, providerutils.PostJSONOptions{
		URL: url, Headers: providerutils.CombineHeaders(h, opts.Headers), Body: body, Fetch: m.p.s.Fetch, OnError: errorHandler,
	})
	if err != nil {
		return nil, err
	}
	return &httpResult{resp: resp, headers: headers, url: url}, nil
}

func timestamp(created *float64) *time.Time {
	if created == nil {
		return nil
	}
	t := time.UnixMilli(int64(*created * 1000)).UTC()
	return &t
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type chatResponse struct {
	ID      *string  `json:"id"`
	Created *float64 `json:"created"`
	Model   *string  `json:"model"`
	Choices []struct {
		Message struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			ToolCalls        []struct {
				ID       *string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func cacheMetadata(usage any, keepNull bool) *jsjson.Object {
	get := func(k string) any {
		o, ok := usage.(*jsjson.Object)
		if !ok || o == nil {
			return jsjson.Undefined
		}
		v, ok := o.Get(k)
		if !ok || (v == nil && !keepNull) {
			return jsjson.Undefined
		}
		return v
	}
	return providerutils.ObjU("promptCacheHitTokens", get("prompt_cache_hit_tokens"), "promptCacheMissTokens", get("prompt_cache_miss_tokens"))
}

// DoGenerate implements provider.LanguageModel.
func (m *ChatModel) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	args, warnings := m.getArgs(opts)
	r, err := m.do(ctx, opts, args)
	if err != nil {
		return nil, err
	}
	var res chatResponse
	raw, err := providerutils.ReadJSONResponse(r.resp, r.url, args, &res)
	if err != nil {
		return nil, err
	}
	if len(res.Choices) == 0 {
		return nil, provider.NewError("AI_TypeValidationError", "Type validation failed: choices[0] is missing", nil)
	}
	choice := res.Choices[0]
	content := []provider.Content{}
	if rc := choice.Message.ReasoningContent; rc != nil && *rc != "" {
		content = append(content, provider.Content{Type: provider.ContentReasoning, Text: *rc})
	}
	for _, tc := range choice.Message.ToolCalls {
		id := ""
		if tc.ID != nil {
			id = *tc.ID
		} else {
			id = m.p.s.GenerateID()
		}
		content = append(content, provider.Content{Type: provider.StreamToolCall, ToolCallID: id, ToolName: tc.Function.Name, Input: tc.Function.Arguments})
	}
	if t := choice.Message.Content; t != nil && *t != "" {
		content = append(content, provider.Content{Type: provider.ContentText, Text: *t})
	}
	usage := stripUsage(providerutils.RawGet(raw, "usage"))
	return &provider.GenerateResult{
		Content:          content,
		FinishReason:     MapFinishReason(choice.FinishReason),
		Usage:            ConvertUsage(usage),
		ProviderMetadata: provider.ProviderMetadata{optionsName: cacheMetadata(usage, true)},
		Request:          &provider.RequestInfo{Body: args},
		Response:         &provider.ResponseInfo{ID: deref(res.ID), ModelID: deref(res.Model), Timestamp: timestamp(res.Created), Headers: r.headers, Body: raw},
		Warnings:         warnings,
	}, nil
}

type chatChunk struct {
	ID      *string  `json:"id"`
	Created *float64 `json:"created"`
	Model   *string  `json:"model"`
	Choices []struct {
		Delta *struct {
			Content          *string                       `json:"content"`
			ReasoningContent *string                       `json:"reasoning_content"`
			ToolCalls        []providerutils.ToolCallDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// DoStream implements provider.LanguageModel.
func (m *ChatModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	args, warnings := m.getArgs(opts)
	body := args.Clone()
	body.Set("stream", true)
	body.Set("stream_options", jsjson.Obj("include_usage", true))
	r, err := m.do(ctx, opts, body)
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
		tracker := &providerutils.StreamingToolCallTracker{Emit: emit, GenerateID: m.p.s.GenerateID}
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
			if o, ok := ev.RawValue.(*jsjson.Object); ok && o.Has("error") && !o.Has("choices") {
				finish = provider.FinishReason{Unified: provider.FinishError}
				msg, _ := providerutils.RawString(providerutils.RawPath(o, "error", "message"))
				emit(provider.StreamPart{Type: provider.StreamError, Error: msg})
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
				usage = stripUsage(u)
			}
			if len(v.Choices) > 0 {
				choice := v.Choices[0]
				if choice.FinishReason != nil {
					finish = MapFinishReason(choice.FinishReason)
				}
				if d := choice.Delta; d != nil {
					if rc := d.ReasoningContent; rc != nil && *rc != "" {
						if !activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningStart, ID: "reasoning-0"})
							activeReasoning = true
						}
						emit(provider.StreamPart{Type: provider.StreamReasoningDelta, ID: "reasoning-0", Delta: *rc})
					}
					if d.Content != nil && *d.Content != "" {
						if !activeText {
							emit(provider.StreamPart{Type: provider.StreamTextStart, ID: "txt-0"})
							activeText = true
						}
						if activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0"})
							activeReasoning = false
						}
						emit(provider.StreamPart{Type: provider.StreamTextDelta, ID: "txt-0", Delta: *d.Content})
					}
					// len > 0, not != nil: a gateway that sends "tool_calls": [] on
					// every delta decodes to a non-nil empty slice, and ending
					// reasoning there split one thought into a part per token.
					// (GitHub: #851)
					if len(d.ToolCalls) > 0 {
						if activeReasoning {
							emit(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: "reasoning-0"})
							activeReasoning = false
						}
						for _, tc := range d.ToolCalls {
							if err := tracker.ProcessDelta(tc); err != nil {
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
		tracker.Flush()
		u := ConvertUsage(usage)
		emit(provider.StreamPart{Type: provider.StreamFinish, FinishReason: &finish, Usage: &u,
			ProviderMetadata: provider.ProviderMetadata{optionsName: cacheMetadata(usage, false)}})
		drain()
	}
	return &provider.StreamResult{Stream: seq, Request: &provider.RequestInfo{Body: body}, Response: &provider.ResponseInfo{Headers: r.headers}}, nil
}
