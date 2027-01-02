package afterturn

// finalizeTurn's quick reply suggestions (server.ts runTurnSuggestions):
// chat.autoSuggestions.enabled ?? true, getMessageById, then
// suggestion-generator.ts generateSuggestionsWithToolModel, and with two or
// more grounded suggestions updateMessageMetadata(id, { suggestions }) plus
// message_updated.
//
// Known divergence: a model answer whose JSON escapes a lone surrogate
// (\ud800) parses to U+FFFD here and to the lone surrogate in Node.

import (
	"context"
	"errors"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

const (
	maxSuggestions      = 5
	maxSuggestionLength = 80
)

const suggestionsSystemPrompt = `You are a quick reply suggestion analyzer. Analyze AI assistant responses and extract clickable quick-reply options ONLY when the AI presents **explicit, enumerated choices** for the user to pick from.

CRITICAL RULE: The AI response must contain **concrete options listed out** for the user to select. A question alone is NEVER enough — there must be clearly stated options/choices in the text.

Generate suggestions ONLY when ALL of these conditions are met:
1. The AI explicitly lists out 2 or more **specific, concrete options** (numbered, lettered, bulleted, or inline with "or"/"还是")
2. The AI asks the user to **pick/choose** among those listed options
3. The options are **actionable choices** that determine what the AI does next

Examples that SHOULD produce suggestions:
- "I can: 1. Add tests 2. Fix the bug. Which would you prefer?" → {"suggestions": ["Add tests", "Fix the bug"]}
- "Should I use approach A or approach B?" → {"suggestions": ["Approach A", "Approach B"]}
- "Do you want me to proceed with the changes? (yes/no)" → {"suggestions": ["Yes", "No"]}

Examples that should return EMPTY (no suggestions):
- "What do you think?" → {} (question without listed options)
- "Does that make sense?" → {} (rhetorical/conversational question)
- "Do you have any questions?" → {} (open-ended question)
- "Is there anything else I can help with?" → {} (open-ended offer)
- "What would you like to do next?" → {} (open-ended, no options listed)
- "How does this look?" → {} (feedback question, no choices listed)
- "Shall I explain further?" → {} (question but no explicit choices listed — do NOT infer yes/no)
- "Would you like me to help with that?" → {} (no explicit choices)
- "Have you tried restarting?" → {} (diagnostic question)
- "Does that work?" → {} (conversational check-in)
- "What do you think?" → {} (asking for opinion, no options)
- "Want me to explain?" → {} (question without listed choices)
- "Here's what I found: 1. File A 2. File B 3. File C" → {} (informational list, not asking to choose)
- "I've completed the task. Let me know if you need anything else." → {} (task done)

KEY DISTINCTION: A yes/no question like "Should I proceed?" does NOT get suggestions UNLESS the response explicitly frames it as a binary choice (e.g., "yes/no", "是/否"). Do NOT infer yes/no options from ordinary questions. The choices must be **written out** in the text.

Rules for suggestions:
- Max 80 characters per suggestion
- 2-5 suggestions maximum
- Use the exact choice text from the AI response

Return JSON: {"suggestions": [...]} or {"suggestions": []}`

func suggestionsPrompt(lastPart string) string {
	return "Analyze this AI assistant response and extract quick reply suggestions:\n\n\"\"\"\n" + lastPart + "\n\"\"\"\n\nReturn JSON with suggestions array:"
}

// suggestions is runTurnSuggestions for a Go turn.
func (s *Service) suggestions(threadID, messageID string) {
	ctx, cancel := background(threadID)
	defer cancel()
	db := s.DB()
	if db == nil {
		s.toNode(ctx, StepSuggestions, threadID, messageID, "no database")
		return
	}
	on, err := settingEnabled(db, "chat", "autoSuggestions")
	if err != nil {
		s.toNode(ctx, StepSuggestions, threadID, messageID, "settings")
		return
	}
	if !on {
		return
	}
	msg, err := readMessage(ctx, db, messageID)
	if err != nil {
		s.toNode(ctx, StepSuggestions, threadID, messageID, "message")
		return
	}
	if msg == nil {
		return
	}
	got, err := s.generateSuggestions(ctx, msg)
	if errors.Is(err, errNode) {
		s.toNode(ctx, StepSuggestions, threadID, messageID, "unported")
		return
	}
	if err != nil {
		log.Printf("[Suggestions] Failed to generate suggestions: %v", err)
		return
	}
	if len(got) == 0 {
		return
	}
	list := make([]any, len(got))
	for i, v := range got {
		list[i] = v
	}
	patch := jsonx.NewObject()
	patch.Set("suggestions", list)
	if s.write(ctx, threadID, messageID, patch) {
		log.Printf("[Suggestions] Generated %d suggestions for message %s", len(got), messageID)
	}
}

// messageText is the text parts joined with "\n"; errNode for a shape
// Node's filter/map/join would read differently or throw on.
func messageText(msg *jsonx.Object) (string, error) {
	var parts []any
	switch p := msg.Val("parts").(type) {
	case []any:
		parts = p
	default:
		if jsonx.Truthy(p) {
			return "", errNode // parts.filter throws
		}
	}
	var texts []string
	for _, part := range parts {
		po, ok := jsonx.AsObject(part)
		if !ok {
			return "", errNode
		}
		if po.Val("type") != "text" {
			continue
		}
		t, ok := po.Val("text").(string)
		if !ok {
			return "", errNode // join's String(undefined / number / ...)
		}
		texts = append(texts, t)
	}
	return strings.Join(texts, "\n"), nil
}

// generateSuggestions is generateSuggestionsWithToolModel(message).
func (s *Service) generateSuggestions(ctx context.Context, msg *jsonx.Object) ([]string, error) {
	if msg.Val("role") != "assistant" {
		return nil, nil
	}
	text, err := messageText(msg)
	if err != nil {
		return nil, err
	}
	units := u16(text)
	if len(units) < 20 {
		return nil, nil
	}
	pid, mid, ok, err := s.toolModel(ctx, s.DB(), toolModelSkips{
		"[Suggestions] No tool model configured, skipping suggestions",
		"[Suggestions] Invalid tool model format, skipping suggestions",
		"[Suggestions] Tool model provider not available, skipping suggestions",
	})
	if err != nil || !ok {
		return nil, err
	}
	lastPart, ok := u16tail(units, 2000)
	if !ok {
		return nil, errNode // the slice splits a surrogate pair
	}
	out, ok, err := s.Gen.Text(ctx, pid, mid, suggestionsSystemPrompt, suggestionsPrompt(lastPart), afterTurnUsage)
	if err != nil {
		if errors.Is(err, toolgen.ErrNode) {
			return nil, errNode
		}
		log.Printf("[Suggestions] AI analysis failed: %v", err)
		return nil, nil
	}
	if !ok {
		return nil, errNode // the model went away between the two reads
	}
	responseText := jsonx.TrimJS(out)
	src := responseText
	if i := strings.IndexByte(responseText, '{'); i >= 0 {
		if j := strings.LastIndexByte(responseText, '}'); j > i {
			src = responseText[i : j+1]
		}
	}
	parsed, err := jsonx.Parse([]byte(src))
	if err != nil {
		log.Printf("[Suggestions] Failed to parse AI response: %s", responseText)
		return nil, nil
	}
	if parsed == nil {
		log.Printf("[Suggestions] AI analysis failed: TypeError: Cannot read properties of null (reading 'suggestions')")
		return nil, nil
	}
	var raw any
	if o, ok := jsonx.AsObject(parsed); ok {
		raw = o.Val("suggestions")
	}
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case string:
		// for...of over a string: its code points.
		for _, r := range v {
			items = append(items, string(r))
		}
	default:
		if jsonx.Truthy(v) {
			log.Printf("[Suggestions] AI analysis failed: TypeError: suggestions is not iterable")
			return nil, nil
		}
	}
	got := sanitizeSuggestions(lastPart, items)
	log.Printf("[Suggestions] AI-generated %d suggestions", len(got))
	return got, nil
}

