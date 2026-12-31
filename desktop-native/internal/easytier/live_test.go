package easytier

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLiveEasyTierEndToEnd(t *testing.T) {
	if os.Getenv("ALMA_EASYTIER_LIVE_TEST") != "1" {
		t.Skip("set ALMA_EASYTIER_LIVE_TEST=1 to run live E2E test")
	}
	cfg, _, err := LoadActiveConfig()
	if err != nil || cfg == nil {
		t.Fatalf("LoadActiveConfig failed: cfg=%v err=%v", cfg, err)
	}
	tunnel, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	tmpDir := tunnel.TempDir()
	defer func() {
		tunnel.Stop()
		if _, statErr := os.Stat(tmpDir); !os.IsNotExist(statErr) {
			t.Errorf("temp dir %s not cleaned up after Stop", tmpDir)
		}
	}()

	if err := tunnel.WaitReady(context.Background(), 40*time.Second); err != nil {
		t.Fatalf("WaitReady failed: %v", err)
	}

	client := &http.Client{Timeout: 8 * time.Second}

	// 1. Unauthenticated direct forward addr must return 401
	unauthResp, err := client.Get("http://" + tunnel.ForwardAddr() + "/api/health")
	if err != nil {
		t.Fatalf("unauth probe failed: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauthResp.StatusCode)
	}

	// 2. Authenticated proxy endpoints
	for _, path := range []string{"/api/health", "/api/threads", "/api/bots", "/api/easytier/status"} {
		resp, err := client.Get(tunnel.LocalBaseURL() + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, resp.StatusCode, string(body))
		}
		if path == "/api/easytier/status" {
			if cfg.NetworkSecret != "" && strings.Contains(string(body), cfg.NetworkSecret) {
				t.Fatalf("/api/easytier/status leaked network secret")
			}
			if cfg.AuthPassword != "" && strings.Contains(string(body), cfg.AuthPassword) {
				t.Fatalf("/api/easytier/status leaked auth password")
			}
			var st map[string]any
			if err := json.Unmarshal(body, &st); err != nil || st["running"] != true {
				t.Fatalf("unexpected easytier status: %s", string(body))
			}
		}
	}

	// 3. Authenticated WebSocket upgrade
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wsCancel()
	wsURL := "ws" + strings.TrimPrefix(tunnel.LocalBaseURL(), "http") + "/ws/threads"
	conn, resp, err := websocket.Dial(wsCtx, wsURL, nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("WS dial %s failed (HTTP %d): %v", wsURL, status, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "ok")

	// 3b. Client proxy must be blocked from mutating server providers (403)
	forbidReq, err := http.NewRequest(http.MethodPost, tunnel.LocalBaseURL()+"/api/providers", strings.NewReader(`{"name":"hack"}`))
	if err != nil {
		t.Fatal(err)
	}
	forbidReq.Header.Set("Content-Type", "application/json")
	forbidResp, err := client.Do(forbidReq)
	if err != nil {
		t.Fatalf("POST /api/providers via client proxy failed: %v", err)
	}
	forbidBody, _ := io.ReadAll(forbidResp.Body)
	forbidResp.Body.Close()
	if forbidResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST /api/providers via client proxy, got %d: %s", forbidResp.StatusCode, string(forbidBody))
	}

	// 4. Negative test: cannot bypass Caddy to port 23010
	negCfg := *cfg
	negCfg.TargetAddr = strings.Split(cfg.TargetAddr, ":")[0] + ":23010"
	negTunnel, err := Start(context.Background(), &negCfg)
	if err != nil {
		t.Fatalf("negative tunnel Start failed: %v", err)
	}
	defer negTunnel.Stop()
	negClient := &http.Client{Timeout: 3 * time.Second}
	for i := 0; i < 6; i++ {
		resp, err := negClient.Get("http://" + negTunnel.ForwardAddr() + "/api/health")
		if err == nil {
			resp.Body.Close()
			t.Fatalf("SECURITY VIOLATION: direct access to :23010 succeeded with HTTP %d", resp.StatusCode)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
