package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The prompt app editor's model row actions: PromptAppEditor.tsx renders
// the composer's own ToolSelectorAction and ReasoningEffortAction, so
// these reuse the composer ports with the editor's local state.

// szPaToolsKey is the private composer key the editor's tool selection
// lives under while the panel is shown. It never names a thread, so
// cmpPatchThread skips it (selectedTools/selectedMCPServers are the
// editor's local state; tools are saved with the app).
const szPaToolsKey = "\x00pa-editor"

// szPaEdExtra is the editor state the actions need.
type szPaEdExtra struct {
	effortP  cmpHover
	effortIn bool
	toolsP   cmpHover
	toolsIn  bool
	toolsWas bool
	mcp      []string // selectedMCPServers (not saved, as in Electron)
}

type szPaToolsFg struct{}
type szPaEffortFg struct{}

// szPaTools is ToolSelectorAction: the wrench with the selected count
// (built-in + MCP tools unless Auto, plus MCP servers), opening on hover
// (closing 150ms after the pointer leaves) or on click into the w-80
// standalone ToolSelectorPanel: title, layout toggle, Auto / Select all /
// Clear all, the 260px list and the MCP servers section.
func (a *App) szPaTools(c *ui.Context, p *theme.Palette, ed *qwPaEditor) {
	key := szPaToolsKey
	x := &ed.sz
	sel := cmpSel{auto: ed.toolsAuto, ids: ed.tools}
	count := len(x.mcp)
	if !sel.auto {
		count += len(sel.ids)
	}
	b := cmpAction(c.Key("sz-pa-tools"), p, i18n.T("chat.tools.button", "Tools"), false)
	fg := p.MutedForeground
	if !sel.auto && count > 0 {
		fg = p.Foreground.Alpha(0.85)
	}
	if b.Hovered() {
		fg = p.Foreground
	}
	fg = fadeColor(b, szPaToolsFg{}, fg, hoverDuration)
	b.Children(func() {
		ui.Icon(c, luWrench).Size(13, 13).TextColor(fg)
		if !sel.auto && count > 0 {
			ui.Text(c, itoa(count)).FontSize(11).FontWeight(500).LineHeight(1).TextColor(fg)
		}
	})

	h := &x.toolsP
	in := b.Hovered() || (h.open && x.toolsIn)
	h.track(a, c, b, in, b.Clicked())
	if h.open {
		// the standalone panel has no search box
		a.cmp.capsQ = ""
		a.cmpLoadLists()
	} else if x.toolsWas {
		a.cmp.capsMCPOpen = false // the composer collapses it on close too
	}
	x.toolsWas = h.open

	_, wh := c.Size()
	ab := b.Bounds()
	below := wh - (ab.Y + ab.H) - cmpCapsOffset - cmpCapsPad
	above := ab.Y - cmpCapsOffset - cmpCapsPad
	avail := max(max(below, above), 120)

	panel := a.cmpCard(c, p, b, h, cmpCapsW, cmpCapsOffset, func(panel ui.Element) {
		panel.MaxHeight(avail)
		a.cmp.tools[key] = &cmpSel{auto: ed.toolsAuto, ids: ed.tools}
		a.cmp.mcp[key] = x.mcp
		panel.Children(func() {
			a.cmpToolsPanel(c, p, key, sel, false, h.pres.entering)
		})
		if s := a.cmp.tools[key]; s != nil {
			ed.toolsAuto = s.auto
			if !s.auto {
				ed.tools = s.ids
			}
		}
		x.mcp = a.cmp.mcp[key]
	})
	x.toolsIn = panel.Hovered()
}

// szPaEffort is ReasoningEffortAction as the editor renders it: no
// availableEfforts (Off + low/medium/high/xhigh) and no Fast row; the
// lightbulb with the short label, a hover card (80ms in, 120ms out, w-64,
// sideOffset 10) of checkbox rows.
func (a *App) szPaEffort(c *ui.Context, p *theme.Palette, ed *qwPaEditor) {
	x := &ed.sz
	effort := ed.effort
	if effort == "" {
		effort = "off"
	}
	active := effort != "off"
	fg := p.MutedForeground
	if active {
		fg = p.Foreground.Alpha(0.85)
	}
	label := i18n.T("reasoning.button", "Reasoning")
	b := cmpAction(c.Key("sz-pa-effort"), p, label, false)
	if b.Hovered() {
		fg = p.Foreground
	}
	fg = fadeColor(b, szPaEffortFg{}, fg, hoverDuration)
	b.Children(func() {
		ui.Icon(c, cmpLightbulb).Size(13, 13).TextColor(fg)
		if active {
			ui.Text(c, cmpEffortShort[effort]).FontSize(11).FontWeight(500).LineHeight(1).TextColor(fg)
		}
	})
	h := &x.effortP
	in := b.Hovered() || (h.open && x.effortIn)
	h.track(a, c, b, in, b.Clicked())
	panel := a.cmpCard(c, p, b, h, 208, 10, func(panel ui.Element) {
		panel.Children(func() {
			ui.Column(c).Padding(9.75, 13).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, label).FontSize(textSm).FontWeight(500).LineHeight(1.25).TextColor(p.Foreground)
				ui.Text(c, i18n.T("reasoning.description", "Adjust the reasoning effort for models that support extended thinking.")).
					FontSize(textXs).LineHeight(1.375).TextColor(p.MutedForeground).Margin(3.25, 0, 0, 0)
			})
			ui.Scroll(c).Grow(1).Shrink(1).Children(func() {
				ui.Column(c).Padding(6.5, 13).Gap(6.5).Children(func() {
					for _, o := range []string{"off", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"} {
						if szPaEffortRow(c.Key("eff-"+o), p, o, o == effort) {
							ed.effort = o
						}
					}
				})
			})
		})
	})
	x.effortIn = panel.Hovered()
}

// szPaEffortRow is cmpEffortRow reporting the pick instead of writing the
// composer's effort.
func szPaEffortRow(c *ui.Context, p *theme.Palette, o string, sel bool) bool {
	row := ui.ButtonBase(c).Margin(0, -6.5).Padding(4.875, 6.5).Gap(9.75).Radius(radiusMd).AlignItems(ui.Start).
		Label(cmpEffortLabel[o])
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Transition(colorFade(hoverDuration)).Children(func() {
		cmpCheckBox(c, p, sel)
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
				if o == "off" {
					ui.Icon(c, cmpBan).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
				} else {
					op := float32(1)
					switch o {
					case "low":
						op = 0.4
					case "medium":
						op = 0.7
					}
					ui.Icon(c, cmpLightbulb).Size(13, 13).TextColor(p.Foreground.Alpha(op)).Shrink(0)
				}
				ui.Text(c, cmpEffortLabel[o]).FontSize(textSm).FontWeight(500).LineHeight(1.25).TextColor(p.Foreground)
			})
			ui.Text(c, i18n.T("reasoning.effortDesc."+o, "")).FontSize(textXs).LineHeight(1.375).TextColor(p.MutedForeground)
		})
	})
	return row.Clicked() && !sel
}
