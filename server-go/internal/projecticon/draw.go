package projecticon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"slices"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/webp"
)

var pngMagic = []byte{0x89, 0x50, 0x4e, 0x47}

// icoPNG is icoPNG: an .ico's largest PNG entry; nil when it has none.
func icoPNG(b []byte) []byte {
	if len(b) < 6 || binary.LittleEndian.Uint16(b[0:]) != 0 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil
	}
	var best []byte
	bestW := 0
	n := int(binary.LittleEndian.Uint16(b[4:]))
	for i := 0; i < n && 6+16*(i+1) <= len(b); i++ {
		e := 6 + 16*i
		w := int(b[e])
		if w == 0 {
			w = 256
		}
		size := int(binary.LittleEndian.Uint32(b[e+8:]))
		off := int(binary.LittleEndian.Uint32(b[e+12:]))
		if off < 0 || size < 0 || off+size > len(b) {
			continue
		}
		d := b[off : off+size]
		if w > bestW && len(d) >= 4 && bytes.Equal(d[:4], pngMagic) {
			best, bestW = d, w
		}
	}
	return best
}

// picture is a decoded candidate: a raster, or an SVG drawn at any size.
type picture struct {
	raster image.Image
	svg    *oksvg.SvgIcon
	w, h   float64
}

// decode is loadImage: PNG, JPEG, WebP, an .ico's bitmaps, or SVG.
func decode(b []byte, isSvg bool) (*picture, bool) {
	if isSvg || looksSVG(b) {
		icon, err := oksvg.ReadIconStream(bytes.NewReader(b), oksvg.IgnoreErrorMode)
		if err != nil {
			return nil, false
		}
		w, h := svgSize(b, icon)
		if w <= 0 || h <= 0 {
			return nil, false
		}
		return &picture{svg: icon, w: w, h: h}, true
	}
	var img image.Image
	var err error
	switch {
	case bytes.HasPrefix(b, pngMagic):
		img, err = png.Decode(bytes.NewReader(b))
	case bytes.HasPrefix(b, []byte{0xff, 0xd8}):
		img, err = jpeg.Decode(bytes.NewReader(b))
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		img, err = webp.Decode(bytes.NewReader(b))
	case len(b) >= 6 && binary.LittleEndian.Uint16(b[0:]) == 0 && binary.LittleEndian.Uint16(b[2:]) == 1:
		var ok bool
		img, ok = icoBitmap(b)
		if !ok {
			return nil, false
		}
	default:
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	r := img.Bounds()
	return &picture{raster: img, w: float64(r.Dx()), h: float64(r.Dy())}, true
}

func looksSVG(b []byte) bool {
	head := b[:min(len(b), 1024)]
	return bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}

// svgSize is an SVG's own size: its width and height, else its viewBox.
func svgSize(b []byte, icon *oksvg.SvgIcon) (float64, float64) {
	w, h := attrLength(b, "width"), attrLength(b, "height")
	vw, vh := icon.ViewBox.W, icon.ViewBox.H
	switch {
	case w > 0 && h > 0:
		return w, h
	case w > 0 && vw > 0:
		return w, w * vh / vw
	case h > 0 && vh > 0:
		return h * vw / vh, h
	}
	return vw, vh
}

// attrLength is the root <svg>'s width or height in pixels; 0 for none or
// a percentage.
func attrLength(b []byte, name string) float64 {
	s := string(b)
	i := strings.Index(strings.ToLower(s), "<svg")
	if i < 0 {
		return 0
	}
	end := strings.IndexByte(s[i:], '>')
	if end < 0 {
		return 0
	}
	tag := s[i : i+end]
	for _, q := range []string{`"`, `'`} {
		key := " " + name + "=" + q
		j := strings.Index(tag, key)
		if j < 0 {
			continue
		}
		v := tag[j+len(key):]
		k := strings.Index(v, q)
		if k < 0 {
			return 0
		}
		v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v[:k]), "px"))
		var f float64
		if _, err := fmtSscan(v, &f); err != nil || math.IsNaN(f) {
			return 0
		}
		return f
	}
	return 0
}

// drawn is Drawn.
type drawn struct {
	png   []byte
	score int
}

