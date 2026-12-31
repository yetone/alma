//go:build contract

package contract

import (
	"bytes"
	"encoding/base64"
	"image"
	pngpkg "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GET /api/workspaces/:id/favicon (server.ts getWorkspaceFavicon; Go's
// internal/workspaces/favicon.go): which file each project layout answers,
// byte for byte.
func TestCtWorkspaceFavicon(t *testing.T) {
	c := newClient(t)
	png := "\x89PNG\r\n\x1a\nct-png"
	svg := `<svg xmlns="http://www.w3.org/2000/svg"/>`
	data := func(mime, body string) string {
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString([]byte(body))
	}
	big := strings.Repeat("x", 512*1024+1)
	cases := []struct {
		name  string
		files map[string]string
		want  any // nil: {dataUrl: null}
	}{
		{"none", map[string]string{"README.md": "x"}, nil},
		{"root svg first", map[string]string{"favicon.svg": svg, "favicon.png": png}, data("image/svg+xml", svg)},
		{"root ico before public svg", map[string]string{"favicon.ico": "ico", "public/favicon.svg": svg}, data("image/x-icon", "ico")},
		{"empty and oversized skipped", map[string]string{"favicon.svg": "", "favicon.ico": big, "app/icon.png": png}, data("image/png", png)},
		{"directory skipped", map[string]string{"favicon.svg/x": "x", ".idea/icon.svg": svg}, data("image/svg+xml", svg)},
		{"index link in public", map[string]string{
			"index.html":       `<html><head><LINK Href="/img/a.png?v=2" REL="Shortcut Icon"></head></html>`,
			"public/img/a.png": png,
		}, data("image/png", png)},
		{"last href in the tag wins", map[string]string{
			"index.html": `<link href="one.png" rel='icon' href='two.webp'>`,
			"one.png":    png, "two.webp": "webp",
		}, data("image/webp", "webp")},
		{"href past the first gt", map[string]string{
			"index.html":     `<link rel="icon" href="a>b.png">`,
			"public/a>b.png": png,
		}, data("image/png", png)},
		{"rel needs a word boundary", map[string]string{
			"index.html": `<link xrel="icon" href="a.png"><link data-rel="icon" href="b.png">`,
			"a.png":      png, "b.png": "bpng",
		}, data("image/png", "bpng")},
		{"link needs a word boundary", map[string]string{
			"index.html": `<linky rel="icon" href="a.png">`,
			"a.png":      png,
		}, nil},
		{"kelvin sign does not fold", map[string]string{
			"index.html": "<linK rel=\"icon\" href=\"a.png\">",
			"a.png":      png,
		}, nil},
		{"scheme href skipped", map[string]string{
			"index.html":        `<link rel="icon" href="https://x.test/a.png">`,
			"public/index.html": `<link rel="icon" href="b.svg">`,
			"public/b.svg":      svg,
		}, data("image/svg+xml", svg)},
		{"dirname of the source", map[string]string{
			"src/index.html": `<link rel="icon" href="c.jpeg">`,
			"src/c.jpeg":     "jpeg",
		}, data("image/jpeg", "jpeg")},
		{"escape refused", map[string]string{
			"index.html": `<link rel="icon" href="../outside.png">`,
		}, nil},
		{"unknown extension", map[string]string{
			"index.html": `<link rel="icon" href="a.gif">`,
			"a.gif":      "gif",
		}, nil},
		{"dotfile has no extension", map[string]string{
			"index.html": `<link rel="icon" href=".png">`,
			".png":       png,
		}, nil},
		{"root route", map[string]string{
			"src/routes/__root.tsx": "links: () => [{ rel: 'stylesheet', href: '/a.css' }, { rel : 'icon', HREF: \"/logo.png\" }]",
			"public/logo.png":       png,
		}, data("image/png", png)},
		{"root route run without rel", map[string]string{
			"app/root.tsx": "{ href: '/x.png' } { rel: 'icon' }",
			"x.png":        png,
		}, nil},
		{"trimmed and one slash", map[string]string{
			"index.html": "<link rel=\"icon\" href=\"　/d.png\">",
			"d.png":      png,
		}, data("image/png", png)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "proj")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(parent, "outside.png"), []byte(png), 0o644); err != nil {
				t.Fatal(err)
			}
			for rel, body := range tc.files {
				p := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ws := ctWorkspace(t, c, dir)
			got := c.get("/api/workspaces/" + esc(str(ws["id"])) + "/favicon").Want(200).Obj()
			if len(got) != 1 || got["dataUrl"] != tc.want {
				t.Fatalf("favicon %v\nwant %v", got, tc.want)
			}
		})
	}

	// A picture that can be drawn answers as a small square PNG, wherever
	// it is; the .idea folder's icon is the one someone chose.
	solid := func(w, h int) string {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			img.Pix[i] = 0xff
			if i%4 == 1 {
				img.Pix[i] = 0x40
			}
		}
		var b bytes.Buffer
		if err := pngpkg.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	drawn := func(t *testing.T, url any) {
		t.Helper()
		b64, ok := strings.CutPrefix(str(url), "data:image/png;base64,")
		b, err := base64.StdEncoding.DecodeString(b64)
		if !ok || err != nil {
			t.Fatalf("no PNG: %.80s", str(url))
		}
		cfg, err := pngpkg.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width != 96 || cfg.Height != 96 {
			t.Fatalf("%v %dx%d, want 96x96", err, cfg.Width, cfg.Height)
		}
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  any // nil: drawn
	}{
		{"app icon in a subfolder", map[string]string{"ios/App/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png": solid(512, 512), "favicon.png": png}, nil},
		{"build icon", map[string]string{"build/icon.png": solid(256, 256), "README.md": "x"}, nil},
		{"idea icon first", map[string]string{"build/icon.png": solid(256, 256), ".idea/icon.svg": svg}, data("image/svg+xml", svg)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, body := range tc.files {
				p := filepath.Join(dir, filepath.FromSlash(rel))
				os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ws := ctWorkspace(t, c, dir)
			got := c.get("/api/workspaces/" + esc(str(ws["id"])) + "/favicon").Want(200).Obj()
			if tc.want == nil {
				drawn(t, got["dataUrl"])
			} else if got["dataUrl"] != tc.want {
				t.Fatalf("favicon %v\nwant %v", got, tc.want)
			}
		})
	}

	// A picture chosen by hand is kept as one too.
	t.Run("chosen picture", func(t *testing.T) {
		ws := ctWorkspace(t, c, t.TempDir())
		path := "/api/workspaces/" + esc(str(ws["id"]))
		big := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="#c33"/></svg>`
		got := c.put(path, map[string]any{"icon": data("image/svg+xml", big)}).Want(200).Obj()
		drawn(t, got["icon"])
		c.put(path, map[string]any{"icon": data("image/svg+xml", "<svg")}).Want(400)
	})

	t.Run("missing workspace", func(t *testing.T) {
		got := c.get("/api/workspaces/ct-no-such-workspace/favicon").Want(200)
		if string(got.Body) != `{"dataUrl":null}` {
			t.Fatalf("body %s", got.Body)
		}
	})
	t.Run("path gone", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "gone")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte(svg), 0o644)
		ws := ctWorkspace(t, c, dir)
		os.RemoveAll(dir)
		got := c.get("/api/workspaces/" + esc(str(ws["id"])) + "/favicon").Want(200)
		if string(got.Body) != `{"dataUrl":null}` {
			t.Fatalf("body %s", got.Body)
		}
	})
}
