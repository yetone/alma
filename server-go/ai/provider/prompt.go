package provider

import (
	"encoding/base64"
	"time"
)

// FileData is SharedV4FileData. Type is data|url|reference|text.
// For "data", Data holds base64 (standard alphabet, padded).
type FileData struct {
	Type      string            `json:"type"`
	Data      string            `json:"data,omitempty"`
	URL       string            `json:"url,omitempty"`
	Reference map[string]string `json:"reference,omitempty"`
	Text      string            `json:"text,omitempty"`
}

// DataFromBytes returns {type:'data'} file data for raw bytes.
func DataFromBytes(b []byte) FileData {
	return FileData{Type: "data", Data: base64.StdEncoding.EncodeToString(b)}
}

// DataFromBase64 returns {type:'data'} file data for a base64 string.
func DataFromBase64(s string) FileData { return FileData{Type: "data", Data: s} }

// DataFromURL returns {type:'url'} file data.
func DataFromURL(u string) FileData { return FileData{Type: "url", URL: u} }

// Bytes decodes base64 data (nil for non-data or invalid input).
func (f FileData) Bytes() []byte {
	if f.Type != "data" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(f.Data)
	if err != nil {
		b, _ = base64.RawStdEncoding.DecodeString(f.Data)
	}
	return b
}

// Prompt is LanguageModelV4Prompt.
type Prompt []Message

// Message roles.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is a LanguageModelV4Message. System messages use System; all others
// use Content.
type Message struct {
	Role            string          `json:"role"`
	System          string          `json:"-"`
	Content         []Part          `json:"-"`
	ProviderOptions ProviderOptions `json:"providerOptions,omitempty"`
}

// Part types used in prompts.
const (
	PartText                 = "text"
	PartFile                 = "file"
	PartReasoning            = "reasoning"
	PartReasoningFile        = "reasoning-file"
	PartCustom               = "custom"
	PartToolCall             = "tool-call"
	PartToolResult           = "tool-result"
	PartToolApprovalResponse = "tool-approval-response"
	PartToolApprovalRequest  = "tool-approval-request"
)

