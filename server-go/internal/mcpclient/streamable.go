package mcpclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// streamableError is StreamableHTTPError: "Streamable HTTP error: <msg>".
type streamableError struct {
	msg string
	// rpc is the JSON-RPC error the refusal's body carried, if any.
	rpc *McpError
}

func (e *streamableError) Error() string { return "Streamable HTTP error: " + e.msg }

// Unwrap lets errors.As find the server's JSON-RPC error: a server that
// refuses initialize with an HTTP error status still says why in its body,
// e.g. "Unsupported protocol version" with data.supported (Discord:
// LagunAPaTa — the retry never read it and walked down to 2024-10-07).
func (e *streamableError) Unwrap() error {
	if e.rpc == nil {
		return nil
	}
	return e.rpc
}

// errUnauthorized is the SDK's UnauthorizedError().
var errUnauthorized = errors.New("Unauthorized")

// Reconnection options (DEFAULT_STREAMABLE_HTTP_RECONNECTION_OPTIONS).
const (
	reconnectInitial = 1000.0
	reconnectMax     = 30000.0
	reconnectGrow    = 1.5
	reconnectRetries = 2
)

// streamableTransport is StreamableHTTPClientTransport.
type streamableTransport struct {
	remote

	mu                  sync.Mutex
	sessionID           string
	protocolVersion     string
	resourceMetadataURL string
	scope               string
	completedAuth       bool
	serverRetryMs       int // 0: none
}

func newStreamable(r remote) *streamableTransport {
	t := &streamableTransport{remote: r}
	t.init()
	return t
}

func (t *streamableTransport) start(context.Context) error { return nil }

func (t *streamableTransport) setProtocolVersion(v string) {
	t.mu.Lock()
	t.protocolVersion = v
	t.mu.Unlock()
}

func (t *streamableTransport) headers(ctx context.Context) (http.Header, error) {
	t.mu.Lock()
	sid, pv := t.sessionID, t.protocolVersion
	t.mu.Unlock()
	return t.commonHeaders(ctx, sid, pv)
}

func (t *streamableTransport) close() {
	t.cancel()
	if t.h.onClose != nil {
		t.h.onClose()
	}
}

func (t *streamableTransport) send(ctx context.Context, msg *jsonx.Object) error {
	h, err := t.headers(ctx)
	if err != nil {
		return err
	}
	h.Set("content-type", "application/json")
	h.Set("accept", "application/json, text/event-stream")
	if v := requestVersion(msg); v != "" {
		h.Set("MCP-Protocol-Version", v)
		if method, _ := msg.Val("method").(string); method != "" {
			h.Set("Mcp-Method", method)
			if name := requestName(method, msg); name != "" {
				h.Set("Mcp-Name", headerValue(name))
			}
		}
	}
	req, err := http.NewRequestWithContext(t.ctx, http.MethodPost, t.url, bytes.NewReader(jsonx.Marshal(msg)))
	if err != nil {
		return &fetchFailed{cause: err}
	}
	req.Header = h
	resp, err := t.do(req)
	if err != nil {
		return err
	}
	if sid := resp.Header.Get("mcp-session-id"); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		if resp.StatusCode == 401 && t.oauth != nil {
			t.mu.Lock()
			done := t.completedAuth
			t.mu.Unlock()
			if done {
				return &streamableError{msg: "Server returned 401 after successful authentication"}
			}
			rmu, scope, _ := wwwAuthenticate(resp)
			t.mu.Lock()
			t.resourceMetadataURL, t.scope = rmu, scope
			t.mu.Unlock()
			result, err := t.oauth.Auth(ctx, t.name, t.url, t.headers0(), rmu, scope)
			if err != nil {
				return err
			}
			if result != "AUTHORIZED" {
				return errUnauthorized
			}
			t.mu.Lock()
			t.completedAuth = true
			t.mu.Unlock()
			return t.send(ctx, msg)
		}
		body := readText(resp)
		return &streamableError{msg: "Error POSTing to endpoint: " + body, rpc: rpcErrorIn(body)}
	}
	t.mu.Lock()
	t.completedAuth = false
	t.mu.Unlock()

	if resp.StatusCode == 202 {
		resp.Body.Close()
		if msg.Val("method") == "notifications/initialized" && !msg.Has("id") {
			go func() { _ = t.startOrAuthSSE("", 0) }()
		}
		return nil
	}
	_, hasID := msg.Get("id")
	isRequest := msg.Has("method") && hasID && msg.Val("id") != nil
	ct := resp.Header.Get("content-type")
	if !isRequest {
		resp.Body.Close()
		return nil
	}
	switch {
	case strings.Contains(ct, "text/event-stream"):
		go t.handleStream(resp.Body, false)
	case strings.Contains(ct, "application/json"):
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return &fetchFailed{cause: err}
		}
		v, err := jsonx.Parse(b)
		if err != nil {
			return err
		}
		list, isArr := v.([]any)
		if !isArr {
			list = []any{v}
		}
		var msgs []*jsonx.Object
		for _, e := range list {
			m, ok := jsonx.AsObject(e)
			if !ok || m.Val("jsonrpc") != "2.0" {
				return errors.New("Invalid JSON-RPC message")
			}
			msgs = append(msgs, m)
		}
		for _, m := range msgs {
			t.h.onMessage(m)
		}
	default:
		resp.Body.Close()
		return &streamableError{msg: "Unexpected content type: " + ct}
	}
	return nil
}

