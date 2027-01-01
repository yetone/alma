package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// The MCP Servers settings endpoints (src/services/mcpApiClient.ts).

// MCOAuthConfig holds static OAuth client credentials (oauth.clientId /
// oauth.clientSecret) from a marketplace server template.
type MCOAuthConfig struct {
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
}

// MCConfig is MCPServerConfig: MCPStdioConfig (command, args, env) or
// MCPRemoteConfig (url, headers, transport, oauth).
type MCConfig struct {
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Transport string            `json:"transport,omitempty"`
	OAuth     *MCOAuthConfig    `json:"oauth,omitempty"`
}

// IsStdio is isStdioConfig.
func (c MCConfig) IsStdio() bool { return c.Command != "" }

// IsRemote is isRemoteConfig.
func (c MCConfig) IsRemote() bool { return c.URL != "" }

// MCServer is MCPInstalledServer.
type MCServer struct {
	ID          string   `json:"id"`
	RegistryID  string   `json:"registryId,omitempty"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Config      MCConfig `json:"config"`
	Enabled     bool     `json:"enabled"`
	Status      string   `json:"status,omitempty"`
	LastError   string   `json:"lastError,omitempty"`
	InstalledAt string   `json:"installedAt,omitempty"`
	UpdatedAt   string   `json:"updatedAt,omitempty"`
}

// MCInput is CreateMCPServerInput / UpdateMCPServerInput.
type MCInput struct {
	RegistryID  string    `json:"registryId,omitempty"`
	Name        string    `json:"name,omitempty"`
	Description string    `json:"description,omitempty"`
	Config      *MCConfig `json:"config,omitempty"`
	Enabled     *bool     `json:"enabled,omitempty"`
}

// MCParam is an installation method's parameter.
type MCParam struct {
	Name        string `json:"name"`
	Key         string `json:"key,omitempty"`
	Description string `json:"description,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Default     string `json:"default,omitempty"`
}

// MCMethod is MCPInstallationMethod. Its config is a JSON string or an
// object in the registry; Config holds the parsed one (nil when neither).
type MCMethod struct {
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	Config        *MCConfig `json:"-"`
	Prerequisites []string  `json:"prerequisites,omitempty"`
	Parameters    []MCParam `json:"parameters,omitempty"`
}

// UnmarshalJSON parses config from a string or an object (parseConfig).
func (m *MCMethod) UnmarshalJSON(b []byte) error {
	type plain MCMethod
	var raw struct {
		plain
		RawConfig json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*m = MCMethod(raw.plain)
	if len(raw.RawConfig) == 0 {
		return nil
	}
	var s string
	cfgBytes := []byte(raw.RawConfig)
	if json.Unmarshal(raw.RawConfig, &s) == nil {
		cfgBytes = []byte(s)
	}
	var cfg MCConfig
	if json.Unmarshal(cfgBytes, &cfg) == nil {
		m.Config = &cfg
	}
	return nil
}

// MCRegistryServer is MCPRegistryServer.
type MCRegistryServer struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Author        string     `json:"author"`
	URL           string     `json:"url,omitempty"`
	License       string     `json:"license,omitempty"`
	Category      string     `json:"category,omitempty"`
	Tags          []string   `json:"tags,omitempty"`
	Featured      bool       `json:"featured,omitempty"`
	Verified      bool       `json:"verified,omitempty"`
	Installations []MCMethod `json:"installations,omitempty"`
}

// MCResource is a resource GET /api/mcp-client/resources lists.
type MCResource struct {
	ID          string `json:"id"`
	ServerName  string `json:"serverName"`
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// MCResourceContent is MCPResourceContent: text, or a base64 blob.
type MCResourceContent struct {
	URI      string  `json:"uri"`
	MimeType string  `json:"mimeType,omitempty"`
	Text     *string `json:"text,omitempty"`
	Blob     string  `json:"blob,omitempty"`
}

func mcID(id string) string { return url.PathEscape(id) }

// MCList is GET /api/mcp-servers.
func (c *Client) MCList(ctx context.Context) ([]MCServer, error) {
	var out []MCServer
	err := c.do(ctx, http.MethodGet, "/api/mcp-servers", nil, &out)
	return out, err
}

// MCCreate is POST /api/mcp-servers.
func (c *Client) MCCreate(ctx context.Context, in MCInput) (MCServer, error) {
	var out MCServer
	err := c.do(ctx, http.MethodPost, "/api/mcp-servers", in, &out)
	return out, err
}

// MCUpdate is PUT /api/mcp-servers/:id.
func (c *Client) MCUpdate(ctx context.Context, id string, in MCInput) (MCServer, error) {
	var out MCServer
	err := c.do(ctx, http.MethodPut, "/api/mcp-servers/"+mcID(id), in, &out)
	return out, err
}

// MCDelete is DELETE /api/mcp-servers/:id.
func (c *Client) MCDelete(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/mcp-servers/"+mcID(id), nil, nil)
}

// MCMarketplace is GET /api/mcp-marketplace.
func (c *Client) MCMarketplace(ctx context.Context) ([]MCRegistryServer, error) {
	var out struct {
		Servers []MCRegistryServer `json:"servers"`
	}
	err := c.do(ctx, http.MethodGet, "/api/mcp-marketplace", nil, &out)
	return out.Servers, err
}

// MCReconnect is POST /api/mcp-client/reconnect/:name.
func (c *Client) MCReconnect(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/api/mcp-client/reconnect/"+mcID(name), nil, nil)
}

// MCResources is GET /api/mcp-client/resources.
func (c *Client) MCResources(ctx context.Context) ([]MCResource, error) {
	var out struct {
		Resources []MCResource `json:"resources"`
	}
	err := c.do(ctx, http.MethodGet, "/api/mcp-client/resources", nil, &out)
	return out.Resources, err
}

// MCReadResource is POST /api/mcp-client/resources/read {serverName, uri}.
func (c *Client) MCReadResource(ctx context.Context, server, uri string) (MCResourceContent, error) {
	var out struct {
		Content MCResourceContent `json:"content"`
	}
	err := c.do(ctx, http.MethodPost, "/api/mcp-client/resources/read", map[string]any{"serverName": server, "uri": uri}, &out)
	return out.Content, err
}
