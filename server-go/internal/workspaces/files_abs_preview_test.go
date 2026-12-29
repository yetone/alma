package workspaces

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/chatpic"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestFilesAbsBinaryPreview(t *testing.T) {
	reg := router.New("")
	RegisterAbs(reg)
	pic := routetest.Screenshot(t)
	p := filepath.Join(t.TempDir(), "屏幕截图 1.png")
	if err := os.WriteFile(p, pic, 0o644); err != nil {
		t.Fatal(err)
	}
	q := "/api/files-abs-binary?path=" + url.QueryEscape(p)
	w, err := routetest.Do(t, reg, "GET", q+"&preview=600", "")
	if err != nil || w.Code != 200 || w.Header().Get("X-Alma-Preview") != "small" || w.Body.Len() == 0 || w.Body.Len() > len(pic)/2 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len(), len(pic))
	}
	w, err = routetest.Do(t, reg, "GET", q, "")
	if err != nil || w.Header().Get("X-Alma-Preview") != "" || !bytes.Equal(w.Body.Bytes(), pic) {
		t.Fatal(err, w.Header(), w.Body.Len())
	}
	// Saved under its name, it is the file.
	w, err = routetest.Do(t, reg, "GET", q+"&preview=600&download=1", "")
	if err != nil || !bytes.Equal(w.Body.Bytes(), pic) {
		t.Fatal(err, w.Header(), w.Body.Len())
	}
}

func TestFilesAbsBinaryVideoPreview(t *testing.T) {
	frame := routetest.Screenshot(t)
	fail := false
	defer chatpic.SetVideoExtractorForTest(func(context.Context, string, int) ([]byte, error) {
		if fail {
			return nil, errors.New("no ffmpeg")
		}
		return frame, nil
	})()
	reg := router.New("")
	RegisterAbs(reg)
	clip := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00clip")
	p := filepath.Join(t.TempDir(), "demo clip.mp4")
	if err := os.WriteFile(p, clip, 0o644); err != nil {
		t.Fatal(err)
	}
	q := "/api/files-abs-binary?path=" + url.QueryEscape(p)
	w, err := routetest.Do(t, reg, "GET", q+"&preview=600", "")
	if err != nil || w.Code != 200 || w.Header().Get("X-Alma-Preview") != "small" || w.Header().Get("Content-Type") != "image/jpeg" || w.Body.Len() == 0 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len())
	}
	w, err = routetest.Do(t, reg, "GET", q, "")
	if err != nil || w.Header().Get("X-Alma-Preview") != "" || !bytes.Equal(w.Body.Bytes(), clip) {
		t.Fatal(err, w.Header(), w.Body.Len())
	}
	w, err = routetest.Do(t, reg, "GET", q+"&preview=600&download=1", "")
	if err != nil || !bytes.Equal(w.Body.Bytes(), clip) {
		t.Fatal(err, w.Header(), w.Body.Len())
	}
	fail = true
	w, err = routetest.Do(t, reg, "GET", q+"&preview=700", "")
	if err != nil || w.Code != 204 || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
		t.Fatal(err, w.Code, w.Header(), w.Body.Len())
	}
}
