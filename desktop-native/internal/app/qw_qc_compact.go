package app

// Quick Chat's own pieces of the shared chat view (src/pages/QuickChat.tsx):
// the compact message list (px-2 py-2, space-y-2 pb-4, no per-row gutters),
// its scroll-to-bottom floater, the standalone wrench ToolSelectorAction
// that replaces the main composer's "Tools & Skills" popover, and the
// model/tool defaults QuickChat starts with.

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	qwQcFloatBottom = 12   // bottom: inputHeight + 12
	qwQcToolsListH  = 260  // ToolSelectorPanel's max-h-[260px] when not embedded
	qwQcPad         = 6.5  // px-2 / py-2 / space-y-2
	qwQcListBottom  = 19.5 // m2: pb-4 + py-2 (the end sentinel's space-y-2 is the row's own bottom)
)

type qwQcScaleKey struct{}
type qwQcToolsFgKey struct{}

// qwQcListPad is the message list's padding: the main window's
// (top, right, bottom, left) unless this is Quick Chat, whose scroll box is
// px-2 py-2 with the content's pb-4 under the last message.
func (a *App) qwQcListPad(top, right, bottom, left float32) (float32, float32, float32, float32) {
	if !a.qwQuickChat() {
		return top, right, bottom, left
	}
	// The last row's own bottom (space-y-2 on the end sentinel) plus this
	// make space-y-2 + pb-4 + py-2.
	return qwQcPad, qwQcPad, qwQcListBottom, qwQcPad
}

// qwQcRowPad is a message row's padding: Quick Chat's ChatMessageCards sit
// edge to edge, space-y-2 apart.
func (a *App) qwQcRowPad(top, right, bottom, left float32) (float32, float32, float32, float32) {
	if !a.qwQuickChat() {
		return top, right, bottom, left
	}
	return 0, 0, qwQcPad, 0
}

// qwQcOverlays draws Quick Chat's list overlays in place of the main
// window's (scroll button, timeline, split target, debug panel) and reports
// whether it did.
func (a *App) qwQcOverlays(c *ui.Context, p *theme.Palette, ts *threadState) bool {
	if !a.qwQuickChat() {
		return false
	}
	a.qwQcFloater(c, p, ts)
	return true
}

// qwQcFloater is QuickChat's scroll-to-bottom Button: w-10 h-10
// rounded-full, border-border/60 bg-background/70 (dark: white/10,
// background/30), text-foreground/80, shadow-2xl, backdrop-blur-lg,
// hover:scale-110 over 200ms, ArrowDown w-4; shown while the list has
// overflow and does not follow its end; bottom = inputHeight + 12.
func (a *App) qwQcFloater(c *ui.Context, p *theme.Palette, ts *threadState) {
	if ts.data == nil || len(ts.data.Messages) == 0 || ts.list.AtEnd() {
		return
	}
	ui.Row(c.Key("qc-scroll-row")).Absolute().Left(0).Right(0).Bottom(qwQcFloatBottom).Justify(ui.Center).PassThrough().Children(func() {
		label := i18n.T("quickChat.scrollToBottom", "Scroll to bottom")
		size := touchDim(cvBtnSize, touchTarget)
		b := ui.ButtonBase(c.Key("qc-scroll-bottom")).Size(size, size).Radius(size / 2).Label(label).Tooltip(label).Justify(ui.Center).AlignItems(ui.Center)
		hovered := b.Hovered()
		fg := p.Foreground.Alpha(0.8)
		border := p.Border.Alpha(0.6)
		tint := p.Background.Alpha(0.7)
		if p.Dark {
			fg = ui.RGBA(255, 255, 255, 0.8)
			border = ui.RGBA(255, 255, 255, 0.1)
			tint = p.Background.Alpha(0.3)
		}
		if hovered {
			fg = p.Foreground
		}
		frost(b, true, 16, tint)
		b.Border(1, border).Shadow(0, 25, 50, -12, ui.RGBA(0, 0, 0, 0.25))
		sc := float32(1)
		if hovered {
			sc = 1.1
		}
		if b.TouchHighlighted() {
			sc = .94
		}
		if sc = fadeValue(b, qwQcScaleKey{}, sc, cvBtnDur); sc != 1 {
			b.TransformOrigin(0.5, 0.5).Scale(sc, sc)
		}
		b.Children(func() {
			ui.Icon(c, cviArrowDown).Size(touchDim(13, 20), touchDim(13, 20)).TextColor(fg)
		})
		if b.Clicked() {
			ts.list.FollowEnd = true
			ts.list.ScrollToEnd()
		}
	})
}

