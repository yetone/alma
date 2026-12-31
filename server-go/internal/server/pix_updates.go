package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

const pixUpdatesGroup = "pix-updates"

var pixUpdatesContentTypes = map[string]struct {
	contentType  string
	cacheControl string
}{
	".yml": {
		contentType:  "text/yaml; charset=utf-8",
		cacheControl: "no-cache, no-store, must-revalidate",
	},
	".json": {
		contentType:  "application/json; charset=utf-8",
		cacheControl: "no-cache, no-store, must-revalidate",
	},
	".zip": {
		contentType:  "application/zip",
		cacheControl: "public, max-age=31536000, immutable",
	},
	".blockmap": {
		contentType:  "application/octet-stream",
		cacheControl: "public, max-age=31536000, immutable",
	},
}

func (s *Server) registerPixUpdates(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/pix-updates/:file", pixUpdatesGroup, false, s.handlePixUpdateFile)
}

func pixUpdatesDir() string {
	raw := strings.TrimSpace(os.Getenv("ALMA_PIX_UPDATES_DIR"))
	if raw == "" {
		return ""
	}
	return filepath.Clean(raw)
}

func pixUpdateFileValid(name string) (ext string, ok bool) {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return "", false
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return "", false
	}
	ext = strings.ToLower(filepath.Ext(name))
	if _, allowed := pixUpdatesContentTypes[ext]; !allowed {
		return "", false
	}
	return ext, true
}

func (s *Server) handlePixUpdateFile(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	root := pixUpdatesDir()
	if root == "" {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "pix updates not configured"})
		return nil
	}
	rootInfo, err := os.Stat(root)
	if err != nil || !rootInfo.IsDir() {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "pix updates not configured"})
		return nil
	}
	name := router.Param(r, "file")
	ext, ok := pixUpdateFileValid(name)
	if !ok {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	fullPath := filepath.Join(root, name)
	if filepath.Dir(fullPath) != root {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	realFile, err := filepath.EvalSymlinks(fullPath)
	if err != nil || filepath.Dir(realFile) != realRoot {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	f, err := os.Open(realFile)
	if err != nil {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	meta := pixUpdatesContentTypes[ext]
	w.Header().Set("Content-Type", meta.contentType)
	w.Header().Set("Cache-Control", meta.cacheControl)
	http.ServeContent(w, r, name, st.ModTime(), f)
	return nil
}
