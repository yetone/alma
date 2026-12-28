package app

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// gwLocalPNG writes a small picture at path.
func gwLocalPNG(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 160, 120))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// gwLocalDrain runs what the app posts to the UI thread until done says so.
func gwLocalDrain(t *testing.T, posted chan func(), done func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !done() {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("the picture never finished loading")
		}
	}
}

// TestGwLightboxOpensLocalImages: the Lightbox window shows a picture on
// disk that a reply names by file:// URL or path, as the chat shows it
// inline. GwFetch is HTTP only, so the window said "Failed to load image".
func TestGwLightboxOpensLocalImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a picture.png")
	gwLocalPNG(t, path)
	slash := "/" + strings.TrimPrefix(filepath.ToSlash(path), "/") // C:/… is /C:/… in a URL
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	for name, u := range map[string]string{
		"file URL":         "file://" + slash,
		"escaped file URL": "file://" + strings.ReplaceAll(slash, " ", "%20"),
		"path":             path,
	} {
		t.Run(name, func(t *testing.T) {
			a := New()
			a.client = api.NewClient(srv.URL)
			posted := make(chan func(), 64)
			a.post = func(fn func()) { posted <- fn }
			a.gw().lb.images = []api.GwImage{{ID: u, URL: u, Filename: "a picture.png"}}
			tt := ui.NewTester(a.gwLightboxView, 1000, 700)
			tt.Frame()
			pic := a.gw().full[u]
			if pic == nil {
				t.Fatal("the viewer did not ask for the picture")
			}
			gwLocalDrain(t, posted, func() bool { return pic.failed || pic.src != nil })
			tt.Frame()
			if _, failed := tt.Find("Failed to load image"); failed || pic.src == nil {
				t.Fatalf("the viewer could not open %s: %q", u, tt.Texts())
			}
		})
	}
}

// TestW5MdImageOpensResolvedPath: clicking a markdown image with a
// workspace-relative path hands the viewer the path it resolves to; the
// viewer has no workspace to resolve it in.
func TestW5MdImageOpensResolvedPath(t *testing.T) {
	ws := t.TempDir()
	path := filepath.Join(ws, "img", "a.png")
	gwLocalPNG(t, path)
	a := New()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	id := "ws1"
	a.threads = []api.Thread{{ID: "t1", WorkspaceID: &id}}
	a.current = "t1"
	a.cv.ws = map[string]*cvWorkspace{id: {loaded: true, w: &api.CVWorkspace{ID: id, Path: ws}}}
	opened := ""
	old := msgOpenLightboxWindow
	msgOpenLightboxWindow = func(_ *App, imgs []api.GwImage, _ int, _ bool) bool {
		opened = imgs[0].URL
		return true
	}
	t.Cleanup(func() { msgOpenLightboxWindow = old })
	tt := ui.NewTester(func(c *ui.Context) { a.w5MdImage(c, a.palette(c), nil, "img/a.png", 0) }, 400, 300)
	tt.Frame()
	pic := a.msgPic("img/a.png")
	gwLocalDrain(t, posted, func() bool { return pic.failed || pic.src != nil })
	tt.Frame()
	tt.Frame()
	tt.ClickAt(40, 40)
	tt.Frame()
	if opened == "" {
		t.Fatal("a click did not open the viewer")
	}
	if got := filepath.Clean(filepath.FromSlash(opened)); got != filepath.Clean(path) {
		t.Fatalf("the viewer was given %q, want %q", opened, path)
	}
}
