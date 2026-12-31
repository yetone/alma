package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestClientGuardReadOnlyAdmin(t *testing.T) {
	t.Setenv("ALMA_CLIENT_READONLY_ADMIN", "1")

	blocked := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/providers"},
		{http.MethodPut, "/api/providers/magpie"},
		{http.MethodDelete, "/api/providers/magpie"},
		{http.MethodPost, "/api/agents"},
		{http.MethodPost, "/api/easytier/restart"},
		{http.MethodPost, "/api/mcp-servers"},
		{http.MethodPatch, "/api/skills/foo"},
		{http.MethodPost, "/api/pix-updates/pix-mac.yml"},
		{http.MethodPost, "/api/settings/reset"},
	}
	for _, tc := range blocked {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set(clientRoleHeader, "client")
		if !isClientReadOnlyBlocked(req) {
			t.Fatalf("expected %s %s to be blocked for client role", tc.method, tc.path)
		}
		adminReq := httptest.NewRequest(tc.method, tc.path, nil)
		if isClientReadOnlyBlocked(adminReq) {
			t.Fatalf("expected %s %s to be allowed without client role header", tc.method, tc.path)
		}
	}

	allowed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/providers"},
		{http.MethodGet, "/api/models"},
		{http.MethodPost, "/api/threads"},
		{http.MethodPost, "/api/bots"},
		{http.MethodPatch, "/api/bots/b1"},
		{http.MethodPut, "/api/settings"},
		{http.MethodGet, "/api/easytier/status"},
		{http.MethodPost, "/api/plugins"},
		{http.MethodPost, "/api/plugins/a/enable"},
		{http.MethodPut, "/api/plugins/a/settings"},
		{http.MethodDelete, "/api/plugins/a"},
		{http.MethodPost, "/api/secrets"},
		{http.MethodDelete, "/api/secrets/mykey"},
		{http.MethodPost, "/api/cron"},
		{http.MethodPut, "/api/cron/j1"},
		{http.MethodDelete, "/api/cron/j1"},
	}
	for _, tc := range allowed {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set(clientRoleHeader, "client")
		if isClientReadOnlyBlocked(req) {
			t.Fatalf("expected %s %s to be allowed for client role", tc.method, tc.path)
		}
	}
}

func TestClientGuardSettingsKeys(t *testing.T) {
	t.Setenv("ALMA_CLIENT_READONLY_ADMIN", "1")

	blockedPayloads := []string{
		`{"agents":{"enabled":false}}`,
		`{"providers":{}}`,
		`{"memory":{"embeddingModel":"x"}}`,
		`{"chat":{"defaultModel":"magpie:foo"}}`,
		`{"defaultModel":"magpie:foo"}`,
		`{"general":{"language":"zh"},"agents":{"enabled":true}}`,
	}
	for _, raw := range blockedPayloads {
		parsed, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		obj, _ := jsonx.AsObject(parsed)
		clientReq := httptest.NewRequest(http.MethodPut, "/api/settings", nil)
		clientReq.Header.Set(clientRoleHeader, "client")
		if !isClientSettingsWriteBlocked(clientReq, obj) {
			t.Fatalf("expected client PUT /api/settings %s to be blocked", raw)
		}
		adminReq := httptest.NewRequest(http.MethodPut, "/api/settings", nil)
		if isClientSettingsWriteBlocked(adminReq, obj) {
			t.Fatalf("expected admin PUT /api/settings %s to be allowed", raw)
		}
	}

	allowedPayloads := []string{
		`{"general":{"language":"zh","theme":"dark"}}`,
		`{"ui":{"pinnedBots":["bot_1"]}}`,
		`{"themeConfig":{},"keybindings":{}}`,
	}
	for _, raw := range allowedPayloads {
		parsed, err := jsonx.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		obj, _ := jsonx.AsObject(parsed)
		clientReq := httptest.NewRequest(http.MethodPut, "/api/settings", nil)
		clientReq.Header.Set(clientRoleHeader, "client")
		if isClientSettingsWriteBlocked(clientReq, obj) {
			t.Fatalf("expected client PUT /api/settings %s to be allowed", raw)
		}
	}
}
