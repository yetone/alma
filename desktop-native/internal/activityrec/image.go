package activityrec

// The capture pipeline's pixel work (activityRecorderService.ts): a frame
// decoded to BGRA (the headless nativeImage's layout), scaled to the
// 160x90 compare size, and the three dedup layers over it: the FNV-1a
// hash of its grey levels, the 32-bin grey histogram (Hellinger distance)
// and the per-pixel diff.
//
// Node decodes with jpeg-js and scales with Skia (@napi-rs/canvas,
// imageSmoothingQuality 'high': a Mitchell bicubic); this port decodes
// with image/jpeg and scales with the same bicubic, so hash_hex, the
// histogram and diff_pct can differ from Node's in their low bits (the
// decoders' rounding). What they feed (dedup or skip, the
// visual-change trigger) is checked against decisions recorded from Node
// in image_fixture_test.go.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"sync"
	"time"
)

// cmpWidth x cmpHeight is CMP_SIZE.
const (
	cmpWidth  = 160
	cmpHeight = 90
	histBins  = 32
	// fullCaptureMaxLongEdge is FULL_CAPTURE_MAX_LONG_EDGE.
	fullCaptureMaxLongEdge = 2560
)

// bitmap is a tightly packed BGRA image (nativeImage.toBitmap()).
type bitmap struct {
	w, h int
	pix  []byte
}

func (b *bitmap) empty() bool { return b == nil || b.w == 0 || b.h == 0 }

// decodeImage is nativeImage.createFromPath's decode: PNG or JPEG by their
// signatures, to BGRA. An image it cannot read is empty (nil, no error),
// as createFromPath's is.
func decodeImage(data []byte) *bitmap {
	var img image.Image
	var err error
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		img, err = png.Decode(bytes.NewReader(data))
	case bytes.HasPrefix(data, []byte{0xff, 0xd8}):
		img, err = jpeg.Decode(bytes.NewReader(data))
	default:
		return nil
	}
	if err != nil || img == nil {
		return nil
	}
	return toBGRA(img)
}

// toBGRA flattens img over nothing (alpha kept) into BGRA.
func toBGRA(img image.Image) *bitmap {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	out := &bitmap{w: w, h: h, pix: make([]byte, w*h*4)}
	switch src := img.(type) {
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				yi := src.YOffset(r.Min.X+x, r.Min.Y+y)
				ci := src.COffset(r.Min.X+x, r.Min.Y+y)
				cr, cg, cb := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				o := (y*w + x) * 4
				out.pix[o], out.pix[o+1], out.pix[o+2], out.pix[o+3] = cb, cg, cr, 255
			}
		}
	case *image.Gray:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				g := src.Pix[(y)*src.Stride+x]
				o := (y*w + x) * 4
				out.pix[o], out.pix[o+1], out.pix[o+2], out.pix[o+3] = g, g, g, 255
			}
		}
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*src.Stride + x*4
				o := (y*w + x) * 4
				out.pix[o], out.pix[o+1], out.pix[o+2], out.pix[o+3] = src.Pix[i+2], src.Pix[i+1], src.Pix[i], src.Pix[i+3]
			}
		}
	default:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
				o := (y*w + x) * 4
				out.pix[o], out.pix[o+1], out.pix[o+2], out.pix[o+3] = c.B, c.G, c.R, c.A
			}
		}
	}
	return out
}

// resizeCmp is img.resize(CMP_SIZE): the frame scaled to exactly 160x90.
// The same size is copied as is (Skia draws an identity transform without
// filtering).
func resizeCmp(b *bitmap) *bitmap {
	return resizeTo(b, cmpWidth, cmpHeight)
}

// resizeTo scales b to w x h as the headless nativeImage's resize does:
// @napi-rs/canvas 0.1.88 draws imageSmoothingQuality 'high' with
// SkSamplingOptions(SkCubicResampler::Mitchell()), a bicubic (B = C = 1/3)
// sampled at each destination pixel's centre with no mipmaps, edges
// clamped. (A box/mipmap prefilter, Skia's 'medium', is far from it: the
// fixture's decisions flip.)
func resizeTo(b *bitmap, w, h int) *bitmap {
	if b.empty() {
		return &bitmap{}
	}
	if b.w == w && b.h == h {
		return &bitmap{w: w, h: h, pix: append([]byte(nil), b.pix...)}
	}
	out := &bitmap{w: w, h: h, pix: make([]byte, w*h*4)}
	// The taps and weights of each column and row, once.
	type taps struct {
		i [4]int
		w [4]float64
	}
	axis := func(n, src int) []taps {
		t := make([]taps, n)
		scale := float64(src) / float64(n)
		for d := range t {
			f := (float64(d)+0.5)*scale - 0.5
			i0 := int(math.Floor(f))
			for k := 0; k < 4; k++ {
				t[d].i[k] = min(max(i0-1+k, 0), src-1)
				t[d].w[k] = mitchell(f - float64(i0-1+k))
			}
		}
		return t
	}
	xs, ys := axis(w, b.w), axis(h, b.h)
	for y, ty := range ys {
		for x, tx := range xs {
			var acc [4]float64
			for j := 0; j < 4; j++ {
				row := ty.i[j] * b.w * 4
				for k := 0; k < 4; k++ {
					wt := ty.w[j] * tx.w[k]
					p := row + tx.i[k]*4
					acc[0] += wt * float64(b.pix[p])
					acc[1] += wt * float64(b.pix[p+1])
					acc[2] += wt * float64(b.pix[p+2])
					acc[3] += wt * float64(b.pix[p+3])
				}
			}
			o := (y*w + x) * 4
			for c := 0; c < 4; c++ {
				out.pix[o+c] = byte(math.Min(255, math.Max(0, math.Round(acc[c]))))
			}
		}
	}
	return out
}

