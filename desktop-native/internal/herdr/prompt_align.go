package herdr

// The prompt in the agent's own words (iOS PendingPrompt.aligned, Android
// PendingPrompt.aligned). The screen is drawn for a terminal, and a panel
// beside the choices (an AskUserQuestion's preview, a diff) runs into the
// rows read off it, so the question, its labels and the panel above come
// out garbled. The tool call waiting for the answer, in the session's
// transcript, holds the question, its header, its choices and what they
// mean word for word. The screen still says which question is up, where
// the cursor is and what is ticked, so answering goes by it as before.

import "strings"

// PendingCalls is the latest turn's tool calls with no result yet: a
// question waiting for its answer, a command for its permission.
func PendingCalls(items []ChatItem) []ToolCall {
	if len(items) > 40 {
		items = items[len(items)-40:]
	}
	var out []ToolCall
	for _, it := range items {
		if it.Tool != nil && !it.Tool.Done {
			out = append(out, *it.Tool)
		}
	}
	return out
}

// AlignPrompt is p in the words of the calls it waits on; p itself is
// left as it was. nil stays nil.
func AlignPrompt(p *PendingPrompt, calls []ToolCall) *PendingPrompt {
	if p == nil {
		return nil
	}
	out := *p
	out.Options = append([]PromptOption(nil), p.Options...)
	if isCodexQueuedPrompt(p) {
		for k := len(calls) - 1; k >= 0; k-- {
			call := calls[k]
			if call.Name != "AskUserQuestion" && call.Name != "ask_user_question" {
				continue
			}
			qs, firstIdx, remaining := askUnansweredQuestions(call)
			if len(qs) == 0 {
				continue
			}
			cur := qs[firstIdx]
			if text, ok := cur["question"].(string); ok && text != "" {
				out.Question = &text
			}
			var header string
			if h, ok := cur["header"].(string); ok && h != "" {
				header = h
			}
			if len(qs) > 1 {
				pos := "Question " + chatItoa(firstIdx+1) + "/" + chatItoa(len(qs))
				if header != "" {
					header += " · " + pos
				} else {
					header = pos
				}
			}
			if header != "" {
				out.Header = &header
			}
			var details []string
			for _, label := range alignLabels(cur) {
				if label != "" {
					details = append(details, "• "+label)
				}
			}
			for _, next := range remaining {
				details = append(details, "Next: "+next)
			}
			if len(details) > 0 {
				out.Context = &PromptContext{Detail: details, Notes: []string{}}
			}
			return &out
		}
		return &out
	}
	for k := len(calls) - 1; k >= 0; k-- {
		call := calls[k]
		// agy's ask_question too (ask_user_question): its long choices wrap
		// on screen and read cut short (X: @blankrezzz).
		if call.Name != "AskUserQuestion" && call.Name != "ask_user_question" {
			continue
		}
		questions, _ := call.Input["questions"].([]any)
		// Of a few questions, the one whose choices are on screen.
		var best map[string]any
		bestScore := 0
		for _, raw := range questions {
			q, _ := raw.(map[string]any)
			labels := alignLabels(q)
			if len(labels) == 0 || len(labels) > len(p.Options) {
				continue
			}
			score := 0
			for i, l := range labels {
				if alignSameStart(l, p.Options[i].Label) {
					score++
				}
			}
			if score >= max(1, (len(labels)+1)/2) && score > bestScore {
				best, bestScore = q, score
			}
		}
		if best == nil {
			continue
		}
		choices, _ := best["options"].([]any)
		for i, raw := range choices {
			if l, ok := raw.(string); ok {
				out.Options[i].Label = l
				continue
			}
			choice, _ := raw.(map[string]any)
			if l, ok := choice["label"].(string); ok {
				out.Options[i].Label = l
			}
			d, _ := choice["description"].(string)
			out.Options[i].Detail = d
		}
		// Claude Code's own rows after them ("Type something", "Chat about
		// this"): the column the panel beside them starts at goes.
		for i := len(choices); i < len(out.Options); i++ {
			out.Options[i].Label = alignOwnColumn(out.Options[i].Label)
		}
		if q, ok := best["question"].(string); ok {
			out.Question = &q
		}
		out.Header = nil
		if h, ok := best["header"].(string); ok && h != "" {
			out.Header = &h
		}
		// What the screen showed above it was the panel, not a command.
		out.Context = nil
		return &out
	}
	// A permission's own choices aren't in the transcript: what a panel
	// beside them left on their rows, past a wide gap, goes.
	for i := range out.Options {
		out.Options[i].Label = alignOwnColumn(out.Options[i].Label)
	}
	if out.Question != nil {
		q := alignOwnColumn(*out.Question)
		out.Question = &q
	}
	// A command waiting for permission: the call has it whole.
	// Compared without spaces, since the screen wraps it; a command taller
	// than the screen shows only its end, so it is found inside the call's.
	// Every screen token must appear in order so parallel background agents
	// sharing the same `cd ~/worktree && ...` prefix don't align onto each
	// other's calls; an exact match wins over a partial prefix match.
	if p.Context != nil && p.Context.Command != nil {
		rawSeen := trimPromptEllipsis(*p.Context.Command)
		seenBare := alignBare(rawSeen)
		seen := []rune(seenBare)
		var matched *ToolCall
		var matchedCmd string
		for k := len(calls) - 1; k >= 0 && len(seen) > 0; k-- {
			call := calls[k]
			if call.Name != "Bash" {
				continue
			}
			command, _ := call.Input["command"].(string)
			whole := alignBare(command)
			if p.Context.Clipped {
				n := min(32, len(seen))
				if n < 8 || !strings.Contains(whole, string(seen[:n])) || !alignCommandMatches(rawSeen, whole) {
					continue
				}
			} else {
				wholeRunes := []rune(whole)
				n := min(24, len(seen), len(wholeRunes))
				if n < 4 || string(seen[:n]) != string(wholeRunes[:n]) || !alignCommandMatches(rawSeen, whole) {
					continue
				}
			}
			if seenBare == whole {
				c := call
				matched, matchedCmd = &c, command
				break
			}
			if matched == nil {
				c := call
				matched, matchedCmd = &c, command
			}
		}
		if matched != nil {
			ctx := *p.Context
			cmd := matchedCmd
			ctx.Command = &cmd
			ctx.FromCall = true
			if ctx.Title == "" && !ctx.Untitled {
				ctx.Title = "Bash command"
			}
			if d, _ := matched.Input["description"].(string); d != "" {
				ctx.Detail = []string{d}
			}
			out.Context = &ctx
		}
	}
	return &out
}

