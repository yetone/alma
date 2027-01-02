package herdr

// Codex CLI 0.180+ queues non-blocking request_user_input_async questions
// collapsed at the bottom of the TUI while continuing to work or after a turn:
//
//	• Queued follow-up inputs
//	  ? 1 question
//	    ⇧← to answer
//
// With multiple questions in the queue, "? 2 questions" appears instead.
// Pressing shift+left opens the interactive question overlay on screen.

import (
	"strconv"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

var (
	reCodexQueuedCount = lazyre.New(`^(?:[•●·]\s*)?\?\s+(\d+)\s+questions?\b`)
	reCodexQueuedHint  = lazyre.New(`(?i)(?:⇧←|shift\+←|shift\+left)\s+to\s+answer\b`)
)

// codexQueuedRow returns the line index of the "⇧← to answer" hint and the
// queued question count when Codex's collapsed async question indicator is
// visible near the bottom of the screen, or (-1, 0) otherwise.
func codexQueuedRow(lines []string) (row, count int) {
	start := max(0, len(lines)-25)
	for i := len(lines) - 1; i >= start; i-- {
		t := trimFrame(lines[i])
		if !reCodexQueuedHint.MatchString(t) {
			continue
		}
		for j, seen := i-1, 0; j >= start && seen < 2; j-- {
			prev := trimFrame(lines[j])
			if prev == "" {
				continue
			}
			seen++
			if m := reCodexQueuedCount.FindStringSubmatch(prev); m != nil {
				n, err := strconv.Atoi(m[1])
				if err == nil && n > 0 {
					return i, n
				}
			}
		}
	}
	return -1, 0
}

// isCodexQueuedPrompt reports whether p was built from Codex's collapsed
// "Queued follow-up inputs / ? N question / ⇧← to answer" indicator.
func isCodexQueuedPrompt(p *PendingPrompt) bool {
	return p != nil && len(p.Options) == 1 && len(p.Options[0].Keys) == 1 &&
		len(p.Options[0].Keys[0]) == 1 && p.Options[0].Keys[0][0] == "shift+left"
}

// codexQueuedQuestions turns Codex's collapsed async question indicator into
// a PendingPrompt whose action sends shift+left to open the overlay.
func codexQueuedQuestions(lines []string) *PendingPrompt {
	row, count := codexQueuedRow(lines)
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
	return &PendingPrompt{
		Question: &q,
		Options: []PromptOption{
			{Number: "1", Label: label, Keys: [][]string{{"shift+left"}}},
		},
		Cursor: -1,
		Hints:  &hints,
	}
}
