package app

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

var mcpGatewayShotDir = os.Getenv("ALMA_MCP_GW_SHOT_DIR")

func TestMCPGatewaySettingsCard(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/mcp/servers":
			_, _ = w.Write([]byte(`{"servers":[]}`))
		case "/api/mcp/marketplace":
			_, _ = w.Write([]byte(`{"servers":[]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	a.post = func(fn func()) { fn() }
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{}
	a.showSettings("mcp", "")
	a.sw.tab = "mcp"

	gw := a.mcGw()
	gw.testOverride = true
	gw.st = &api.MCPGatewayStatus{
		Enabled:          true,
		PublicBaseURL:    "https://mcp.example.com",
		ConnectorURL:     "https://mcp.example.com/mcp",
		ConnectorName:    "Alma",
		HasAccessKey:     true,
		AccessKeyPrefix:  "alma_mcp_9f42c1",
		OAuthClientCount: 1,
		OAuthTokenCount:  2,
		ToolCount:        12,
	}
	gw.domainInput = gw.st.PublicBaseURL
	gw.nameInput = gw.st.ConnectorName
	gw.inputsSynced = true

	tt := ui.NewTester(a.SettingsView, 1240, 980)
	tt.SetScale(2)
	for i := 0; i < 16; i++ {
		a.sw.tab = "mcp"
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	bgdSettle(tt)
	tt.Frame()

	for _, want := range []string{
		"Alma MCP Gateway",
		"Enabled · 12 tools",
		"Public HTTPS Domain",
		"Connector @Name",
		"https://mcp.example.com/mcp",
		"Copy URL",
		"Rotate Key",
		"Revoke Sessions (2)",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in MCP settings view: %v", want, tt.Texts())
		}
	}

	// Click Copy URL and verify clipboard receives the exact Connector URL.
	rects := tt.FindAll("Copy URL")
	if len(rects) == 0 {
		t.Fatalf("Copy URL button rect not found")
	}
	r := rects[0]
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != "https://mcp.example.com/mcp" {
		t.Fatalf("clipboard mismatch: got %q", got)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("expected Copied feedback after clicking Copy URL: %v", tt.Texts())
	}
	time.Sleep(1600 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Copied") || !tt.HasText("Copy URL") {
		t.Fatalf("expected Copy URL label restored after 1.5s feedback window")
	}

	for raw, want := range map[string]string{
		"mcp.example.com/mcp/":   "https://mcp.example.com",
		"http://localhost:8080/": "http://localhost:8080",
		"127.0.0.1:23001":        "http://127.0.0.1:23001",
	} {
		if got := normalizeGatewayBaseURL(raw); got != want {
			t.Fatalf("normalizeGatewayBaseURL(%q) = %q, want %q", raw, got, want)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, tt.Image()); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 50_000 {
		t.Fatalf("screenshot PNG too small: %d bytes", buf.Len())
	}
	if mcpGatewayShotDir != "" {
		if err := os.MkdirAll(mcpGatewayShotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(mcpGatewayShotDir, "shot-blade1-mcp-gateway.png")
		if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("saved real 2x MyGo MCP Gateway screenshot: %s (%d bytes)", outPath, buf.Len())
	}
}
