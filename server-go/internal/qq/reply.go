package qq

import (
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// DeliveredTracker is a bounded FIFO set of (threadID, assistantMessageID) pairs
// preventing duplicate deliveries on repeated generation_completed frames.
type DeliveredTracker struct {
	cap   int
	mu    sync.Mutex
	keys  map[string]struct{}
	order []string
}

func NewDeliveredTracker(cap int) *DeliveredTracker {
	if cap <= 0 {
		cap = 512
	}
	return &DeliveredTracker{
		cap:   cap,
		keys:  make(map[string]struct{}, cap),
		order: make([]string, 0, cap),
	}
}

func (d *DeliveredTracker) Mark(threadID, messageID string) bool {
	if messageID == "" {
		return true
	}
	k := threadID + "\x00" + messageID
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.keys[k]; exists {
		return false
	}
	if len(d.order) >= d.cap {
		delete(d.keys, d.order[0])
		d.order = d.order[1:]
	}
	d.keys[k] = struct{}{}
	d.order = append(d.order, k)
	return true
}

// replyAccumulator merges message_added full frames and message_delta increments
// without losing opening words or duplicating re-announced rows, while skipping
// subagent rows (non-empty parentToolCallId).
type replyAccumulator struct {
	text    string
	counted map[string]string // assistantMessageID -> already counted text
}

func isReplyTextPartType(t string) bool {
	return t == "text" || t == "output_text"
}

func (a *replyAccumulator) addDelta(messageID string, delta *jsonx.Object) string {
	if delta == nil {
		return ""
	}
	var chunk string
	switch str(delta.Val("type")) {
	case "text_append":
		if isReplyTextPartType(str(delta.Val("partType"))) {
			chunk = str(delta.Val("text"))
		}
	case "text-delta":
		chunk = str(delta.Val("textDelta"))
	case "part_add":
		if part, ok := jsonx.AsObject(delta.Val("part")); ok && part != nil {
			if !jsonx.Truthy(part.Val("parentToolCallId")) && isReplyTextPartType(str(part.Val("type"))) {
				chunk = str(part.Val("text"))
			}
		}
	}
	if chunk == "" {
		return ""
	}
	a.text += chunk
	if messageID != "" {
		if a.counted == nil {
			a.counted = make(map[string]string)
		}
		a.counted[messageID] += chunk
	}
	return chunk
}

func (a *replyAccumulator) addFrame(row *jsonx.Object) string {
	if row == nil || jsonx.Truthy(row.Val("parentToolCallId")) || jsonx.Truthy(row.Val("parent_tool_call_id")) {
		return ""
	}
	id := str(row.Val("id"))
	msg, ok := jsonx.AsObject(row.Val("message"))
	if !ok || msg == nil || str(msg.Val("role")) != "assistant" {
		return ""
	}
	full := extractMessageText(msg)
	if full == "" {
		return ""
	}
	if a.counted == nil {
		a.counted = make(map[string]string)
	}
	prev := a.counted[id]
	if len(full) <= len(prev) || !strings.HasPrefix(full, prev) {
		return ""
	}
	added := full[len(prev):]
	a.text += added
	a.counted[id] = full
	return added
}

func extractMessageText(msg *jsonx.Object) string {
	if msg == nil {
		return ""
	}
	parts, ok := msg.Val("parts").([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		po, ok := jsonx.AsObject(p)
		if !ok || po == nil || jsonx.Truthy(po.Val("parentToolCallId")) {
			continue
		}
		if isReplyTextPartType(str(po.Val("type"))) {
			b.WriteString(str(po.Val("text")))
		}
	}
	return b.String()
}

func summarizeError(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 300
	}
	first := ""
	for _, line := range strings.Split(raw, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			first = t
			break
		}
	}
	for strings.HasPrefix(strings.ToLower(first), "error:") {
		first = strings.TrimSpace(first[len("error:"):])
	}
	if first == "" {
		return "Generation failed"
	}
	r := []rune(first)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return first
}

// splitChunks splits a long reply into QQ-safe chunks respecting newline boundaries.
func splitChunks(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = 2000
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			chunks = append(chunks, strings.TrimSpace(string(runes)))
			break
		}
		cut := maxRunes
		for i := maxRunes; i > maxRunes/2; i-- {
			if runes[i-1] == '\n' {
				cut = i
				break
			}
		}
		chunk := strings.TrimSpace(string(runes[:cut]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		runes = runes[cut:]
	}
	return chunks
}
