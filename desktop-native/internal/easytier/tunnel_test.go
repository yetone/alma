package easytier

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRenderRuntimeTOML(t *testing.T) {
	cfg := &Config{
		Enabled:       true,
		Hostname:      "mac-test-alma",
		NetworkName:   "alma-demo",
		NetworkSecret: "secret-abc",
		Peers:         []string{"tcp://1.2.3.4:11010", "udp://1.2.3.4:11010"},
		TargetAddr:    "10.126.0.10:23020",
	}
	rendered := RenderRuntimeTOML(cfg, 45678)
	for _, want := range []string{
		`hostname = "mac-test-alma"`,
		`dhcp = true`,
		`listeners = []`,
		`network_name = "alma-demo"`,
		`network_secret = "secret-abc"`,
		`uri = "tcp://1.2.3.4:11010"`,
		`bind_addr = "127.0.0.1:45678"`,
		`dst_addr = "10.126.0.10:23020"`,
		`no_tun = true`,
		`use_smoltcp = true`,
		`latency_first = true`,
		`enable_quic_proxy = true`,
		`multi_thread = true`,
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("missing %q in TOML:\n%s", want, rendered)
		}
	}
}

func TestAuthProxyHTTP_SSE_WS(t *testing.T) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alma:pw-test"))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Alma-Client-Role") != "client" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "data: one\n\n")
			flusher.Flush()
			_, _ = fmt.Fprint(w, "data: two\n\n")
			flusher.Flush()
		case "/ws/threads":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte("hello-ws"))
			_ = conn.Close(websocket.StatusNormalClosure, "")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	ln, srv, err := startAuthProxy(u.Host, "alma", "pw-test")
	if err != nil {
		t.Fatalf("startAuthProxy failed: %v", err)
	}
	go srv.Serve(ln)
	defer srv.Close()

	base := "http://" + ln.Addr().String()
	resp, err := http.Get(base + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health check failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	resp, err = http.Get(base + "/api/sse")
	if err != nil {
		t.Fatalf("sse failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "data: one") || !strings.Contains(string(body), "data: two") {
		t.Fatalf("unexpected sse body: %q", string(body))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws://" + ln.Addr().String() + "/ws/threads"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.CloseNow()
	_, msg, err := conn.Read(ctx)
	if err != nil || string(msg) != "hello-ws" {
		t.Fatalf("unexpected ws message: %q err=%v", string(msg), err)
	}
}

func TestTunnelTempConfigAndWaitReady401(t *testing.T) {
	tmp := t.TempDir()
	mockBin := filepath.Join(tmp, "mock-easytier-core")
	script := "#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALMA_EASYTIER_CORE_BIN", mockBin)

	tunnel, err := Start(context.Background(), &Config{
		Enabled:       true,
		NetworkName:   "demo",
		NetworkSecret: "secret-xyz",
		Peers:         []string{"tcp://127.0.0.1:1"},
		TargetAddr:    "10.126.0.10:23020",
		AuthUsername:  "alma",
		AuthPassword:  "bad-pw",
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	info, err := os.Stat(tunnel.tomlPath)
	if err != nil {
		t.Fatalf("temp config missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected temp config mode 0600, got %o", info.Mode().Perm())
	}
	tmpDir := tunnel.TempDir()
	tunnel.Stop()
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("expected temp dir %s removed after Stop", tmpDir)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	ln, srv, err := startAuthProxy(u.Host, "alma", "wrong")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	probe := &Tunnel{
		cfg:          &Config{TargetAddr: u.Host},
		localBaseURL: "http://" + ln.Addr().String(),
	}
	if err := probe.WaitReady(context.Background(), 5*time.Second); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected fast 401 failure, got %v", err)
	}
}
func TestSaveConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "client.json")
	in := &Config{
		Enabled:       true,
		Hostname:      "mac-roundtrip-alma",
		NetworkName:   "alma-rt",
		NetworkSecret: "secret-rt",
		Peers:         []string{"tcp://1.2.3.4:11010"},
		TargetAddr:    "10.126.0.10:23020",
		AuthUsername:  "alma",
		AuthPassword:  "pw-rt",
		Listeners:     []string{},
	}
	if err := SaveConfig(path, in); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat saved config failed: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out Config
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Hostname != in.Hostname || out.NetworkName != in.NetworkName || out.NetworkSecret != in.NetworkSecret || out.TargetAddr != in.TargetAddr {
		t.Fatalf("round-trip mismatch: got %+v want %+v", out, in)
	}
}