// qwQcTools is ToolSelectorAction: the wrench with the selected count
// (built-in tools unless Auto, plus MCP servers), opening on hover (closing
// 150ms after the pointer leaves) or on click, into a w-80 popover of the
// standalone ToolSelectorPanel (title, layout toggle, description, Auto /
// Select all / Clear all, a 260px list, MCP servers).
func (a *App) qwQcTools(c *ui.Context, p *theme.Palette, key string, disabled bool) {
	tools := a.cmpTools(key)
	mcp := a.cmp.mcp[key]
	count := len(mcp)
	if !tools.auto {
		count += len(tools.ids)
	}
	b := cmpAction(c.Key("qc-tools"), p, i18n.T("chat.tools.button", "Tools"), disabled)
	fg := p.MutedForeground
	if !tools.auto && count > 0 {
		fg = p.Foreground.Alpha(0.85)
	}
	if b.Hovered() && !disabled {
		fg = p.Foreground
	}
	fg = fadeColor(b, qwQcToolsFgKey{}, fg, hoverDuration)
	b.Children(func() {
		cmpActionGlyph(c, luWrench).TextColor(fg)
		if !tools.auto && count > 0 {
			ui.Text(c, itoa(count)).FontSize(touchDim(11, 14)).FontWeight(500).LineHeight(1).TextColor(fg)
		}
	})

	// The same hover state as the main composer's popover, so the panel's
	// blur-to-hide check (qwQcBlur: capsIn) keeps working.
	h := &a.cmp.capsP
	if !h.claim(key, cmpActionClaim(b) && !disabled) {
		return
	}
	in := (b.Hovered() && !disabled) || (h.open && a.cmp.capsIn)
	h.track(a, c, b, in, b.Clicked() && !disabled)
	if disabled {
		h.open = false
	}
	a.cmp.capsQ = "" // the standalone panel has no search box
	if !h.open {
		a.cmp.capsMCPOpen = false
	} else {
		a.cmpLoadLists()
	}

	// max-h-[var(--radix-popover-content-available-height)]: the larger of
	// the room below and above the trigger, less collisionPadding.
	_, wh := c.Size()
	ab := b.Bounds()
	below := wh - (ab.Y + ab.H) - cmpCapsOffset - cmpCapsPad
	above := ab.Y - cmpCapsOffset - cmpCapsPad
	avail := max(max(below, above), 120)

	panel := a.cmpCard(c, p, b, h, cmpCapsW, cmpCapsOffset, func(panel ui.Element) {
		panel.MaxHeight(avail)
		panel.Children(func() {
			a.cmpToolsPanel(c, p, key, tools, disabled, h.pres.entering)
		})
	})
	a.cmp.capsIn = panel.Hovered()
}

// qwQcToolsTitle is the standalone ToolSelectorPanel's header top: "Tools"
// (text-sm font-medium leading-tight) with the size-7 layout toggle, then
// the description (mt-1 text-xs leading-snug); the buttons follow mt-2.
// Nothing outside Quick Chat, where the panel is embedded.
func (a *App) qwQcToolsTitle(c *ui.Context, p *theme.Palette, key string) {
	if !a.qwQuickChat() && key != szPaToolsKey {
		return
	}
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Text(c, i18n.T("chat.tools.button", "Tools")).FontSize(textSm).FontWeight(500).LineHeight(1.25).TextColor(p.Foreground).Grow(1)
		compact := a.cmpCompactView(key)
		ic := cmpLayoutGrid
		if compact {
			ic = cmpLayoutList
		}
		lb := ghostIcon{w: 22.75, radius: radiusMd, icon: 13, fg: p.Foreground, hoverBg: pillHover(p)}.
			build(c.Key("qc-tools-layout"), p, ic, i18n.T("chat.tools.switchLayout", "Switch layout"))
		if lb.Clicked() {
			a.cmpSetCompactView(key, !compact)
		}
	})
	ui.Text(c, i18n.T("chat.tools.description", "Allow Alma to use the selected tools for the next response.")).
		FontSize(textXs).LineHeight(1.375).TextColor(p.MutedForeground).Margin(3.25, 0, 6.5, 0)
}

