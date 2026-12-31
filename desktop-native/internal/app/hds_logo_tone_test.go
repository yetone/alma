package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// toneLogo is a 40×40 logo: a ring of ink with nothing behind it, or on a
// ground of its own, with a spot of another colour in it.
func toneLogo(ink, ground, spot color.Color) string {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	fill := func(r image.Rectangle, c color.Color) {
		if c != nil {
			draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
		}
	}
	fill(img.Bounds(), ground)
	fill(image.Rect(4, 4, 36, 10), ink)
	fill(image.Rect(4, 30, 36, 36), ink)
	fill(image.Rect(4, 10, 10, 30), ink)
	fill(image.Rect(30, 10, 36, 30), ink)
	fill(image.Rect(10, 10, 18, 18), spot)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestLogoTone(t *testing.T) {
	black, white, red := color.RGBA{30, 28, 26, 255}, color.RGBA{250, 250, 250, 255}, color.RGBA{230, 90, 70, 255}
	for _, tc := range []struct {
		name string
		url  string
		want hdsLogoTone
	}{
		{"black mark", toneLogo(black, nil, nil), hdsLogoBlack},
		{"white mark", toneLogo(white, nil, nil), hdsLogoWhite},
		{"black with a colour", toneLogo(black, nil, red), hdsLogoPlain},
		{"white with a colour", toneLogo(white, nil, red), hdsLogoPlain},
		{"black on its own ground", toneLogo(white, black, nil), hdsLogoPlain},
		{"all black", toneLogo(black, black, nil), hdsLogoPlain},
		{"no picture", "data:image/png;base64,AAAA", hdsLogoPlain},
		{"not base64", "data:image/svg+xml,<svg/>", hdsLogoPlain},
	} {
		if got := hdsLogoToneOf(tc.url); got != tc.want {
			t.Errorf("%s: tone %d, want %d", tc.name, got, tc.want)
		}
	}
}

// A black logo stands on a white plate on a dark page only, a white one on a
// dark plate on a light page only.
func TestLogoPlate(t *testing.T) {
	black, white := color.RGBA{30, 28, 26, 255}, color.RGBA{250, 250, 250, 255}
	for _, tc := range []struct {
		name   string
		ink    color.Color
		pal    *theme.Palette
		plated bool
	}{
		{"black on dark", black, theme.Dark(), true},
		{"black on light", black, theme.Light(), false},
		{"white on dark", white, theme.Dark(), false},
		{"white on light", white, theme.Light(), true},
	} {
		u := toneLogo(tc.ink, nil, nil)
		img, _ := pjDataImage(u)
		look := hdsWsLook{img: img, tone: hdsLogoToneOf(u)}
		for where, draw := range map[string]func(c *ui.Context){
			"an agent's workspace": func(c *ui.Context) { hdsWsMark(c, tc.pal, look, 40, 1) },
			"a chat's project":     func(c *ui.Context) { hdsLogoAlone(c, tc.pal, u, img, 40, 8) },
		} {
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Fill().AlignItems(ui.Start).Background(tc.pal.Sidebar).Children(func() { draw(c) })
			}, 60, 60)
			tt.Frame()
			s := tt.Image()
			b := s.Bounds()
			at := func(x, y int) int { // of the 60×60 page
				r, _, _, _ := s.At(b.Min.X+x*b.Dx()/60, b.Min.Y+y*b.Dy()/60).RGBA()
				return int(r >> 8)
			}
			page, middle := at(55, 55), at(20, 20) // the ring's hole
			if d := middle - page; (d > 60 || d < -60) != tc.plated {
				t.Errorf("%s, %s: page %d, inside the logo %d, want a plate: %v", where, tc.name, page, middle, tc.plated)
			}
		}
	}
}
