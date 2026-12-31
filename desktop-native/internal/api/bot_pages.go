package api

import (
	"context"
	"net/url"
)

type BotPageSummary struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	RoutineID string `json:"routineId,omitempty"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

type BotPage struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	RoutineID string `json:"routineId,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type BotWorkspaceFile struct {
	Name      string `json:"name"`
	RelPath   string `json:"relPath"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

type BotPagesResponse struct {
	Pages []BotPageSummary   `json:"pages"`
	Files []BotWorkspaceFile `json:"files"`
}

func (c *Client) BotPages(ctx context.Context, botID string) (*BotPagesResponse, error) {
	var out BotPagesResponse
	if err := c.do(ctx, "GET", "/api/bots/"+url.PathEscape(botID)+"/pages", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetBotPage(ctx context.Context, botID, slug string) (*BotPage, error) {
	var out BotPage
	if err := c.do(ctx, "GET", "/api/bots/"+url.PathEscape(botID)+"/pages/"+url.PathEscape(slug), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutBotPage(ctx context.Context, botID, slug, content string) (*BotPageSummary, error) {
	var out BotPageSummary
	if err := c.do(ctx, "PUT", "/api/bots/"+url.PathEscape(botID)+"/pages/"+url.PathEscape(slug), map[string]any{"content": content}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteBotPage(ctx context.Context, botID, slug string) error {
	return c.do(ctx, "DELETE", "/api/bots/"+url.PathEscape(botID)+"/pages/"+url.PathEscape(slug), nil, nil)
}
