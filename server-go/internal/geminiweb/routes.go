package geminiweb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

// Group is the kill-switch group name for /api/gemini-web/*.
const Group = "gemini-web"

type gatewayCache struct {
	mu   sync.Mutex
	name string
	at   time.Time
}

var mcpConnectorCache gatewayCache

// gatewayConnectorName reads /api/mcp-gateway/status on the local Alma server
// (enabled && connectorName) with a 15s cache and 1.5s timeout.
func (e *Engine) gatewayConnectorName() string {
	mcpConnectorCache.mu.Lock()
	defer mcpConnectorCache.mu.Unlock()
	if time.Since(mcpConnectorCache.at) < 15*time.Second {
		return mcpConnectorCache.name
	}
	mcpConnectorCache.at = time.Now()
	base := e.BaseURL
	if base == "" {
		base = "http://127.0.0.1:23001"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/mcp-gateway/status", nil)
	if err != nil {
		return mcpConnectorCache.name
	}
	resp, err := (&http.Client{Timeout: 1500 * time.Millisecond}).Do(req)
	if err != nil {
		return mcpConnectorCache.name
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return mcpConnectorCache.name
	}
	var body map[string]any
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return mcpConnectorCache.name
	}
	if en, ok := body["enabled"].(bool); ok && !en {
		mcpConnectorCache.name = ""
		return ""
	}
	for _, k := range []string{"connectorName", "name"} {
		if s, ok := body[k].(string); ok && s != "" {
			mcpConnectorCache.name = s
			break
		}
	}
	return mcpConnectorCache.name
}

// Status returns a JSON-serializable snapshot for the settings card and tests.
func (e *Engine) Status(ctx context.Context) map[string]any {
	e.init()
	cfg := e.config()
	h := e.hub()
	chromeAvail := h != nil && h.Connected()
	chromeBrowser := ""
	if h != nil {
		type browserNamer interface{ BrowserName() string }
		if bn, ok := h.(browserNamer); ok {
			chromeBrowser = bn.BrowserName()
		}
	}
	magpieURL := cfg.MagpieMCPUrl
	if e.MagpieURL != "" {
		magpieURL = e.MagpieURL
	}
	magpie := &MagpieBrowserDriver{URL: magpieURL, APIKey: cfg.MagpieAPIKey, BrowserID: cfg.MagpieBrowserID}
	magpieAvail := magpie.Available(ctx)
	browsers := []MagpieBrowserInfo{}
	{
		bctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if list, err := magpie.ListBrowsers(bctx); err == nil && list != nil {
			browsers = list
		}
		cancel()
	}
	active := "none"
	switch {
	case cfg.Transport == TransportChromeRelay && chromeAvail:
		active = "chrome-relay"
	case cfg.Transport == TransportMagpieBrowser && magpieAvail:
		active = "magpie-browser"
	case cfg.Transport == TransportAuto && chromeAvail:
		active = "chrome-relay"
	case cfg.Transport == TransportAuto && magpieAvail:
		active = "magpie-browser"
	}
	// Mask magpieApiKey in the settings response (boolean hasKey only).
	return map[string]any{
		"transport":       cfg.Transport,
		"magpieMcpUrl":    magpieURL,
		"hasMagpieApiKey": cfg.MagpieAPIKey != "",
		"autoMention":     cfg.AutoMention,
		"autoMentionSet":  cfg.AutoMentionSet,
		"autoApproveMcp":  cfg.AutoApproveMcp,
		"thinkingLevel":   cfg.ThinkingLevel,
		"magpieBrowserId": cfg.MagpieBrowserID,
		"accountIndex":    cfg.AccountIndex,
		"chromeRelay":     map[string]any{"connected": chromeAvail, "browser": chromeBrowser},
		"magpieBrowser":   map[string]any{"connected": magpieAvail, "browsers": browsers},
		"connected":       active != "none",
		"sessionCount":    e.storeHandle().sessionCount(),
		"activeDriver":    active,
	}
}

// TestConnection runs a lightweight round-trip (status or prompt send) and
// returns (success, modelUsed, errText).
func (e *Engine) TestConnection(ctx context.Context, modelID, prompt string) (string, string) {
	spec, ok := LookupModel(modelID)
	if !ok {
		spec = BuiltinModels[2] // gemini-web-helium: fast, avoids burning Carbon quota
	}
	if prompt == "" {
		prompt = "Reply with OK."
	}
	m := &Provider{ID: ProviderID, Model: spec.ID, Service: e}
	sr, err := m.DoStream(ctx, provider.CallOptions{
		Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: prompt}}}},
	})
	if err != nil {
		return spec.ID, err.Error()
	}
	got := ""
	for p := range sr.Stream {
		if p.Type == provider.StreamTextDelta {
			got += p.Delta
		} else if p.Type == provider.StreamError {
			if er, ok := p.Error.(error); ok {
				return spec.ID, er.Error()
			}
			return spec.ID, "stream error"
		}
	}
	if got == "" {
		return spec.ID, "empty response"
	}
	return spec.ID, ""
}

