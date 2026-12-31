package turns

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// withUniversalMultimodalInput is multimodal-input.ts's (v4 branch): every
// request's prompt goes through dedupeToolCallIds then promoteToolResultImages,
// and every stream through dedupeToolCallStream and stopRunawayToolInput. getAIModel applies it to
// every chat model (server.ts), so every Go turn gets it.
func withUniversalMultimodalInput(m provider.LanguageModel) provider.LanguageModel {
	stripReasoning := replaysReasoningAsText(m) // reasoningreplay.go
	return ai.WrapLanguageModel(ai.WrapLanguageModelOptions{Model: m, Middleware: []ai.LanguageModelMiddleware{{
		TransformParams: func(_ context.Context, _ ai.MiddlewareCallType, params provider.CallOptions, _ provider.LanguageModel) (provider.CallOptions, error) {
			if stripReasoning {
				params.Prompt = stripAssistantReasoning(params.Prompt)
			} else if passesBackEmptyReasoning(m, params.Prompt) {
				params.Prompt = withEmptyReasoningContent(params.Prompt)
			}
			params.Prompt = promoteToolResultImages(dedupeToolCallIds(params.Prompt))
			return params, nil
		},
		WrapStream: func(_ context.Context, w ai.WrapCall) (*provider.StreamResult, error) {
			res, err := w.DoStream()
			if err != nil || res == nil {
				return res, err
			}
			out := *res
			out.Stream = stopRunawayToolInput(dedupeToolCallStream(res.Stream))
			return &out, nil
		},
	}}})
}

func isImageToolResultFile(c provider.ToolResultContent) bool {
	return c.Type == "file" && (c.MediaType == "image" || strings.HasPrefix(c.MediaType, "image/"))
}

// splitToolResultImages is splitV4ToolResultImages.
func splitToolResultImages(o *provider.ToolResultOutput) (*provider.ToolResultOutput, []provider.Part) {
	if o == nil || o.Type != "content" {
		return o, nil
	}
	var images []provider.Part
	var remaining []provider.ToolResultContent
	for _, c := range o.Content {
		if isImageToolResultFile(c) {
			images = append(images, provider.Part{Type: provider.PartFile, Data: c.Data, MediaType: c.MediaType, Filename: c.Filename, ProviderOptions: c.ProviderOptions})
		} else {
			remaining = append(remaining, c)
		}
	}
	if len(images) == 0 {
		return o, nil
	}
	if len(remaining) == 0 {
		s := ""
		if len(images) != 1 {
			s = "s"
		}
		remaining = []provider.ToolResultContent{{Type: "text", Text: fmt.Sprintf("[%d image%s attached below]", len(images), s)}}
	}
	next := *o
	next.Content = remaining
	return &next, images
}

// toolImage is an image taken out of a tool's result, and the tool it came
// from.
type toolImage struct {
	tool  string
	image provider.Part
}

// maxImageSource is the longest file name an image's label gives, in UTF-16
// units; an MCP resource's can be a whole data: URI.
const maxImageSource = 512

var imageSourceControls = lazyre.New(`[\x00-\x1f\x7f]+`)

// imagesUserMessage is multimodal-input.ts's toolImagesMessage: each image is
// named, as nothing else here says which call it came from (#1629).
func imagesUserMessage(images []toolImage) provider.Message {
	content := []provider.Part{{Type: provider.PartText, Text: "Images returned by the preceding tool call:"}}
	for i, img := range images {
		named := ""
		if src := imageSourceControls.ReplaceAllString(img.image.Filename, " "); src != "" && utf16Len(src) <= maxImageSource {
			named = " (" + src + ")"
		}
		content = append(content,
			provider.Part{Type: provider.PartText, Text: fmt.Sprintf("Image %d of %d, from %s%s:", i+1, len(images), img.tool, named)},
			img.image)
	}
	return provider.Message{Role: provider.RoleUser, Content: content}
}

// promoteToolResultImages is promoteToolResultImagesV4: images in tool
// outputs move to an adjacent user message.
func promoteToolResultImages(prompt provider.Prompt) provider.Prompt {
	promoted := make(provider.Prompt, 0, len(prompt))
	var pending []toolImage
	flush := func() {
		if len(pending) == 0 {
			return
		}
		promoted = append(promoted, imagesUserMessage(pending))
		pending = nil
	}
	for _, m := range prompt {
		if m.Role != provider.RoleTool {
			flush()
		}
		if (m.Role != provider.RoleTool && m.Role != provider.RoleAssistant) || m.Content == nil {
			promoted = append(promoted, m)
			continue
		}
		var images []toolImage
		content := make([]provider.Part, len(m.Content))
		for i, p := range m.Content {
			content[i] = p
			if p.Type != provider.PartToolResult {
				continue
			}
			out, imgs := splitToolResultImages(p.Output)
			if len(imgs) > 0 {
				for _, img := range imgs {
					images = append(images, toolImage{tool: p.ToolName, image: img})
				}
				content[i].Output = out
			}
		}
		next := m
		next.Content = content
		promoted = append(promoted, next)
		if len(images) > 0 {
			if m.Role == provider.RoleTool {
				pending = append(pending, images...)
			} else {
				promoted = append(promoted, imagesUserMessage(images))
			}
		}
	}
	flush()
	return promoted
}