// sanitizeSuggestions is sanitizeAndValidateSuggestions.
func sanitizeSuggestions(source string, raw []any) []string {
	src := normalizeForComparison(source)
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		str, ok := item.(string)
		if !ok {
			continue
		}
		c := jsonx.TrimJS(str)
		if c == "" || len(u16(c)) > maxSuggestionLength || looksLikeCode(c) {
			continue
		}
		n := normalizeForComparison(c)
		if n == "" || !strings.Contains(src, n) {
			continue
		}
		key := jsLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) >= maxSuggestions {
			break
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// normalizeForComparison is text.toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, ”).
func normalizeForComparison(text string) string {
	return strings.Map(func(r rune) rune {
		if jsonx.IsJSSpace(r) || unicode.In(r, unicode.P, unicode.S) {
			return -1
		}
		return r
	}, jsLower(text))
}

var commandWords = []string{"npm", "yarn", "pnpm", "git", "cd", "ls", "cat", "rm", "mkdir", "curl", "wget"}

// looksLikeCode is suggestion-generator.ts looksLikeCode.
func looksLikeCode(text string) bool {
	if strings.ContainsAny(text, "{}()[]<>") {
		first, _ := utf8.DecodeRuneInString(text)
		if !strings.ContainsRune("（）【】「」", first) {
			return true
		}
	}
	if strings.HasPrefix(text, "/") || strings.HasPrefix(text, `\`) {
		return true
	}
	for i := 0; i+1 < len(text); i++ {
		if isSlash(text[i]) && isSlash(text[i+1]) {
			return true
		}
		if text[i] == '.' && text[i+1] == '.' {
			j := i
			for j < len(text) && text[j] == '.' {
				j++
			}
			if j < len(text) && isSlash(text[j]) {
				return true
			}
		}
	}
	for _, w := range commandWords {
		if strings.HasPrefix(text, w) {
			if r, size := utf8.DecodeRuneInString(text[len(w):]); size > 0 && jsonx.IsJSSpace(r) {
				return true
			}
		}
	}
	return strings.Contains(text, "`")
}

func isSlash(b byte) bool { return b == '/' || b == '\\' }
