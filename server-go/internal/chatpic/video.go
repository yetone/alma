package chatpic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/webp"

	"github.com/yetone/alma/server-go/internal/upright"
)

const (
	// maxVideoBytes caps the size of a video opened for a cover frame.
	maxVideoBytes = 1 << 30
	// maxFrameBytes caps the single frame read back from an extractor.
	maxFrameBytes = 16 << 20
	// videoTimeout bounds one frame extraction so a corrupt file never hangs.
	videoTimeout = 10 * time.Second

	// Bounded in-memory LRU for video posters: zero disk files on the
	// computer, while avoiding repeated frame extraction for non-immutable
	// routes (/api/herdr/sent, /api/files-abs-binary) or multiple devices.
	posterCacheEntries = 32
	posterCacheBytes   = 4 << 20
)

var (
	videoExts = map[string]bool{
		".mp4":  true,
		".m4v":  true,
		".mov":  true,
		".webm": true,
		".mkv":  true,
		".avi":  true,
		".ogv":  true,
		".3gp":  true,
	}

	videoBrands = map[string]bool{
		"mp41": true, "mp42": true, "isom": true, "iso2": true,
		"iso5": true, "iso6": true, "avc1": true, "qt  ": true,
		"M4V ": true, "3gp4": true, "3gp5": true, "3gp6": true, "3g2a": true,
	}

	errNoVideoExtractor = errors.New("no video frame extractor available")

	// extractVideoFrame extracts a single frame image (PNG/JPEG/WebP) from
	// file. Tests replace it via SetVideoExtractorForTest.
	extractVideoFrame = defaultExtractVideoFrame

	posters posterLRU
)

// isVideo reports whether file is a video container that should be answered
// with a cover frame (or 204 No Content on failure) when `preview` is asked,
// never with the raw video bytes. Called only after picture magic bytes
// (PNG/JPEG/WebP) have been ruled out.
func isVideo(file string, head []byte) bool {
	ext := strings.ToLower(filepath.Ext(file))
	if videoExts[ext] {
		return true
	}
	if ext != "" {
		return false
	}
	return sniffVideo(head)
}

func sniffVideo(head []byte) bool {
	switch {
	case len(head) >= 4 && head[0] == 0x1a && head[1] == 0x45 && head[2] == 0xdf && head[3] == 0xa3:
		return true // EBML (WebM / Matroska)
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "AVI ":
		return true
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return videoBrands[string(head[8:12])]
	}
	return false
}

// videoPoster returns a JPEG cover frame of file scaled for tall, or nil
// when no frame can be extracted.
func videoPoster(ctx context.Context, file string, st os.FileInfo, tall int) []byte {
	if st.Size() <= 0 || st.Size() > maxVideoBytes {
		return nil
	}
	abs := file
	if a, err := filepath.Abs(file); err == nil {
		abs = a
	}
	key := posterKey{path: abs, size: st.Size(), modTime: st.ModTime().UnixNano(), tall: tall}
	if hit := posters.get(key); hit != nil {
		return hit
	}
	select {
	case making <- struct{}{}:
		defer func() { <-making }()
	case <-ctx.Done():
		return nil
	}
	if hit := posters.get(key); hit != nil {
		return hit
	}
	raw, err := extractVideoFrame(ctx, abs, tall)
	if err != nil || len(raw) == 0 {
		return nil
	}
	body := encodePoster(raw, tall)
	if len(body) == 0 {
		return nil
	}
	posters.put(key, body)
	return body
}

