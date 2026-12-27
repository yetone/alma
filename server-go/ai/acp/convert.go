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

func mediaKind(part provider.Part) string {
	// Only inline file data becomes an ACP media block.
	if part.Type != provider.PartFile || part.Data.Type != "data" {
		return ""
	}
	switch {
	case strings.HasPrefix(part.MediaType, "image/"):
		return "image"
	case strings.HasPrefix(part.MediaType, "audio/"):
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

// lastUserTurn returns the range of the last user message and any consecutive
// steers folded into the same turn. A reused session gets just this range.
func lastUserTurn(prompt provider.Prompt) (start, end int) {
	end = len(prompt)
	for end > 0 && prompt[end-1].Role != provider.RoleUser {
		end--
	}
	start = end
	for start > 0 && prompt[start-1].Role == provider.RoleUser {
		start--
	}
	return start, end
}

func hasUserImage(history provider.Prompt) bool {
	for _, msg := range history {
		if msg.Role != provider.RoleUser {
			continue
		}
		for _, part := range msg.Content {
			if mediaKind(part) == "image" {
				return true
			}
		}
	}
	return false
}

// ConvertMessagesToACP flattens the prompt into role-less ACP content blocks.
// A fresh session gets the history too. When it includes user images, label
// them and mark where the current turn starts, even if it starts with a file.
func ConvertMessagesToACP(prompt provider.Prompt, isFreshSession bool) []any {
	start, end := lastUserTurn(prompt)
	// A prompt ending in an assistant or tool message has no new user turn.
	markReplay := isFreshSession && end == len(prompt) && hasUserImage(prompt[:start])
	if !isFreshSession {
		prompt = prompt[start:end]
	}
	blocks := []any{}
	for i, msg := range prompt {
		if markReplay && i == start {
			blocks = append(blocks, jsjson.Obj("type", "text", "text", "[Current user turn]"))
		}
		prefix := rolePrefixes[msg.Role]
		earlierUser := markReplay && i < start && msg.Role == provider.RoleUser
		if earlierUser {
			prefix = "Earlier user: "
		}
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
				if kind := mediaKind(part); kind != "" {
					if earlierUser && kind == "image" {
						blocks = append(blocks, jsjson.Obj("type", "text", "text", "[Earlier user image]"))
					}
					blocks = append(blocks, jsjson.Obj("type", kind, "mimeType", part.MediaType, "data", extractBase64Data(part.Data.Data)))
				}
			}
		}
	}
	return blocks
}
