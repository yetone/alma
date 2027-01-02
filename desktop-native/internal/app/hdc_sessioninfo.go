package app

// What Claude Code shows under its prompt box (origin herdr/SessionInfo.tsx):
// the model and its effort, the permission mode when it isn't the default,
// the folder and branch, and how full the context is. Only what the
// transcript says shows; nothing is guessed.

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	hdcEfforts = map[string]string{"low": "low effort", "medium": "medium effort", "high": "high effort",
		"xhigh": "extra high effort", "max": "max effort", "ultra": "ultra effort", "persistent": "persistent mode", "auto": "auto effort"}
	hdcModes = map[string]string{"plan": "plan mode", "acceptEdits": "accept edits", "bypassPermissions": "bypass permissions",
		"auto": "auto mode", "dontAsk": "don't ask"}
)

// hdcThousands is toLocaleString for an integer: 123,456.
func hdcThousands(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// What Claude Code shows under its prompt box no longer sits in a band of
// its own under the composer: the model and the permission mode ride in
// the composer's tool row (hdcPermChip, hdcComposerInfo), how full the
// context is after them (hdcContextMeter), and the branch and folder go up to
// the title (hdcBranch), so the composer reads as one quiet box.

// hdcComposerInfo is the model · effort after the attach button, for an
// agent whose model the chat can't pick from its list (Claude Code's and
// Codex's are the pickers, hdc_picker.go). With onModel, the model takes a
// click, which sends the agent's own /model, so switching needs no typing
// (Discord: -。-).
//
// Before the transcript names a model (a new session: Codex writes nothing
// until the first message) the chip still shows, as "Model", wherever it
// takes a click, so the model can be picked before anything is sent
// (X: @hanyitim).
func hdcComposerInfo(c *ui.Context, p *theme.Palette, st *herdr.AgentSettings, onModel func()) {
	if st == nil {
		st = &herdr.AgentSettings{}
	}
	// Before the first reply, what the session was started with (its
	// --model, ANTHROPIC_MODEL, settings model and effortLevel).
	model, effort := st.CurrentModel(), st.CurrentEffort()
	if model != "" || onModel != nil {
		name := herdr.ModelDisplayName(model)
		level := ""
		if effort != "" {
			level = effort
			if en, ok := hdcEfforts[effort]; ok {
				level = i18n.T("herdr.info.effort."+effort, en)
			}
		}
		title := i18n.T("herdr.info.model", "Model: {{model}}", "model", model)
		if model == "" {
			name = i18n.T("herdr.info.modelSection", "Model")
			title, level = "", ""
		}
		if level != "" {
			title += "\n" + level
		}
		fg := p.MutedForeground
		var item ui.Element
		if onModel != nil {
			if title != "" {
				title += "\n"
			}
			title += i18n.T("herdr.info.switchModel", "Click to switch model")
			b := ui.ButtonBase(c.Key("hdc-info-model")).AlignItems(ui.Center).Height(touchDim(22.75, touchTarget)).Padding(0, 4.875).MinWidth(touchDim(39, touchTarget)).Shrink(1).
				Radius(radiusMd).Label(name)
			if b.Hovered() {
				b.Background(p.Muted)
				fg = p.Foreground
			}
			if b.Clicked() {
				onModel()
			}
			item = z6Title(c, p, b, title)
		} else {
			item = z6Title(c, p, ui.Row(c.Key("hdc-info-model")).AlignItems(ui.Center).Height(22.75).Padding(0, 4.875).MinWidth(39).Shrink(1), title) // z6: title=, the system tooltip
		}
		item.Children(func() {
			spans := []ui.Span{{Text: name, Color: fg}}
			if level != "" {
				// Chrome's " · " is ~1.5px narrower than ours: tighten it.
				spans = append(spans, ui.Span{Text: " · ", Color: fg.Alpha(.7), LetterSpacing: -.5}, ui.Span{Text: level, Color: fg.Alpha(.7)})
			}
			ui.RichText(c, spans...).FontSize(textXs).LineHeight(lhXs).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).TextAlign(ui.Start)
		})
	}
}

// hdcModeTitle says the mode the agent's own session is on.
func hdcModeTitle(mode string) string {
	return i18n.T("herdr.info.modeTitle", "Permission mode: {{mode}}", "mode", hdcModeName(mode))
}

