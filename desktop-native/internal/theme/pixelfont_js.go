package theme

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/webfiles"
)

// registerPixelFonts has the browser fetch the pixel faces when text first
// uses them.
func registerPixelFonts() {
	for file, family := range map[string]string{
		"fusion-pixel.ttf":      FontPixel,
		"fusion-pixel-mono.ttf": FontPixelMono,
	} {
		if url := webfiles.URL(file); url != "" {
			_ = ui.RegisterFontURL(url, family, 400, func() { webfiles.Arrived() })
		}
	}
}
