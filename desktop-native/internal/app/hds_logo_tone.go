package app

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/png"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsLogoTone is how a project's logo stands on the page. Most are drawn as
// they are; a black mark with nothing behind it is gone on a dark page, and a
// white one on a light page, so there it gets a plate. iOS (LogoTone.swift)
// and Android (LogoTone.kt) decide the same way.
type hdsLogoTone int8

const (
	hdsLogoPlain hdsLogoTone = iota // reads on either
	hdsLogoBlack                    // needs a light page
	hdsLogoWhite                    // needs a dark page
)

// hdsLogoTones holds each logo's tone by its data: URL, as pjImgCache its picture.
var hdsLogoTones = map[string]hdsLogoTone{}

func hdsLogoToneOf(u string) hdsLogoTone {
	t, ok := hdsLogoTones[u]
	if !ok {
		if _, data, found := strings.Cut(u, ";base64,"); found {
			if b, err := base64.StdEncoding.DecodeString(data); err == nil {
				if img, _, err := image.Decode(bytes.NewReader(b)); err == nil {
					t = hdsImageTone(img)
				}
			}
		}
		hdsLogoTones[u] = t
	}
	return t
}

// hdsImageTone: a logo that covers its square brings its own ground. Of the
// others, one with next to nothing (3%) lighter than a dark grey is black,
// one with next to nothing darker than a light grey is white.
func hdsImageTone(img image.Image) hdsLogoTone {
	b := img.Bounds()
	var cover, light, dark float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA() // times alpha
			if a == 0 {
				continue
			}
			w := float64(a) / 0xffff
			l := (.2126*float64(r) + .7152*float64(g) + .0722*float64(bl)) / float64(a)
			cover += w
			if l > .35 {
				light += w
			}
			if l < .65 {
				dark += w
			}
		}
	}
	switch {
	case cover == 0 || cover > .9*float64(b.Dx()*b.Dy()):
		return hdsLogoPlain
	case light < .03*cover:
		return hdsLogoBlack
	case dark < .03*cover:
		return hdsLogoWhite
	}
	return hdsLogoPlain
}

// plate is the ground a logo of this tone needs on a dark or light page.
func (t hdsLogoTone) plate(dark bool) (ui.Color, bool) {
	switch {
	case t == hdsLogoBlack && dark:
		return ui.RGB(255, 255, 255), true
	case t == hdsLogoWhite && !dark:
		return ui.RGB(28, 28, 30), true
	}
	return ui.Color{}, false
}

// hdsLogoImage is l's logo in a square of size, drawn in from the edges when
// it stands on a plate.
func hdsLogoImage(c *ui.Context, l hdsWsLook, size, radius float32, plated bool) ui.Element {
	if plated {
		size, radius = size*.76, 0
	}
	return ui.Image(c, l.img).Size(size, size).Fit(ui.Contain).Radius(radius)
}

// hdsLogoAlone is the logo at data: URL u where no tile holds it: a chat
// group's head in the sidebar, the project card. Only one that needs a plate
// gets a box.
func hdsLogoAlone(c *ui.Context, p *theme.Palette, u string, img ui.ImageSource, size, radius float32) ui.Element {
	plate, on := hdsLogoToneOf(u).plate(p.Dark)
	if !on {
		return ui.Image(c, img).Size(size, size).Fit(ui.Contain).Radius(radius)
	}
	return ui.Box(c).Size(size, size).Shrink(0).Radius(radius).Background(plate).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Image(c, img).Size(size*.76, size*.76).Fit(ui.Contain)
	})
}
