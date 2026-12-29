package geminiweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MagpieBrowserDriver talks Streamable HTTP MCP (JSON-RPC 2.0) to Magpie's
// `browser` tool at <magpieMcpUrl> (default http://127.0.0.1:3425/mcp/magpie/browser).
// It opens/reuses background tabs in Magpie's own [Magpie] group via
// action:"tab_new", front:false (never activates the tab or steals focus) and
// runs scripts with action:"evaluate", tab:<id>.
type MagpieBrowserDriver struct {
	URL        string
	APIKey     string
	BrowserID  string // optional Magpie browser id (e.g. "b2" for a specific Comet/Chrome profile)
	HTTPClient *http.Client

	ids          atomic.Int64
	bindMu       sync.Mutex
	boundSession map[string]string
}

// MagpieBrowserInfo describes one connected browser/profile from Magpie's `browsers` action.
type MagpieBrowserInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default"`
}

var magpieBrowserLineRE = regexp.MustCompile(`^\s*(\*?)\s*(b[0-9]+)\s+(.+?)\s*$`)

// ParseMagpieBrowsers parses the text returned by Magpie's action:"browsers".
// Lines look like "  b1 Chrome 159, extension 0.1.11, connected 22:59" or
// "* b2 Comet 158, extension 0.1.11, connected 22:59" (* marks the default).
func ParseMagpieBrowsers(txt string) []MagpieBrowserInfo {
	out := []MagpieBrowserInfo{}
	for _, line := range strings.Split(txt, "\n") {
		m := magpieBrowserLineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rest := strings.TrimSpace(m[3])
		label := rest
		if idx := strings.Index(rest, ", extension"); idx > 0 {
			label = strings.TrimSpace(rest[:idx])
		} else if idx := strings.Index(rest, ","); idx > 0 {
			label = strings.TrimSpace(rest[:idx])
		}
		out = append(out, MagpieBrowserInfo{ID: m[2], Label: label, Default: m[1] == "*"})
	}
	return out
}

func (d *MagpieBrowserDriver) Name() string { return "magpie-browser" }

func (d *MagpieBrowserDriver) client() *http.Client {
	if d.HTTPClient != nil {
		return d.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (d *MagpieBrowserDriver) url() string {
	if d.URL != "" {
		return d.URL
	}
	return DefaultMagpieMCPURL
}

func (d *MagpieBrowserDriver) key() string {
	if d.APIKey != "" {
		return d.APIKey
	}
	// Optional ~/.magpie/browser-api-key or MAGPIE_API_KEY env (loopback needs none).
	if v := os.Getenv("MAGPIE_API_KEY"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err == nil {
		for _, p := range []string{".magpie/browser-api-key", ".config/magpie/browser-api-key"} {
			if b, err := os.ReadFile(filepath.Join(home, p)); err == nil {
				return strings.TrimSpace(string(b))
			}
		}
	}
	return ""
}

func (d *MagpieBrowserDriver) rpc(ctx context.Context, method string, params any) (map[string]any, error) {
	id := d.ids.Add(1)
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url(), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if k := d.key(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	// Pin the Magpie tab group per Alma thread (Magpie's own session header).
	req.Header.Set("X-Magpie-Browser-Session", d.sessionHeader(ctx))

	resp, err := d.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("magpie mcp HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	// Streamable HTTP may answer as SSE ("data: {...}") or plain JSON.
	var rpcResp map[string]any
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "text/event-stream") || bytes.HasPrefix(bytes.TrimSpace(body), []byte("event:")) || bytes.Contains(body, []byte("\ndata:")) {
		for _, line := range strings.Split(string(body), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "data:") {
				payloadLine := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				var candidate map[string]any
				if json.Unmarshal([]byte(payloadLine), &candidate) == nil {
					if _, ok := candidate["result"]; ok || candidate["error"] != nil {
						rpcResp = candidate
						break
					}
				}
			}
		}
	} else {
		_ = json.Unmarshal(body, &rpcResp)
	}
	if rpcResp == nil {
		return nil, fmt.Errorf("magpie mcp: unparseable response: %s", truncate(string(body), 200))
	}
	if er, ok := rpcResp["error"].(map[string]any); ok && len(er) > 0 {
		return nil, fmt.Errorf("magpie mcp error: %v", er["message"])
	}
	res, _ := rpcResp["result"].(map[string]any)
	return res, nil
}

func sessionHeaderFromCtx(ctx context.Context) string {
	if s := sessionKeyFromCtx(ctx); s != "" {
		safe := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, s)
		return "alma-gemini-" + safe
	}
	return "alma-gemini-web"
}

func (d *MagpieBrowserDriver) sessionHeader(ctx context.Context) string {
	base := sessionHeaderFromCtx(ctx)
	bid := strings.TrimSpace(d.BrowserID)
	if bid == "" {
		return base
	}
	safeB := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, bid)
	return "alma-gemini-" + safeB + "-" + strings.TrimPrefix(base, "alma-gemini-")
}

func (d *MagpieBrowserDriver) rawCall(ctx context.Context, args map[string]any) (string, error) {
	res, err := d.rpc(ctx, "tools/call", map[string]any{"name": "browser", "arguments": args})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", fmt.Errorf("magpie browser: empty result")
	}
	if bad, _ := res["isError"].(bool); bad {
		return "", fmt.Errorf("magpie browser: %s", extractToolText(res))
	}
	return extractToolText(res), nil
}

