package geminiweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yetone/alma/server-go/internal/chromerelay"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ChromeHub is the subset of *chromerelay.Hub ChromeRelayDriver calls
// (an interface so tests can fake the extension socket).
type ChromeHub interface {
	Connected() bool
	RunTool(ctx context.Context, name string, input []byte) ([]byte, error)
}

// ChromeRelayDriver drives Alma's own Chrome extension through the in-process
// chromerelay Hub (session-isolated tabs, active:false, never steals focus).
type ChromeRelayDriver struct {
	Hub   ChromeHub
	OnTab func(tabID string)
}

func (d *ChromeRelayDriver) Name() string { return "chrome-relay" }

func (d *ChromeRelayDriver) Available(ctx context.Context) bool {
	return d != nil && d.Hub != nil && d.Hub.Connected()
}

func (d *ChromeRelayDriver) run(ctx context.Context, sessionKey, tool string, in map[string]any) (map[string]any, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	ctx = chromerelay.WithSession(ctx, sessionKey)
	raw, err := d.Hub.RunTool(ctx, tool, b)
	if err != nil {
		return nil, err
	}
	parsed, perr := jsonx.Parse(raw)
	o, ok := jsonx.AsObject(parsed)
	if perr != nil || !ok {
		return nil, fmt.Errorf("chromerelay: unexpected %s reply", tool)
	}
	// jsonx.Object -> map via JSON roundtrip for plain map consumers.
	out := map[string]any{}
	for _, k := range o.Keys() {
		out[k] = toPlain(o.Val(k))
	}
	return out, nil
}

func toPlain(v any) any {
	switch x := v.(type) {
	case *jsonx.Object:
		m := map[string]any{}
		for _, k := range x.Keys() {
			m[k] = toPlain(x.Val(k))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toPlain(e)
		}
		return out
	default:
		return v
	}
}

func (d *ChromeRelayDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	if !d.Available(ctx) {
		return "", ErrExtensionNotInstalled
	}
	// Reuse a tab that already sits on this conversation URL (background, never steals focus).
	tabs, err := d.run(ctx, sessionKey, "ChromeRelayListTabs", map[string]any{})
	if err == nil {
		if list, ok := tabs["tabs"].([]any); ok {
			for _, tv := range list {
				tm, ok := tv.(map[string]any)
				if !ok {
					continue
				}
				u, _ := tm["url"].(string)
				tid := tabIDString(tm["id"])
				if tid == "" || u == "" {
					continue
				}
				if (tabHint != "" && tid == tabHint) || sameConversationURL(u, targetURL) {
					if d.OnTab != nil {
						d.OnTab(tid)
					}
					return tid, nil
				}
			}
		}
	}
	// Otherwise navigate an already-owned background tab of this session, or
	// open a new one (ChromeRelayNavigate with no tabId calls openTab(url, false)
	// which creates with active:false and enables focus emulation, not front focus).
	in := map[string]any{"url": targetURL}
	if tabHint != "" {
		// Only pass tabHint when we didn't find a matching existing conversation
		// tab above and the caller explicitly wants that session tab reused.
		// Keep it simple: opening/reusing via session tabs is handled by Hub.For(sessionKey).
	}
	out, err := d.run(ctx, sessionKey, "ChromeRelayNavigate", in)
	if err != nil {
		return "", err
	}
	if e, ok := out["error"].(string); ok && e != "" {
		return "", errors.New(e)
	}
	tid := tabIDString(out["tabId"])
	if tid == "" {
		return "", fmt.Errorf("chromerelay: navigate returned no tabId")
	}
	if d.OnTab != nil {
		d.OnTab(tid)
	}
	return tid, nil
}

func (d *ChromeRelayDriver) Eval(ctx context.Context, sessionKey, tabID, script string) (string, error) {
	if !d.Available(ctx) {
		return "", ErrExtensionNotInstalled
	}
	id := parseTabIDAny(tabID)
	out, err := d.run(ctx, sessionKey, "ChromeRelayEval", map[string]any{"tabId": id, "code": script})
	if err != nil {
		return "", err
	}
	if e, ok := out["error"].(string); ok && e != "" {
		return "", errors.New(e)
	}
	res, _ := out["result"].(string)
	return res, nil
}

// CloseTab closes one ChromeRelay session tab (best effort for ephemeral turns).
func (d *ChromeRelayDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	if !d.Available(ctx) || strings.TrimSpace(tabID) == "" {
		return nil
	}
	out, err := d.run(ctx, sessionKey, "ChromeRelayCloseTab", map[string]any{"tabId": parseTabIDAny(tabID)})
	if err != nil {
		return err
	}
	if e, ok := out["error"].(string); ok && e != "" {
		return errors.New(e)
	}
	return nil
}

func parseTabIDAny(s string) any {
	var f float64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%f", &f); err == nil && f > 0 {
		return f
	}
	return s
}

func tabIDString(v any) string {
	switch x := v.(type) {
	case float64:
		return fmt.Sprintf("%.0f", x)
	case string:
		return x
	default:
		return ""
	}
}