// alignCommandMatches reports whether every whitespace-delimited token of
// rawSeen appears in order inside whole (an unspaced candidate command).
func alignCommandMatches(rawSeen, whole string) bool {
	tokens := strings.Fields(trimPromptEllipsis(rawSeen))
	if len(tokens) == 0 {
		return false
	}
	pos := 0
	for _, tok := range tokens {
		tok = trimPromptEllipsis(tok)
		if tok == "" {
			continue
		}
		i := strings.Index(whole[pos:], tok)
		if i < 0 {
			return false
		}
		pos += i + len(tok)
	}
	return pos > 0
}

func alignLabels(q map[string]any) []string {
	opts, _ := q["options"].([]any)
	labels := make([]string, len(opts))
	for i, raw := range opts {
		switch o := raw.(type) {
		case string:
			labels[i] = o
		case map[string]any:
			labels[i], _ = o["label"].(string)
		}
	}
	return labels
}

// askUnansweredQuestions returns the questions of an ask call, the index of
// the first question not yet recorded in call.Result, and the texts of any
// subsequent unanswered questions.
func askUnansweredQuestions(call ToolCall) (qs []map[string]any, first int, remaining []string) {
	raw, _ := call.Input["questions"].([]any)
	for _, r := range raw {
		if q, ok := r.(map[string]any); ok {
			qs = append(qs, q)
		}
	}
	if len(qs) == 0 {
		return nil, 0, nil
	}
	first = -1
	for i, q := range qs {
		text, _ := q["question"].(string)
		answered := text != "" && call.Result != "" && strings.Contains(call.Result, `"`+text+`"="`)
		if answered {
			continue
		}
		if first < 0 {
			first = i
		} else if text != "" {
			remaining = append(remaining, text)
		}
	}
	if first < 0 {
		first = 0
	}
	return qs, first, remaining
}

func alignSqueezed(s string) string { return strings.Join(strings.Fields(s), " ") }

// alignBare is s without its whitespace.
func alignBare(s string) string { return strings.Join(strings.Fields(s), "") }

