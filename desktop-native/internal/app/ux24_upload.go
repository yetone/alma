package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Sending while attachments upload (T3Code #33092). An image's chip shows
// as soon as it is added, a spinner in place of its thumbnail until the
// upload lands; before, nothing showed until then, and Enter in between
// sent the message without the image, which then turned up alone in the
// emptied composer. Send now takes the text at once and holds it: the box
// clears, a line over the chips says it is waiting, and the message goes
// when the last upload lands. If one fails, the text comes back into the
// box to send again.

// ux24Uploading reports whether any of key's attachments is uploading.
func (a *App) ux24Uploading(key string) bool {
	for _, at := range a.cmp.atts[key] {
		if at.uploading {
			return true
		}
	}
	return false
}

// Keep the follow-up choice made at the keypress: steerOnce has been
// cleared by the time the last upload lands.
type ux24Send struct {
	text  string
	steer bool
}

// ux24Hold takes text to send once key's uploads land.
func (a *App) ux24Hold(key, text string, steer bool) {
	if a.cmp.held == nil {
		a.cmp.held = map[string]ux24Send{}
	}
	a.cmp.held[key] = ux24Send{text: text, steer: steer}
}

// ux24Landed sends key's held text once nothing uploads any more.
func (a *App) ux24Landed(key string) {
	send, ok := a.cmp.held[key]
	if !ok || a.ux24Uploading(key) {
		return
	}
	delete(a.cmp.held, key)
	if !a.cmpSubmitWithFollowUp(key, send.text, send.steer) {
		a.ux24Restore(key, send.text)
		return
	}
	cmpHistory.Add(key, send.text)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// ux24Failed puts key's held text back when an upload failed.
func (a *App) ux24Failed(key string) {
	send, ok := a.cmp.held[key]
	if !ok {
		return
	}
	delete(a.cmp.held, key)
	a.ux24Restore(key, send.text)
}

func (a *App) ux24Restore(key, text string) {
	if text == "" {
		return
	}
	if cur := a.draft[key]; cur != "" {
		text += "\n" + cur
	}
	a.draft[key] = text
}

// ux24Placeholder is the chip of an image being uploaded.
func (a *App) ux24Placeholder(key, name, mediaType string, size int64) *cmpAtt {
	ph := &cmpAtt{name: name, mediaType: mediaType, size: size, uploading: true}
	a.cmpAppend(key, ph)
	return ph
}

// ux24Replace puts atts where placeholder ph is, unless ph was removed
// meanwhile (then the upload is dropped).
func (a *App) ux24Replace(key string, ph *cmpAtt, atts []*cmpAtt) {
	list := a.cmp.atts[key]
	for i, at := range list {
		if at != ph {
			continue
		}
		for _, n := range atts {
			a.cmp.attSeq++
			n.id = "att-" + itoa(a.cmp.attSeq)
		}
		out := append(append(append([]*cmpAtt{}, list[:i]...), atts...), list[i+1:]...)
		a.cmp.atts[key] = out
		a.ux24Landed(key)
		return
	}
}

// ux24HeldLine is the line over the chips while a send waits.
func (a *App) ux24HeldLine(c *ui.Context, p *theme.Palette, key string) {
	if _, ok := a.cmp.held[key]; !ok {
		return
	}
	ui.Row(c).Gap(6.5).AlignItems(ui.Center).Padding(9.75, 9.75, 0, 9.75).Children(func() {
		pjSpinner(c, 11.375, p.MutedForeground)
		ui.Text(c, i18n.T("chat.sendAfterUpload", "Sends when the upload finishes")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
	})
}
