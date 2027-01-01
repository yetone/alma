package theme

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// Fusion Pixel at 12 pixels an em, the bitmap look of the 2000s' interface
// fonts, Chinese included (SIL Open Font License, FusionPixel-OFL.txt).
// Only the themes that wear it have it registered: it is 7 MB of outlines.
const (
	FontPixel     = "Fusion Pixel 12px"
	FontPixelMono = "Fusion Pixel 12px Mono"
)

var pixelOnce sync.Once

// RegisterPixelFonts makes FontPixel and FontPixelMono available to
// Font(family). Cheap after the first call.
func RegisterPixelFonts() {
	pixelOnce.Do(func() {
		ui.SetPixelFamilies(FontPixel, FontPixelMono)
		registerPixelFonts()
	})
}
