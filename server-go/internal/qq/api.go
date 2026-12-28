package qq

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultAPIBase is the QQ Open Platform OpenAPI v2 host.
const DefaultAPIBase = "https://api.bot.qq.com"

// ErrNotImplemented marks unimplemented optional paths.
var ErrNotImplemented = errors.New("qq: not implemented")

// Client implements OpenAPIClient over Go's standard net/http.
type Client struct {
	Tokens    TokenProvider
	HTTP      *http.Client
	APIBase   string // "": DefaultAPIBase
	UserAgent string
	Cache     UploadCache
	Now       func() time.Time
	Logf      func(string, ...any)
}

// NewClient constructs a QQ OpenAPI v2 client.
func NewClient(tokens TokenProvider, hc *http.Client, apiBase string, cache UploadCache, now func() time.Time, logf func(string, ...any)) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	if cache == nil {
		cache = NewMemoryUploadCache(256)
	}
	if now == nil {
		now = time.Now
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Client{
		Tokens:    tokens,
		HTTP:      hc,
		APIBase:   apiBase,
		UserAgent: "alma-qq/1.0",
		Cache:     cache,
		Now:       now,
		Logf:      logf,
	}
}

func (c *Client) baseURL() string {
	b := strings.TrimRight(c.APIBase, "/")
	if b == "" {
		return DefaultAPIBase
	}
	return b
}

func messagePath(scope ChatScope, targetID string) string {
	if scope == ScopeGroup {
		return "/v2/groups/" + targetID + "/messages"
	}
	return "/v2/users/" + targetID + "/messages"
}

func mediaUploadPath(scope ChatScope, targetID string) string {
	if scope == ScopeGroup {
		return "/v2/groups/" + targetID + "/files"
	}
	return "/v2/users/" + targetID + "/files"
}

func uploadPreparePath(scope ChatScope, targetID string) string {
	if scope == ScopeGroup {
		return "/v2/groups/" + targetID + "/upload_prepare"
	}
	return "/v2/users/" + targetID + "/upload_prepare"
}

func uploadPartFinishPath(scope ChatScope, targetID string) string {
	if scope == ScopeGroup {
		return "/v2/groups/" + targetID + "/upload_part_finish"
	}
	return "/v2/users/" + targetID + "/upload_part_finish"
}

func streamMessagePath(openid string) string {
	return "/v2/users/" + openid + "/stream_messages"
}

// nextMsgSeq generates a message sequence number in 1..65535 so repeated
// passive replies anchored to the same msg_id are not deduplicated by QQ.
func nextMsgSeq(now time.Time) int {
	var b [2]byte
	_, _ = rand.Read(b[:])
	r := int(binary.BigEndian.Uint16(b[:]))
	t := int(now.UnixMilli() % 100_000_000)
	seq := (t ^ r) % 65535
	if seq <= 0 {
		seq = 1
	}
	return seq
}

// doJSON executes an authenticated QQ OpenAPI request, retrying once on HTTP 401
// after invalidating the cached access token.
func (c *Client) doJSON(ctx context.Context, method, apiPath string, body, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.Tokens.Token(ctx)
		if err != nil {
			return err
		}
		var rd io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			rd = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+apiPath, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "QQBot "+tok)
		if c.UserAgent != "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.HTTP.Do(req)
		if err != nil {
			return &APIError{HTTPStatus: 0, Path: apiPath, BizMessage: err.Error()}
		}
		rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			return &APIError{HTTPStatus: resp.StatusCode, Path: apiPath, BizMessage: readErr.Error()}
		}

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			c.Tokens.Invalidate()
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			apiErr := &APIError{HTTPStatus: resp.StatusCode, Path: apiPath}
			var errPayload struct {
				Code    int    `json:"code"`
				ErrCode int    `json:"err_code"`
				Message string `json:"message"`
			}
			if json.Unmarshal(rawResp, &errPayload) == nil {
				if errPayload.Code != 0 {
					apiErr.BizCode = errPayload.Code
				} else {
					apiErr.BizCode = errPayload.ErrCode
				}
				apiErr.BizMessage = errPayload.Message
			}
			if apiErr.BizMessage == "" {
				apiErr.BizMessage = strings.TrimSpace(string(rawResp))
			}
			return apiErr
		}

		if out != nil && len(rawResp) > 0 {
			if err := json.Unmarshal(rawResp, out); err != nil {
				return fmt.Errorf("qq decode %s: %w", apiPath, err)
			}
		}
		return nil
	}
	return &APIError{HTTPStatus: http.StatusUnauthorized, Path: apiPath, BizMessage: "unauthorized"}
}