// encodePoster decodes an extracted video frame (PNG, JPEG, or WebP), scales
// it down to Long(w, h, tall) without upscaling, and encodes it as JPEG.
func encodePoster(raw []byte, tall int) []byte {
	kind := kindOf(raw)
	if kind == 0 {
		return nil
	}
	var cfg image.Config
	var err error
	switch kind {
	case isPNG:
		cfg, err = png.DecodeConfig(bytes.NewReader(raw))
	case isJPEG:
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(raw))
	case isWebP:
		cfg, err = webp.DecodeConfig(bytes.NewReader(raw))
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > room/4/cfg.Height {
		return nil
	}
	w, h, turned := cfg.Width, cfg.Height, 1
	if kind == isJPEG {
		if o := upright.Orientation(raw); o > 1 && o <= 8 {
			turned = o
		}
	}
	if turned >= 5 {
		w, h = h, w
	}
	var img image.Image
	switch kind {
	case isPNG:
		img, err = png.Decode(bytes.NewReader(raw))
	case isJPEG:
		img, err = jpeg.Decode(bytes.NewReader(raw))
	case isWebP:
		img, err = webp.Decode(bytes.NewReader(raw))
	}
	if err != nil || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
		return nil
	}
	long := Long(w, h, tall)
	var outImg image.Image = img
	if long < max(w, h) {
		ratio := float64(long) / float64(max(w, h))
		dw := max(1, int(float64(cfg.Width)*ratio+0.5))
		dh := max(1, int(float64(cfg.Height)*ratio+0.5))
		rgba := shrink(img, dw, dh)
		img = nil
		if turned > 1 {
			rgba = upright.Turn(rgba, turned)
		}
		outImg = rgba
	} else if turned > 1 {
		outImg = upright.Turn(toRGBA(img), turned)
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, outImg, &jpeg.Options{Quality: quality}) != nil {
		return nil
	}
	return out.Bytes()
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func defaultExtractVideoFrame(ctx context.Context, file string, tall int) ([]byte, error) {
	if ff := findFFmpeg(); ff != "" {
		if out, err := extractWithFFmpeg(ctx, ff, file); err == nil && len(out) > 0 {
			return out, nil
		}
	}
	return extractWithPlatform(ctx, file, tall)
}

func findFFmpeg() string {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	if runtime.GOOS == "darwin" {
		// GUI apps launched from Finder often omit Homebrew from PATH.
		for _, p := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
				return p
			}
		}
	}
	return ""
}

func extractWithFFmpeg(ctx context.Context, ff, file string) ([]byte, error) {
	vctx, cancel := context.WithTimeout(ctx, videoTimeout)
	defer cancel()
	vf := fmt.Sprintf("scale=min(iw\\,%d):min(ih\\,%d):force_original_aspect_ratio=decrease,format=rgb24", longest, longest)
	cmd := exec.CommandContext(vctx, ff,
		"-v", "error",
		"-nostdin",
		"-i", file,
		"-map", "0:v:0",
		"-frames:v", "1",
		"-an", "-sn", "-dn",
		"-vf", vf,
		"-f", "image2pipe",
		"-vcodec", "png",
		"pipe:1",
	)
	hideWindow(cmd)
	out := &limitWriter{limit: maxFrameBytes}
	cmd.Stdout = out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.buf.Bytes(), nil
}

type limitWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.limit {
		return 0, errors.New("frame exceeds size limit")
	}
	return w.buf.Write(p)
}

type posterKey struct {
	path    string
	size    int64
	modTime int64
	tall    int
}

type posterEntry struct {
	key  posterKey
	body []byte
}

type posterLRU struct {
	mu      sync.Mutex
	entries []posterEntry
	bytes   int
}

func (c *posterLRU) get(k posterKey) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.entries {
		if e.key == k {
			if i < len(c.entries)-1 {
				copy(c.entries[i:], c.entries[i+1:])
				c.entries[len(c.entries)-1] = e
			}
			return e.body
		}
	}
	return nil
}

func (c *posterLRU) put(k posterKey, body []byte) {
	if len(body) == 0 || len(body) > posterCacheBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.entries {
		if e.key == k {
			c.bytes -= len(e.body)
			c.entries = append(c.entries[:i], c.entries[i+1:]...)
			break
		}
	}
	c.entries = append(c.entries, posterEntry{key: k, body: body})
	c.bytes += len(body)
	for len(c.entries) > posterCacheEntries || c.bytes > posterCacheBytes {
		c.bytes -= len(c.entries[0].body)
		c.entries = c.entries[1:]
	}
}

func (c *posterLRU) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.bytes = 0
}

// SetVideoExtractorForTest replaces the video frame extractor and clears the
// in-memory poster cache for the duration of a test, returning a restore fn.
func SetVideoExtractorForTest(fn func(ctx context.Context, file string, tall int) ([]byte, error)) func() {
	prev := extractVideoFrame
	posters.reset()
	if fn == nil {
		extractVideoFrame = defaultExtractVideoFrame
	} else {
		extractVideoFrame = fn
	}
	return func() {
		extractVideoFrame = prev
		posters.reset()
	}
}
