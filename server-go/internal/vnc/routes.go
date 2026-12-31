package vnc

import (
	"context"
	_ "embed"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

//go:embed pix-vnc.html
var pixVNCHTML []byte

func Register(reg *router.Registry, m *Manager) {
	reg.Handle(http.MethodGet, "/api/vnc/status", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, m.Status())
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/start", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			URL      string `json:"url"`
			Takeover *bool  `json:"takeover"`
		}
		if len(body) > 0 {
			_ = json.Unmarshal(body, &req)
		}
		takeover := true
		if req.Takeover != nil {
			takeover = *req.Takeover
		}
		st, err := m.Start(r.Context(), req.URL, takeover)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, st)
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/stop", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, m.Stop())
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/navigate", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid JSON body")
			return nil
		}
		st, err := m.Navigate(r.Context(), req.URL)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, st)
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/takeover", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Active bool   `json:"active"`
			By     string `json:"by"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid JSON body")
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, m.SetTakeover(req.Active, req.By))
		return nil
	})

	serveHTML := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws: wss:; img-src 'self' data: blob:;")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pixVNCHTML)
	}

	reg.Handle(http.MethodGet, "/api/vnc/viewer", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		serveHTML(w)
		return nil
	})

	reg.Handle(http.MethodGet, "/api/vnc/viewer/{*filePath}", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		rel := strings.TrimPrefix(router.Param(r, "filePath"), "/")
		if rel == "" || rel == "pix-vnc.html" {
			serveHTML(w)
			return nil
		}
		if strings.Contains(rel, "..") || strings.ContainsRune(rel, 0) {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid path")
			return nil
		}
		for _, seg := range strings.Split(rel, "/") {
			if seg == "" || strings.HasPrefix(seg, ".") {
				httpx.Error(w, r, http.StatusBadRequest, "Invalid path")
				return nil
			}
		}
		baseAbs, err := filepath.EvalSymlinks(m.NoVNCDir)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "noVNC assets not installed")
			return nil
		}
		cand := filepath.Join(baseAbs, filepath.FromSlash(rel))
		resolved, err := filepath.EvalSymlinks(cand)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		if resolved != baseAbs && !strings.HasPrefix(resolved, baseAbs+string(os.PathSeparator)) {
			httpx.Error(w, r, http.StatusForbidden, "Forbidden")
			return nil
		}
		f, err := os.Open(resolved)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		ext := strings.ToLower(filepath.Ext(resolved))
		switch ext {
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		default:
			if ct := mime.TypeByExtension(ext); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		http.ServeContent(w, r, st.Name(), st.ModTime(), f)
		return nil
	})
}

func (m *Manager) ServeWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		Subprotocols:       []string{"binary"},
	})
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	ws.SetReadLimit(16 << 20)

	tcpConn, err := net.DialTimeout("tcp", m.RFBAddr, 5*time.Second)
	if err != nil {
		_ = ws.Close(websocket.StatusTryAgainLater, "vnc server unavailable")
		return
	}
	defer tcpConn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	errCh := make(chan error, 2)
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, rerr := tcpConn.Read(buf)
			if n > 0 {
				if werr := ws.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					errCh <- werr
					return
				}
			}
			if rerr != nil {
				errCh <- rerr
				return
			}
		}
	}()

	go func() {
		for {
			msgType, data, rerr := ws.Read(ctx)
			if rerr != nil {
				errCh <- rerr
				return
			}
			if msgType == websocket.MessageBinary || msgType == websocket.MessageText {
				if _, werr := tcpConn.Write(data); werr != nil {
					errCh <- werr
					return
				}
			}
		}
	}()

	<-errCh
	cancel()
}
