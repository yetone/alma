package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// szPaEmojiPopover is the prompt app editor's icon popover as
// PromptAppEditor.tsx has it: PopoverContent "w-auto p-0 border-none
// shadow-lg" (sideOffset 5, align start) holding EmojiPicker at 350×400
// with no theme prop, so the library's light theme in both app themes,
// with its preview.
func szPaEmojiPopover(c *ui.Context, trig ui.Element, ed *qwPaEditor) {
	shown := ed.emojiPres.shown(ed.emojiOpen)
	if !shown {
		return
	}
	isOpen := ed.emojiOpen
	ui.PopoverBase(c, trig, &shown, func(panel ui.Element) {
		panel.AttachTo(trig, ui.AnchorTopStart, ui.AnchorBottomStart)
		panel.Margin(5, 0, 0, 0).Width(350).Radius(8).
			Shadow(0, 10, 15, -3, ui.RGBA(0, 0, 0, 0.1)).Shadow(0, 4, 6, -4, ui.RGBA(0, 0, 0, 0.1))
		ed.emojiPres.radix(panel, isOpen, 0, -slide, 0.5, 0)
		panel.Children(func() {
			szEmojiPicker(c, &ed.emojiSt, szEmojiOpts{W: 350, H: 400, Preview: true, Placeholder: i18n.T("nativeUi.emoji.searchPlaceholder", "Search emoji...")}, func(e string) {
				ed.icon, ed.emojiOpen = e, false
			})
		})
	})
	if isOpen && !shown {
		ed.emojiOpen = false
	}
}
