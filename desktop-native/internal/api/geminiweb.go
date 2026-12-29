package api

import (
	"context"
	"net/http"
)

// GeminiWebBrowserItem is one connected browser/profile exposed by Magpie Browser.
type GeminiWebBrowserItem struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default"`
}

// GeminiWebStatus mirrors GET /api/gemini-web/status.
type GeminiWebStatus struct {
	Transport       string `json:"transport"`
	MagpieMCPUrl    string `json:"magpieMcpUrl"`
	MagpieBrowserID string `json:"magpieBrowserId"`
	AccountIndex    string `json:"accountIndex"`
	AutoMention     string `json:"autoMention"`
	AutoApproveMcp  bool   `json:"autoApproveMcp"`
	Connected       bool   `json:"connected"`
	ActiveDriver    string `json:"activeDriver"`
	ChromeRelay     struct {
		Connected bool   `json:"connected"`
		Browser   string `json:"browser"`
	} `json:"chromeRelay"`
	MagpieBrowser struct {
		Connected bool                   `json:"connected"`
		Browsers  []GeminiWebBrowserItem `json:"browsers"`
	} `json:"magpieBrowser"`
}

// GeminiWebStatusGet fetches GET /api/gemini-web/status.
func (c *Client) GeminiWebStatusGet(ctx context.Context) (*GeminiWebStatus, error) {
	var out GeminiWebStatus
	err := c.do(ctx, http.MethodGet, "/api/gemini-web/status", nil, &out)
	return &out, err
}

// GeminiWebConfigPost posts a partial config patch to /api/gemini-web/config.
func (c *Client) GeminiWebConfigPost(ctx context.Context, patch map[string]any) (*GeminiWebStatus, error) {
	var out GeminiWebStatus
	err := c.do(ctx, http.MethodPost, "/api/gemini-web/config", patch, &out)
	return &out, err
}
