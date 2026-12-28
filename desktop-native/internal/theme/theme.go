// Package theme carries Alma's design tokens (src/index.css :root and
// .dark) into MyGo themes, so the native app looks like the Electron one.
package theme

import "github.com/egoist/mygo/ui"

// Palette is the set of Alma tokens the views use beyond ui.Theme's.
type Palette struct {
	Dark bool

	tip *ui.TooltipLook

	Background, Foreground      ui.Color
	Card, CardForeground        ui.Color
	Popover, PopoverForeground  ui.Color
	Primary, PrimaryForeground  ui.Color
	Secondary, SecondaryFg      ui.Color
	Muted, MutedForeground      ui.Color
	Accent, AccentForeground    ui.Color
	Destructive                 ui.Color
	Border, Input, Ring         ui.Color
	Sidebar, SidebarForeground  ui.Color
	SidebarAccent, SidebarAccFg ui.Color
	SidebarBorder               ui.Color
	ChatUserBg, ChatUserFg      ui.Color
	Scrollbar                   ui.Color
	Sel                         ui.Color // a picked list row's wash (menus, pickers); zero: derived from Primary

	// Measured from the Electron renderer (scripts/reference.mjs).
	CardEdge      ui.Color // the floating sidebar's and rail's 1px edge
	CardShadow    ui.Color // a floating pill's shadow (the sidebar card: sbCardShadow)
	RowFg         ui.Color // an unselected sidebar row's title
	CodeBlockBg   ui.Color
	CodeBlockEdge ui.Color
	ComposerBg    ui.Color // the home composer's muted wash

	// InlineCodeBg and InlineCodeFg are a theme's own fill and ink for
	// inline code in chat (base30 inline_code_bg / inline_code_fg); zero:
	// derived from Foreground (fb1_markdown.go fb1InlineCode).
	InlineCodeBg, InlineCodeFg ui.Color

	// TerminalBg is a theme's own background for the terminal panel
	// (base30 terminal_bg); zero: TerminalBackground() gives Background.
	TerminalBg ui.Color

	Radius   float32
	FontSize float32
}

// TerminalBackground is the color the terminal panel is drawn on: the
// theme's own TerminalBg when set, else the app Background.
func (p *Palette) TerminalBackground() ui.Color {
	if p.TerminalBg != (ui.Color{}) {
		return p.TerminalBg
	}
	return p.Background
}

// Light is Magpie's light look, token for token (magpie
// internal/gui/assets/app.css :root): a pale grey window with white cards,
// hairlines in place of shadows, graphite text, and a softer graphite for what acts
// (no hue at all, not Magpie's indigo).
func Light() *Palette {
	return &Palette{
		Background: ui.Hex("#f4f4f6"), Foreground: ui.Hex("#1c1c21"), // --bg, --fg
		Card: ui.Hex("#ffffff"), CardForeground: ui.Hex("#1c1c21"), // --card
		Popover: ui.Hex("#ffffff"), PopoverForeground: ui.Hex("#1c1c21"), // --pop-bg
		Primary: ui.Hex("#45474e"), PrimaryForeground: ui.Hex("#ffffff"), // --accent, --accent-fg
		Secondary: ui.Hex("#f1f1f4"), SecondaryFg: ui.Hex("#4b4b53"), // --pill, --fg-2
		Muted: ui.Hex("#f1f1f4"), MutedForeground: ui.Hex("#85858d"), // --pill, --muted
		Accent: ui.Hex("#e9e9ee"), AccentForeground: ui.Hex("#1c1c21"), // --pill-hover
		Destructive: ui.Hex("#d64545"),                                                    // --red
		Border:      ui.Hex("#e3e3e8"), Input: ui.Hex("#e3e3e8"), Ring: ui.Hex("#45474e"), // --line, --accent
		Sidebar: ui.Hex("#f4f4f6"), SidebarForeground: ui.Hex("#4b4b53"), // --bg, --fg-2
		SidebarAccent: ui.Hex("#ffffff"), SidebarAccFg: ui.Hex("#1c1c21"), // the open page: --card
		SidebarBorder: ui.Hex("#e3e3e8"),
		ChatUserBg:    ui.Hex("#ffffff"), ChatUserFg: ui.Hex("#1c1c21"),
		Scrollbar: ui.Hex("#b9b9c2"), // --faint
		Sel:       ui.Hex("#ececef"), // --sel
		CardEdge:  ui.Hex("#e3e3e8"), CardShadow: ui.RGBA(20, 22, 30, 0.16),
		RowFg:       ui.Hex("#4b4b53"),
		CodeBlockBg: ui.Hex("#f9f9fb"), CodeBlockEdge: ui.Hex("#ececf0"), // --card-2, --line-2
		ComposerBg: ui.Hex("#ffffff"),
		Radius:     10, FontSize: 13,
	}
}

