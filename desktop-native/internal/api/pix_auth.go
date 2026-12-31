package api

import (
	"context"
	"net/http"
)

type PixAuthConfig struct {
	Enabled          bool   `json:"enabled"`
	RequireLogin     bool   `json:"requireLogin"`
	SMTPConfigured   bool   `json:"smtpConfigured"`
	PendingSMTPSetup bool   `json:"pendingSmtpSetup"`
	FromEmail        string `json:"fromEmail,omitempty"`
	AllowlistCount   int    `json:"allowlistCount"`
}

type PixAccount struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	CreatedAt   int64  `json:"createdAt"`
	LastLoginAt int64  `json:"lastLoginAt"`
}

type PixSendCodeResp struct {
	OK           bool `json:"ok"`
	CooldownSec  int  `json:"cooldownSec"`
	ExpiresInSec int  `json:"expiresInSec"`
}

type PixVerifyCodeResp struct {
	Token   string     `json:"token"`
	Account PixAccount `json:"account"`
}

func (c *Client) PixAuthConfig(ctx context.Context) (*PixAuthConfig, error) {
	var out PixAuthConfig
	if err := c.do(ctx, http.MethodGet, "/api/auth/config", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixAuthSendCode(ctx context.Context, email string) (*PixSendCodeResp, error) {
	var out PixSendCodeResp
	if err := c.do(ctx, http.MethodPost, "/api/auth/send-code", map[string]any{"email": email}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixAuthVerifyCode(ctx context.Context, email, code, deviceName string) (*PixVerifyCodeResp, error) {
	var out PixVerifyCodeResp
	body := map[string]any{"email": email, "code": code, "deviceName": deviceName}
	if err := c.do(ctx, http.MethodPost, "/api/auth/verify-code", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixAuthMe(ctx context.Context) (*PixAccount, error) {
	var out struct {
		Account PixAccount `json:"account"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/auth/me", nil, &out); err != nil {
		return nil, err
	}
	return &out.Account, nil
}

func (c *Client) PixAuthUpdateMe(ctx context.Context, displayName string) (*PixAccount, error) {
	var out struct {
		Account PixAccount `json:"account"`
	}
	if err := c.do(ctx, http.MethodPut, "/api/auth/me", map[string]any{"displayName": displayName}, &out); err != nil {
		return nil, err
	}
	return &out.Account, nil
}

func (c *Client) PixAuthLogout(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/auth/logout", map[string]any{}, nil)
}
