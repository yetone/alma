package herdr

import (
	"strconv"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

// ZCode CLI renders approval and question prompts inside a rounded box
// (packages/tui/src/app-approval-panel.tsx, app-question-panel.tsx):
//
//	╭─ Approval required: Bash ─────────────────────────────╮
//	│ Reason                                                │
//	│ $ ls -la                                              │
//	│ > Allow once                                          │
//	│   Deny                                                │
//	╰─ Up/Down choose, Enter confirms, Esc denies ──────────╯
//
//	╭─ Question 1/2: Model ─────────────────────────────────╮
//	│ Which model should we use?                            │
//	│ > (*) Auto - Recommended                              │
//	│   ( ) Other - Type a custom answer                    │
//	╰─ Enter answers, s skips, o edits Other, Esc declines ─╯

var (
	zcodeQuestionTitleRe = lazyre.New(`^Question \d+/\d+:\s*(.*)$`)
	zcodeOptionRe        = lazyre.New(`^(>|\s)\s*(\(\*\)|\( \)|\[x\]|\[ \])\s+(.+)$`)
	zcodeApprovalRowRe   = lazyre.New(`^(>|\s)\s+(\S.*)$`)
)

func zcodePrompt(lines []string) *PendingPrompt {
	b := dimBoxOf(lines)
	if b == nil {
		return nil
	}
	if tool, ok := strings.CutPrefix(b.title, "Approval required:"); ok {
		return zcodeApprovalPrompt(strings.TrimSpace(tool), b)
	}
	if m := zcodeQuestionTitleRe.FindStringSubmatch(b.title); m != nil {
		return zcodeQuestionPrompt(strings.TrimSpace(m[1]), b)
	}
	if b.title == "Review answers" {
		return zcodeReviewPrompt(b)
	}
	return nil
}

func zcodeApprovalPrompt(tool string, b *dimBox) *PendingPrompt {
	var detail []string
	var options []PromptOption
	cursor := -1
	hints := ""
	for i := len(b.rows) - 1; i >= 0; i-- {
		row := b.rows[i]
		trimmed := strings.TrimSpace(row)
		if trimmed == "" {
			continue
		}
		if hints == "" && strings.Contains(trimmed, "Enter confirms") {
			hints = trimmed
			continue
		}
		if m := zcodeApprovalRowRe.FindStringSubmatch(row); m != nil && (len(options) > 0 || m[1] == ">" || strings.HasPrefix(row, "  ")) {
			// Only collect the trailing choice block; lines above it are reason/input/scope.
			if strings.HasPrefix(row, "> ") || strings.HasPrefix(row, "  ") {
				sel := m[1] == ">"
				options = append(options, PromptOption{
					Label:    strings.TrimSpace(m[2]),
					Selected: sel,
				})
				continue
			}
		}
		if len(options) > 0 {
			for j := i; j >= 0; j-- {
				if d := strings.TrimSpace(b.rows[j]); d != "" {
					detail = append([]string{d}, detail...)
				}
			}
			break
		}
	}
	if len(options) < 2 {
		return nil
	}
	for l, r := 0, len(options)-1; l < r; l, r = l+1, r-1 {
		options[l], options[r] = options[r], options[l]
	}
	for i := range options {
		options[i].Number = strconv.Itoa(i + 1)
		if options[i].Selected {
			cursor = i
		}
	}
	if hints == "" && b.foot != "" {
		hints = b.foot
	}
	title := "Approval required"
	if tool != "" {
		title = "Approval required: " + tool
	}
	q := title
	var hp *string
	if hints != "" {
		h := hints
		hp = &h
	}
	return &PendingPrompt{
		Question: &q,
		Options:  options,
		Context:  &PromptContext{Title: title, Detail: detail},
		Cursor:   cursor,
		Bare:     true,
		Cancel:   true,
		Hints:    hp,
	}
}

func zcodeQuestionPrompt(header string, b *dimBox) *PendingPrompt {
	var questionLines []string
	var options []PromptOption
	cursor := -1
	hints := ""
	for _, row := range b.rows {
		trimmed := strings.TrimSpace(row)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "Enter answers") || strings.Contains(trimmed, "Enter reviews") {
			hints = trimmed
			continue
		}
		if m := zcodeOptionRe.FindStringSubmatch(row); m != nil {
			sel := m[1] == ">"
			mark := m[2]
			var checked *bool
			if mark == "[x]" || mark == "[ ]" {
				v := mark == "[x]"
				checked = &v
			}
			if sel {
				cursor = len(options)
			}
			options = append(options, PromptOption{
				Number:   strconv.Itoa(len(options) + 1),
				Label:    strings.TrimSpace(m[3]),
				Selected: sel,
				Checked:  checked,
			})
			continue
		}
		if len(options) == 0 {
			questionLines = append(questionLines, trimmed)
		}
	}
	if len(options) == 0 {
		return nil
	}
	q := strings.Join(questionLines, " ")
	if q == "" {
		q = header
	}
	if hints == "" && b.foot != "" {
		hints = b.foot
	}
	var headPtr, hintPtr *string
	if header != "" {
		h := header
		headPtr = &h
	}
	if hints != "" {
		h := hints
		hintPtr = &h
	}
	return &PendingPrompt{
		Question: &q,
		Header:   headPtr,
		Options:  options,
		Cursor:   cursor,
		Bare:     true,
		Cancel:   true,
		Hints:    hintPtr,
	}
}

func zcodeReviewPrompt(b *dimBox) *PendingPrompt {
	var detail []string
	hints := ""
	for _, row := range b.rows {
		trimmed := strings.TrimSpace(row)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "Enter submits") {
			hints = trimmed
			continue
		}
		detail = append(detail, trimmed)
	}
	if len(detail) == 0 {
		return nil
	}
	q := "Review answers"
	var hintPtr *string
	if hints != "" {
		h := hints
		hintPtr = &h
	}
	return &PendingPrompt{
		Question: &q,
		Options: []PromptOption{
			{Number: "1", Label: "Submit", Selected: true, Keys: [][]string{{"enter"}}},
			{Number: "2", Label: "Edit", Keys: [][]string{{"tab"}}},
		},
		Context: &PromptContext{Title: "Review answers", Detail: detail},
		Cursor:  0,
		Bare:    true,
		Cancel:  true,
		Hints:   hintPtr,
	}
}
