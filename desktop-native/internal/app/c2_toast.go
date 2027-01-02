package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// c2PushKeyedToast is toast(t, {id}): a live toast with the same id is
// updated in place (its text, kind and timer), not stacked again;
// otherwise a new one is pushed. Callers set the rest on the result.
//
// The toast goes where pushToast would put it (n4_swtoast.go: the Settings
// stack while Settings has the focus), and the id is looked up in that same
// stack. It used to look in, and read [0] of, the main stack after a push
// that went to Settings: with no main toast that was an index out of range
// on the UI thread, and the app quit.
func (a *App) c2PushKeyedToast(key string, k toastKind, title, desc string) *toastItem {
	var it *toastItem
	if a.n4PushSettingsToast(func() { it = a.c2KeyedToastHere(key, k, title, desc) }) {
		return it
	}
	return a.c2KeyedToastHere(key, k, title, desc)
}

// c2PushKeyedMainToast is c2PushKeyedToast for a toaster origin mounts in
// the main window only (TtsDownloadNotifications: !isSubWindow), whichever
// window has the focus.
func (a *App) c2PushKeyedMainToast(key string, k toastKind, title, desc string) *toastItem {
	if a.n4Swapped { // never from inside a swap, but the main stack is the other one then
		a.w7SwToastSwap()
		defer a.w7SwToastSwap()
	}
	return a.c2KeyedToastHere(key, k, title, desc)
}

// c2KeyedToastHere updates or pushes the keyed toast on the stack now in
// a.toasts, without routing.
func (a *App) c2KeyedToastHere(key string, k toastKind, title, desc string) *toastItem {
	for _, it := range a.toasts {
		if it.c2Key == key && it.removed.IsZero() {
			it.kind, it.title, it.desc, it.left = k, title, desc, toastLifetime
			return it
		}
	}
	a.toastSeq++
	it := &toastItem{id: a.toastSeq, kind: k, title: title, desc: desc, left: toastLifetime, c2Key: key}
	a.toasts = append([]*toastItem{it}, a.toasts...)
	return it
}

// c2ToastTitlePad is .alma-toast-closable [data-title]: the title keeps
// clear of the close button.
func c2ToastTitlePad(it *toastItem) float32 {
	if it.c2Close {
		return touchDim(20, 0)
	}
	return 0
}

// c2ToastClose is .alma-toast-closable [data-close-button]: inside the
// top-right corner (8/8), 20×20, radius 6, borderless; the glyph at .5
// that shows a --muted surface and full opacity on hover; a 12px X.
func (a *App) c2ToastClose(c *ui.Context, p *theme.Palette, it *toastItem, fg ui.Color, content float32, removed bool) {
	if !it.c2Close {
		return
	}
	size := touchDim(20, 44)
	offset := touchDim(8, 4)
	b := ui.ButtonBase(c.Key("c2-close")).Absolute().Right(offset).Top(offset).Size(size, size).Radius(touchDim(6, 10)).
		Justify(ui.Center).AlignItems(ui.Center).Label("Close toast").Opacity(content)
	op := mpToastCloseHover(b, p, (b.Hovered() || b.TouchHighlighted()) && !removed) // mp_tips.go: sonner fades it
	b.Children(func() {
		ui.Icon(c, siX).Size(touchDim(12, 18), touchDim(12, 18)).TextColor(fg).Opacity(op)
	})
	if b.Clicked() && !removed {
		it.removed = c.Now()
	}
}

// Unlike the small desktop close icon, the touch button can span two
// lines. Keep the title, description and action clear of its whole column.
func touchToastInset(it *toastItem) float32 {
	if touchMode() && it.c2Close {
		return 40
	}
	return 0
}
