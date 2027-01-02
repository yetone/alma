package api

import (
	"context"
	"net/http"
)

// ModelPreset is one saved 模型方案 (electron/model-presets.ts): the models
// its sub-agents, its bots and the chat run on. A key of Models is a
// sub-agent profile id (settings.agents.profiles[].id), a bot slug, or
// "thread" for the chat's own model.
type ModelPreset struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Models map[string]string `json:"models"`
}

// ModelPresetsResponse is GET/PUT /api/model-presets: the saved schemes and
// which one is on. Active is "" when the file names none.
type ModelPresetsResponse struct {
	Active  string        `json:"active"`
	Presets []ModelPreset `json:"presets"`
}

// ModelPresetSkip is one key of a scheme that could not be applied: an agent
// the settings do not have, a bot that is not there, a chat that is gone.
type ModelPresetSkip struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// ModelPresetApplied is what POST /api/model-presets/activate changed.
type ModelPresetApplied struct {
	Profiles []string          `json:"profiles"`
	Bots     []string          `json:"bots"`
	Thread   string            `json:"thread"`
	Skipped  []ModelPresetSkip `json:"skipped"`
}

// ModelPresetActivateResponse is POST /api/model-presets/activate's answer:
// the scheme now active and what applying it touched.
type ModelPresetActivateResponse struct {
	Active  string             `json:"active"`
	Applied ModelPresetApplied `json:"applied"`
}

// ModelPresets is GET /api/model-presets. A server with no file answers an
// empty list, not an error.
func (c *Client) ModelPresets(ctx context.Context) (*ModelPresetsResponse, error) {
	var out ModelPresetsResponse
	if err := c.do(ctx, http.MethodGet, "/api/model-presets", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutModelPresets saves the whole file (PUT /api/model-presets).
func (c *Client) PutModelPresets(ctx context.Context, body ModelPresetsResponse) (*ModelPresetsResponse, error) {
	var out ModelPresetsResponse
	if err := c.do(ctx, http.MethodPut, "/api/model-presets", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ActivateModelPreset applies preset id and remembers it as the active one.
// threadID, when not empty, is the chat whose own model `models.thread`
// sets; no other chat is touched.
func (c *Client) ActivateModelPreset(ctx context.Context, id, threadID string) (*ModelPresetActivateResponse, error) {
	body := map[string]any{"id": id}
	if threadID != "" {
		body["threadId"] = threadID
	}
	var out ModelPresetActivateResponse
	if err := c.do(ctx, http.MethodPost, "/api/model-presets/activate", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