func (c *Client) GatewayURL(ctx context.Context) (string, error) {
	var resp struct {
		URL string `json:"url"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/gateway", nil, &resp); err != nil {
		return "", err
	}
	if resp.URL == "" {
		return "", errors.New("qq /gateway returned empty url")
	}
	return resp.URL, nil
}

func (c *Client) SendMessage(ctx context.Context, opts SendOptions) (*MessageResponse, error) {
	if opts.Target.TargetID == "" {
		return nil, errors.New("qq send: targetId required")
	}
	payload := map[string]any{}
	msgType := opts.MsgType
	if msgType == 0 && opts.FileInfo != "" {
		msgType = MsgTypeMedia
	} else if msgType == 0 && opts.Markdown {
		msgType = MsgTypeMarkdown
	}
	payload["msg_type"] = int(msgType)

	switch msgType {
	case MsgTypeMarkdown:
		payload["markdown"] = map[string]any{"content": opts.Content}
	case MsgTypeMedia:
		payload["media"] = map[string]any{"file_info": opts.FileInfo}
		if opts.Content != "" {
			payload["content"] = opts.Content
		}
	default:
		payload["content"] = opts.Content
	}
	if opts.Keyboard != nil {
		payload["keyboard"] = opts.Keyboard
	}

	// QQ requires msg_id and event_id to be mutually exclusive (msg_id wins).
	if opts.Target.MsgID != "" {
		payload["msg_id"] = opts.Target.MsgID
		payload["msg_seq"] = nextMsgSeq(c.Now())
	} else if opts.Target.EventID != "" {
		payload["event_id"] = opts.Target.EventID
		payload["msg_seq"] = nextMsgSeq(c.Now())
	} else {
		payload["msg_seq"] = 1
	}

	var out MessageResponse
	if err := c.doJSON(ctx, http.MethodPost, messagePath(opts.Target.Scope, opts.Target.TargetID), payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SendStreamFrame(ctx context.Context, openid string, frame StreamFrameRequest) (*MessageResponse, error) {
	if openid == "" {
		return nil, errors.New("qq stream: openid required")
	}
	var out MessageResponse
	if err := c.doJSON(ctx, http.MethodPost, streamMessagePath(openid), frame, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SendTyping(ctx context.Context, target ReplyTarget, seconds int) error {
	if target.Scope != ScopeC2C || target.TargetID == "" {
		return nil
	}
	if seconds <= 0 {
		seconds = 30
	}
	payload := map[string]any{
		"msg_type": int(MsgTypeInputNotify),
		"input_notify": map[string]any{
			"input_type":   1,
			"input_second": seconds,
		},
		"msg_seq": nextMsgSeq(c.Now()),
	}
	if target.MsgID != "" {
		payload["msg_id"] = target.MsgID
	}
	return c.doJSON(ctx, http.MethodPost, messagePath(ScopeC2C, target.TargetID), payload, nil)
}

func (c *Client) AckInteraction(ctx context.Context, interactionID string, code int) error {
	if interactionID == "" {
		return nil
	}
	return c.doJSON(ctx, http.MethodPut, "/interactions/"+interactionID, map[string]int{"code": code}, nil)
}

func (c *Client) UploadMedia(ctx context.Context, target ReplyTarget, fileType MediaFileType, localPath string) (*UploadResult, error) {
	st, err := os.Stat(localPath)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("qq upload: %s is not a regular file", localPath)
	}
	if maxSize := MaxUploadSize(fileType); st.Size() > maxSize {
		return nil, fmt.Errorf("qq upload: file %s (%d bytes) exceeds limit (%d bytes)", filepath.Base(localPath), st.Size(), maxSize)
	}
	if st.Size() >= LargeFileThreshold {
		return c.uploadChunked(ctx, target, fileType, localPath, st.Size())
	}
	return c.uploadSmall(ctx, target, fileType, localPath)
}

func (c *Client) Download(ctx context.Context, rawURL, dir, fileName string) (string, error) {
	if rawURL == "" {
		return "", errors.New("qq download: empty url")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("qq download %s: HTTP %d", rawURL, resp.StatusCode)
	}
	dest := filepath.Join(dir, sanitizeFileName(fileName))
	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 100<<20)); err != nil {
		f.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return dest, nil
}

func sanitizeFileName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	var b strings.Builder
	for _, r := range name {
		if r <= 0x1f || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), ". ")
	if out == "" {
		return "file"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}