// Dark is Magpie's dark look, token for token (app.css's dark :root).
func Dark() *Palette {
	return &Palette{
		Dark:       true,
		Background: ui.Hex("#1a1a1e"), Foreground: ui.Hex("#ededf1"),
		Card: ui.Hex("#232327"), CardForeground: ui.Hex("#ededf1"),
		Popover: ui.Hex("#26262b"), PopoverForeground: ui.Hex("#ededf1"),
		Primary: ui.Hex("#c6c8ce"), PrimaryForeground: ui.Hex("#17181b"),
		Secondary: ui.Hex("#2d2d33"), SecondaryFg: ui.Hex("#b9b9c1"),
		Muted: ui.Hex("#2d2d33"), MutedForeground: ui.Hex("#8b8b94"),
		Accent: ui.Hex("#36363d"), AccentForeground: ui.Hex("#ededf1"),
		Destructive: ui.Hex("#f28b82"),
		Border:      ui.Hex("#333339"), Input: ui.Hex("#333339"), Ring: ui.Hex("#c6c8ce"),
		Sidebar: ui.Hex("#1a1a1e"), SidebarForeground: ui.Hex("#b9b9c1"),
		SidebarAccent: ui.Hex("#232327"), SidebarAccFg: ui.Hex("#ededf1"),
		SidebarBorder: ui.Hex("#333339"),
		ChatUserBg:    ui.Hex("#232327"), ChatUserFg: ui.Hex("#ededf1"),
		Scrollbar: ui.Hex("#56565f"),
		Sel:       ui.Hex("#2f3035"),
		CardEdge:  ui.Hex("#333339"), CardShadow: ui.RGBA(0, 0, 0, 0.55),
		RowFg:       ui.Hex("#b9b9c1"),
		CodeBlockBg: ui.Hex("#1f1f23"), CodeBlockEdge: ui.Hex("#2c2c32"),
		ComposerBg: ui.Hex("#232327"),
		Radius:     10, FontSize: 13,
	}
}