func hdcModeName(mode string) string {
	if en, ok := hdcModes[mode]; ok {
		return i18n.T("herdr.info.mode."+mode, en)
	}
	return mode
}

// hdcModeChip is the mode the agent's own session is on (plan, accept edits),
// when it isn't the default, after the model. When suppressAuto is true,
// "auto" is skipped: the shield before the model tells it (hdcPermChip).
func hdcModeChip(c *ui.Context, p *theme.Palette, st *herdr.AgentSettings, suppressAuto ...bool) {
	if st == nil {
		return
	}
	if len(suppressAuto) > 0 && suppressAuto[0] && strings.EqualFold(st.PermissionMode, "auto") {
		return
	}
	if st.PermissionMode != "" && st.PermissionMode != "default" && st.PermissionMode != "bypassPermissions" && st.PermissionMode != "dontAsk" && st.PermissionMode != "yolo" && st.PermissionMode != "dangerous" {
		label := hdcModeName(st.PermissionMode)
		item := z6Title(c, p, ui.Row(c.Key("hdc-info-mode")).AlignItems(ui.Center).Gap(3.25).Height(22.75).Padding(0, 4.875).MinWidth(39).Shrink(1),
			hdcModeTitle(st.PermissionMode))
		item.Children(func() {
			ui.Icon(c, hdciShieldAlert).Size(9.75, 9.75).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		})
	}
}

// hdcContextMeter is how full the context is, "48k", after the model;
// the exact count is its tooltip. With onCompact it is a button that sends
// the agent's own /compact, shown as just the icon before a count is known
// (Discord: -。-).
func hdcContextMeter(c *ui.Context, p *theme.Palette, st *herdr.AgentSettings, onCompact func()) {
	tokens := 0
	if st != nil {
		tokens = st.ContextTokens
	}
	if tokens == 0 && onCompact == nil {
		return
	}
	title := ""
	if tokens > 0 {
		title = i18n.T("herdr.info.contextTitle", "Context in use: {{tokens}} tokens (as of the latest reply)", "tokens", hdcThousands(tokens))
	}
	fg := p.MutedForeground
	var item ui.Element
	if onCompact != nil {
		if title != "" {
			title += "\n"
		}
		title += i18n.T("herdr.info.compact", "Click to compact the context")
		b := ui.ButtonBase(c.Key("hdc-info-context")).AlignItems(ui.Center).Justify(ui.Center).Gap(3.25).Height(touchDim(22.75, touchTarget)).MinWidth(touchDim(22.75, touchTarget)).Padding(0, 4.875).Shrink(0).
			Radius(radiusMd).Label(i18n.T("herdr.info.compactLabel", "Compact context"))
		if b.Hovered() {
			b.Background(p.Muted)
			fg = p.Foreground
		}
		if b.Clicked() {
			onCompact()
		}
		item = z6Title(c, p, b, title)
	} else {
		item = z6Title(c, p, ui.Row(c.Key("hdc-info-context")).AlignItems(ui.Center).Gap(3.25).Height(22.75).Padding(0, 4.875).Shrink(0), title)
	}
	item.Children(func() {
		ui.Icon(c, hdciLayers).Size(touchDim(9.75, 17), touchDim(9.75, 17)).TextColor(fg).Shrink(0)
		if tokens > 0 {
			ui.Text(c, herdr.CompactTokens(tokens)).FontSize(textXs).LineHeight(lhXs).FontFeatures("tnum").TextColor(fg).NoWrap()
		}
	})
}

const hdcBranchMinW = 39

// hdcBranch is the session's branch beside the title, the folder in its
// tooltip; with no branch, the folder stays in the title's tooltip only.
func hdcBranch(c *ui.Context, p *theme.Palette, st *herdr.AgentSettings, home string) bool {
	if st == nil || st.Cwd == "" || st.GitBranch == "" {
		return false
	}
	title := i18n.T("herdr.info.branch", "Git branch: {{branch}}", "branch", st.GitBranch) + "\n" + herdr.AbbreviateHome(st.Cwd, home)
	item := z6Title(c, p, ui.Row(c.Key("hdc-branch")).AlignItems(ui.Center).Gap(3.25).MinWidth(hdcBranchMinW).Shrink(2), title)
	item.Children(func() {
		ui.Icon(c, hdciGitBranch).Size(9.75, 9.75).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c, st.GitBranch).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	})
	return true
}