// Part is one prompt content part (flat union keyed by Type).
type Part struct {
	Type string `json:"type"`
	// text / reasoning
	Text string `json:"text,omitempty"`
	// file / reasoning-file
	Data      FileData `json:"data,omitempty"`
	MediaType string   `json:"mediaType,omitempty"`
	Filename  string   `json:"filename,omitempty"`
	// custom
	Kind string `json:"kind,omitempty"`
	// tool-call / tool-result
	ToolCallID string `json:"toolCallId,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	Input      any    `json:"input,omitempty"`
	// RawInput is the model's original arguments JSON text for a tool-call,
	// used only when replaying raw-arguments APIs (Responses arguments).
	RawInput         string            `json:"-"`
	ProviderExecuted *bool             `json:"providerExecuted,omitempty"`
	Output           *ToolResultOutput `json:"output,omitempty"`
	// tool-approval-response
	ApprovalID string  `json:"approvalId,omitempty"`
	Approved   bool    `json:"approved,omitempty"`
	Reason     *string `json:"reason,omitempty"`
	// tool-approval-request
	IsAutomatic *bool  `json:"isAutomatic,omitempty"`
	Signature   string `json:"signature,omitempty"`

	ProviderOptions ProviderOptions `json:"providerOptions,omitempty"`
}

// ToolResultOutput is LanguageModelV4ToolResultOutput.
// Type: text | json | execution-denied | error-text | error-json | content.
type ToolResultOutput struct {
	Type            string              `json:"type"`
	Value           any                 `json:"value,omitempty"`
	Reason          *string             `json:"reason,omitempty"`
	Content         []ToolResultContent `json:"-"`
	ProviderOptions ProviderOptions     `json:"providerOptions,omitempty"`
}

// ToolResultContent is one item of a {type:'content'} tool result:
// text{text} | file{data,mediaType,filename} | custom{kind}.
type ToolResultContent struct {
	Type            string          `json:"type"`
	Text            string          `json:"text,omitempty"`
	Data            FileData        `json:"data,omitempty"`
	MediaType       string          `json:"mediaType,omitempty"`
	Filename        string          `json:"filename,omitempty"`
	Kind            string          `json:"kind,omitempty"`
	ProviderOptions ProviderOptions `json:"providerOptions,omitempty"`
	// URL is only set on the legacy model-level "image-url"/"file-url"
	// items; ai.ConvertToLanguageModelPrompt rewrites them to "file".
	URL string `json:"url,omitempty"`
	// Order is the key order of a "file" item as the JS object that
	// mapToolResultOutput built it (a chat-completions tool message is its
	// JSON.stringify): "" data, mediaType, filename (toModelOutput's own
	// objects and the legacy image/url items); OrderConverted mediaType,
	// filename, data (a "file" item); OrderFileData data, filename,
	// mediaType (a legacy "file-data" item).
	Order string `json:"-"`
}

// ToolResultContent.Order values.
const (
	OrderConverted = "converted"
	OrderFileData  = "file-data"
)

// StreamPart / Content types.
const (
	StreamTextStart           = "text-start"
	StreamTextDelta           = "text-delta"
	StreamTextEnd             = "text-end"
	StreamReasoningStart      = "reasoning-start"
	StreamReasoningDelta      = "reasoning-delta"
	StreamReasoningEnd        = "reasoning-end"
	StreamToolInputStart      = "tool-input-start"
	StreamToolInputDelta      = "tool-input-delta"
	StreamToolInputEnd        = "tool-input-end"
	StreamToolApprovalRequest = "tool-approval-request"
	StreamToolCall            = "tool-call"
	StreamToolResult          = "tool-result"
	StreamCustom              = "custom"
	StreamFile                = "file"
	StreamReasoningFile       = "reasoning-file"
	StreamSource              = "source"
	StreamStreamStart         = "stream-start"
	StreamResponseMetadata    = "response-metadata"
	StreamFinish              = "finish"
	StreamRaw                 = "raw"
	StreamError               = "error"
	ContentText               = "text"
	ContentReasoning          = "reasoning"
)

// StreamPart is a LanguageModelV4StreamPart (flat union keyed by Type).
// Content (generate results) uses the same struct with Text instead of Delta.
type StreamPart struct {
	Type  string `json:"type"`
	ID    string `json:"id,omitempty"`
	Delta string `json:"delta,omitempty"`
	Text  string `json:"text,omitempty"`

	ToolCallID       string `json:"toolCallId,omitempty"`
	ToolName         string `json:"toolName,omitempty"`
	Input            string `json:"input,omitempty"` // tool-call: JSON text
	ProviderExecuted *bool  `json:"providerExecuted,omitempty"`
	Dynamic          *bool  `json:"dynamic,omitempty"`
	Title            string `json:"title,omitempty"`
	Result           any    `json:"result,omitempty"`
	IsError          *bool  `json:"isError,omitempty"`
	Preliminary      *bool  `json:"preliminary,omitempty"`
	ApprovalID       string `json:"approvalId,omitempty"`

	Kind      string    `json:"kind,omitempty"`
	MediaType string    `json:"mediaType,omitempty"`
	Data      *FileData `json:"data,omitempty"`

	SourceType string `json:"sourceType,omitempty"`
	URL        string `json:"url,omitempty"`
	Filename   string `json:"filename,omitempty"`

	Warnings     []Warning     `json:"warnings,omitempty"`
	Timestamp    *time.Time    `json:"timestamp,omitempty"`
	ModelID      string        `json:"modelId,omitempty"`
	Usage        *Usage        `json:"usage,omitempty"`
	FinishReason *FinishReason `json:"finishReason,omitempty"`
	RawValue     any           `json:"rawValue,omitempty"`
	Error        any           `json:"error,omitempty"`

	ProviderMetadata ProviderMetadata `json:"providerMetadata,omitempty"`
}

// Content is a LanguageModelV4Content item.
type Content = StreamPart
