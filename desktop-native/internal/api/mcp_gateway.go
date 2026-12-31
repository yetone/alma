package api

import (
	"context"
	"net/http"
)

// MCPGatewayStatus mirrors GET /api/mcp-gateway/status.
type MCPGatewayStatus struct {
	Enabled            bool     `json:"enabled"`
	PublicBaseURL      string   `json:"publicBaseUrl"`
	ConnectorURL       string   `json:"connectorUrl"`
	ConnectorName      string   `json:"connectorName"`
	HasAccessKey       bool     `json:"hasAccessKey"`
	AccessKeyPrefix    string   `json:"accessKeyPrefix"`
	OAuthClientCount   int      `json:"oauthClientCount"`
	OAuthTokenCount    int      `json:"oauthTokenCount"`
	ToolCount          int      `json:"toolCount"`
	Tools              []string `json:"tools"`
	GeneratedAccessKey string   `json:"generatedAccessKey,omitempty"`
	AccessKey          string   `json:"accessKey,omitempty"`
}

func (c *Client) MCPGatewayStatusGet(ctx context.Context) (*MCPGatewayStatus, error) {
	var out MCPGatewayStatus
	err := c.do(ctx, http.MethodGet, "/api/mcp-gateway/status", nil, &out)
	return &out, err
}

func (c *Client) MCPGatewayConfigPost(ctx context.Context, patch map[string]any) (*MCPGatewayStatus, error) {
	var out MCPGatewayStatus
	err := c.do(ctx, http.MethodPost, "/api/mcp-gateway/config", patch, &out)
	return &out, err
}

func (c *Client) MCPGatewayRotateKeyPost(ctx context.Context) (*MCPGatewayStatus, error) {
	var out MCPGatewayStatus
	err := c.do(ctx, http.MethodPost, "/api/mcp-gateway/rotate-key", map[string]any{}, &out)
	return &out, err
}

func (c *Client) MCPGatewayRevokeTokensPost(ctx context.Context) (*MCPGatewayStatus, error) {
	var out MCPGatewayStatus
	err := c.do(ctx, http.MethodPost, "/api/mcp-gateway/revoke-tokens", map[string]any{}, &out)
	return &out, err
}
