package vnc

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestValidateURL(t *testing.T) {
	for _, ok := range []string{"", "https://example.com", "http://127.0.0.1:8080/a?b=1"} {
		if _, err := validateURL(ok); err != nil {
			t.Fatalf("expected %q valid, got %v", ok, err)
		}
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://example.com", "https://"} {
		if _, err := validateURL(bad); err == nil {
			t.Fatalf("expected %q rejected", bad)
		}
	}
}

func TestVNCRoutesAndViewerAssets(t *testing.T) {
	novncDir := t.TempDir()
	coreDir := filepath.Join(novncDir, "core")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "rfb.js"), []byte("export default class RFB {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &Manager{NoVNCDir: novncDir, RFBAddr: "127.0.0.1:5900", CDPAddr: "127.0.0.1:9222", Width: 1280, Height: 800}
	reg := router.New("")
	Register(reg, m)

	rec, err := routetest.Do(t, reg, http.MethodGet, "/api/vnc/status", "")
	if err != nil || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"wsPath":"/ws/vnc"`) {
		t.Fatalf("unexpected status: code=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	rec, err = routetest.Do(t, reg, http.MethodPost, "/api/vnc/takeover", `{"active":true,"by":"alice"}`)
	if err != nil || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"takeover":true`) {
		t.Fatalf("unexpected takeover: code=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	rec, err = routetest.Do(t, reg, http.MethodGet, "/api/vnc/viewer/pix-vnc.html", "")
	if err != nil || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "core/rfb.js") {
		t.Fatalf("unexpected viewer html: code=%d err=%v", rec.Code, err)
	}
	rec, err = routetest.Do(t, reg, http.MethodGet, "/api/vnc/viewer/core/rfb.js", "")
	if err != nil || rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected rfb.js: code=%d ct=%q err=%v", rec.Code, rec.Header().Get("Content-Type"), err)
	}
	rec, err = routetest.Do(t, reg, http.MethodGet, "/api/vnc/viewer/..%2Fsecret", "")
	if err != nil || rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal, got %d err=%v", rec.Code, err)
	}
}

func TestServeWSRFBBridge(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("RFB 003.008\n"))
		buf := make([]byte, 64)
		n, _ := conn.Read(buf)
		if n > 0 {
			_, _ = conn.Write(buf[:n])
		}
	}()

	m := &Manager{RFBAddr: ln.Addr().String()}
	srv := httptest.NewServer(http.HandlerFunc(m.ServeWS))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "")

	_, banner, err := ws.Read(ctx)
	if err != nil || !bytes.Equal(banner, []byte("RFB 003.008\n")) {
		t.Fatalf("unexpected RFB banner: %q err=%v", banner, err)
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("PING")); err != nil {
		t.Fatal(err)
	}
	_, echo, err := ws.Read(ctx)
	if err != nil || !bytes.Equal(echo, []byte("PING")) {
		t.Fatalf("unexpected RFB echo: %q err=%v", echo, err)
	}
}
