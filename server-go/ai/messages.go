package ai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// ModelMessage is the ai ModelMessage union (system|user|assistant|tool).
// Content holds string content; Parts (when non-nil) holds array content.
// System messages always use Content.
type ModelMessage struct {
	Role            string                   `json:"role"`
	Content         string                   `json:"-"`
	Parts           []ModelPart              `json:"-"`
	ProviderOptions provider.ProviderOptions `json:"providerOptions,omitempty"`
}

// HasParts reports array content.
func (m ModelMessage) HasParts() bool { return m.Parts != nil }

// SystemMessage builds {role:'system', content}.
func SystemMessage(text string) ModelMessage { return ModelMessage{Role: "system", Content: text} }

// UserMessage builds {role:'user', content: text}.
func UserMessage(text string) ModelMessage { return ModelMessage{Role: "user", Content: text} }

// AssistantMessage builds {role:'assistant', content: text}.
func AssistantMessage(text string) ModelMessage {
	return ModelMessage{Role: "assistant", Content: text}
}

// ModelPart is one content part of a ModelMessage (flat union keyed by Type):
// text, image, file, reasoning, reasoning-file, custom, tool-call,
// tool-result, tool-approval-request, tool-approval-response.
type ModelPart struct {
	Type string
	Text string
	// Data is the image/file payload: a string (base64, data: URL or URL),
	// []byte, *url.URL, provider.FileData, or map[string]string (provider
	// reference).
	Data      any
	MediaType string
	Filename  string
	Kind      string

	ToolCallID string
	ToolName   string
	Input      any
	// RawInput carries a parsed tool-call's original arguments JSON text for
	// replaying function_call.arguments; execution uses Input. Not serialized.
	RawInput         string `json:"-"`
	ProviderExecuted *bool
	Output           *provider.ToolResultOutput

	ApprovalID  string
	Approved    bool
	Reason      *string
	IsAutomatic *bool
	Signature   string

	ProviderOptions provider.ProviderOptions
}

// TextPart builds a text part.
func TextPart(text string) ModelPart { return ModelPart{Type: "text", Text: text} }

func dataToJSON(d any) any {
	switch v := d.(type) {
	case nil:
		return jsjson.Undefined
	case []byte:
		return base64.StdEncoding.EncodeToString(v)
	case *url.URL:
		return v.String()
	}
	return d
}

// MarshalJSON renders the part like the JS object.
func (p ModelPart) MarshalJSON() ([]byte, error) {
	o := jsjson.Obj("type", p.Type)
	po := func() {
		if p.ProviderOptions != nil {
			o.Set("providerOptions", p.ProviderOptions)
		}
	}
	switch p.Type {
	case "text", "reasoning":
		o.Set("text", p.Text)
	case "image":
		o.Set("image", dataToJSON(p.Data))
		if p.MediaType != "" {
			o.Set("mediaType", p.MediaType)
		}
	case "file", "reasoning-file":
		o.Set("data", dataToJSON(p.Data))
		if p.Filename != "" {
			o.Set("filename", p.Filename)
		}
		o.Set("mediaType", p.MediaType)
	case "custom":
		o.Set("kind", p.Kind)
	case "tool-call":
		o.Set("toolCallId", p.ToolCallID)
		o.Set("toolName", p.ToolName)
		o.Set("input", p.Input)
		if p.ProviderExecuted != nil {
			o.Set("providerExecuted", *p.ProviderExecuted)
		}
	case "tool-result":
		o.Set("toolCallId", p.ToolCallID)
		o.Set("toolName", p.ToolName)
		if p.Output != nil {
			o.Set("output", p.Output)
		}
	case "tool-approval-request":
		o.Set("approvalId", p.ApprovalID)
		o.Set("toolCallId", p.ToolCallID)
		if p.IsAutomatic != nil {
			o.Set("isAutomatic", *p.IsAutomatic)
		}
		if p.Signature != "" {
			o.Set("signature", p.Signature)
		}
	case "tool-approval-response":
		o.Set("approvalId", p.ApprovalID)
		o.Set("approved", p.Approved)
		if p.Reason != nil {
			o.Set("reason", *p.Reason)
		}
		if p.ProviderExecuted != nil {
			o.Set("providerExecuted", *p.ProviderExecuted)
		}
	}
	po()
	return o.MarshalJSON()
}

