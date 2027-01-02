//go:build windows && (amd64 || arm64)

package windows

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// testDIB is a bitmap's header, with what follows it.
func testDIB(size, w, h, depth, compression int, rest ...[]byte) []byte {
	b := make([]byte, size)
	le := binary.LittleEndian
	le.PutUint32(b, uint32(size))
	le.PutUint32(b[4:], uint32(w))
	le.PutUint32(b[8:], uint32(int32(h)))
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], uint16(depth))
	le.PutUint32(b[16:], uint32(compression))
	return append(b, bytes.Join(rest, nil)...)
}

func testMasks(m ...uint32) []byte {
	var b []byte
	for _, v := range m {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// Pictures the clipboard really holds, each with the colour at the top left
// and at the bottom right. Several of these pasted as nothing, as an
// invisible picture, or with red and blue the other way round
// (GitHub: #1351).
func TestDIBToImage(t *testing.T) {
	red, blue := color.NRGBA{200, 20, 10, 255}, color.NRGBA{10, 20, 200, 255}
	bgra := func(c color.NRGBA, a byte) []byte { return []byte{c.B, c.G, c.R, a} }
	rgbx := func(c color.NRGBA) []byte { return []byte{c.R, c.G, c.B, 0} }
	join := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
	v5 := func(compression int, masks []byte, pixels ...[]byte) []byte {
		b := testDIB(124, 1, 2, 32, compression)
		copy(b[40:], masks)
		return append(b, join(pixels...)...)
	}
	var inside bytes.Buffer
	pic := image.NewNRGBA(image.Rect(0, 0, 1, 2))
	pic.SetNRGBA(0, 0, red)
	pic.SetNRGBA(0, 1, blue)
	if err := png.Encode(&inside, pic); err != nil {
		t.Fatal(err)
	}
	palette := join(bgra(red, 0), bgra(blue, 0))

	for _, c := range []struct {
		name        string
		dib         []byte
		first, last color.NRGBA
	}{
		{"32 bits, bottom up", testDIB(40, 1, 2, 32, biRGB, bgra(blue, 0), bgra(red, 0)), red, blue},
		{"32 bits, top down", testDIB(40, 1, -2, 32, biRGB, bgra(red, 0), bgra(blue, 0)), red, blue},
		{"24 bits", testDIB(40, 1, 2, 24, biRGB, bgra(blue, 0), bgra(red, 0)), red, blue},
		{"V5 with no alpha drawn", v5(biRGB, nil, bgra(blue, 0), bgra(red, 0)), red, blue},
		{"V5 with alpha", v5(biBitfields, testMasks(0xff0000, 0xff00, 0xff, 0xff000000), bgra(blue, 255), bgra(red, 128)),
			color.NRGBA{200, 20, 10, 128}, blue},
		{"red first, by its masks", testDIB(40, 1, 2, 32, biBitfields, testMasks(0xff, 0xff00, 0xff0000), rgbx(blue), rgbx(red)), red, blue},
		{"16 bits, 555", testDIB(40, 1, 2, 16, biRGB, []byte{0x1f, 0, 0, 0}, []byte{0, 0x7c, 0, 0}),
			color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}},
		{"16 bits, 565", testDIB(40, 1, 2, 16, biBitfields, testMasks(0xf800, 0x07e0, 0x001f), []byte{0xe0, 0x07, 0, 0}, []byte{0, 0xf8, 0, 0}),
			color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}},
		{"8 bits", func() []byte {
			b := testDIB(40, 1, 2, 8, biRGB, palette, []byte{1, 0, 0, 0}, []byte{0, 0, 0, 0})
			binary.LittleEndian.PutUint32(b[32:], 2)
			return b
		}(), red, blue},
		{"4 bits", testDIB(40, 3, 1, 4, biRGB, palette, make([]byte, 14*4), []byte{0x00, 0x10, 0, 0}), red, blue},
		{"1 bit", testDIB(40, 10, 1, 1, biRGB, palette, []byte{0x00, 0x40, 0, 0}), red, blue},
		{"a PNG inside", testDIB(40, 1, 2, 0, biPNG, inside.Bytes()), red, blue},
	} {
		img := dibToImage(c.dib)
		if img == nil {
			t.Errorf("%s: not read", c.name)
			continue
		}
		at := func(p image.Point) color.NRGBA { return color.NRGBAModel.Convert(img.At(p.X, p.Y)).(color.NRGBA) }
		b := img.Bounds()
		if f, l := at(b.Min), at(b.Max.Sub(image.Pt(1, 1))); f != c.first || l != c.last {
			t.Errorf("%s: %v … %v, want %v … %v", c.name, f, l, c.first, c.last)
		}
	}
}

// What is not a bitmap, or says it is larger than it is, is refused.
func TestDIBToImageRefusesBrokenOnes(t *testing.T) {
	for name, dib := range map[string][]byte{
		"empty":             nil,
		"short header":      make([]byte, 39),
		"no pixels":         testDIB(40, 4, 4, 32, biRGB),
		"cut off":           testDIB(40, 4, 4, 32, biRGB, make([]byte, 63)),
		"no masks":          testDIB(40, 4, 4, 32, biBitfields, make([]byte, 8)),
		"no palette":        testDIB(40, 4, 4, 8, biRGB, make([]byte, 16)),
		"huge":              testDIB(40, 1<<30, 1<<30, 32, biRGB, make([]byte, 64)),
		"lowest height":     testDIB(40, 1, -1<<31, 32, biRGB, make([]byte, 64)),
		"run-length":        testDIB(40, 4, 4, 8, 1, make([]byte, 2048)),
		"header past end":   func() []byte { b := testDIB(40, 1, 1, 32, biRGB, make([]byte, 4)); b[0] = 200; return b }(),
		"palette past end":  func() []byte { b := testDIB(40, 1, 1, 32, biRGB, make([]byte, 4)); b[35] = 0xff; return b }(),
		"a PNG that is not": testDIB(40, 1, 2, 0, biPNG, []byte("not a picture")),
	} {
		if img := dibToImage(dib); img != nil {
			t.Errorf("%s: read as %v", name, img.Bounds())
		}
	}
}

// A shot of two 4K screens (66 MB of pixels) is read, and soon enough for a
// paste.
func BenchmarkDIBToPNGTwo4K(b *testing.B) {
	dib := testDIB(40, 7680, 2160, 32, biRGB, bytes.Repeat([]byte{10, 20, 200, 0}, 7680*2160))
	for b.Loop() {
		if _, err := dibToPNG(dib); err != nil {
			b.Fatal(err)
		}
	}
}
