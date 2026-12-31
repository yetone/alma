package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/mcpgateway"
)

func TestMCPGatewayOriginIsolation(t *testing.T) {
	gw := &mcpgateway.Service{
		DataDir:    t.TempDir(),
		PublicPort: 23101,
		InternalHandler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"workspaces":[]}`))
		}),
	}
	_, key, err := gw.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"https://mcp.example.com"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{MCPGateway: gw}

	// Cross-origin + public Host to /mcp succeeds with Bearer key.
	r1 := httptest.NewRequest(http.MethodPost, "http://mcp.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"herdr_workspaces"}}`))
	r1.Host = "mcp.example.com"
	r1.Header.Set("Origin", "https://gemini.google.com")
	r1.Header.Set("Authorization", "Bearer "+key)
	w1 := httptest.NewRecorder()
	s.ServeHTTP(w1, r1)
	if w1.Code != http.StatusOK || !strings.Contains(w1.Body.String(), "workspaces") {
		t.Fatalf("expected 200 on /mcp over public Host, got %d: %s", w1.Code, w1.Body.String())
	}

	// Cross-origin or public Host to /api/threads MUST still be blocked 403 by originguard!
	r2 := httptest.NewRequest(http.MethodGet, "http://mcp.example.com/api/threads", nil)
	r2.Host = "mcp.example.com"
	r2.Header.Set("Origin", "https://gemini.google.com")
	w2 := httptest.NewRecorder()
	s.ServeHTTP(w2, r2)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("expected originguard 403 on /api/threads, got %d: %s", w2.Code, w2.Body.String())
	}
}
