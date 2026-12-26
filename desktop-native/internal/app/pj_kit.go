package app

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// pjState is everything this area keeps per App: the project card, time
// clues, scratch references, snippets/bundles, reference dialogs,
// crystallization and the first-run permissions screen.
type pjState struct {
	card    pjCardState
	clues   pjCluesState
	scratch pjScratchState
	snip    pjSnippetState
	bundle  pjBundleState
	msgRefs pjMsgRefsState
	link    pjLinkState
	dock    pjDockState
	crystal pjCrystalDlgState
	perm    pjPermScreen
}

var (
	pjStatesMu sync.Mutex
	pjStates   = map[*App]*pjState{}
)

func (a *App) pj() *pjState {
	pjStatesMu.Lock()
	defer pjStatesMu.Unlock()
	st := pjStates[a]
	if st == nil {
		st = &pjState{}
		pjStates[a] = st
	}
	return st
}

// pjErr is an error's user-facing text (the server's {"error"} message).
func pjErr(err error) string {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Message != "" {
		return ae.Message
	}
	var ce *api.PjCodeError
	if errors.As(err, &ce) && ce.Message != "" {
		return ce.Message
	}
	return err.Error()
}

// pjDlgColors are DialogContent's bg, text, border and shadow tint.
func pjDlgColors(p *theme.Palette) (bg, fg, edge, shadow ui.Color) {
	if p.Dark {
		return ui.Hex("#262626"), ui.Hex("#f3f4f6"), ui.Hex("#404040").Alpha(0.5), ui.RGBA(0, 0, 0, 0.3)
	}
	return ui.Hex("#ffffff"), ui.Hex("#1e2939"), ui.Hex("#e5e7eb").Alpha(0.6), ui.RGBA(0, 0, 0, 0.25)
}

// pjTitleColor is DialogTitle's text-gray-700 / dark:text-gray-200.
func pjTitleColor(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#e5e7eb")
	}
	return ui.Hex("#364153")
}

// pjDescColor is DialogDescription's gray-500 / dark:gray-400.
func pjDescColor(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#99a1af")
	}
	return ui.Hex("#6a7282")
}

// pjDlgOpts places a pjDialog: w wide (clamped to the window), top < 0
// centers it vertically, else it sits top px down; maxH is a fraction of
// the window height; fixedH > 0 pins its height.
type pjDlgOpts struct {
	w, top, maxH, fixedH float32
}

// pjDialog is shadcn's Dialog (fade + zoom-95, frosted black/30 backdrop,
// Escape and outside click close) with the panel's content left to fn,
// which builds directly into the panel column (no scroll).
func pjDialog(c *ui.Context, p *theme.Palette, key string, pres *presence, open bool, onClose func(), o pjDlgOpts, fn func()) {
	if !pres.shown(open) {
		return
	}
	ww, wh := c.Size()
	ui.Overlay(c, func() {
		root := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if open {
			root.Modal()
		} else {
			root.PassThrough()
		}
		v := pres.progress(root, open, dialogDuration, cssEaseOut)
		if open && onClose != nil && root.OverlayShortcut(0, ui.KeyEscape) {
			onClose()
		}
		root.Children(func() {
			back := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			dnFrostFade(back, p, v, 3, ui.RGBA(0, 0, 0, 0.3)) // dn_modal.go: the panel fades, not the root
			if open && onClose != nil && back.Clicked() {
				onClose()
			}
			w := min(o.w, ww-26)
			bg, fg, edge, shadow := pjDlgColors(p)
			panel := ui.Column(c.Key("panel"))
			h := panel.LayoutBounds().H
			maxH := wh * o.maxH
			if o.maxH <= 0 {
				maxH = wh * 0.85
			}
			if o.fixedH > 0 {
				h = min(o.fixedH, maxH)
				panel.Height(h)
			}
			top := (wh - min(h, maxH)) / 2
			if o.top >= 0 {
				top = o.top
			}
			panel.Absolute().Left((ww-w)/2).Top(top).Width(w).MaxHeight(maxH).Radius(radiusXl).Border(1, edge).Background(bg).
				TextColor(fg).Shadow(n1DlgShadow(p.Dark, shadow)).TransformOrigin(0.5, 0.5).Clip()
			pres.dialogPanel(panel, open)
			panel.Children(fn)
		})
	})
}

