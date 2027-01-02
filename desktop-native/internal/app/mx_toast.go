package app

// Sonner toasts that carry an action, as index.css restacks them: a grid
// of icon + title on top and the description with the button below
// (:has([data-button])), or, for .alma-toast-stacked (useAddScratchReference),
// the description over a full row and the button under it, right-aligned,
// with .alma-toast-enter's quiet ↵ after its label.

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	mxToastColGap = 8
	mxToastRowGap = 6
	mxToastDescLH = 12 * 1.45
	mxToastBtnH   = 26 // mgBtn Sm
)

// mxToastEstimate is an action toast's height before it is laid out.
func mxToastEstimate(it *toastItem) float32 {
	h := float32(toastPadding*2+2) + toastTitleLH
	if it.mxStacked {
		if it.desc != "" {
			h += mxToastRowGap + mxToastDescLH
		}
		return h + mxToastRowGap + 2 + mxToastBtnH
	}
	return h + mxToastRowGap + max(mxToastBtnH, mxToastDescLH)
}

// mxToastGrid draws an action toast's content and records its height.
func mxToastGrid(c *ui.Context, it *toastItem, fg, descFg, bg ui.Color, content float32, removed bool) {
	w := float32(toastWidth-2*toastPadding-2) - touchToastInset(it)
	col := ui.Column(c).Width(w).Gap(mxToastRowGap).Opacity(content)
	col.Children(func() {
		ui.Row(c).Gap(mxToastColGap).AlignItems(ui.Center).Children(func() {
			if icon := toastIcon(it.kind); icon != nil {
				ui.Box(c).Size(toastIconWidth, toastIconWidth).Shrink(0).Children(func() {
					ui.Icon(c, icon).Size(20, 20).TextColor(fg).Absolute().Left(-2).Top(-2)
				})
			} else if it.kind == f2ToastLoading {
				f2ToastLoader(c, bg.R < 128) // f2_pl.go; sonner's dark bg is #000
			}
			ui.Text(c, it.title).FontSize(toastFontSize).LineHeight(toastTitleLH/toastFontSize).FontWeight(500).TextColor(fg).Grow(1).Shrink(1).MinWidth(0).MaxLines(toastMaxLines).Ellipsis("…").Padding(0, c2ToastTitlePad(it), 0, 0) // c2_toast.go
		})
		desc := func() ui.Element {
			// 12px / 1.45 at opacity .72; stacked, two lines at most.
			return ui.Text(c, it.desc).MinWidth(0).MaxLines(toastMaxLines).Ellipsis("…").FontSize(12).LineHeight(1.45).TextColor(descFg).Opacity(0.72)
		}
		if it.mxStacked {
			if it.desc != "" {
				desc().MaxLines(2).FillWidth()
			}
			ui.Row(c).Justify(ui.End).Margin(2, 0, 0, 0).FillWidth().Children(func() { mxToastButton(c, it, fg, bg, removed) })
			return
		}
		ui.Row(c).Gap(mxToastColGap).AlignItems(ui.Center).Children(func() {
			if it.desc != "" {
				desc().Grow(1).Shrink(1)
			} else {
				ui.Spacer(c)
			}
			mxToastButton(c, it, fg, bg, removed)
		})
	})
	if b := col.Bounds(); b.H > 0 {
		it.h = b.H + toastPadding*2 + 2
	}
}

// mxToastButton is [data-button] on mgBtn's frame (26 high, sm padding,
// radius 6, 12.5px/500, pressed scale) in the toast's own colours: the
// --normal-text background with --normal-bg text, which no palette
// variant has.
func mxToastButton(c *ui.Context, it *toastItem, fg, bg ui.Color, removed bool) {
	ab := ui.ButtonBase(c).Height(touchDim(mxToastBtnH, 44)).Padding(0, sgButtonSmX).Radius(radiusSm).Shrink(0).
		Justify(ui.Center).AlignItems(ui.Center).Label(it.action)
	abg := fg
	if ab.Hovered() && !removed {
		abg = fg.Mix(bg, 0.12)
	}
	ab.Background(abg).Transition(colorFade(hoverDuration))
	if touchMode() {
		ab.MinWidth(48)
	}
	mgPress(ab, .96, touchPressed(ab) && !removed)
	ab.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, it.action).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(bg).MaxLines(1)
			if it.mxStacked {
				ui.Text(c, "↵").FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(bg).Opacity(0.55).MarginStart(6)
			}
		})
	})
	// bindEnterToToastAction: Enter confirms a stacked toast while it is
	// up, unless a focused button or field takes the key first.
	enter := it.mxStacked && !removed && (c.Shortcut(0, ui.KeyEnter) || mxToastEnterReq)
	if enter {
		mxToastEnterReq = false
	}
	if (ab.Clicked() || enter) && !removed {
		if it.onAction != nil {
			it.onAction()
		}
		it.removed = c.Now()
	}
}

// mxScratchAdded is useAddScratchReference's toast: 「已加入参考」 with the
// created label and 「加入当前提问」, which puts @[label](uri) in the
// draft.
func (a *App) mxScratchAdded(it api.PjScratch) {
	a.pj().scratch.stale = true
	t := a.pushToast(toastSuccess, i18n.T("references.scratch.added", "Added as a reference — kept for 30 minutes"), it.Label)
	t.action = i18n.T("references.scratch.insert", "Add to this message")
	t.mxStacked = true
	label, uri := it.Label, it.URI
	t.onAction = func() { a.pjInsertToken(label, uri) }
}

// mxAddScratch creates a scratch reference of kind with payload for the
// thread and shows its toast; errors show as error toasts.
func (a *App) mxAddScratch(kind, label string, payload api.PjScratchPayload, threadID string) {
	cl, ctx := a.client, a.ctx
	if cl == nil {
		return
	}
	go func() {
		it, err := cl.PjCreateScratch(ctx, kind, label, payload, threadID, "")
		a.update(func() {
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.mxScratchAdded(it)
		})
	}()
}

// mxToastEnterReq is an Enter the composer passed on to the newest
// stacked toast (bindEnterToToastAction).
var mxToastEnterReq bool

// mxToastEnter reports a live stacked toast, which then takes this Enter:
// the composer calls it for Enter on draft s, which passes it on only
// when it is empty (bindEnterToToastAction's empty composer).
func (a *App) mxToastEnter(s string) bool {
	if strings.TrimSpace(s) != "" || !a.mxToastLive() {
		return false
	}
	mxToastEnterReq = true
	a.update(func() {})
	return true
}

// mxToastLive reports a stacked toast still up.
func (a *App) mxToastLive() bool {
	for _, it := range a.toasts {
		if it.mxStacked && it.removed.IsZero() {
			return true
		}
	}
	return false
}