// SoftDark is Dark lifted a step for long reading (Settings → Theme → Soft
// Dark): Magpie's #1a1a1e window (L* 9) under #ededf1 text (14.9:1) makes
// thin strokes, CJK above all, halo on the near-black. Every layer moves up
// about one step, the same neutral hue and the same gaps between layers,
// and body text eases to #e2e2e7 (12.3:1, near ChatGPT's #212121/#ececec).
func SoftDark() *Palette {
	return &Palette{
		Dark:       true,
		Background: ui.Hex("#222226"), Foreground: ui.Hex("#e2e2e7"),
		Card: ui.Hex("#2a2a2f"), CardForeground: ui.Hex("#e2e2e7"),
		Popover: ui.Hex("#2d2d33"), PopoverForeground: ui.Hex("#e2e2e7"),
		Primary: ui.Hex("#c6c8ce"), PrimaryForeground: ui.Hex("#17181b"),
		Secondary: ui.Hex("#34343a"), SecondaryFg: ui.Hex("#b9b9c1"),
		Muted: ui.Hex("#34343a"), MutedForeground: ui.Hex("#96969f"),
		Accent: ui.Hex("#3c3c43"), AccentForeground: ui.Hex("#e2e2e7"),
		Destructive: ui.Hex("#f28b82"),
		Border:      ui.Hex("#3a3a41"), Input: ui.Hex("#3a3a41"), Ring: ui.Hex("#c6c8ce"),
		Sidebar: ui.Hex("#222226"), SidebarForeground: ui.Hex("#b9b9c1"),
		SidebarAccent: ui.Hex("#2a2a2f"), SidebarAccFg: ui.Hex("#e2e2e7"),
		SidebarBorder: ui.Hex("#3a3a41"),
		ChatUserBg:    ui.Hex("#2a2a2f"), ChatUserFg: ui.Hex("#e2e2e7"),
		Scrollbar: ui.Hex("#5c5c66"),
		Sel:       ui.Hex("#37383e"),
		CardEdge:  ui.Hex("#3a3a41"), CardShadow: ui.RGBA(0, 0, 0, 0.55),
		RowFg:       ui.Hex("#b9b9c1"),
		CodeBlockBg: ui.Hex("#26262b"), CodeBlockEdge: ui.Hex("#333339"),
		ComposerBg: ui.Hex("#2a2a2f"),
		Radius:     10, FontSize: 13,
	}
}

// For returns the palette for an appearance.
func For(dark bool) *Palette {
	if dark {
		return Dark()
	}
	return Light()
}

// UI builds the MyGo theme from a palette. Menu/dropdown hovers use Muted,
// never Accent (CLAUDE.md: the dark accent is a bright green).
func (p *Palette) UI() *ui.Theme {
	var t *ui.Theme
	if p.Dark {
		t = ui.DarkTheme()
	} else {
		t = ui.LightTheme()
	}
	t.Background = p.Background
	t.Surface = p.Card
	t.SurfaceHover = p.Muted
	t.SurfacePressed = p.Secondary
	t.Border = p.Border
	t.Text = p.Foreground
	t.TextMuted = p.MutedForeground
	t.Accent = p.Primary
	t.AccentHover = p.Primary.Mix(p.Foreground, 0.08)
	t.AccentPressed = p.Primary.Mix(p.Foreground, 0.16)
	t.AccentText = p.PrimaryForeground
	t.Danger = p.Destructive
	t.Selection = r3Selection(p)
	t.SelectionText = s1SelectionText(p)
	t.Focus = p.Ring
	t.Scrollbar = p.Scrollbar
	// --scrollbar-size is 8px, but its thumb has a 2px transparent border
	// (background-clip: padding-box): what shows is 4px wide.
	t.ScrollbarWidth = 4
	t.Radius = 6
	t.Spacing = 4
	t.FontSize = p.FontSize
	t.Tooltip = p.tipLook()
	return t
}

// Tooltip draws Element.Tooltip's tip in the app's look, set by package
// app; until then the same box without its motion. mygo's own is the
// inverse box, light in a dark theme, unlike every TooltipContent origin
// draws.
var Tooltip func(c *ui.Context, p *Palette, anchor ui.Element, text string)

// tipLook is the palette's Element.Tooltip look, made once so the themes
// UI builds from one palette stay equal.
func (p *Palette) tipLook() *ui.TooltipLook {
	if p.tip == nil {
		p.tip = &ui.TooltipLook{Show: func(c *ui.Context, anchor ui.Element, text string) {
			if Tooltip != nil { // read late: package vars build themes before init runs
				Tooltip(c, p, anchor, text)
				return
			}
			ui.TooltipBase(c, anchor, func(tip ui.Element) {
				tip.Margin(0, 0, 6, 0).MaxWidth(320).Padding(4.875, 9.75).Radius(6.5).
					Background(p.Popover).Border(1, p.Border).Shadow(0, 4, 6, -1, ui.RGBA(0, 0, 0, 0.1))
				tip.Children(func() { ui.Text(c, text).FontSize(p.FontSize * 0.75).TextColor(p.PopoverForeground) })
			})
		}}
	}
	return p.tip
}