// mitchell is the Mitchell-Netravali kernel, B = C = 1/3.
func mitchell(x float64) float64 {
	const B, C = 1.0 / 3, 1.0 / 3
	x = math.Abs(x)
	switch {
	case x < 1:
		return ((12-9*B-6*C)*x*x*x + (-18+12*B+6*C)*x*x + (6 - 2*B)) / 6
	case x < 2:
		return ((-B-6*C)*x*x*x + (6*B+30*C)*x*x + (-12*B-48*C)*x + (8*B + 24*C)) / 6
	}
	return 0
}

// grey is the recorder's luminance of a BGRA pixel: (b0*77 + b1*150 +
// b2*29) >>> 8 over the bytes in their order.
func grey(p []byte, i int) uint32 {
	return (uint32(p[i])*77 + uint32(p[i+1])*150 + uint32(p[i+2])*29) >> 8
}

// fnv1aGrayscaleHash is fnv1aGrayscaleHash: 32-bit FNV-1a over the grey
// levels, 8 hex digits.
func fnv1aGrayscaleHash(pix []byte) string {
	h := uint32(0x811c9dc5)
	for i := 0; i+2 < len(pix); i += 4 {
		h ^= grey(pix, i)
		h *= 0x01000193
	}
	s := strconv.FormatUint(uint64(h), 16)
	for len(s) < 8 {
		s = "0" + s
	}
	return s
}

// computeGrayHistogram is computeGrayHistogram: 32 bins, normalized.
func computeGrayHistogram(pix []byte) []float64 {
	bins := make([]float64, histBins)
	total := 0
	for i := 0; i < len(pix); i += 4 {
		g := grey(pix, i)
		bin := int(math.Floor(float64(g) / 256 * histBins))
		if bin > histBins-1 {
			bin = histBins - 1
		}
		bins[bin]++
		total++
	}
	if total == 0 {
		return bins
	}
	for i := range bins {
		bins[i] /= float64(total)
	}
	return bins
}

// hellingerDistance is hellingerDistance.
func hellingerDistance(a, b []float64) float64 {
	if len(a) != len(b) {
		return 1
	}
	acc := 0.0
	for i := range a {
		d := math.Sqrt(math.Max(0, a[i])) - math.Sqrt(math.Max(0, b[i]))
		acc += d * d
	}
	return math.Sqrt(acc) / math.Sqrt2
}

// pixelDiffFraction is pixelDiffFraction.
func pixelDiffFraction(a, b []byte, tolerance float64) float64 {
	if len(a) != len(b) {
		return 1
	}
	diff := 0
	total := float64(len(a)) / 4
	abs := func(x, y byte) float64 {
		if x > y {
			return float64(x - y)
		}
		return float64(y - x)
	}
	for i := 0; i+2 < len(a); i += 4 {
		if abs(a[i], b[i]) > tolerance || abs(a[i+1], b[i+1]) > tolerance || abs(a[i+2], b[i+2]) > tolerance {
			diff++
		}
	}
	return float64(diff) / total
}

// dupResult is isDuplicate's answer; nil when there is no baseline.
type dupResult struct {
	isDup   bool
	diffPct float64
}

// isDuplicate is the recorder's isDuplicate against a baseline.
func isDuplicate(prevThumb []byte, prevHist []float64, prevHash string, hashHex string, hist []float64, thumb []byte, histThreshold, pixelThreshold, tolerance float64) *dupResult {
	if prevThumb == nil || prevHist == nil {
		return nil
	}
	if prevHash != "" && prevHash == hashHex {
		return &dupResult{isDup: true, diffPct: 0}
	}
	h := hellingerDistance(hist, prevHist)
	if h < histThreshold {
		pd := pixelDiffFraction(thumb, prevThumb, tolerance)
		return &dupResult{isDup: pd < pixelThreshold, diffPct: pd}
	}
	return &dupResult{isDup: false, diffPct: h}
}

