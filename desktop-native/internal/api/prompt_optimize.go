package api

import (
	"context"
	"net/http"
)

type PromptExcerpt struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// PromptOptimizeRequest is the JSON body of POST /api/prompt/optimize.
type PromptOptimizeRequest struct {
	Prompt   string          `json:"prompt"`
	Model    string          `json:"model,omitempty"`
	ThreadID string          `json:"threadId,omitempty"`
	Mode     string          `json:"mode,omitempty"` // "chat" or "herdr"
	Recent   []PromptExcerpt `json:"recent,omitempty"`
}

// PromptOptimizeResponse is the JSON response of POST /api/prompt/optimize.
type PromptOptimizeResponse struct {
	Prompt string `json:"prompt"`
	Model  string `json:"model,omitempty"`
}

// OptimizePrompt rewrites a composer draft prompt via POST /api/prompt/optimize.
func (c *Client) OptimizePrompt(ctx context.Context, req PromptOptimizeRequest) (PromptOptimizeResponse, error) {
	var out PromptOptimizeResponse
	err := c.do(ctx, http.MethodPost, "/api/prompt/optimize", req, &out)
	return out, err
}
