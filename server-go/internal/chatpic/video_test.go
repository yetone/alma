package chatpic

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsVideo(t *testing.T) {
	mp4Head := append([]byte{0, 0, 0, 24}, []byte("ftypmp42\x00\x00\x00\x00")...)
	movHead := append([]byte{0, 0, 0, 20}, []byte("ftypqt  \x00\x00\x00\x00")...)
	heicHead := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00")...)
	m4aHead := append([]byte{0, 0, 0, 24}, []byte("ftypM4A \x00\x00\x00\x00")...)
	ebmlHead := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x01, 0x00, 0x00, 0x00}
	aviHead := []byte("RIFF\x00\x00\x00\x00AVI ")

	for _, c := range []struct {
		file string
		head []byte
		want bool
	}{
		{"clip.mp4", mp4Head, true},
		{"CLIP.MP4", []byte("corrupt"), true},
		{"clip.mov", movHead, true},
		{"clip.m4v", mp4Head, true},
		{"clip.webm", ebmlHead, true},
		{"clip.mkv", ebmlHead, true},
		{"clip.avi", aviHead, true},
		{"clip.ogv", []byte("OggS"), true},
		{"clip.3gp", mp4Head, true},
		// Non-video extensions never sniff as video, even with ISO BMFF bytes.
		{"voice.m4a", mp4Head, false},
		{"voice.m4a", m4aHead, false},
		{"photo.heic", heicHead, false},
		{"pic.png", mp4Head, false},
		{"doc.pdf", mp4Head, false},
		// Extensionless files fall back to unambiguous video magic bytes.
		{"blob", mp4Head, true},
		{"blob", movHead, true},
		{"blob", ebmlHead, true},
		{"blob", aviHead, true},
		{"blob", heicHead, false},
		{"blob", m4aHead, false},
		{"blob", []byte("plain text"), false},
	} {
		if got := isVideo(c.file, c.head); got != c.want {
			t.Errorf("isVideo(%q) = %v, want %v", c.file, got, c.want)
		}
	}
}

func TestEncodePoster(t *testing.T) {
	// Landscape 1920x1080 -> Long(1920, 1080, 780) = 1386 -> 1386x780.
	body := encodePoster(pngOf(t, screen(1920, 1080, 255)), 780)
	if body == nil {
		t.Fatal("nil poster for 1920x1080")
	}
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != 1386 || img.Bounds().Dy() != 780 {
		t.Fatalf("landscape poster: err=%v bounds=%v", err, img.Bounds())
	}

	// Portrait 1080x1920 -> Long(1080, 1920, 780) = 1200 -> 675x1200.
	body = encodePoster(pngOf(t, screen(1080, 1920, 255)), 780)
	if body == nil {
		t.Fatal("nil poster for 1080x1920")
	}
	img, err = jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != 675 || img.Bounds().Dy() != 1200 {
		t.Fatalf("portrait poster: err=%v bounds=%v", err, img.Bounds())
	}

	// Small clip 320x180 -> never upscaled, still encoded as JPEG.
	body = encodePoster(pngOf(t, screen(320, 180, 255)), 780)
	if body == nil {
		t.Fatal("nil poster for small clip")
	}
	img, err = jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Fatalf("small poster: err=%v bounds=%v", err, img.Bounds())
	}

	// Rotated JPEG frame (EXIF orientation 6) comes out upright.
	rot := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := range 360 {
		for x := range 640 {
			c := color.RGBA{20, 30, 200, 255}
			if x < 320 {
				c = color.RGBA{230, 20, 20, 255}
			}
			rot.SetRGBA(x, y, c)
		}
	}
	raw := jpegOf(t, rot)
	exif := append([]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01"), 0, 6, 0, 0, 0, 0, 0, 0)
	seg := append([]byte{0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(exif)+2))...)
	raw = slices.Insert(raw, 2, append(seg, exif...)...)
	body = encodePoster(raw, 780)
	if body == nil {
		t.Fatal("nil poster for rotated frame")
	}
	img, err = jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != 360 || img.Bounds().Dy() != 640 {
		t.Fatalf("rotated poster: err=%v bounds=%v", err, img.Bounds())
	}

	// Corrupt or non-image bytes fail cleanly.
	if got := encodePoster([]byte("not an image"), 780); got != nil {
		t.Errorf("expected nil for corrupt frame, got %d bytes", len(got))
	}
}