// toolCallSignature is tool-call-dedupe.ts's callSignature.
func toolCallSignature(p provider.Part) string {
	var input string
	if s, ok := p.Input.(string); ok {
		input = s
	} else if p.Input == nil {
		input = "null"
	} else if b, err := json.Marshal(p.Input); err == nil {
		input = string(b)
	} else {
		input = fmt.Sprint(p.Input)
	}
	return p.ToolName + "\x00" + input
}

// dedupeToolCallIds is tool-call-dedupe.ts's: every tool-call id in a prompt
// unique, each call kept paired with its result. The same slice comes back
// when no id repeats.
func dedupeToolCallIds(prompt provider.Prompt) provider.Prompt {
	type first struct {
		messageIndex int
		signature    string
	}
	firstCall := map[string]first{}
	dropResults := map[string]int{}
	renameResults := map[string][]string{}
	resultsSeen := map[string]int{}
	dupCounter := 0
	changed := false
	out := make(provider.Prompt, 0, len(prompt))
	for mi, m := range prompt {
		if m.Content == nil || (m.Role != provider.RoleAssistant && m.Role != provider.RoleTool) {
			out = append(out, m)
			continue
		}
		messageChanged := false
		content := make([]provider.Part, 0, len(m.Content))
		for _, p := range m.Content {
			id := p.ToolCallID
			if id == "" {
				content = append(content, p)
				continue
			}
			switch p.Type {
			case provider.PartToolCall:
				f, seen := firstCall[id]
				if !seen {
					firstCall[id] = first{mi, toolCallSignature(p)}
					content = append(content, p)
					continue
				}
				messageChanged = true
				if f.messageIndex == mi && f.signature == toolCallSignature(p) {
					log.Printf("[ToolCallDedupe] dropped a re-emitted tool call %s (%s)", id, p.ToolName)
					dropResults[id]++
					continue
				}
				var renamed string
				for {
					dupCounter++
					renamed = fmt.Sprintf("%s_dup_%d", id, dupCounter)
					if _, taken := firstCall[renamed]; !taken {
						break
					}
				}
				firstCall[renamed] = first{mi, toolCallSignature(p)}
				renameResults[id] = append(renameResults[id], renamed)
				log.Printf("[ToolCallDedupe] renamed a reused tool call id %s → %s", id, renamed)
				p.ToolCallID = renamed
				content = append(content, p)
			case provider.PartToolResult:
				seen := resultsSeen[id]
				resultsSeen[id] = seen + 1
				if seen == 0 {
					content = append(content, p)
					continue
				}
				if dropResults[id] > 0 {
					dropResults[id]--
					messageChanged = true
					continue
				}
				if q := renameResults[id]; len(q) > 0 {
					renameResults[id] = q[1:]
					messageChanged = true
					p.ToolCallID = q[0]
					content = append(content, p)
					continue
				}
				messageChanged = true
			default:
				content = append(content, p)
			}
		}
		if !messageChanged {
			out = append(out, m)
			continue
		}
		changed = true
		if len(content) > 0 {
			next := m
			next.Content = content
			out = append(out, next)
		}
	}
	if !changed {
		return prompt
	}
	return out
}

// dedupeToolCallStream is tool-call-dedupe.ts's: a tool call the provider
// streams a second time within one response is dropped.
func dedupeToolCallStream(src iter.Seq[provider.StreamPart]) iter.Seq[provider.StreamPart] {
	return func(yield func(provider.StreamPart) bool) {
		calls := map[string]bool{}
		started := map[string]bool{}
		ended := map[string]bool{}
		suppressed := map[string]bool{}
		for part := range src {
			id := part.ID
			switch part.Type {
			case provider.StreamToolInputStart:
				if id != "" && started[id] {
					suppressed[id] = true
					continue
				}
				if id != "" {
					started[id] = true
				}
			case provider.StreamToolInputDelta:
				if id != "" && (suppressed[id] || ended[id]) {
					continue
				}
			case provider.StreamToolInputEnd:
				if id != "" && suppressed[id] {
					delete(suppressed, id)
					continue
				}
				if id != "" && ended[id] {
					continue
				}
				if id != "" {
					ended[id] = true
				}
			case provider.StreamToolCall:
				if part.ToolCallID != "" && calls[part.ToolCallID] {
					log.Printf("[ToolCallDedupe] dropped a re-streamed tool call %s", part.ToolCallID)
					continue
				}
				if part.ToolCallID != "" {
					calls[part.ToolCallID] = true
				}
			}
			if !yield(part) {
				return
			}
		}
	}
}
