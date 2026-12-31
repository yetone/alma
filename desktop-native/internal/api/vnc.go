package api

import "context"

type VNCStatus struct {
	Running     bool     `json:"running"`
	Takeover    bool     `json:"takeover"`
	TakeoverBy  string   `json:"takeoverBy,omitempty"`
	CurrentURL  string   `json:"currentUrl,omitempty"`
	CDPURL      string   `json:"cdpUrl"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	StartedAt   string   `json:"startedAt,omitempty"`
	ViewerPath  string   `json:"viewerPath"`
	WSPath      string   `json:"wsPath"`
	Available   bool     `json:"available"`
	MissingBins []string `json:"missingBins,omitempty"`
}

func (c *Client) VNCStatus(ctx context.Context) (*VNCStatus, error) {
	var out VNCStatus
	if err := c.do(ctx, "GET", "/api/vnc/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) VNCStart(ctx context.Context, rawURL string, takeover bool) (*VNCStatus, error) {
	var out VNCStatus
	if err := c.do(ctx, "POST", "/api/vnc/start", map[string]any{"url": rawURL, "takeover": takeover}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) VNCStop(ctx context.Context) (*VNCStatus, error) {
	var out VNCStatus
	if err := c.do(ctx, "POST", "/api/vnc/stop", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) VNCNavigate(ctx context.Context, rawURL string) (*VNCStatus, error) {
	var out VNCStatus
	if err := c.do(ctx, "POST", "/api/vnc/navigate", map[string]any{"url": rawURL}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) VNCTakeover(ctx context.Context, active bool, by string) (*VNCStatus, error) {
	var out VNCStatus
	if err := c.do(ctx, "POST", "/api/vnc/takeover", map[string]any{"active": active, "by": by}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
