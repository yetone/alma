package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestGwRemoteImageClient(t *testing.T) {
	a := New()
	a.ctx = context.Background()
	a.client = nil
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/picture" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("picture"))
	}))
	defer srv.Close()
	u := srv.URL + "/api/picture"
	const key = "test-remote:pane"
	hdcLbChats[u] = key
	defer delete(hdcLbChats, u)
	a.hdcSt().panes[key] = &hdcPaneSt{sel: &hdcSel{Remote: true, Backend: &herdr.ChatBackend{Base: srv.URL, HTTP: srv.Client()}}}
	c := a.gwImageClient(u)
	if c == nil || c.HTTP != srv.Client() {
		t.Fatal("missing pane transport")
	}
	if b, err := gwFetchBytes(a, c, u); err != nil || string(b) != "picture" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := gwFetchBytes(a, nil, u); err == nil {
		t.Fatal("expected disconnected error")
	}
	if b, err := gwFetchBytes(a, nil, "data:image/png;base64,YQ=="); err != nil || string(b) != "a" {
		t.Fatalf("%q %v", b, err)
	}
}

// Local markdown image paths (absolute paths like /tmp/.../preview.png and
// file:// URLs) must load through the same local-image path as msgPic rather
// than issuing an HTTP GET against the daemon (GitHub: vigorX777, #1575).
func TestGwFetchBytesLocalImagePath(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "preview.png")
	want := []byte("png-local-bytes")
	if err := os.WriteFile(imgPath, want, 0o600); err != nil {
		t.Fatal(err)
	}

	var gotHTTPPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHTTPPath = r.URL.Path
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := New()
	a.ctx = context.Background()
	c := api.NewClient(srv.URL)
	c.HTTP = srv.Client()
	a.client = c

	// Absolute local path (e.g. ![preview](/tmp/.../preview.png)).
	b, err := gwFetchBytes(a, c, imgPath)
	if err != nil {
		t.Fatalf("gwFetchBytes(%q) failed (HTTP path=%q): %v", imgPath, gotHTTPPath, err)
	}
	if string(b) != string(want) {
		t.Fatalf("got %q, want %q", b, want)
	}
	if gotHTTPPath != "" {
		t.Fatalf("unexpected HTTP request to daemon: %q", gotHTTPPath)
	}

	// file:// URL for the same local file.
	fileURL := "file://" + filepath.ToSlash(imgPath)
	b, err = gwFetchBytes(a, c, fileURL)
	if err != nil || string(b) != string(want) {
		t.Fatalf("gwFetchBytes(%q) = %q, %v; want %q", fileURL, b, err, want)
	}
}
