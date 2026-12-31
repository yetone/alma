package app

// ux_qreturn: a question the agent stops asking keeps what was written
// for it (after T3Code #38005). When a pending AskUserQuestion goes away
// without the user answering or dismissing it — the turn was stopped, the
// request expired — the custom answers typed into its card go back to the
// thread's composer instead of vanishing with the card.

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// msgQReturnDrafts moves the typed answers of questions no longer pending
// into their threads' composers.
func (a *App) msgQReturnDrafts(s *msgPendState) {
	if len(s.drafts) == 0 {
		return
	}
	pending := make(map[string]bool, len(s.questions))
	for _, q := range s.questions {
		pending[q.RequestID] = true
	}
	returned := false
	for rid, d := range s.drafts {
		if pending[rid] || s.responding[rid] {
			continue
		}
		delete(s.drafts, rid)
		text := msgQDraftText(d)
		if text == "" || d.thread == "" || a.draft == nil {
			continue
		}
		cur := strings.TrimRight(a.draft[d.thread], " \t\n")
		if cur != "" {
			text = cur + "\n\n" + text
		}
		a.poCancel("chat:"+d.thread, true)
		a.draft[d.thread] = text
		returned = true
	}
	if returned {
		a.showToast(i18n.T("askUserQuestion.answerReturned", "The question ended — your answer is back in the composer"))
	}
}

// msgQDraftText is the custom answers typed into a question card, one
// paragraph each.
func msgQDraftText(d *msgQDraft) string {
	if d == nil {
		return ""
	}
	var parts []string
	for _, c := range d.custom {
		if t := strings.TrimSpace(c); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}
