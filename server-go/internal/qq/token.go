package qq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTokenBaseURL is the QQ Open Platform OAuth2 token host.
	DefaultTokenBaseURL = "https://api.bot.qq.com"
	// tokenRefreshBuffer refreshes tokens 5 minutes ahead of expiry.
	tokenRefreshBuffer = 5 * time.Minute
)

// TokenManager implements TokenProvider with singleflight refresh coalescing
// and proactive expiry buffering.
type TokenManager struct {
	AppID     string
	AppSecret string
	HTTP      *http.Client
	BaseURL   string // "": DefaultTokenBaseURL
	UserAgent string
	Now       func() time.Time

	mu       sync.Mutex
	token    string
	expires  time.Time
	inFlight chan struct{}
	lastErr  error
}

// NewTokenManager creates a TokenManager for one QQ bot's credentials.
func NewTokenManager(appID, appSecret string, hc *http.Client, baseURL string, now func() time.Time) *TokenManager {
	if hc == nil {
		hc = http.DefaultClient
	}
	if now == nil {
		now = time.Now
	}
	return &TokenManager{
		AppID:     appID,
		AppSecret: appSecret,
		HTTP:      hc,
		BaseURL:   baseURL,
		Now:       now,
	}
}

// Token returns a cached valid access token or fetches a new one.
// Concurrent callers share one in-flight HTTP request.
func (m *TokenManager) Token(ctx context.Context) (string, error) {
	for {
		m.mu.Lock()
		if m.token != "" && m.Now().Before(m.expires.Add(-tokenRefreshBuffer)) {
			tok := m.token
			m.mu.Unlock()
			return tok, nil
		}
		if m.inFlight != nil {
			ch := m.inFlight
			m.mu.Unlock()
			select {
			case <-ch:
				m.mu.Lock()
				tok, err := m.token, m.lastErr
				m.mu.Unlock()
				if err != nil {
					return "", err
				}
				if tok != "" {
					return tok, nil
				}
				continue
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		ch := make(chan struct{})
		m.inFlight = ch
		m.lastErr = nil
		m.mu.Unlock()

		tok, ttl, err := m.fetch(ctx)

		m.mu.Lock()
		if err == nil {
			m.token = tok
			m.expires = m.Now().Add(ttl)
			m.lastErr = nil
		} else {
			m.lastErr = err
		}
		m.inFlight = nil
		close(ch)
		m.mu.Unlock()

		if err != nil {
			return "", err
		}
		return tok, nil
	}
}

// Invalidate clears the cached token so the next Token call re-fetches.
func (m *TokenManager) Invalidate() {
	m.mu.Lock()
	m.token = ""
	m.expires = time.Time{}
	m.mu.Unlock()
}

// StartBackgroundRefresh periodically refreshes the token ahead of expiry until ctx ends.
func (m *TokenManager) StartBackgroundRefresh(ctx context.Context) {
	for {
		m.mu.Lock()
		wait := time.Until(m.expires.Add(-tokenRefreshBuffer))
		hasToken := m.token != ""
		m.mu.Unlock()

		if !hasToken {
			wait = 30 * time.Second
		} else if wait < 10*time.Second {
			wait = 10 * time.Second
		}

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, _ = m.Token(rctx)
			cancel()
		}
	}
}

func (m *TokenManager) fetch(ctx context.Context) (string, time.Duration, error) {
	base := strings.TrimRight(m.BaseURL, "/")
	if base == "" {
		base = DefaultTokenBaseURL
	}
	payload, err := json.Marshal(map[string]string{
		"appId":        m.AppID,
		"clientSecret": m.AppSecret,
	})
	if err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/app/getAppAccessToken", bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.UserAgent != "" {
		req.Header.Set("User-Agent", m.UserAgent)
	}

	resp, err := m.HTTP.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("qq token request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("qq token read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, &APIError{
			HTTPStatus: resp.StatusCode,
			Path:       "/app/getAppAccessToken",
			BizMessage: strings.TrimSpace(string(body)),
		}
	}

	var parsed struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		Code        int             `json:"code"`
		Message     string          `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", 0, fmt.Errorf("qq token decode: %w", err)
	}
	if parsed.AccessToken == "" {
		if parsed.Message != "" {
			return "", 0, &APIError{
				HTTPStatus: resp.StatusCode,
				Path:       "/app/getAppAccessToken",
				BizCode:    parsed.Code,
				BizMessage: parsed.Message,
			}
		}
		return "", 0, errors.New("qq token response missing access_token")
	}

	secs := parseExpiresIn(parsed.ExpiresIn)
	if secs <= 0 {
		secs = 7200
	}
	return parsed.AccessToken, time.Duration(secs) * time.Second, nil
}

func parseExpiresIn(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v
		}
	}
	return 0
}