// UnmarshalJSON parses a JS-shaped part.
func (p *ModelPart) UnmarshalJSON(b []byte) error {
	var raw struct {
		Type             string                     `json:"type"`
		Text             string                     `json:"text"`
		Image            json.RawMessage            `json:"image"`
		Data             json.RawMessage            `json:"data"`
		MediaType        string                     `json:"mediaType"`
		Filename         string                     `json:"filename"`
		Kind             string                     `json:"kind"`
		ToolCallID       string                     `json:"toolCallId"`
		ToolName         string                     `json:"toolName"`
		Input            json.RawMessage            `json:"input"`
		ProviderExecuted *bool                      `json:"providerExecuted"`
		Output           *provider.ToolResultOutput `json:"output"`
		ApprovalID       string                     `json:"approvalId"`
		Approved         bool                       `json:"approved"`
		Reason           *string                    `json:"reason"`
		IsAutomatic      *bool                      `json:"isAutomatic"`
		Signature        string                     `json:"signature"`
		ProviderOptions  provider.ProviderOptions   `json:"providerOptions"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = ModelPart{Type: raw.Type, Text: raw.Text, MediaType: raw.MediaType, Filename: raw.Filename, Kind: raw.Kind,
		ToolCallID: raw.ToolCallID, ToolName: raw.ToolName, ProviderExecuted: raw.ProviderExecuted, Output: raw.Output,
		ApprovalID: raw.ApprovalID, Approved: raw.Approved, Reason: raw.Reason, IsAutomatic: raw.IsAutomatic,
		Signature: raw.Signature, ProviderOptions: raw.ProviderOptions}
	dataRaw := raw.Data
	if raw.Type == "image" {
		dataRaw = raw.Image
	}
	if len(dataRaw) > 0 {
		v, err := jsjson.Decode(dataRaw)
		if err != nil {
			return err
		}
		switch d := v.(type) {
		case string:
			p.Data = d
		case *jsjson.Object:
			if d.Has("type") {
				var fd provider.FileData
				if err := json.Unmarshal(dataRaw, &fd); err != nil {
					return err
				}
				p.Data = fd
			} else {
				ref := map[string]string{}
				for _, k := range d.Keys() {
					ref[k] = d.GetString(k)
				}
				p.Data = ref
			}
		default:
			return fmt.Errorf("unsupported part data %s", string(dataRaw))
		}
	}
	if len(raw.Input) > 0 {
		v, err := jsjson.Decode(raw.Input)
		if err != nil {
			return err
		}
		p.Input = v
	}
	return nil
}

// MarshalJSON renders the message like the JS object.
func (m ModelMessage) MarshalJSON() ([]byte, error) {
	o := jsjson.Obj("role", m.Role)
	if m.Parts != nil {
		o.Set("content", m.Parts)
	} else {
		o.Set("content", m.Content)
	}
	if m.ProviderOptions != nil {
		o.Set("providerOptions", m.ProviderOptions)
	}
	return o.MarshalJSON()
}

// UnmarshalJSON parses a JS-shaped message.
func (m *ModelMessage) UnmarshalJSON(b []byte) error {
	var raw struct {
		Role            string                   `json:"role"`
		Content         json.RawMessage          `json:"content"`
		ProviderOptions provider.ProviderOptions `json:"providerOptions"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*m = ModelMessage{Role: raw.Role, ProviderOptions: raw.ProviderOptions}
	if len(raw.Content) > 0 && raw.Content[0] == '"' {
		return json.Unmarshal(raw.Content, &m.Content)
	}
	if len(raw.Content) > 0 && raw.Content[0] == '[' {
		m.Parts = []ModelPart{}
		return json.Unmarshal(raw.Content, &m.Parts)
	}
	return nil
}
