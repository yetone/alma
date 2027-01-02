package app

// A saved partial answer must still show why it ended after navigation or a
// restart: generation_error is transient, turnEndReason lives with the reply.

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// msgInterruptedText is the notice, or "" where it has nothing to add: a
// reply the person already answered, one whose error card is still up
// (ts.lastError), and a genfail- row, which is itself the error.
func msgInterruptedText(ts *threadState, m *api.Message, streaming bool) string {
	if !msgWasCut(ts, m, streaming) {
		return ""
	}
	return i18n.T("chat.responseInterrupted", "Response interrupted. The content above may be incomplete; send another message to continue.")
}

// msgWasCut reports whether m is the thread's last reply and a failure ended
// it with nothing else on the page to say so.
func msgWasCut(ts *threadState, m *api.Message, streaming bool) bool {
	if streaming || ts.data == nil || ts.lastError != "" {
		return false
	}
	i := msgCutAt(ts.data.Messages)
	return i >= 0 && ts.data.Messages[i].ID == m.ID
}

// msgCutAt is where the chat's last word is a reply a failure cut off, or
// -1. Alma's own rows after it don't count: her hourly "nothing to report"
// answers nobody, and would have taken the notice away with it.
func msgCutAt(msgs []api.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := &msgs[i]
		if m.Role() == "assistant" && metaString(m, "turnEndReason") == "error" && !msgMetaBool(m, "stopped") && !strings.HasPrefix(m.Message.ID, "genfail-") {
			return i
		}
		if !msgMachineRow(m) {
			return -1 // the chat went on
		}
	}
	return -1
}

func (a *App) msgInterrupted(c *ui.Context, p *theme.Palette, ts *threadState, m *api.Message, streaming bool) {
	text := msgInterruptedText(ts, m, streaming)
	if text == "" {
		return
	}
	a.msgInterruptedRow(c, p, ts, text).Margin(chatBlock, 0, 0, chatInset)
}

// botIMInterrupted is the same notice under a messenger stream. The stream
// draws no row for a reply of steps alone, so a turn cut off after them left
// the person's message with nothing under it, as if nobody had read it
// (postmortem/882).
func (a *App) botIMInterrupted(c *ui.Context, p *theme.Palette, ts *threadState) {
	if a.generating[ts.id] || ts.data == nil || ts.lastError != "" || a.redoOf(ts) != nil || msgCutAt(ts.data.Messages) < 0 {
		return
	}
	el, er := a.botIMExtra(ts.id)
	a.msgInterruptedRow(c, p, ts, i18n.T("chat.replyInterrupted", "Reply interrupted")).Margin(0, botIMPadX+er, 9.75, botIMPadX+el)
}

// msgInterruptedRow is the notice: what happened, and the button that runs
// the turn again.
func (a *App) msgInterruptedRow(c *ui.Context, p *theme.Palette, ts *threadState, text string) ui.Element {
	return ui.Row(c.Key("msg-interrupted")).Padding(8, 10).Gap(6).Radius(radiusMd).Role(ui.RoleStatus).
		Background(p.Destructive.Alpha(.06)).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, luCircleAlert).Size(13, 13).TextColor(p.Destructive).Shrink(0)
		ui.Text(c, text).FontSize(textSm).LineHeight(1.5).TextColor(p.Destructive).Grow(1).Shrink(1)
		switch a.retryTurnKind(ts.id) { // retry_key.go
		case retryTurnAgain:
			if a.a1ErrKeyed(c, p, "retry", i18n.T("chat.retryTurn", "Retry"), a.retryTurnKeys(ts.id, retryTurnAgain)) {
				a.retryTurn(ts.id, c.Now())
			}
		case retryTurnContinue:
			if a.a1ErrKeyed(c, p, "continue", i18n.T("chat.continueTurn", "Continue"), a.retryTurnKeys(ts.id, retryTurnContinue)) {
				a.retryTurn(ts.id, c.Now())
			}
		}
	})
}
