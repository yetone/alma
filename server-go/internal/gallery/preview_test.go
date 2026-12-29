package gallery

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/chatpic"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// A phone's chat asks for the height it draws; everybody else gets the file.
func TestCachePreview(t *testing.T) {
	data := t.TempDir()
	pic := routetest.Screenshot(t)
	os.MkdirAll(filepath.Join(data, "gallery_cache"), 0o755)
	if err := os.WriteFile(filepath.Join(data, "gallery_cache", "a.png"), pic, 0o644); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	RegisterCache(reg, data)

	w, err := routetest.Do(t, reg, "GET", "/api/gallery/cache/a.png?preview=600", "")
	if err != nil || w.Code != 200 || w.Header().Get("X-Alma-Preview") != "small" || w.Header().Get("Cache-Control") != "public, max-age=86400" || w.Body.Len() == 0 || w.Body.Len() > len(pic)/2 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len(), len(pic))
	}
	w, err = routetest.Do(t, reg, "GET", "/api/gallery/cache/a.png", "")
	if err != nil || w.Header().Get("X-Alma-Preview") != "" || !bytes.Equal(w.Body.Bytes(), pic) {
		t.Fatal(err, w.Header(), w.Body.Len())
	}
	// Nothing outside the folder, whatever is asked for.
	os.WriteFile(filepath.Join(data, "b.png"), pic, 0o644)
	for _, p := range []string{"../b.png", "%2e%2e/b.png", "missing.png"} {
		if w, err := routetest.Do(t, reg, "GET", "/api/gallery/cache/"+p+"?preview=600", ""); err == nil && w.Code == 200 {
			t.Errorf("%s was answered", p)
		}
	}
}

func TestCacheVideoPreview(t *testing.T) {
	data := t.TempDir()
	frame := routetest.Screenshot(t)
	fail := false
	defer chatpic.SetVideoExtractorForTest(func(context.Context, string, int) ([]byte, error) {
		if fail {
			return nil, errors.New("no ffmpeg")
		}
		return frame, nil
	})()
	os.MkdirAll(filepath.Join(data, "gallery_cache"), 0o755)
	clip := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00clip")
	if err := os.WriteFile(filepath.Join(data, "gallery_cache", "clip.mp4"), clip, 0o644); err != nil {
		t.Fatal(err)
	}
	reg := router.New("")
	RegisterCache(reg, data)

	w, err := routetest.Do(t, reg, "GET", "/api/gallery/cache/clip.mp4?preview=600", "")
	if err != nil || w.Code != 200 || w.Header().Get("X-Alma-Preview") != "small" ||
		w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "public, max-age=86400" || w.Body.Len() == 0 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len())
	}
	// Extractor unavailable: graceful 204 instead of streaming the video.
	fail = true
	w, err = routetest.Do(t, reg, "GET", "/api/gallery/cache/clip.mp4?preview=700", "")
	if err != nil || w.Code != 204 || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len())
	}
	// Traversal and missing files stay rejected.
	os.WriteFile(filepath.Join(data, "outside.mp4"), clip, 0o644)
	for _, p := range []string{"../outside.mp4", "%2e%2e/outside.mp4", "missing.mp4"} {
		if w, err := routetest.Do(t, reg, "GET", "/api/gallery/cache/"+p+"?preview=600", ""); err == nil && (w.Code == 200 || w.Code == 204) {
			t.Errorf("%s was answered with %d", p, w.Code)
		}
	}
}
