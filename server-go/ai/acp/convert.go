package acp

import (
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

var rolePrefixes = map[string]string{
	provider.RoleSystem:    "System: ",
	provider.RoleAssistant: "Assistant: ",
	provider.RoleTool:      "Result: ",
}

func mediaKind(mimeType string) string {
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "image"
	case strings.HasPrefix(mimeType, "audio/"):
		return "audio"
	}
	return ""
}

// extractBase64Data drops a data: URL's header (the part after the first
// comma, as split(",")[1]).
func extractBase64Data(data string) string {
	if !strings.Contains(data, ",") {
		return data
	}
	return strings.Split(data, ",")[1]
}

// ConvertMessagesToACP is convertAiSdkMessagesToAcp: the prompt as ACP
// content blocks. A session that already holds the history (not fresh) gets
// only the trailing user turn (one user message, or all consecutive trailing
// user messages when multiple steers were folded together). ACP blocks have
// no role, so text is prefixed with it ("System: ", "Assistant: ", "Result: "),
// on the first block of a message only.
func ConvertMessagesToACP(prompt provider.Prompt, isFreshSession bool) []any {
	return ConvertMessagesToACPWithOptions(prompt, isFreshSession, false)
}

// ConvertMessagesToACPWithOptions converts prompt messages to ACP content blocks.
// When singleUserOnly is true and isFreshSession is false (DSH thin-handoff
// resumed/reused sessions), ONLY the single trailing user message is emitted,
// never preceding consecutive historical user messages.
func ConvertMessagesToACPWithOptions(prompt provider.Prompt, isFreshSession bool, singleUserOnly bool) []any {
	messages := []provider.Message(prompt)
	if !isFreshSession {
		var last []provider.Message
		for i := len(prompt) - 1; i >= 0; i-- {
			if prompt[i].Role == provider.RoleUser {
				start := i
				if !singleUserOnly {
					for start > 0 && prompt[start-1].Role == provider.RoleUser {
						start--
					}
				}
				last = append([]provider.Message{}, prompt[start:i+1]...)
				break
			}
		}
		messages = last
	}
	blocks := []any{}
	for _, msg := range messages {
		prefix := rolePrefixes[msg.Role]
		if msg.Role == provider.RoleSystem {
			// A system message's content is a string.
			blocks = append(blocks, jsjson.Obj("type", "text", "text", prefix+msg.System+" "))
			continue
		}
		needsPrefix := true
		for _, part := range msg.Content {
			current := ""
			if needsPrefix {
				current = prefix
			}
			switch part.Type {
			case provider.PartText:
				blocks = append(blocks, jsjson.Obj("type", "text", "text", current+part.Text))
				needsPrefix = false
			case provider.PartToolCall:
				text := "[Tool Call: " + part.ToolName + "(" + jsjson.MarshalString(part.Input) + ")]"
				blocks = append(blocks, jsjson.Obj("type", "text", "text", current+text))
				needsPrefix = false
			case provider.PartToolResult:
				// part.result ?? part.output: a prompt's tool result is output.
				text := "null"
				if part.Output != nil {
					text = jsjson.MarshalString(part.Output)
				}
				blocks = append(blocks, jsjson.Obj("type", "text", "text", current+text))
				needsPrefix = false
			case provider.PartFile:
				// typeof data === "string": base64 data, not a URL.
				if part.Data.Type != "data" {
					continue
				}
				if kind := mediaKind(part.MediaType); kind != "" {
					blocks = append(blocks, jsjson.Obj("type", kind, "mimeType", part.MediaType, "data", extractBase64Data(part.Data.Data)))
				}
			}
		}
	}
	return blocks
}