func TestServeVideo(t *testing.T) {
	frame := pngOf(t, screen(1920, 1080, 255))
	var calls atomic.Int32
	var fail atomic.Bool
	restore := SetVideoExtractorForTest(func(_ context.Context, _ string, _ int) ([]byte, error) {
		calls.Add(1)
		if fail.Load() {
			return nil, errors.New("ffmpeg unavailable")
		}
		return frame, nil
	})
	defer restore()

	dir := t.TempDir()
	clip := filepath.Join(dir, "demo.mp4")
	mp4Bytes := append([]byte{0, 0, 0, 24}, []byte("ftypmp42\x00\x00\x00\x00demo")...)
	if err := os.WriteFile(clip, mp4Bytes, 0o600); err != nil {
		t.Fatal(err)
	}

	ask := func(method, target string, head ...string) (*httptest.ResponseRecorder, bool) {
		r := httptest.NewRequest(method, target, nil)
		for i := 0; i+1 < len(head); i += 2 {
			r.Header.Set(head[i], head[i+1])
		}
		w := httptest.NewRecorder()
		return w, Serve(w, r, clip, "public, max-age=86400")
	}

	// First request extracts and scales the cover frame.
	w, ok := ask("GET", "/demo.mp4?preview=780")
	if !ok || w.Code != http.StatusOK || w.Header().Get(Header) != HeaderSmall ||
		w.Header().Get("Content-Type") != kindJPEG || w.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("first: ok=%v code=%d headers=%v", ok, w.Code, w.Header())
	}
	img, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 1386 || img.Bounds().Dy() != 780 {
		t.Fatalf("decoded poster: err=%v bounds=%v", err, img.Bounds())
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// Second identical request hits the in-memory LRU without re-extracting.
	w2, ok := ask("GET", "/demo.mp4?preview=780")
	if !ok || w2.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), w2.Body.Bytes()) {
		t.Fatalf("cached: ok=%v code=%d", ok, w2.Code)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected LRU hit, calls = %d", calls.Load())
	}

	// Changing the file invalidates the in-memory cache key.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(clip, append(mp4Bytes, 'X'), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(clip, future, future)
	w3, ok := ask("GET", "/demo.mp4?preview=780")
	if !ok || w3.Code != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("after edit: ok=%v code=%d calls=%d", ok, w3.Code, calls.Load())
	}

	// Requests without valid preview leave the response untouched for full playback.
	for _, c := range [][]string{
		{"GET", "/demo.mp4"},
		{"GET", "/demo.mp4?preview=0"},
		{"GET", "/demo.mp4?preview=99999"},
		{"GET", "/demo.mp4?preview=bad"},
		{"HEAD", "/demo.mp4?preview=780"},
		{"GET", "/demo.mp4?preview=780", "Range", "bytes=0-10"},
		{"GET", "/demo.mp4?preview=780", "If-None-Match", "x"},
	} {
		if w, ok := ask(c[0], c[1], c[2:]...); ok || len(w.Header()) > 0 || w.Body.Len() > 0 {
			t.Errorf("%v should not be intercepted by preview", c)
		}
	}

	// Missing file returns false so the caller sends its own 404.
	wMiss := httptest.NewRecorder()
	if Serve(wMiss, httptest.NewRequest("GET", "/missing.mp4?preview=780", nil), filepath.Join(dir, "missing.mp4"), "") {
		t.Errorf("missing file should not be handled by Serve")
	}

	// Empty 0-byte video answers 204 No Content without invoking extractor.
	empty := filepath.Join(dir, "empty.mp4")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wEmpty := httptest.NewRecorder()
	if !Serve(wEmpty, httptest.NewRequest("GET", "/empty.mp4?preview=780", nil), empty, "public, max-age=86400") ||
		wEmpty.Code != http.StatusNoContent || wEmpty.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("empty video: code=%d headers=%v", wEmpty.Code, wEmpty.Header())
	}

	// Extractor failure answers 204 No Content (never streams raw video bytes)
	// and does not cache the failure.
	fail.Store(true)
	wFail, ok := ask("GET", "/demo.mp4?preview=600")
	if !ok || wFail.Code != http.StatusNoContent || wFail.Header().Get("Cache-Control") != "no-store" || wFail.Body.Len() != 0 {
		t.Fatalf("failure fallback: ok=%v code=%d headers=%v len=%d", ok, wFail.Code, wFail.Header(), wFail.Body.Len())
	}
	fail.Store(false)
	wRecover, ok := ask("GET", "/demo.mp4?preview=600")
	if !ok || wRecover.Code != http.StatusOK || wRecover.Header().Get(Header) != HeaderSmall {
		t.Fatalf("recovery after failure: ok=%v code=%d", ok, wRecover.Code)
	}
}

