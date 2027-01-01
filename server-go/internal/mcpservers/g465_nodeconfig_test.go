package mcpservers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mcpclient"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// G465: a config file ReadConfig turns down is read as Node's getConfig()
// reads it.
func TestG465ConfigAsNode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	reg := router.New("")
	Register(reg, &Service{Manager: &mcpclient.Manager{ConfigPath: path}})
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Not JSON.parse's (trailing comma, comments, a BOM): {mcpServers: {}}.
	for _, s := range []string{`{"mcpServers": {"a": {"command": "x"},}}`, "// x\n{}", "\ufeff{\"mcpServers\":{}}", ""} {
		write(s)
		if got := jsonx.MarshalString(routetest.Want(t, reg, "GET", "/api/mcp-servers", "", 200)); got != "[]" {
			t.Fatalf("%q: %s", s, got)
		}
		routetest.Obj(t, reg, "GET", "/api/mcp-servers/a", "", 404)
	}
	// Not readable (a directory): the same.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := jsonx.MarshalString(routetest.Want(t, reg, "GET", "/api/mcp-servers", "", 200)); got != "[]" {
		t.Fatal(got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Parsed: a missing or null mcpServers is getMCPServers' TypeError.
	for s, msg := range map[string]string{
		`null`:                 "Cannot read properties of null (reading 'mcpServers')",
		`{"servers": {}}`:      "Cannot convert undefined or null to object",
		`{"mcpServers": null}`: "Cannot convert undefined or null to object",
		`[]`:                   "Cannot convert undefined or null to object",
		`"mcpServers"`:         "Cannot convert undefined or null to object",
	} {
		write(s)
		o := routetest.Obj(t, reg, "GET", "/api/mcp-servers", "", 500)
		if o.Val("error") != "Failed to load MCP servers: "+msg {
			t.Fatalf("%s: %s", s, jsonx.MarshalString(o))
		}
		if _, err := routetest.Do(t, reg, "GET", "/api/mcp-servers/a", ""); httpx.DeferWhy(err) != "mcp config servers missing" {
			t.Fatal(s, err)
		}
	}
	// Any other shape is Node's.
	for _, s := range []string{`{"mcpServers": []}`, `{"mcpServers": "ab"}`, `{"mcpServers": 1}`} {
		write(s)
		if _, err := routetest.Do(t, reg, "GET", "/api/mcp-servers", ""); httpx.DeferWhy(err) != "mcp config servers not an object" {
			t.Fatal(s, err)
		}
	}
	// A config Go reads is listed as before.
	write(`{"mcpServers": {"a": {"command": "x"}}}`)
	l, _ := routetest.Want(t, reg, "GET", "/api/mcp-servers", "", 200).([]any)
	if len(l) != 1 {
		t.Fatal(l)
	}
	if o, _ := jsonx.AsObject(l[0]); o.Val("id") != "a" || o.Val("status") != "disconnected" {
		t.Fatal(jsonx.MarshalString(o))
	}
}

func TestCreateRemotePreservesTransport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	reg := router.New("")
	Register(reg, &Service{Manager: &mcpclient.Manager{ConfigPath: path}})

	routetest.Obj(t, reg, "POST", "/api/mcp-servers",
		`{"name":"sse-srv","config":{"url":"https://example.invalid/sse","headers":{"X-A":"1"},"transport":"sse"}}`, 201)

	cfg, err := mcpclient.ReadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := jsonx.AsObject(cfg.Val("mcpServers"))
	entry, _ := jsonx.AsObject(servers.Val("sse-srv"))
	if entry == nil || entry.Val("transport") != "sse" || entry.Val("url") != "https://example.invalid/sse" {
		t.Fatalf("saved entry = %s", jsonx.MarshalString(entry))
	}
}