// pjHeader is DialogHeader holding a title (and optional description).
func pjHeader(c *ui.Context, p *theme.Palette, title, desc string) {
	ui.Column(c).Padding(16.25, 16.25, 9.75, 16.25).Gap(4.875).Shrink(0).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(500).LineHeight(1.25).LetterSpacing(-0.325).TextColor(pjTitleColor(p))
		if desc != "" {
			ui.Text(c, desc).FontSize(textSm).LineHeight(lhSm).TextColor(pjDescColor(p))
		}
	})
}

// pjSpinner is Loader2 animate-spin.
func pjSpinner(c *ui.Context, s float32, fg ui.Color) ui.Element {
	return g5Spinner(c, s, fg)
}

// pjLabel is shadcn Label: text-sm font-medium leading-none.
func pjLabel(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textSm).FontWeight(500).LineHeight(1.15).TextColor(p.Foreground)
}

// pjCaption is the text-xs muted span over a control.
func pjCaption(c *ui.Context, p *theme.Palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
}

// pjIconBtn is Button ghost size icon-xs (24px → 19.5) holding one icon.
func pjIconBtn(c *ui.Context, p *theme.Palette, icon *ui.SVG, sz float32, label string, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Size(19.5, 19.5).Radius(radiusMd).Justify(ui.Center).AlignItems(ui.Center).Label(label).Tooltip(label).
		Shrink(0).Disabled(disabled)
	fg := p.MutedForeground
	if b.Hovered() && !disabled {
		b.Background(p.Muted)
		fg = p.Foreground
	}
	b.Transition(colorFade(hoverDuration))
	return b.Children(func() { ui.Icon(c, icon).Size(sz, sz).TextColor(fg) })
}

// pjPrimaryIconBtn is Button default size icon-xs.
func pjPrimaryIconBtn(c *ui.Context, p *theme.Palette, icon *ui.SVG, sz float32, label string, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Size(19.5, 19.5).Radius(radiusMd).Justify(ui.Center).AlignItems(ui.Center).Label(label).Tooltip(label).
		Shrink(0).Disabled(disabled)
	bg := p.Primary
	if b.Hovered() && !disabled {
		bg = p.Primary.Alpha(0.9)
	}
	b.Background(bg).Transition(colorFade(hoverDuration))
	return b.Children(func() { ui.Icon(c, icon).Size(sz, sz).TextColor(p.PrimaryForeground) })
}

// pjGhostSm is mgBtn ghost Sm with an optional leading icon.
func pjGhostSm(c *ui.Context, p *theme.Palette, icon *ui.SVG, label string, disabled bool) ui.Element {
	return mgBtn(c, p, btnOpt{V: btnGhost, Sm: true, Icon: icon, Label: label, Disabled: disabled}).Shrink(0)
}

// pjTextLink is a small text button (underline on hover).
func pjTextLink(c *ui.Context, p *theme.Palette, label string, size float32, fg, hover ui.Color) ui.Element {
	b := ui.ButtonBase(c).Label(label).Shrink(0)
	col := fg
	if b.Hovered() {
		col = hover
	}
	return b.Children(func() {
		t := ui.Text(c, label).FontSize(size).LineHeight(1.4).TextColor(col)
		if b.Hovered() {
			t.Underline()
		}
	})
}

// pjEllipsize shortens s to n runes.
func pjEllipsize(s string, n int) string {
	if cut, more := clipChars(s, n); more {
		return cut + "…"
	}
	return s
}

// pjParseTime reads an ISO timestamp.
func pjParseTime(s string) time.Time {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(f, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// pjDate is toLocaleDateString: 2026/11/2 style for en-US M/D/YYYY.
func pjDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return sxLocaleDate(t.Local())
}

// pjDateTime is toLocaleString.
func pjDateTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return sxLocaleDateTime(t.Local())
}

// pjEscapeLabel escapes a token label for @[label](uri).
func pjEscapeLabel(s string) string {
	s = strings.NewReplacer("[", " ", "]", " ", "(", " ", ")", " ", "\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = strings.TrimSpace(refLabelSpace.ReplaceAllString(s, " "))
	if s == "" {
		s = "untitled"
	}
	return s
}

// pjInsertToken is a reference insert into the current composer.
func (a *App) pjInsertToken(label, uri string) {
	a.cmpRefInsertExternal(a.current, label, uri, true)
}