// Register mounts GET /api/gemini-web/status, POST /api/gemini-web/config and
// POST /api/gemini-web/test on the Go registry.
func (e *Engine) Register(r *router.Registry) {
	e.init()
	r.Handle(http.MethodGet, "/api/gemini-web/status", Group, false, e.routeStatus)
	r.Handle(http.MethodPost, "/api/gemini-web/config", Group, true, e.routeConfig)
	r.Handle(http.MethodPost, "/api/gemini-web/test", Group, true, e.routeTest)
	r.Handle(http.MethodPost, "/api/gemini-web/reset-session", Group, true, e.routeResetSession)
	r.Handle(http.MethodPost, "/api/gemini-web/generate", Group, true, e.routeGenerate)
}

func (e *Engine) routeResetSession(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over || (len(body) > 0 && !json.Valid(body)) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON body")
		return nil
	}
	var req struct {
		All      bool   `json:"all"`
		ThreadID string `json:"threadId"`
	}
	if len(body) > 0 {
		_ = json.Unmarshal(body, &req)
	}
	st := e.storeHandle()
	cleared := 0
	if strings.TrimSpace(req.ThreadID) != "" {
		cleared = st.deleteSession(strings.TrimSpace(req.ThreadID))
	} else if req.All || len(body) == 0 || strings.TrimSpace(string(body)) == "{}" {
		cleared = st.clearSessions()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": cleared, "sessionCount": st.sessionCount()})
	return nil
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (e *Engine) routeStatus(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	writeJSON(w, http.StatusOK, e.Status(r.Context()))
	return nil
}

func (e *Engine) routeConfig(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over || !json.Valid(body) {
		httpx.Error(w, r, 400, "invalid JSON body")
		return nil
	}
	var patch map[string]json.RawMessage
	if json.Unmarshal(body, &patch) != nil {
		httpx.Error(w, r, 400, "expected JSON object")
		return nil
	}
	cfg, err := e.storeHandle().updateConfig(patch)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	// Reset cached connector cache so changes show immediately.
	mcpConnectorCache.mu.Lock()
	mcpConnectorCache.at = time.Time{}
	mcpConnectorCache.mu.Unlock()
	out := e.Status(r.Context())
	out["ok"] = true
	out["config"] = cfg
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (e *Engine) routeTest(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
	modelID := ""
	prompt := ""
	if len(body) > 0 {
		var req map[string]any
		if json.Unmarshal(body, &req) == nil {
			modelID, _ = req["modelId"].(string)
			prompt, _ = req["prompt"].(string)
		}
	}
	start := time.Now()
	mid, errText := e.TestConnection(r.Context(), modelID, prompt)
	out := map[string]any{
		"success":   errText == "",
		"modelId":   mid,
		"latencyMs": time.Since(start).Milliseconds(),
		"status":    e.Status(r.Context()),
	}
	if errText != "" {
		out["error"] = errText
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// routeGenerate handles Node's loopback calls for auxiliary model work.
func (e *Engine) routeGenerate(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over || len(body) == 0 || !json.Valid(body) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON body")
		return nil
	}
	var req struct {
		ModelID   string          `json:"modelId"`
		Prompt    json.RawMessage `json:"prompt"`
		ThreadID  string          `json:"threadId"`
		Ephemeral bool            `json:"ephemeral"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON body")
		return nil
	}
	prompt, err := parseGeneratePrompt(req.Prompt)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, err.Error())
		return nil
	}
	modelID := strings.TrimSpace(req.ModelID)
	if _, ok := LookupModel(modelID); !ok {
		modelID = "gemini-web-helium"
	}
	threadID := strings.TrimSpace(req.ThreadID)
	if req.Ephemeral || threadID == "" {
		threadID = "ephemeral-gen-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	m := &Provider{ID: ProviderID, Model: modelID, Service: e, ThreadID: threadID}
	res, err := m.DoGenerate(r.Context(), provider.CallOptions{Prompt: prompt})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	var text, reasoning string
	for _, c := range res.Content {
		if c.Type == provider.ContentReasoning {
			reasoning += c.Text
		} else if c.Type == provider.ContentText {
			text += c.Text
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "model": modelID, "text": text, "reasoning": reasoning})
	return nil
}

func parseGeneratePrompt(raw json.RawMessage) (provider.Prompt, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, errors.New("prompt is required")
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		return provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: s}}}}, nil
	}
	var msgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msgs); err != nil {
		return nil, err
	}
	out := make(provider.Prompt, 0, len(msgs))
	for _, m := range msgs {
		role := m.Role
		switch role {
		case "system", "user", "assistant":
		default:
			continue
		}
		msg := provider.Message{Role: role}
		ct := strings.TrimSpace(string(m.Content))
		if strings.HasPrefix(ct, `"`) {
			var s string
			_ = json.Unmarshal(m.Content, &s)
			if role == provider.RoleSystem {
				msg.System = s
			} else {
				msg.Content = []provider.Part{{Type: provider.PartText, Text: s}}
			}
		} else if strings.HasPrefix(ct, "[") {
			var parts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal(m.Content, &parts); err == nil {
				for _, p := range parts {
					if (p.Type == "text" || p.Type == "") && p.Text != "" {
						msg.Content = append(msg.Content, provider.Part{Type: provider.PartText, Text: p.Text})
					}
				}
			}
			if role == provider.RoleSystem {
				msg.System = messageText(msg)
			}
		}
		out = append(out, msg)
	}
	if len(out) == 0 {
		return nil, errors.New("prompt has no usable messages")
	}
	return out, nil
}

// ErrNotConfigured reports a missing engine.
var errNotConfigured = errors.New("gemini-web engine not configured")
