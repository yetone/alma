package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/ledger"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// completedProcess works on the same logical reply as msgRow (including
// resumed attempts). Keep the groups intact so reopening uses the original
// part keys, Markdown, Task cards and activity timelines.
func (a *App) completedProcess(m *api.Message, d *msgDerived, streaming bool) (turnFold, int) {
	if streaming || !truthy(a.settingAt("chat.autoCollapseTurnProcess")) || m.Role() != "assistant" ||
		msgMetaBool(m, "stopped") || n1NonAnswerTurnEnds[metaString(m, "turnEndReason")] {
		return turnFold{}, 0
	}
	// Only a real closing text counts. A progress update before a trailing
	// tool, promoted reasoning or a Task child's text isn't the answer.
	answer := -1
	for i := len(d.groups) - 1; i >= 0; i-- {
		g := d.groups[i]
		pt := &m.Message.Parts[g.start]
		if g.kind == msgGroupFile || (pt.Type == "text" && strings.TrimSpace(pt.Text) == "") {
			continue
		}
		if pt.Type == "text" {
			answer = i
		}
		break
	}
	if answer <= 0 {
		return turnFold{}, 0
	}
	f := *turnFoldFor(m, d)
	// Count each standalone card once. The toolbar's Task keys also
	// include nested cards and TaskOutput calls already counted in rails.
	f.units -= len(f.tasks)
	for _, g := range d.groups[:answer] {
		if g.kind == msgGroupTool {
			f.units++
		}
	}
	if f.units == 0 {
		return turnFold{}, 0
	}
	// Handoff requests change independently of the derived parts. Check
	// nested tools too, including those drawn inside a Task.
	for i := range m.Message.Parts {
		pt := &m.Message.Parts[i]
		if !pt.IsTool() {
			continue
		}
		if msgPartWaits(pt) || a.msgHeld(pt) {
			return turnFold{}, 0
		}
		if a.msgPend != nil {
			for _, q := range a.msgPend.questions {
				if id := q.ToolCallID(); id != "" && (id == pt.ToolCallID || id == msgCanonCallID(pt.ToolCallID)) {
					return turnFold{}, 0
				}
			}
		}
		if w6IsAskQuestion(msgToolName(pt)) && pt.State != "output-error" {
			if _, _, answered := a.msgQSummary(pt); !answered {
				return turnFold{}, 0
			}
		}
	}
	f.processKey = "process:" + ledger.SendKey(m)
	return f, answer
}

// processStart returns the first visible group. Only clicks write state.
func (a *App) processStart(c *ui.Context, p *theme.Palette, f turnFold, answer int, duration string) int {
	open := a.msgState().processOpen[f.processKey]
	label := msgPlural("activity.phase.steps", "{{count}} step", "{{count}} steps", f.units)
	if duration != "" {
		label += " · " + i18n.T("chat.workedFor", "Worked for {{duration}}", "duration", duration)
	}
	icon := msgIcChevronRight
	if open {
		icon = msgIcChevronDown
	}
	btn := ui.ButtonBase(c.Key(f.processKey)).Label(label).Padding(5, 0).Gap(5).AlignItems(ui.Center)
	a.w5ActRoot(c, f.processKey, btn).Children(func() {
		ui.Icon(c, icon).Size(11, 11).TextColor(p.MutedForeground)
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Unselectable()
	})
	if btn.Clicked() {
		a.w5ActAnchorStart(c, f.processKey)
		a.turnFoldSet([]turnFold{f}, !open, c.Now())
	}
	if open {
		return 0
	}
	return answer
}
