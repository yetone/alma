package app

// Settings → User Interface → Chat font size (ui.chatFontSize): the size of
// the text in conversations alone, px, whatever Font Size makes of the rest
// of the window (X: @LockUrLep). It sizes what people and agents write: the
// replies, the thinking, your own bubbles, code blocks, tables and formulas,
// in Alma's chats, the agents' and the bots'. Tool rows, menus and the
// composer stay with the window.
//
// None set (0) is the look as it was: a reply at 14px, or 13 in the classic
// style, zoomed with the window by Font Size.
//
// mygo zooms a window, not a part of one, so the size goes in where the
// themes are made: all of their gaps are in ems of it.

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	chatTextPath = "ui.chatFontSize"
	chatTextMin  = 10
	chatTextMax  = 32
)

func init() {
	settingsDefaults[chatTextPath] = float64(0)
}

// uiSNumber is a number of this computer's settings.ui, 0 without one.
func (a *App) uiSNumber(key string) float64 {
	switch v := a.uiSSetting(key).(type) {
	case float64:
		return v
	case int:
		return float64(v)
	}
	return 0
}

// uiSFontZoom is what Font Size zooms the windows by.
func (a *App) uiSFontZoom() float64 {
	size := a.uiSNumber("fontSize")
	if size == 0 {
		size = uiSFontSizeDefault
	}
	return min(32, max(10, size)) / uiSFontSizeDefault
}

// chatTextBase is a reply's size by its style alone, before any zoom.
func (a *App) chatTextBase() float64 {
	if a.msgClassicProse() {
		return textBody
	}
	return msgProseSize
}

// chatTextSet is the size set for conversations in the window's own units
// (Font Size zooms those), 0 while none is.
func (a *App) chatTextSet() float64 {
	v := a.uiSNumber("chatFontSize")
	if v <= 0 || math.IsNaN(v) {
		return 0
	}
	return min(chatTextMax, max(chatTextMin, v)) / a.uiSFontZoom()
}

// chatTextShown is the size a reply has while none is set, for the field.
func (a *App) chatTextShown() float64 {
	return math.Round(a.chatTextBase() * a.uiSFontZoom())
}

// chatTextScale is what a conversation's text is scaled by: 1 with no size
// set.
func (a *App) chatTextScale() float32 {
	if v := a.chatTextSet(); v > 0 {
		return float32(v / a.chatTextBase())
	}
	return 1
}

// botIMSize is the size of a bubble's text in a bot chat or a room.
func (a *App) botIMSize() float32 {
	if v := a.chatTextSet(); v > 0 {
		return float32(v)
	}
	return botIMTextSize
}

// chatScaleTheme scales a reply's theme by k, its lines kept whole pixels so
// that they stand evenly on a screen of one pixel a point.
func (a *App) chatScaleTheme(th *markdown.Theme, k float32) {
	if k == 1 {
		return
	}
	z := float32(a.uiSFontZoom())
	line := th.FontSize * k * th.LineHeight
	th.FontSize *= k
	th.LineHeight = float32(math.Round(float64(line*z))) / z / th.FontSize
}

// chatScaleCode makes o draw its code blocks k times their size.
func (a *App) chatScaleCode(o *markdown.Options, k float32) {
	if k == 1 {
		return
	}
	in := func(f func(*ui.Context, *markdown.CodeBlockView)) func(*ui.Context, *markdown.CodeBlockView) {
		if f == nil {
			return nil
		}
		return func(c *ui.Context, b *markdown.CodeBlockView) {
			was := a.codeScale
			a.codeScale = k
			defer func() { a.codeScale = was }()
			f(c, b)
		}
	}
	o.CodeBlock = in(o.CodeBlock)
	if o.Code != nil {
		code := make(map[string]func(*ui.Context, *markdown.CodeBlockView), len(o.Code))
		for lang, f := range o.Code {
			code[lang] = in(f)
		}
		o.Code = code
	}
}