func TestPosterLRU(t *testing.T) {
	var c posterLRU
	for i := range posterCacheEntries + 5 {
		k := posterKey{path: "v", size: int64(i + 1), tall: 780}
		c.put(k, []byte{byte(i + 1)})
	}
	if len(c.entries) != posterCacheEntries {
		t.Fatalf("len = %d, want %d", len(c.entries), posterCacheEntries)
	}
	if c.get(posterKey{path: "v", size: 1, tall: 780}) != nil {
		t.Errorf("oldest entry should have been evicted")
	}
	if got := c.get(posterKey{path: "v", size: int64(posterCacheEntries + 5), tall: 780}); len(got) != 1 {
		t.Errorf("newest entry missing: %v", got)
	}
	// Byte cap eviction.
	c.reset()
	chunk := make([]byte, posterCacheBytes/2)
	chunk[0] = 1
	k1 := posterKey{path: "a", size: 1, tall: 780}
	k2 := posterKey{path: "b", size: 2, tall: 780}
	k3 := posterKey{path: "c", size: 3, tall: 780}
	c.put(k1, chunk)
	c.put(k2, chunk)
	_ = c.get(k1) // touch k1 so k2 is LRU
	c.put(k3, chunk)
	if c.get(k2) != nil {
		t.Errorf("k2 should have been evicted by byte cap")
	}
	if c.get(k1) == nil || c.get(k3) == nil {
		t.Errorf("k1 and k3 should remain cached")
	}
}

func TestServeVideoWithRealFFmpeg(t *testing.T) {
	ff := findFFmpeg()
	if ff == "" {
		t.Skip("ffmpeg not installed")
	}
	clip := filepath.Join(t.TempDir(), "real.mp4")
	cmd := exec.Command(ff, "-v", "error", "-nostdin", "-y",
		"-f", "lavfi", "-i", "color=c=red:s=640x360:d=0.2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", clip)
	hideWindow(cmd)
	if err := cmd.Run(); err != nil {
		t.Skipf("could not synthesize test mp4 with ffmpeg: %v", err)
	}
	posters.reset()
	w := httptest.NewRecorder()
	if !Serve(w, httptest.NewRequest("GET", "/real.mp4?preview=600", nil), clip, "public, max-age=60") {
		t.Fatal("Serve returned false for real mp4")
	}
	if w.Code != http.StatusOK || w.Header().Get(Header) != HeaderSmall || w.Header().Get("Content-Type") != kindJPEG {
		t.Fatalf("code=%d headers=%v", w.Code, w.Header())
	}
	img, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 360 {
		t.Fatalf("decoded real mp4 frame: err=%v bounds=%v", err, img.Bounds())
	}
}
