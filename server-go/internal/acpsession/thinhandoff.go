package acpsession

// Thin cold-start handoff for an ACP agent runtime that owns its context
// (DSH): acp-thin-handoff.ts. A fresh DSH session gets goal, last conclusion,
// recent turns, key paths and the current user message (with attachments)
// instead of the whole thread flattened into one prompt.

import (
	"regexp"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/agentprofile"
)

const thinHandoffClip = 600

var thinSpaceRE = regexp.MustCompile(`\s+`)

func clipThinText(text string, n int) string {
	t := strings.TrimSpace(thinSpaceRE.ReplaceAllString(text, " "))
	return agentprofile.ClipRunes(t, n)
}

// modelMessageText extracts ONLY plain text parts; never serializes tool calls or tool results JSON.
func modelMessageText(m ai.ModelMessage) string {
	if len(m.Parts) == 0 {
		return m.Content
	}
	var parts []string
	for _, p := range m.Parts {
		if p.Type == "text" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n")
}

var thinPathRE = regexp.MustCompile(`(?:~)?/[A-Za-z0-9._@%+\-/]+|[A-Za-z]:\\[A-Za-z0-9._@%+\\\-]+`)

func thinKeyPaths(text string) []string {
	var out []string
	for _, m := range thinPathRE.FindAllString(text, -1) {
		p := strings.TrimRight(m, ".,;:)")
		if len(p) < 4 {
			continue
		}
		seen := false
		for _, x := range out {
			if x == p {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		out = append(out, agentprofile.ClipRunes(p, 160))
	}
	if len(out) > 6 {
		out = out[len(out)-6:]
	}
	return out
}

func assembleBoundedHandoff(header []string, goal, conclusion string, recent, paths, footer []string, maxRunes int) string {
	build := func(g, c string, r, p []string) string {
		lines := append([]string{}, header...)
		if g != "" {
			lines = append(lines, "Goal: "+g)
		}
		if c != "" {
			lines = append(lines, "Last conclusion: "+c)
		}
		if len(r) > 0 {
			lines = append(lines, "Recent turns (bounded):")
			lines = append(lines, r...)
		}
		if len(p) > 0 {
			lines = append(lines, "Key paths:")
			for _, x := range p {
				lines = append(lines, "- "+x)
			}
		}
		lines = append(lines, footer...)
		return strings.Join(lines, "\n")
	}

	curRecent := append([]string{}, recent...)
	curPaths := append([]string{}, paths...)
	curConclusion := conclusion
	curGoal := goal

	out := build(curGoal, curConclusion, curRecent, curPaths)
	if agentprofile.RuneLength(out) <= maxRunes {
		return out
	}
	for len(curRecent) > 0 && agentprofile.RuneLength(out) > maxRunes {
		curRecent = curRecent[1:]
		out = build(curGoal, curConclusion, curRecent, curPaths)
	}
	for len(curPaths) > 0 && agentprofile.RuneLength(out) > maxRunes {
		curPaths = curPaths[1:]
		out = build(curGoal, curConclusion, curRecent, curPaths)
	}
	if curConclusion != "" && agentprofile.RuneLength(out) > maxRunes {
		overhead := agentprofile.RuneLength(build(curGoal, "", nil, nil)) + agentprofile.RuneLength("Last conclusion: \n")
		avail := maxRunes - overhead
		if avail >= 16 {
			curConclusion = agentprofile.ClipRunes(curConclusion, avail)
		} else {
			curConclusion = ""
		}
		out = build(curGoal, curConclusion, nil, nil)
	}
	if curGoal != "" && agentprofile.RuneLength(out) > maxRunes {
		overhead := agentprofile.RuneLength(build("", "", nil, nil)) + agentprofile.RuneLength("Goal: \n")
		avail := maxRunes - overhead
		if avail >= 16 {
			curGoal = agentprofile.ClipRunes(curGoal, avail)
		} else {
			curGoal = ""
		}
		out = build(curGoal, "", nil, nil)
	}
	if agentprofile.RuneLength(out) <= maxRunes {
		return out
	}
	closing := "\n</handoff>"
	bodyBudget := max(1, maxRunes-agentprofile.RuneLength(closing))
	return agentprofile.ClipRunes(out, bodyBudget) + closing
}

// ThinHandoffText is thinHandoffText (strictly <= 2400 runes, zero tool JSON).
func ThinHandoffText(messages []ai.ModelMessage, threadTitle string, clip int) string {
	return ThinHandoffTextBounded(messages, threadTitle, clip, agentprofile.MaxThinHandoffRunes)
}

// ThinHandoffTextBounded builds the handoff text bounded to maxRunes Unicode scalar values.
func ThinHandoffTextBounded(messages []ai.ModelMessage, threadTitle string, clip, maxRunes int) string {
	if clip <= 0 {
		clip = thinHandoffClip
	}
	if maxRunes <= 0 {
		maxRunes = agentprofile.MaxThinHandoffRunes
	}
	lastUser := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	end := len(messages)
	if lastUser >= 0 {
		end = lastUser
	}
	// Exclude tool-role messages completely so historical tool args/results JSON never leaks.
	var prior []ai.ModelMessage
	for _, m := range messages[:max(0, end)] {
		if m.Role == "user" || m.Role == "assistant" {
			prior = append(prior, m)
		}
	}
	users, assistants := []ai.ModelMessage{}, []ai.ModelMessage{}
	for _, m := range prior {
		switch m.Role {
		case "user":
			users = append(users, m)
		case "assistant":
			assistants = append(assistants, m)
		}
	}
	goal := ""
	if t := strings.TrimSpace(threadTitle); t != "" {
		goal = clipThinText(t, 160)
	} else if len(users) > 0 {
		goal = clipThinText(modelMessageText(users[len(users)-1]), 160)
	}
	conclusion := ""
	if len(assistants) > 0 {
		conclusion = clipThinText(modelMessageText(assistants[len(assistants)-1]), clip)
	}
	var recent []string
	start := max(0, len(prior)-6)
	recentClip := min(240, clip)
	for _, m := range prior[start:] {
		text := clipThinText(modelMessageText(m), recentClip)
		if text != "" {
			recent = append(recent, "- "+m.Role+": "+text)
		}
	}
	var joined strings.Builder
	for _, m := range prior {
		joined.WriteString(modelMessageText(m))
		joined.WriteByte('\n')
	}
	paths := thinKeyPaths(joined.String())
	header := []string{
		"<handoff>",
		"A fresh agent session starts on this Alma thread.",
		"Continue from the current user message below; your own session keeps the context from here.",
	}
	footer := []string{
		"Constraints: stay within the task and its scope; use your own skills, MCP tools and memory discovery; ask the user only for decisions that are theirs; when done, report what you ran and what showed.",
		"</handoff>",
	}
	return assembleBoundedHandoff(header, goal, conclusion, recent, paths, footer, maxRunes)
}

// CurrentUserTurnMessages keeps ONLY the single latest user turn with its
// verbatim text and attachments (0 historical messages replayed on resumed/reused DSH sessions).
func CurrentUserTurnMessages(messages []ai.ModelMessage) []ai.ModelMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return []ai.ModelMessage{messages[i]}
		}
	}
	if len(messages) > 0 {
		return []ai.ModelMessage{messages[len(messages)-1]}
	}
	return []ai.ModelMessage{}
}

// ThinHandoffMessages is thinHandoffModelMessages: leading system messages +
// one user message carrying the handoff and the latest user's own content
// (attachments kept as parts).
func ThinHandoffMessages(messages []ai.ModelMessage, threadTitle string) []ai.ModelMessage {
	var leading []ai.ModelMessage
	for _, m := range messages {
		if m.Role != "system" {
			break
		}
		leading = append(leading, m)
	}
	lastUser := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	if lastUser < 0 {
		if len(messages) > 0 {
			return messages[len(messages)-1:]
		}
		return []ai.ModelMessage{}
	}
	latest := messages[lastUser]
	handoff := ThinHandoffText(messages, threadTitle, 0)
	var combined ai.ModelMessage
	combined.Role = "user"
	if len(latest.Parts) > 0 {
		parts := make([]ai.ModelPart, 0, len(latest.Parts)+1)
		parts = append(parts, ai.TextPart(handoff))
		parts = append(parts, latest.Parts...)
		combined.Parts = parts
	} else {
		combined.Content = handoff + "\n\n--- Current user message ---\n" + latest.Content
	}
	combined.ProviderOptions = latest.ProviderOptions
	return append(leading, combined)
}
