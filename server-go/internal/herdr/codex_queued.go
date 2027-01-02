package herdr

// Codex CLI 0.180+ queues non-blocking request_user_input_async questions
// collapsed at the bottom of the TUI while continuing to work or after a turn:
//
//	• Queued follow-up inputs
//	  ? 1 question
//	    ⇧← to answer
//
// Pressing shift+left opens the interactive question overlay on screen.
// Mirrors shared/lib/herdr/prompt.ts codexQueuedRow / codexQueuedPrompt.

import (
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/lazyre"
)

var (
	codexQueuedCountRe = lazyre.New(`^(?:[•●·]` + jsS + `*)?\?` + jsS + `+([0-9]+)` + jsS + `+` + ci("question") + `[sS]?\b`)
	codexQueuedHintRe  = lazyre.New(`(?:⇧←|` + ci("shift") + `\+(?:←|` + ci("left") + `))` + jsS + `+` + ci("to") + jsS + `+` + ci("answer") + `\b`)
)

// CodexQueuedRow returns the line index of the "⇧← to answer" hint and the
// queued question count when Codex's collapsed async question indicator is
// visible near the bottom of the screen, or (-1, 0) otherwise.
func CodexQueuedRow(lines []string) (row, count int) {
	start := max(0, len(lines)-25)
	for i := len(lines) - 1; i >= start; i-- {
		t := strings.TrimFunc(lines[i], isFrame)
		if !codexQueuedHintRe.MatchString(t) {
			continue
		}
		for j, seen := i-1, 0; j >= start && seen < 2; j-- {
			prev := strings.TrimFunc(lines[j], isFrame)
			if prev == "" {
				continue
			}
			seen++
			if m := codexQueuedCountRe.FindStringSubmatch(prev); m != nil {
				n, err := strconv.Atoi(m[1])
				if err == nil && n > 0 {
					return i, n
				}
			}
		}
	}
	return -1, 0
}

func codexQueuedPrompt(lines []string) *pendingPrompt {
	row, count := CodexQueuedRow(lines)
	if row < 0 {
		return nil
	}
	q := "1 question waiting"
	label := "Answer question (⇧←)"
	if count > 1 {
		q = strconv.Itoa(count) + " questions waiting"
		label = "Answer questions (⇧←)"
	}
	hints := "⇧← to answer"
	return &pendingPrompt{
		question: &q,
		options: []promptOption{
			{number: "1", label: label, keys: [][]string{{"shift+left"}}},
		},
		hints: &hints,
	}
}
