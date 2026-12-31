package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
)

func newPixUpdatesTestHandler(t *testing.T) http.Handler {
	t.Helper()
	reg := router.New("")
	s := &Server{Registry: reg}
	s.registerPixUpdates(reg)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isClientReadOnlyBlocked(r) {
			writeClientReadOnlyError(w, r)
			return
		}
		rt := reg.Lookup(r)
		if rt == nil {
			http.NotFound(w, r)
			return
		}
		if err := rt.Handler(w, r, nil, false); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
}

func TestPixUpdatesUnconfigured(t *testing.T) {
	t.Setenv("ALMA_PIX_UPDATES_DIR", "")
	h := newPixUpdatesTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/api/pix-updates/pix-mac.yml", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when unconfigured, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "not configured") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestPixUpdatesServeAndRange(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	t.Setenv("ALMA_PIX_UPDATES_DIR", dir)
	t.Setenv("ALMA_CLIENT_READONLY_ADMIN", "1")

	ymlBody := "version: 0.4.3192\nproduct: pix-native\n"
	zipBody := "0123456789ABCDEF"
	if err := os.WriteFile(filepath.Join(dir, "pix-mac.yml"), []byte(ymlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pix-0.4.3192-mac-arm64.zip"), []byte(zipBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden.yml"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.sh"), []byte("echo hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretOutside := filepath.Join(outside, "escape.yml")
	if err := os.WriteFile(secretOutside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretOutside, filepath.Join(dir, "escape.yml")); err != nil {
		t.Fatal(err)
	}

	h := newPixUpdatesTestHandler(t)

	reqYML := httptest.NewRequest(http.MethodGet, "/api/pix-updates/pix-mac.yml", nil)
	reqYML.Header.Set(clientRoleHeader, "client")
	recYML := httptest.NewRecorder()
	h.ServeHTTP(recYML, reqYML)
	if recYML.Code != http.StatusOK {
		t.Fatalf("GET pix-mac.yml status=%d body=%s", recYML.Code, recYML.Body.String())
	}
	if ct := recYML.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/yaml") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if cc := recYML.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("unexpected Cache-Control: %q", cc)
	}
	if recYML.Body.String() != ymlBody {
		t.Fatalf("unexpected body: %q", recYML.Body.String())
	}

	reqHead := httptest.NewRequest(http.MethodHead, "/api/pix-updates/pix-mac.yml", nil)
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD pix-mac.yml status=%d len=%d", recHead.Code, recHead.Body.Len())
	}

	reqRange := httptest.NewRequest(http.MethodGet, "/api/pix-updates/pix-0.4.3192-mac-arm64.zip", nil)
	reqRange.Header.Set("Range", "bytes=0-3")
	recRange := httptest.NewRecorder()
	h.ServeHTTP(recRange, reqRange)
	if recRange.Code != http.StatusPartialContent {
		t.Fatalf("ranged GET status=%d body=%s", recRange.Code, recRange.Body.String())
	}
	if cr := recRange.Header().Get("Content-Range"); cr != "bytes 0-3/16" {
		t.Fatalf("unexpected Content-Range: %q", cr)
	}
	if got, _ := io.ReadAll(recRange.Body); string(got) != "0123" {
		t.Fatalf("unexpected ranged body: %q", string(got))
	}

	reqFull := httptest.NewRequest(http.MethodGet, "/api/pix-updates/pix-0.4.3192-mac-arm64.zip", nil)
	recFull := httptest.NewRecorder()
	h.ServeHTTP(recFull, reqFull)
	if recFull.Code != http.StatusOK || recFull.Body.String() != zipBody {
		t.Fatalf("full zip GET status=%d body=%q", recFull.Code, recFull.Body.String())
	}
	if cc := recFull.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("unexpected zip Cache-Control: %q", cc)
	}

	for _, bad := range []string{
		"/api/pix-updates/..%2Fescape.yml",
		"/api/pix-updates/.hidden.yml",
		"/api/pix-updates/script.sh",
		"/api/pix-updates/escape.yml",
		"/api/pix-updates/missing.yml",
	} {
		reqBad := httptest.NewRequest(http.MethodGet, bad, nil)
		recBad := httptest.NewRecorder()
		h.ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d (%s)", bad, recBad.Code, recBad.Body.String())
		}
	}

	reqPost := httptest.NewRequest(http.MethodPost, "/api/pix-updates/pix-mac.yml", nil)
	reqPost.Header.Set(clientRoleHeader, "client")
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client POST /api/pix-updates/pix-mac.yml, got %d", recPost.Code)
	}
}
