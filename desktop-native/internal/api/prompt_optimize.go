package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// PromptOptimizeRequest is the JSON body of POST /api/prompt/optimize.
type PromptOptimizeRequest struct {
	Prompt      string   `json:"prompt"`
	Model       string   `json:"model,omitempty"`
	ThreadID    string   `json:"threadId,omitempty"`
	Mode        string   `json:"mode,omitempty"` // "chat" or "herdr"
	Attachments []string `json:"attachments,omitempty"`
	Workspace   string   `json:"workspace,omitempty"`
	Agent       string   `json:"agent,omitempty"`
	Stream      bool     `json:"stream,omitempty"`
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

// OptimizePromptStream calls POST /api/prompt/optimize with opt-in SSE streaming.
// Incremental text chunks are passed to onDelta (when non-nil). If an older
// server responds with application/json instead of text/event-stream, it falls
// back cleanly to decoding the JSON response.
func (c *Client) OptimizePromptStream(ctx context.Context, req PromptOptimizeRequest, onDelta func(delta string)) (PromptOptimizeResponse, error) {
	if c == nil {
		return PromptOptimizeResponse{}, fmt.Errorf("alma api: not connected (POST /api/prompt/optimize)")
	}
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return PromptOptimizeResponse{}, err
	}
	path := c.inRepoPath("/api/prompt/optimize")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return PromptOptimizeResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	resp, err := c.HTTP.Do(httpReq)
	if err != nil {
		return PromptOptimizeResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, rerr := io.ReadAll(resp.Body)
		if rerr != nil {
			return PromptOptimizeResponse{}, rerr
		}
		msg, code := parseAPIError(data)
		return PromptOptimizeResponse{}, &Error{Status: resp.StatusCode, Message: msg, Code: code}
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "text/event-stream") {
		data, rerr := io.ReadAll(resp.Body)
		if rerr != nil {
			return PromptOptimizeResponse{}, rerr
		}
		var out PromptOptimizeResponse
		if len(data) == 0 {
			return out, nil
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return PromptOptimizeResponse{}, err
		}
		return out, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var acc strings.Builder
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var ev struct {
			Delta  string `json:"delta"`
			Done   bool   `json:"done"`
			Prompt string `json:"prompt"`
			Model  string `json:"model"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		if ev.Error != "" {
			return PromptOptimizeResponse{}, &Error{Status: http.StatusInternalServerError, Message: ev.Error}
		}
		if ev.Delta != "" {
			acc.WriteString(ev.Delta)
			if onDelta != nil {
				onDelta(ev.Delta)
			}
		}
		if ev.Done {
			finalPrompt := ev.Prompt
			if finalPrompt == "" {
				finalPrompt = acc.String()
			}
			return PromptOptimizeResponse{Prompt: finalPrompt, Model: ev.Model}, nil
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return PromptOptimizeResponse{}, ctx.Err()
		}
		return PromptOptimizeResponse{}, err
	}
	if ctx.Err() != nil {
		return PromptOptimizeResponse{}, ctx.Err()
	}
	return PromptOptimizeResponse{}, io.ErrUnexpectedEOF
}