func (t *streamableTransport) headers0() *jsonx.Object { return t.remote.headers }

// startOrAuthSSE opens the standalone GET stream (or resumes one).
func (t *streamableTransport) startOrAuthSSE(lastEventID string, attempt int) error {
	h, err := t.headers(t.ctx)
	if err != nil {
		return err
	}
	h.Set("Accept", "text/event-stream")
	if lastEventID != "" {
		h.Set("last-event-id", lastEventID)
	}
	req, err := http.NewRequestWithContext(t.ctx, http.MethodGet, t.url, nil)
	if err != nil {
		return err
	}
	req.Header = h
	resp, err := t.do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		if resp.StatusCode == 401 && t.oauth != nil {
			result, err := t.oauth.Auth(t.ctx, t.name, t.url, t.remote.headers, "", "")
			if err != nil {
				return err
			}
			if result != "AUTHORIZED" {
				return errUnauthorized
			}
			return t.startOrAuthSSE(lastEventID, attempt)
		}
		if resp.StatusCode == 405 {
			return nil
		}
		return &streamableError{msg: "Failed to open SSE stream: " + statusText(resp)}
	}
	go t.handleStream(resp.Body, true)
	return nil
}

// handleStream reads one SSE response stream; a stream that ends before
// its response is resumed with GET + last-event-id.
func (t *streamableTransport) handleStream(body io.ReadCloser, reconnectable bool) {
	defer body.Close()
	lastEventID := ""
	primed := false
	gotResponse := false
	_ = readSSE(body, func(ev sseEvent) {
		if ev.id != "" {
			lastEventID = ev.id
			primed = true
		}
		if ev.data == "" {
			return
		}
		if ev.event != "" && ev.event != "message" {
			return
		}
		msg, ok := parseMessage(ev.data)
		if !ok {
			return
		}
		if msg.Has("result") || msg.Has("error") {
			gotResponse = true
		}
		t.h.onMessage(msg)
	}, func(ms int) {
		t.mu.Lock()
		t.serverRetryMs = ms
		t.mu.Unlock()
	})
	if t.ctx.Err() != nil {
		return
	}
	if (reconnectable || primed) && !gotResponse {
		t.scheduleReconnect(lastEventID, 0)
	}
}

func (t *streamableTransport) reconnectDelay(attempt int) time.Duration {
	t.mu.Lock()
	r := t.serverRetryMs
	t.mu.Unlock()
	if r > 0 {
		return time.Duration(r) * time.Millisecond
	}
	ms := math.Min(reconnectInitial*math.Pow(reconnectGrow, float64(attempt)), reconnectMax)
	return time.Duration(ms) * time.Millisecond
}

func (t *streamableTransport) scheduleReconnect(lastEventID string, attempt int) {
	if attempt >= reconnectRetries {
		return // "Maximum reconnection attempts (2) exceeded."
	}
	select {
	case <-t.ctx.Done():
		return
	case <-time.After(t.reconnectDelay(attempt)):
	}
	if err := t.startOrAuthSSE(lastEventID, attempt); err != nil && t.ctx.Err() == nil {
		t.scheduleReconnect(lastEventID, attempt+1)
	}
}
