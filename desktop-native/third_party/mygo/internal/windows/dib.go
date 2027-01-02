//go:build windows && (amd64 || arm64)

package windows

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"math/bits"
)

// maxDIB bounds a clipboard bitmap, which is untrusted: 256 MiB holds a
// screenshot of two 8K screens side by side at 32 bits a pixel.
const maxDIB = 256 << 20

// The compressions a clipboard bitmap comes in.
const (
	biRGB            = 0
	biBitfields      = 3
	biPNG            = 5
	biAlphaBitfields = 6
)

// dibToPNG encodes a device independent bitmap as PNG, fast rather than
// small: it runs on the main thread, while the user waits for a paste.
func dibToPNG(dib []byte) ([]byte, error) {
	img := dibToImage(dib)
	if img == nil {
		return nil, errors.New("mygo: cannot convert clipboard bitmap")
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// dibChannel reads one colour out of a pixel by its mask, as 8 bits.
type dibChannel struct {
	mask  uint32
	shift int
	top   uint32
}

func newDIBChannel(mask uint32) dibChannel {
	if mask == 0 {
		return dibChannel{}
	}
	shift := bits.TrailingZeros32(mask)
	return dibChannel{mask: mask, shift: shift, top: mask >> shift}
}

func (c dibChannel) of(v uint32) uint8 {
	if c.top == 0 {
		return 0
	}
	v = (v & c.mask) >> c.shift
	if c.top == 0xff {
		return uint8(v)
	}
	return uint8((uint64(v)*255 + uint64(c.top)/2) / uint64(c.top))
}

// dibToImage decodes a device independent bitmap as the clipboard holds it:
// 1, 4 or 8 bits with a palette, 16 or 32 bits with or without colour
// masks, 24 bits, or a PNG inside. nil: one it can't read (run-length
// encoded, or broken).
func dibToImage(dib []byte) image.Image {
	if len(dib) < 40 {
		return nil
	}
	le := binary.LittleEndian
	headerSize := int(le.Uint32(dib))
	width, height := int(int32(le.Uint32(dib[4:]))), int(int32(le.Uint32(dib[8:])))
	depth, compression := int(le.Uint16(dib[14:])), le.Uint32(dib[16:])
	if headerSize < 40 || headerSize > len(dib) || width <= 0 || height == 0 {
		return nil
	}
	offset := headerSize
	if compression == biPNG {
		img, err := png.Decode(bytes.NewReader(dib[offset:]))
		if err != nil {
			return nil
		}
		return img
	}

	var r, g, b, a dibChannel
	switch depth {
	case 1, 4, 8, 24:
		if compression != biRGB {
			return nil
		}
	case 16, 32:
		switch compression {
		case biRGB:
			if depth == 16 {
				r, g, b = newDIBChannel(0x7c00), newDIBChannel(0x03e0), newDIBChannel(0x001f)
			} else {
				r, g, b = newDIBChannel(0xff0000), newDIBChannel(0xff00), newDIBChannel(0xff)
				if headerSize > 40 {
					a = newDIBChannel(0xff000000)
				}
			}
		case biBitfields, biAlphaBitfields:
			// The masks are part of a V4 or V5 header, and follow a plain one.
			n := 12
			if compression == biAlphaBitfields || headerSize >= 56 {
				n = 16
			}
			if len(dib) < 40+n {
				return nil
			}
			if headerSize < 40+n {
				offset = 40 + n
			}
			r, g, b = newDIBChannel(le.Uint32(dib[40:])), newDIBChannel(le.Uint32(dib[44:])), newDIBChannel(le.Uint32(dib[48:]))
			if n == 16 {
				a = newDIBChannel(le.Uint32(dib[52:]))
			}
		default:
			return nil
		}
	default:
		return nil
	}

	// The palette: blue, green, red and a byte of nothing each. One of a
	// deeper bitmap is a hint for old screens, and is passed over.
	colors := int(le.Uint32(dib[32:]))
	if depth <= 8 && (colors == 0 || colors > 1<<depth) {
		colors = 1 << depth
	}
	if colors < 0 || colors > (len(dib)-offset)/4 {
		return nil
	}
	palette := dib[offset : offset+4*colors]
	offset += 4 * colors

	bottomUp := height > 0
	if !bottomUp {
		height = -height
	}
	// The dimensions are untrusted. Check division before multiplication,
	// including the INT_MIN height case.
	if width > maxDIB/4 || height > maxDIB/(4*width) {
		return nil
	}
	stride := ((width*depth + 31) / 32) * 4
	if height > (len(dib)-offset)/stride {
		return nil
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	var anyAlpha uint8
	for y := range height {
		row := y
		if bottomUp {
			row = height - 1 - y
		}
		line := dib[offset+row*stride:][:stride]
		out := img.Pix[y*img.Stride:][:4*width]
		for x := range width {
			p := out[4*x:][:4:4]
			p[3] = 255
			switch depth {
			case 24:
				s := line[3*x:][:3:3]
				p[0], p[1], p[2] = s[2], s[1], s[0]
				continue
			case 1, 4, 8:
				i := int(line[x*depth/8]>>(8-depth-x*depth%8)) & (1<<depth - 1)
				if i < colors {
					p[0], p[1], p[2] = palette[4*i+2], palette[4*i+1], palette[4*i]
				}
				continue
			}
			var v uint32
			if depth == 16 {
				v = uint32(le.Uint16(line[2*x:]))
			} else {
				v = le.Uint32(line[4*x:])
			}
			p[0], p[1], p[2] = r.of(v), g.of(v), b.of(v)
			if a.top != 0 {
				p[3] = a.of(v)
				anyAlpha |= p[3]
			}
		}
	}
	// Programs that draw with GDI leave the alpha byte at 0 all over: that
	// is an opaque picture, not an invisible one.
	if a.top != 0 && anyAlpha == 0 {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	return img
}