// alignFlat: without spaces and frame bars, as a question wrapped in Claude
// Code's box reads with a bar on every line.
func alignFlat(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '│' || r == '┃' || r == '║' {
			return -1
		}
		return r
	}, alignBare(s))
}

// alignSameStart: whether a label read off the screen starts as the
// transcript's does.
func alignSameStart(word, seen string) bool {
	a, b := []rune(alignSqueezed(word)), []rune(alignSqueezed(seen))
	n := min(12, len(a), len(b))
	return n > 0 && string(a[:n]) == string(b[:n])
}

// alignOwnColumn is a row's text before a wide gap, past which the panel
// beside it starts.
func alignOwnColumn(label string) string {
	if i := strings.Index(label, "   "); i >= 0 {
		return strings.TrimSpace(label[:i])
	}
	return label
}

// PromptFromCall is PendingPrompt.fromCall: the question the agent waits on,
// from its transcript alone, for when the screen can't be read (a link to a
// remote computer dropping, a read stuck behind it) or reads as no question.
// The banner said only "Waiting for you" while the transcript already held
// the question and its choices. Of a few questions, the one screen shows,
// else the first. Claude Code's own rows follow the choices, numbered as it
// numbers them, so a choice goes by its number.
func PromptFromCall(calls []ToolCall, screen string) *PendingPrompt {
	var call *ToolCall
	for k := len(calls) - 1; k >= 0; k-- {
		if calls[k].Name == "AskUserQuestion" || calls[k].Name == "ask_user_question" {
			call = &calls[k]
			break
		}
	}
	if call == nil {
		return nil
	}
	questions, _ := call.Input["questions"].([]any)
	if len(questions) == 0 {
		return nil
	}
	seen := alignFlat(screen)
	qs, firstIdx, _ := askUnansweredQuestions(*call)
	q, _ := questions[0].(map[string]any)
	if len(qs) > 0 && firstIdx < len(qs) {
		q = qs[firstIdx]
	}
	for _, raw := range questions {
		c, _ := raw.(map[string]any)
		text, _ := c["question"].(string)
		if words := []rune(alignFlat(text)); len(words) >= 8 && strings.Contains(seen, string(words[:min(24, len(words))])) {
			q = c
			break
		}
	}
	question, _ := q["question"].(string)
	if question == "" {
		return nil
	}
	multi, _ := q["multiSelect"].(bool)
	out := &PendingPrompt{Question: &question, Cursor: -1, Cancel: true, FromCall: true}
	choices, _ := q["options"].([]any)
	for i, raw := range choices {
		o := PromptOption{Number: chatItoa(i + 1)}
		switch c := raw.(type) {
		case string:
			o.Label = c
		case map[string]any:
			o.Label, _ = c["label"].(string)
			o.Detail, _ = c["description"].(string)
		}
		if multi {
			f := false
			o.Checked = &f
		}
		out.Options = append(out.Options, o)
	}
	if len(out.Options) == 0 {
		return nil
	}
	if call.Name == "AskUserQuestion" && !multi {
		for _, l := range []string{"Type something.", "Chat about this"} {
			out.Options = append(out.Options, PromptOption{Number: chatItoa(len(out.Options) + 1), Label: l})
		}
	}
	if h, ok := q["header"].(string); ok && h != "" {
		out.Header = &h
	}
	return out
}

// PromptShown: whether screen shows p's question with its first choice as a
// numbered row. The answer's line in the transcript repeats the question once
// it is answered, and a number sent then would go into the message field.
func PromptShown(p *PendingPrompt, screen string) bool {
	if p == nil || p.Question == nil || len(p.Options) == 0 {
		return false
	}
	seen := alignFlat(screen)
	q := []rune(alignFlat(*p.Question))
	first := []rune(alignFlat("1. " + p.Options[0].Label))
	return strings.Contains(seen, string(q[:min(24, len(q))])) && strings.Contains(seen, string(first[:min(16, len(first))]))
}

// PromptIndex is the row of seen's option i in now, the screen's prompt, when
// seen was built from the call: the same words, Claude Code's rows trimmed.
func PromptIndex(i int, seen, now *PendingPrompt) int {
	if !seen.FromCall || now.FromCall {
		return i
	}
	label := seen.Options[i].Label
	for k, o := range now.Options {
		if o.Label == label {
			return k
		}
	}
	trimmed := strings.TrimRight(label, ".")
	for k, o := range now.Options {
		if strings.HasPrefix(o.Label, trimmed) {
			return k
		}
	}
	return i
}