// qwQcToolsListMax caps the standalone panel's tool list (max-h-[260px]).
func (a *App) qwQcToolsListMax(sc ui.Element, key string) {
	if a.qwQuickChat() || key == szPaToolsKey {
		sc.MaxHeight(qwQcToolsListH)
	}
}

// qwQcEnsureDefaults gives a fresh Quick Chat what QuickChat.tsx starts
// with: no tools (selectedTools = [], not Auto) and, when no model is
// picked yet, the most recently used model (models[0] of the list sorted by
// settings.chat.modelUsageHistory, then "<provider> - <name>"), which
// handleModelSelect then records as used.
func (a *App) qwQcEnsureDefaults() {
	a.cmpInit()
	if a.current == "" && a.cmp.tools[""] == nil {
		a.cmp.tools[""] = &cmpSel{}
	}
	if a.draftModel != "" || len(a.models) == 0 || a.settingsTree == nil {
		return
	}
	if k := qwQcUsageFirst(a.models, a.qwQcUsage()); k != "" {
		a.draftModel = k
		a.qwQcRecordUsage(k)
	}
}

// qwQcUsage reads settings.chat.modelUsageHistory (model key -> ms).
func (a *App) qwQcUsage() map[string]float64 {
	out := map[string]float64{}
	if h, ok := a.settingAt("chat.modelUsageHistory").(map[string]any); ok {
		for k, v := range h {
			if f, ok := v.(float64); ok {
				out[k] = f
			}
		}
	}
	return out
}

// qwQcSortByUsage is useModelUsage's sortModelsByUsage: most recently used
// first, unused (equal) models by "<providerName> - <name>".
func qwQcSortByUsage(models []api.Model, usage map[string]float64) []api.Model {
	out := append([]api.Model(nil), models...)
	sort.SliceStable(out, func(i, j int) bool {
		ua, ub := usage[out[i].Key()], usage[out[j].Key()]
		if ua != ub {
			return ua > ub
		}
		ni := strings.ToLower(out[i].ProviderName + " - " + out[i].Name)
		nj := strings.ToLower(out[j].ProviderName + " - " + out[j].Name)
		return ni < nj
	})
	return out
}

func qwQcUsageFirst(models []api.Model, usage map[string]float64) string {
	if s := qwQcSortByUsage(models, usage); len(s) > 0 {
		return s[0].Key()
	}
	return ""
}

// qwQcRecordUsage is recordModelUsage: modelUsageHistory[model] = now,
// saved with the rest of settings.chat. Only Quick Chat records it.
func (a *App) qwQcRecordUsage(model string) {
	if !a.qwQuickChat() || model == "" || a.client == nil {
		return
	}
	chat := map[string]any{}
	if cur, ok := a.settingsTree["chat"].(map[string]any); ok {
		for k, v := range cur {
			chat[k] = v
		}
	}
	hist := map[string]any{}
	if cur, ok := chat["modelUsageHistory"].(map[string]any); ok {
		for k, v := range cur {
			hist[k] = v
		}
	}
	hist[model] = float64(nowMs())
	chat["modelUsageHistory"] = hist
	if a.settingsTree != nil {
		a.settingsTree["chat"] = chat
	}
	cl := a.client
	go func() { _ = cl.UpdateSettings(a.ctx, map[string]any{"chat": chat}) }()
}