func (d *MagpieBrowserDriver) call(ctx context.Context, args map[string]any) (string, error) {
	bid := strings.TrimSpace(d.BrowserID)
	if bid == "" || args["action"] == "browsers" || args["action"] == "use_browser" {
		return d.rawCall(ctx, args)
	}
	// Magpie routes calls by X-Magpie-Browser-Session; `browser` arg is only
	// honoured by the `use_browser` action. Bind this session once per BrowserID.
	sess := d.sessionHeader(ctx)
	d.bindMu.Lock()
	if d.boundSession == nil {
		d.boundSession = map[string]string{}
	}
	needBind := d.boundSession[sess] != bid
	d.bindMu.Unlock()
	if needBind {
		if _, err := d.rawCall(ctx, map[string]any{"action": "use_browser", "browser": bid}); err != nil {
			return "", err
		}
		d.bindMu.Lock()
		d.boundSession[sess] = bid
		d.bindMu.Unlock()
	}
	return d.rawCall(ctx, args)
}

// ListBrowsers returns the connected Magpie browser profiles.
func (d *MagpieBrowserDriver) ListBrowsers(ctx context.Context) ([]MagpieBrowserInfo, error) {
	txt, err := d.call(ctx, map[string]any{"action": "browsers"})
	if err != nil {
		return nil, err
	}
	return ParseMagpieBrowsers(txt), nil
}

func extractToolText(res map[string]any) string {
	content, _ := res["content"].([]any)
	parts := []string{}
	for _, c := range content {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := m["text"].(string); ok {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func (d *MagpieBrowserDriver) Available(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	txt, err := d.call(ctx, map[string]any{"action": "browsers"})
	if err != nil {
		return false
	}
	lower := strings.ToLower(txt)
	// Magpie answers "0 browsers ..." or a listing "N browsers with Magpie Browser are connected".
	if strings.HasPrefix(strings.TrimSpace(lower), "0 ") || strings.Contains(lower, "no browser") {
		return false
	}
	if !strings.Contains(lower, "browser") {
		return false
	}
	bid := strings.TrimSpace(d.BrowserID)
	if bid != "" {
		if browsers := ParseMagpieBrowsers(txt); len(browsers) > 0 {
			for _, b := range browsers {
				if b.ID == bid {
					return true
				}
			}
			return false
		}
	}
	return true
}

var tabLineRE = regexp.MustCompile(`(?:^|\n)\s*[+* ]?\s*(t[0-9]+)\s+"[^"]*"\s+(https?://\S+)`)

func (d *MagpieBrowserDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	// tabHint is used as-is when non-empty (Magpie tab IDs are opaque strings).
	tab := tabHint
	if tab == "" {
		// Check existing background Magpie tabs for this conversation URL.
		if txt, err := d.call(ctx, map[string]any{"action": "tabs"}); err == nil {
			for _, m := range tabLineRE.FindAllStringSubmatch(txt, -1) {
				if sameConversationURL(m[2], targetURL) {
					return m[1], nil
				}
			}
		}
		// Open behind the user's active tab inside [Magpie] group (never front).
		txt, err := d.call(ctx, map[string]any{"action": "tab_new", "url": targetURL, "front": false})
		if err != nil {
			return "", err
		}
		if m := tabLineRE.FindStringSubmatch(txt); m != nil {
			return m[1], nil
		}
		// tab_new text reply: look for a bare t<number> token.
		re := regexp.MustCompile(`\bt[0-9]+\b`)
		if found := re.FindString(txt); found != "" {
			return found, nil
		}
		return "", fmt.Errorf("magpie tab_new did not return a tab id: %s", truncate(txt, 200))
	}
	return tab, nil
}

// CloseTab closes one background Magpie tab by its t<number> id.
func (d *MagpieBrowserDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	if strings.TrimSpace(tabID) == "" {
		return nil
	}
	_, err := d.call(ctx, map[string]any{"action": "tab_close", "tab": tabID})
	return err
}

func (d *MagpieBrowserDriver) Eval(ctx context.Context, sessionKey, tabID, script string) (string, error) {
	args := map[string]any{"action": "evaluate", "script": script}
	if tabID != "" {
		args["tab"] = tabID
	}
	// A freshly opened background tab (tab_new with front:false) may not have
	// booted its default execution context yet; retry briefly on that error.
	deadline := time.Now().Add(10 * time.Second)
	for {
		txt, err := d.call(ctx, args)
		if err == nil {
			// Magpie wraps evaluate replies as text with an optional page-changes tail.
			return extractEvalPayload(txt), nil
		}
		if !strings.Contains(strings.ToLower(err.Error()), "execution context") || time.Now().After(deadline) {
			return "", err
		}
		timer := time.NewTimer(600 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func extractEvalPayload(txt string) string {
	trimmed := strings.TrimSpace(txt)
	// Common wrapper: "Result:\n<json>" or plain JSON line first.
	if i := strings.Index(trimmed, "\n"); i >= 0 {
		first := strings.TrimSpace(trimmed[:i])
		if strings.HasSuffix(strings.ToLower(first), ":") || strings.HasPrefix(strings.ToLower(first), "result") {
			trimmed = strings.TrimSpace(trimmed[i+1:])
		}
	}
	// Strip trailing Magpie page-change diff blocks when the first chunk is valid JSON.
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, `"`) {
		for end := len(trimmed); end > 0; end-- {
			var v any
			if json.Unmarshal([]byte(trimmed[:end]), &v) == nil {
				return trimmed[:end]
			}
		}
	}
	return trimmed
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
