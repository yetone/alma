package ai

import (
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// Stream part types of streamText's fullStream (TextStreamPart) that are
// not language-model part types.
const (
	PartStart                = "start"
	PartFinish               = "finish"
	PartStartStep            = "start-step"
	PartFinishStep           = "finish-step"
	PartAbort                = "abort"
	PartError                = "error"
	PartToolResult           = "tool-result"
	PartToolError            = "tool-error"
	PartToolOutputDenied     = "tool-output-denied"
	PartToolApprovalRequest  = "tool-approval-request"
	PartToolApprovalResponse = "tool-approval-response"
)

// GeneratedFile is a generated file; JSON-rendered as {mediaType, base64}.
type GeneratedFile struct {
	Base64    string `json:"base64"`
	MediaType string `json:"mediaType"`
}

// Bytes decodes the file.
func (f *GeneratedFile) Bytes() []byte { return provider.DataFromBase64(f.Base64).Bytes() }

// RequestMetadata is LanguageModelRequestMetadata.
type RequestMetadata struct {
	Body     any            `json:"body,omitempty"`
	Messages []ModelMessage `json:"messages,omitempty"`
}

// ResponseMetadata is a step's response metadata.
type ResponseMetadata struct {
	ID        string
	Timestamp time.Time
	ModelID   string
	Headers   map[string]string
	Body      any
	// Messages is set on StepResult.Response only.
	Messages []ModelMessage
	hasMsgs  bool
}

// MarshalJSON renders the metadata like the JS object.
func (r ResponseMetadata) MarshalJSON() ([]byte, error) {
	o := jsjson.Obj("id", r.ID, "timestamp", r.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z"), "modelId", r.ModelID)
	if r.Headers != nil {
		o.Set("headers", r.Headers)
	}
	if r.Body != nil {
		o.Set("body", r.Body)
	}
	if r.hasMsgs {
		msgs := r.Messages
		if msgs == nil {
			msgs = []ModelMessage{}
		}
		o.Set("messages", msgs)
	}
	return o.MarshalJSON()
}

// Performance is StepResultPerformance (timings only; never golden-compared).
type Performance struct {
	StepTimeMs                     float64            `json:"stepTimeMs"`
	ToolExecutionMs                map[string]float64 `json:"toolExecutionMs"`
	ResponseTimeMs                 float64            `json:"responseTimeMs"`
	EffectiveOutputTokensPerSecond float64            `json:"effectiveOutputTokensPerSecond"`
	EffectiveTotalTokensPerSecond  float64            `json:"effectiveTotalTokensPerSecond"`
	TimeToFirstOutputMs            *float64           `json:"timeToFirstOutputMs,omitempty"`
	PeakOutputTokensPerSecond      *float64           `json:"peakOutputTokensPerSecond,omitempty"`
}

// StreamPart is the flat TextStreamPart union of streamText's fullStream
// (and the content parts of steps). Type selects the populated fields.
type StreamPart struct {
	Type string

	ID               string
	Text             string // text-delta / reasoning-delta / text / reasoning
	Delta            string // tool-input-delta
	ProviderMetadata provider.ProviderMetadata

	ToolCallID string
	ToolName   string
	Input      any
	// RawInput is a tool-call's arguments text exactly as the model emitted
	// it, before schema validation filled defaults or stripped keys. It is
	// only used to replay the call's arguments to the model; execution still
	// uses Input. Never serialized into stream parts or UI chunks.
	RawInput         string
	Output           any
	Error            any
	ProviderExecuted *bool
	Dynamic          *bool
	Invalid          bool
	Preliminary      bool
	Title            string
	ToolMetadata     *jsjson.Object

	ApprovalID  string
	ToolCall    *StreamPart
	Approved    *bool
	Reason      *string
	IsAutomatic *bool
	Signature   string

	File *GeneratedFile

	SourceType string
	URL        string
	MediaType  string
	Filename   string
	Kind       string

	Request  *RequestMetadata
	Warnings []provider.Warning

	FinishReason    string
	RawFinishReason string
	Usage           *Usage
	Performance     *Performance
	Response        *ResponseMetadata
	TotalUsage      *Usage

	RawValue any

	// internal step-pipeline fields (model-call-response-metadata,
	// tool-execution-end); never part of the public stream.
	timestamp  *time.Time
	modelID    string
	toolExecMs float64
}

// TextStreamPart is the TS name of StreamPart.
type TextStreamPart = StreamPart

func optString(s string) any {
	if s == "" {
		return jsjson.Undefined
	}
	return s
}

func optBoolPtr(b *bool) any {
	if b == nil {
		return jsjson.Undefined
	}
	return *b
}

func optObj(o *jsjson.Object) any {
	if o == nil {
		return jsjson.Undefined
	}
	return o
}

func optPM(p provider.ProviderMetadata) any {
	if p == nil {
		return jsjson.Undefined
	}
	return p
}

func undefIfNil(v any) any {
	if v == nil {
		return jsjson.Undefined
	}
	return v
}

// MarshalJSON renders the part like the JS object passed through
// JSON.stringify (undefined keys dropped, errors as {name, message}).
func (p StreamPart) MarshalJSON() ([]byte, error) {
	var o *jsjson.Object
	switch p.Type {
	case "text-start", "text-end", "reasoning-start", "reasoning-end":
		o = jsjson.Obj("type", p.Type, "id", p.ID, "providerMetadata", optPM(p.ProviderMetadata))
	case "text-delta", "reasoning-delta":
		o = jsjson.Obj("type", p.Type, "id", p.ID, "text", p.Text, "providerMetadata", optPM(p.ProviderMetadata))
	case "text", "reasoning":
		o = jsjson.Obj("type", p.Type, "text", p.Text, "providerMetadata", optPM(p.ProviderMetadata))
	case "tool-input-start":
		o = jsjson.Obj("type", p.Type, "id", p.ID, "toolName", p.ToolName, "providerMetadata", optPM(p.ProviderMetadata),
			"providerExecuted", optBoolPtr(p.ProviderExecuted), "dynamic", optBoolPtr(p.Dynamic), "title", optString(p.Title),
			"toolMetadata", optObj(p.ToolMetadata))
	case "tool-input-delta":
		o = jsjson.Obj("type", p.Type, "id", p.ID, "delta", p.Delta, "providerMetadata", optPM(p.ProviderMetadata))
	case "tool-input-end":
		o = jsjson.Obj("type", p.Type, "id", p.ID, "providerMetadata", optPM(p.ProviderMetadata))
	case "tool-call":
		o = jsjson.Obj("type", p.Type, "toolCallId", p.ToolCallID, "toolName", p.ToolName, "input", undefIfNil(p.Input),
			"providerExecuted", optBoolPtr(p.ProviderExecuted), "providerMetadata", optPM(p.ProviderMetadata),
			"toolMetadata", optObj(p.ToolMetadata), "dynamic", optBoolPtr(p.Dynamic), "title", optString(p.Title))
		if p.Invalid {
			o.Set("invalid", true)
			o.Set("error", errorToJSON(p.Error))
		}
	case "tool-result":
		o = jsjson.Obj("type", p.Type, "toolCallId", p.ToolCallID, "toolName", p.ToolName, "input", undefIfNil(p.Input),
			"output", p.Output, "providerExecuted", optBoolPtr(p.ProviderExecuted), "dynamic", optBoolPtr(p.Dynamic),
			"providerMetadata", optPM(p.ProviderMetadata), "toolMetadata", optObj(p.ToolMetadata))
		if p.Preliminary {
			o.Set("preliminary", true)
		}
	case "tool-error":
		o = jsjson.Obj("type", p.Type, "toolCallId", p.ToolCallID, "toolName", p.ToolName, "input", undefIfNil(p.Input),
			"providerExecuted", optBoolPtr(p.ProviderExecuted), "error", errorToJSON(p.Error), "dynamic", optBoolPtr(p.Dynamic),
			"title", optString(p.Title), "providerMetadata", optPM(p.ProviderMetadata), "toolMetadata", optObj(p.ToolMetadata))
	case "tool-output-denied":
		o = jsjson.Obj("type", p.Type, "toolCallId", p.ToolCallID, "toolName", p.ToolName)
	case "tool-approval-request":
		o = jsjson.Obj("type", p.Type, "approvalId", p.ApprovalID, "toolCall", p.ToolCall,
			"isAutomatic", optBoolPtr(p.IsAutomatic), "signature", optString(p.Signature))
	case "tool-approval-response":
		o = jsjson.Obj("type", p.Type, "approvalId", p.ApprovalID, "approved", optBoolPtr(p.Approved), "toolCall", p.ToolCall,
			"reason", optStrPtr(p.Reason), "providerExecuted", optBoolPtr(p.ProviderExecuted))
	case "file", "reasoning-file":
		o = jsjson.Obj("type", p.Type, "file", p.File, "providerMetadata", optPM(p.ProviderMetadata))
	case "source":
		o = jsjson.Obj("type", p.Type, "sourceType", p.SourceType, "id", p.ID, "url", optString(p.URL), "title", optString(p.Title),
			"mediaType", optString(p.MediaType), "filename", optString(p.Filename), "providerMetadata", optPM(p.ProviderMetadata))
	case "custom":
		o = jsjson.Obj("type", p.Type, "kind", p.Kind, "providerMetadata", optPM(p.ProviderMetadata))
	case "start-step":
		w := p.Warnings
		if w == nil {
			w = []provider.Warning{}
		}
		req := p.Request
		if req == nil {
			req = &RequestMetadata{}
		}
		o = jsjson.Obj("type", p.Type, "request", req, "warnings", w)
	case "finish-step":
		o = jsjson.Obj("type", p.Type, "finishReason", p.FinishReason, "rawFinishReason", optString(p.RawFinishReason),
			"usage", p.Usage, "performance", p.Performance, "providerMetadata", optPM(p.ProviderMetadata), "response", p.Response)
	case "finish":
		o = jsjson.Obj("type", p.Type, "finishReason", p.FinishReason, "rawFinishReason", optString(p.RawFinishReason),
			"totalUsage", p.TotalUsage)
	case "start":
		o = jsjson.Obj("type", p.Type)
	case "abort":
		o = jsjson.Obj("type", p.Type, "reason", optStrPtr(p.Reason))
	case "error":
		o = jsjson.Obj("type", p.Type, "error", errorToJSON(p.Error))
	case "raw":
		o = jsjson.Obj("type", p.Type, "rawValue", p.RawValue)
	default:
		o = jsjson.Obj("type", p.Type)
	}
	return o.MarshalJSON()
}

func optStrPtr(s *string) any {
	if s == nil {
		return jsjson.Undefined
	}
	return *s
}

// StepModel identifies the model of a step.
type StepModel struct {
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

// StepResult is the result of one step (DefaultStepResult).
type StepResult struct {
	CallID           string
	StepNumber       int
	Model            StepModel
	Content          []StreamPart
	FinishReason     string
	RawFinishReason  string
	Usage            Usage
	Performance      *Performance
	Warnings         []provider.Warning
	Request          RequestMetadata
	Response         ResponseMetadata
	ProviderMetadata provider.ProviderMetadata
}

// MarshalJSON renders the own (non-getter) fields like JSON.stringify.
func (s *StepResult) MarshalJSON() ([]byte, error) {
	w := s.Warnings
	if w == nil {
		w = []provider.Warning{}
	}
	content := s.Content
	if content == nil {
		content = []StreamPart{}
	}
	return jsjson.Obj("callId", s.CallID, "stepNumber", s.StepNumber, "model", s.Model,
		"runtimeContext", jsjson.Obj(), "toolsContext", jsjson.Obj(), "content", content,
		"finishReason", s.FinishReason, "rawFinishReason", optString(s.RawFinishReason), "usage", s.Usage,
		"performance", s.Performance, "warnings", w, "request", s.Request, "response", s.Response,
		"providerMetadata", optPM(s.ProviderMetadata)).MarshalJSON()
}

// Text joins the text content.
func (s *StepResult) Text() string {
	t := ""
	for _, p := range s.Content {
		if p.Type == "text" {
			t += p.Text
		}
	}
	return t
}

// ReasoningText joins the reasoning content ("" = undefined).
func (s *StepResult) ReasoningText() string {
	t := ""
	for _, p := range s.Content {
		if p.Type == "reasoning" {
			t += p.Text
		}
	}
	return t
}

func (s *StepResult) filter(types ...string) []StreamPart {
	var out []StreamPart
	for _, p := range s.Content {
		for _, t := range types {
			if p.Type == t {
				out = append(out, p)
			}
		}
	}
	return out
}

// Reasoning returns the reasoning parts.
func (s *StepResult) Reasoning() []StreamPart { return s.filter("reasoning", "reasoning-file") }

// Files returns the generated files.
func (s *StepResult) Files() []*GeneratedFile {
	var out []*GeneratedFile
	for _, p := range s.filter("file") {
		out = append(out, p.File)
	}
	return out
}

// Sources returns the source parts.
func (s *StepResult) Sources() []StreamPart { return s.filter("source") }

// ToolCalls returns the tool-call parts.
func (s *StepResult) ToolCalls() []StreamPart { return s.filter("tool-call") }

// ToolResults returns the tool-result parts.
func (s *StepResult) ToolResults() []StreamPart { return s.filter("tool-result") }

// EndEvent is the onEnd / onFinish event.
type EndEvent struct {
	CallID           string
	StepNumber       int
	Model            StepModel
	FinishReason     string
	RawFinishReason  string
	Usage            Usage
	TotalUsage       Usage
	Content          []StreamPart
	Text             string
	ReasoningText    string
	Reasoning        []StreamPart
	Files            []*GeneratedFile
	Sources          []StreamPart
	ToolCalls        []StreamPart
	ToolResults      []StreamPart
	ResponseMessages []ModelMessage
	Warnings         []provider.Warning
	Request          RequestMetadata
	Response         ResponseMetadata
	ProviderMetadata provider.ProviderMetadata
	Steps            []*StepResult
	FinalStep        *StepResult
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// splitDynamic splits parts into static (dynamic !== true) and dynamic.
func splitDynamic(parts []StreamPart) (static, dynamic []StreamPart) {
	static, dynamic = []StreamPart{}, []StreamPart{}
	for _, p := range parts {
		if provider.IsTrue(p.Dynamic) {
			dynamic = append(dynamic, p)
		} else {
			static = append(static, p)
		}
	}
	return
}

// MarshalJSON renders the event like JSON.stringify. runtimeContext and
// toolsContext are not supported and render as {}.
func (e *EndEvent) MarshalJSON() ([]byte, error) {
	sc, dc := splitDynamic(e.ToolCalls)
	sr, dr := splitDynamic(e.ToolResults)
	return jsjson.Obj("callId", e.CallID, "toolsContext", jsjson.Obj(), "stepNumber", e.StepNumber, "model", e.Model,
		"runtimeContext", jsjson.Obj(),
		"finishReason", e.FinishReason, "rawFinishReason", optString(e.RawFinishReason),
		"usage", e.Usage, "totalUsage", e.TotalUsage, "content", nonNil(e.Content), "text", e.Text,
		"reasoningText", optString(e.ReasoningText), "reasoning", nonNil(e.Reasoning),
		"files", nonNil(e.Files), "sources", nonNil(e.Sources),
		"toolCalls", nonNil(e.ToolCalls), "staticToolCalls", sc, "dynamicToolCalls", dc,
		"toolResults", nonNil(e.ToolResults), "staticToolResults", sr, "dynamicToolResults", dr,
		"responseMessages", nonNil(e.ResponseMessages), "warnings", nonNil(e.Warnings),
		"request", e.Request, "response", e.Response, "providerMetadata", optPM(e.ProviderMetadata),
		"steps", nonNil(e.Steps), "finalStep", e.FinalStep).MarshalJSON()
}

// AbortEvent is the onAbort event.
type AbortEvent struct {
	CallID string
	Steps  []*StepResult
	Reason error // nil = undefined
}

func boolp(b bool) *bool { return &b }
