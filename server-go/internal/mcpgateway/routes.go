package mcpgateway

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

// Group is the route registry group name for /api/mcp-gateway/*.
const Group = "mcp-gateway"

func (s *Service) connectorURL(cfg Config) string {
	if cfg.PublicBaseURL != "" {
		return cfg.PublicBaseURL + "/mcp"
	}
	port := s.PublicPort
	if port <= 0 {
		port = 23001
	}
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp"
}

// Status returns the local admin snapshot for Alma Settings and geminiweb linkage.
func (s *Service) Status() map[string]any {
	cfg := s.Config()
	tools := ToolNames()
	return map[string]any{
		"enabled":          cfg.Enabled,
		"publicBaseUrl":    cfg.PublicBaseURL,
		"connectorUrl":     s.connectorURL(cfg),
		"connectorName":    cfg.ConnectorName,
		"hasAccessKey":     cfg.AccessKeyHash != "",
		"accessKeyPrefix":  cfg.AccessKeyPrefix,
		"oauthClientCount": len(cfg.OAuthClients),
		"oauthTokenCount":  s.ActiveTokenCount(),
		"toolCount":        len(tools),
		"tools":            tools,
		"recentEvents":     s.RecentEvents(),
	}
}

// Register mounts local management routes behind Alma's originguard.
func (s *Service) Register(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/mcp-gateway/status", Group, false, s.routeStatus)
	r.Handle(http.MethodPost, "/api/mcp-gateway/config", Group, true, s.routeConfig)
	r.Handle(http.MethodPost, "/api/mcp-gateway/rotate-key", Group, false, s.routeRotateKey)
	r.Handle(http.MethodPost, "/api/mcp-gateway/revoke-tokens", Group, false, s.routeRevokeTokens)
}

func (s *Service) routeRevokeTokens(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	count := s.RevokeOAuthTokens()
	out := s.Status()
	out["ok"] = true
	out["revoked"] = count
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) routeStatus(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	writeJSON(w, http.StatusOK, s.Status())
	return nil
}

func (s *Service) routeConfig(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over || !json.Valid(body) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON body")
		return nil
	}
	var patch map[string]json.RawMessage
	if json.Unmarshal(body, &patch) != nil {
		httpx.Error(w, r, http.StatusBadRequest, "expected JSON object")
		return nil
	}
	_, generated, err := s.UpdateConfig(patch)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, err.Error())
		return nil
	}
	out := s.Status()
	out["ok"] = true
	if generated != "" {
		out["generatedAccessKey"] = generated
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) routeRotateKey(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	plain, err := s.RotateAccessKey()
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	out := s.Status()
	out["ok"] = true
	out["accessKey"] = plain
	writeJSON(w, http.StatusOK, out)
	return nil
}
