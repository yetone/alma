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
	// Keep the whole closing run of text and files. A promoted thought,
	// a file alone or text nested in a Task isn't a closing answer.
	answer, hasText := len(d.groups), false
	for answer > 0 {
		g := d.groups[answer-1]
		pt := &m.Message.Parts[g.start]
		if g.kind == msgGroupText && pt.Type == "text" {
			hasText = hasText || strings.TrimSpace(pt.Text) != ""
		} else if g.kind != msgGroupFile {
			break
		}
		answer--
	}
	if answer == 0 || !hasText {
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
	// Inline artifacts use the first text part to draw ALL the text,
	// even across tools. Never fold away that part (x1_artifacts.go).
	mayHaveArt := false
	// Handoff requests change independently of the derived parts. Check
	// nested tools too, including those drawn inside a Task.
	for i := range m.Message.Parts {
		pt := &m.Message.Parts[i]
		if !pt.IsTool() {
			if pt.Type == "text" && !mayHaveArt {
				mayHaveArt = strings.Contains(pt.Text, msgFence3) || strings.Contains(pt.Text, "<artifact")
			}
			continue
		}
		// These tools draw content of their own in the process groups.
		if name := msgToolName(pt); bpgIsTool(name) || msgIsCompletion(name) || a.n1ImageResultTool(pt) {
			return turnFold{}, 0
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
	if mayHaveArt {
		if art, _ := a.x1ArtRead(m, false); art != nil && len(art.arts) > 0 && art.first < d.groups[answer].start {
			return turnFold{}, 0
		}
	}
	f.processKey = "process:" + ledger.SendKey(m)
	return f, answer
}

// processStart returns the first group after the folded work. Only clicks write state.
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
