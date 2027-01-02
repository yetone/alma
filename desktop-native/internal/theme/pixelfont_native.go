//go:build !js

package theme

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"

	"github.com/egoist/mygo/ui"
)

var (
	//go:embed assets/FusionPixel12-proportional.ttf.gz
	fusionPixel []byte
	//go:embed assets/FusionPixel12-terminal.ttf.gz
	fusionPixelMono []byte
	// FusionPixelLicense is Fusion Pixel's SIL Open Font License, shipped
	// with it.
	//go:embed assets/FusionPixel-OFL.txt
	FusionPixelLicense string
)

func registerPixelFonts() {
	for _, f := range []struct {
		gz     []byte
		family string
	}{{fusionPixel, FontPixel}, {fusionPixelMono, FontPixelMono}} {
		zr, err := gzip.NewReader(bytes.NewReader(f.gz))
		if err != nil {
			continue
		}
		if b, err := io.ReadAll(zr); err == nil {
			_ = ui.RegisterFont(b, f.family)
		}
	}
}
