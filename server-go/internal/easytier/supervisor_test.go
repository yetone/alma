package easytier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/router"
)

func TestRedactTOML(t *testing.T) {
	cases := []string{
		"network_secret = \"super-secret-value\"",
		"network_secret='single-quoted'",
		"network_secret=bare_secret_123",
		"network_secret  =  \"spaced\"",
	}
	for _, input := range cases {
		out := RedactTOML(input)
		if !strings.Contains(out, "<REDACTED>") {
			t.Fatalf("expected redaction for %q, got %q", input, out)
		}
		if strings.Contains(out, "secret-value") || strings.Contains(out, "single-quoted") || strings.Contains(out, "bare_secret_123") || strings.Contains(out, "spaced") {
			t.Fatalf("secret leaked in %q", out)
		}
	}
}

func TestSanitizeNodeJSON(t *testing.T) {
	raw := []byte(`{"peer_id":123,"hostname":"node-a-alma","config":"[network_identity]\nnetwork_secret = \"my-secret\"\n","nested":{"network_secret":"other-secret","note":"network_secret=inline-secret"}}`)
	got := sanitizeNodeJSON(raw)
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	text := string(encoded)
	for _, forbidden := range []string{"my-secret", "other-secret", "inline-secret", `"config":`} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("sanitized node JSON leaked %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "node-a-alma") {
		t.Fatalf("expected hostname preserved, got %s", text)
	}
}

func TestDisabledRoutes(t *testing.T) {
	reg := router.New("all")
	sup := New(Config{})
	sup.Register(reg)

	call := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		rt := reg.Lookup(req)
		if rt == nil {
			t.Fatalf("route %s %s not registered", method, path)
		}
		rec := httptest.NewRecorder()
		if err := rt.Handler(rec, req, nil, false); err != nil {
			t.Fatalf("route %s %s returned error: %v", method, path, err)
		}
		return rec
	}

	rec := call(http.MethodGet, "/api/easytier/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body["enabled"] != false || body["running"] != false {
		t.Fatalf("unexpected status body: %v", body)
	}

	rec = call(http.MethodGet, "/api/easytier/config")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for disabled config, got %d", rec.Code)
	}

	rec = call(http.MethodPost, "/api/easytier/restart")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disabled restart, got %d", rec.Code)
	}
}

func TestSupervisorLifecycle(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "easytier.toml")
	if err := os.WriteFile(cfgPath, []byte("network_name = \"demo\"\nnetwork_secret = \"top-secret\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mockBin := filepath.Join(tmp, "mock-easytier-core")
	script := "#!/bin/sh\necho \"mock start network_secret=top-secret\"\ntrap 'exit 0' TERM\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	sup := New(Config{
		ConfigPath: cfgPath,
		CoreBin:    mockBin,
		RPCPortal:  "127.0.0.1:15999",
	})
	sup.Start(context.Background())

	var firstPID int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := sup.Status(context.Background())
		if st["running"] == true {
			firstPID = st["pid"].(int)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if firstPID == 0 {
		t.Fatal("mock easytier-core did not start")
	}

	redacted, err := sup.RedactedConfig()
	if err != nil {
		t.Fatalf("RedactedConfig failed: %v", err)
	}
	if strings.Contains(redacted["content"].(string), "top-secret") {
		t.Fatalf("RedactedConfig leaked secret: %v", redacted)
	}

	if err := sup.Restart(); err != nil {
		t.Fatalf("Restart failed: %v", err)
	}
	var secondPID int
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		st := sup.Status(context.Background())
		if st["running"] == true {
			pid := st["pid"].(int)
			if pid != 0 && pid != firstPID {
				secondPID = pid
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if secondPID == 0 {
		t.Fatalf("expected restart to spawn new pid (first=%d)", firstPID)
	}

	st := sup.Status(context.Background())
	for _, line := range st["recentLogs"].([]string) {
		if strings.Contains(line, "top-secret") {
			t.Fatalf("recentLogs leaked secret: %s", line)
		}
	}

	sup.Close()
	if st = sup.Status(context.Background()); st["running"] == true {
		t.Fatal("expected supervisor not running after Close")
	}
	if err := syscall.Kill(secondPID, 0); err == nil {
		t.Fatalf("expected child pid %d to be terminated", secondPID)
	}
}