// backoff is BackoffCounter (base 500 ms, cap 30 s).
type backoff struct {
	mu       sync.Mutex
	failures int
	next     time.Time
	now      func() time.Time
}

func (b *backoff) shouldSkip() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.now().Before(b.next)
}

func (b *backoff) success() {
	b.mu.Lock()
	b.failures, b.next = 0, time.Time{}
	b.mu.Unlock()
}

func (b *backoff) failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	if b.failures > 16 {
		b.failures = 16
	}
	d := 500 * math.Pow(2, float64(b.failures-1))
	if d > 30_000 {
		d = 30_000
	}
	b.next = b.now().Add(time.Duration(d) * time.Millisecond)
}

func (b *bitmap) String() string { return fmt.Sprintf("%dx%d", b.w, b.h) }

// resizeMedium is resize({quality: 'good'}), the rotator's: Skia's
// 'medium', SkFilterMode::kLinear with SkMipmapMode::kNearest. Each axis
// is box-filtered (2x2 mipmap steps) while it shrinks by 2 or more, then
// sampled bilinearly at the destination pixel centres. Only the archived
// copy's pixels come from it; no decision does.
func resizeMedium(b *bitmap, w, h int) *bitmap {
	if b.empty() {
		return &bitmap{}
	}
	if b.w == w && b.h == h {
		return &bitmap{w: w, h: h, pix: append([]byte(nil), b.pix...)}
	}
	src := b
	for src.w >= 2*w || src.h >= 2*h {
		src = halve(src, src.w >= 2*w, src.h >= 2*h)
	}
	return bilinear(src, w, h)
}

// halve is one mipmap step on the axes asked for (a 2-tap box; an odd
// last column or row is averaged with a 3-tap one, as Skia's downsamplers
// do).
func halve(b *bitmap, hx, hy bool) *bitmap {
	nw, nh := b.w, b.h
	if hx {
		nw = b.w / 2
	}
	if hy {
		nh = b.h / 2
	}
	out := &bitmap{w: nw, h: nh, pix: make([]byte, nw*nh*4)}
	taps := func(i, n int, on bool) []int {
		if !on {
			return []int{i}
		}
		if 2*i+2 < n && 2*i+2 == n-1 {
			return []int{2 * i, 2*i + 1, 2*i + 2}
		}
		return []int{2 * i, 2*i + 1}
	}
	for y := 0; y < nh; y++ {
		ys := taps(y, b.h, hy)
		for x := 0; x < nw; x++ {
			xs := taps(x, b.w, hx)
			var acc [4]int
			for _, sy := range ys {
				row := sy * b.w * 4
				for _, sx := range xs {
					i := row + sx*4
					acc[0] += int(b.pix[i])
					acc[1] += int(b.pix[i+1])
					acc[2] += int(b.pix[i+2])
					acc[3] += int(b.pix[i+3])
				}
			}
			n := len(xs) * len(ys)
			o := (y*nw + x) * 4
			for c := 0; c < 4; c++ {
				out.pix[o+c] = byte((acc[c] + n/2) / n)
			}
		}
	}
	return out
}

// bilinear samples b at the centres of a w x h grid (edges clamped).
func bilinear(b *bitmap, w, h int) *bitmap {
	out := &bitmap{w: w, h: h, pix: make([]byte, w*h*4)}
	sx := float64(b.w) / float64(w)
	sy := float64(b.h) / float64(h)
	clamp := func(v, hi int) int { return min(max(v, 0), hi) }
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)*sy - 0.5
		y0 := int(math.Floor(fy))
		ty := fy - float64(y0)
		y1 := clamp(y0+1, b.h-1)
		y0 = clamp(y0, b.h-1)
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)*sx - 0.5
			x0 := int(math.Floor(fx))
			tx := fx - float64(x0)
			x1 := clamp(x0+1, b.w-1)
			x0 = clamp(x0, b.w-1)
			i00 := (y0*b.w + x0) * 4
			i01 := (y0*b.w + x1) * 4
			i10 := (y1*b.w + x0) * 4
			i11 := (y1*b.w + x1) * 4
			o := (y*w + x) * 4
			for c := 0; c < 4; c++ {
				top := float64(b.pix[i00+c])*(1-tx) + float64(b.pix[i01+c])*tx
				bot := float64(b.pix[i10+c])*(1-tx) + float64(b.pix[i11+c])*tx
				v := top*(1-ty) + bot*ty
				out.pix[o+c] = byte(math.Min(255, math.Max(0, math.Round(v))))
			}
		}
	}
	return out
}