// draw is draw: a candidate decoded and drawn into a square, its score
// moved by what it looks like.
func draw(files Files, root, project string, c Candidate) (*drawn, bool) {
	b := files.Read(root, c.Rel)
	if b == nil {
		return nil, false
	}
	lower := strings.ToLower(c.Rel)
	if strings.HasSuffix(lower, ".ico") {
		if p := icoPNG(b); p != nil {
			b = p
		}
	}
	isSvg := strings.HasSuffix(lower, ".svg")
	pic, ok := decode(b, isSvg)
	if !ok || pic.w <= 0 || pic.h <= 0 {
		return nil, false
	}
	w, h := pic.w, pic.h
	score := c.Score
	aspect := math.Max(w, h) / math.Min(w, h)
	// A wordmark or a banner is no mark for a small square.
	if aspect > 1.6 {
		score -= 40
	} else if aspect > 1.2 {
		score -= 12
	}
	if !isSvg {
		edge := math.Min(w, h)
		if edge < 32 {
			score -= 14
		} else if edge < 64 {
			score -= 6
		} else if edge >= 256 {
			score += 2
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, IconPx, IconPx))
	k := math.Min(IconPx/w, IconPx/h)
	dw, dh := w*k, h*k
	x, y := (IconPx-dw)/2, (IconPx-dh)/2
	if pic.svg != nil {
		pic.svg.SetTarget(x, y, dw, dh)
		scanner := rasterx.NewScannerGV(IconPx, IconPx, out, out.Bounds())
		pic.svg.Draw(rasterx.NewDasher(IconPx, IconPx, scanner), 1)
	} else {
		sb := pic.raster.Bounds()
		m := f64.Aff3{k, 0, x - float64(sb.Min.X)*k, 0, k, y - float64(sb.Min.Y)*k}
		xdraw.CatmullRom.Transform(out, m, pic.raster, sb, xdraw.Over, nil)
	}
	// Nothing drawn (an SVG that draws nothing, a blank layer): not a logo.
	opaque := 0
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] > 24 {
			opaque++
		}
	}
	if float64(opaque) < IconPx*IconPx/50.0 {
		return nil, false
	}
	// A photo that happens to be called what the folder is: longer one way,
	// and nothing of its frame left clear.
	if !isSvg && aspect > 1.2 && float64(opaque) > dw*dh*0.97 && slices.Contains(nameForms(project), stem(c.Rel[strings.LastIndexByte(c.Rel, '/')+1:])) {
		return nil, false
	}
	// A black (or white) mark on nothing disappears on a card of the same
	// shade in one of the themes; a full app icon reads on both.
	if coverage := float64(opaque) / (IconPx * IconPx); coverage < 0.55 {
		var ls []float64
		lum := 0.0
		for i := 0; i < len(out.Pix); i += 4 {
			if out.Pix[i+3] <= 24 {
				continue
			}
			c := color.NRGBAModel.Convert(color.RGBA{out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3]}).(color.NRGBA)
			l := (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255
			ls = append(ls, l)
			lum += l
		}
		lum /= float64(len(ls))
		spread := 0.0
		for _, l := range ls {
			spread += math.Abs(l - lum)
		}
		spread /= float64(len(ls))
		if (lum < 0.18 || lum > 0.88) && spread < 0.12 {
			score -= 10
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, false
	}
	return &drawn{png: buf.Bytes(), score: score}, true
}

// Icon is a folder's logo as a small PNG, and the file it came from.
type Icon struct {
	PNG  []byte
	File string
}

// Find is findProjectIcon: a folder's logo; nil for none.
func Find(root string, files Files) *Icon {
	images, err := files.Images(root)
	if err != nil {
		return nil
	}
	base := strings.TrimRight(strings.ReplaceAll(root, `\`, "/"), "/")
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	var best *drawn
	bestRel := ""
	for _, c := range RankIconPaths(images, base, 8) {
		// The rest can't beat the best even with every bonus.
		if best != nil && c.Score+2 < best.score {
			break
		}
		if d, ok := draw(files, root, base, c); ok && (best == nil || d.score > best.score) {
			best, bestRel = d, c.Rel
		}
	}
	if best == nil {
		return nil
	}
	return &Icon{PNG: best.png, File: bestRel}
}

// Square is squareIcon: a picture someone chose for a workspace, drawn whole
// into the same small square PNG a found logo is; false when it isn't one.
func Square(b []byte) ([]byte, bool) {
	if len(b) == 0 || len(b) > maxBytes {
		return nil, false
	}
	if p := icoPNG(b); p != nil {
		b = p
	}
	pic, ok := decode(b, false)
	if !ok || pic.w <= 0 || pic.h <= 0 {
		return nil, false
	}
	out := image.NewRGBA(image.Rect(0, 0, IconPx, IconPx))
	k := math.Min(IconPx/pic.w, IconPx/pic.h)
	dw, dh := pic.w*k, pic.h*k
	x, y := (IconPx-dw)/2, (IconPx-dh)/2
	if pic.svg != nil {
		pic.svg.SetTarget(x, y, dw, dh)
		scanner := rasterx.NewScannerGV(IconPx, IconPx, out, out.Bounds())
		pic.svg.Draw(rasterx.NewDasher(IconPx, IconPx, scanner), 1)
	} else {
		sb := pic.raster.Bounds()
		m := f64.Aff3{k, 0, x - float64(sb.Min.X)*k, 0, k, y - float64(sb.Min.Y)*k}
		xdraw.CatmullRom.Transform(out, m, pic.raster, sb, xdraw.Over, nil)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}
