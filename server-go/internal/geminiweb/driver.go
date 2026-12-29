package geminiweb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
)

// ErrExtensionNotInstalledPrefix is the leading marker Alma's chat
// browser_guide.go uses to show the browser extension install guide card.
const ErrExtensionNotInstalledPrefix = "EXTENSION_NOT_INSTALLED: Connect Alma Browser Extension or Magpie Browser to chat with your signed-in gemini.google.com session."

// ErrExtensionNotInstalled is returned when neither browser bridge is reachable.
var ErrExtensionNotInstalled = errors.New(ErrExtensionNotInstalledPrefix)

// BrowserDriver drives one background browser bridge on gemini.google.com.
type BrowserDriver interface {
	// Name is "chrome-relay" or "magpie-browser".
	Name() string
	// Available reports whether the bridge is connected right now.
	Available(ctx context.Context) bool
	// EnsureTab returns a background tab on targetURL (or navigates an
	// existing owned tab/tabHint there when needed).
	EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (tabID string, err error)
	// CloseTab closes a tab owned by this session (best effort for ephemeral turns).
	CloseTab(ctx context.Context, sessionKey, tabID string) error
	// Eval evaluates a JS expression in the tab and returns its value as JSON text.
	Eval(ctx context.Context, sessionKey, tabID, script string) (string, error)
}

// AutoDriver prefers ChromeRelay and falls back to Magpie Browser (or the
// explicit transport chosen in Config).
type AutoDriver struct {
	Chrome BrowserDriver
	Magpie BrowserDriver

	mu      sync.Mutex
	session map[string]string // sessionKey -> last used driver name
}

// NewAutoDriver builds the default dual-stack driver.
func NewAutoDriver(chrome, magpie BrowserDriver) *AutoDriver {
	return &AutoDriver{Chrome: chrome, Magpie: magpie, session: map[string]string{}}
}

func (d *AutoDriver) Name() string { return TransportAuto }

func (d *AutoDriver) pick(ctx context.Context, transport, sessionKey string) (BrowserDriver, error) {
	switch transport {
	case TransportChromeRelay:
		if d.Chrome != nil && d.Chrome.Available(ctx) {
			return d.Chrome, nil
		}
		return nil, ErrExtensionNotInstalled
	case TransportMagpieBrowser:
		if d.Magpie != nil && d.Magpie.Available(ctx) {
			return d.Magpie, nil
		}
		return nil, ErrExtensionNotInstalled
	default: // auto
		d.mu.Lock()
		last := d.session[sessionKey]
		d.mu.Unlock()
		if last == "magpie-browser" && d.Magpie != nil && d.Magpie.Available(ctx) {
			return d.Magpie, nil
		}
		if d.Chrome != nil && d.Chrome.Available(ctx) {
			return d.Chrome, nil
		}
		if d.Magpie != nil && d.Magpie.Available(ctx) {
			return d.Magpie, nil
		}
		return nil, ErrExtensionNotInstalled
	}
}

func (d *AutoDriver) remember(sessionKey string, drv BrowserDriver) {
	d.mu.Lock()
	d.session[sessionKey] = drv.Name()
	d.mu.Unlock()
}

// EnsureTab implements BrowserDriver for AutoDriver (transport resolved via
// transportOf, falling back between stacks in "auto").
func (d *AutoDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	return d.ensureWithTransport(ctx, TransportAuto, sessionKey, targetURL, tabHint)
}

func (d *AutoDriver) ensureWithTransport(ctx context.Context, transport, sessionKey, targetURL, tabHint string) (string, error) {
	drv, err := d.pick(ctx, transport, sessionKey)
	if err != nil {
		return "", err
	}
	id, err := drv.EnsureTab(ctx, sessionKey, targetURL, tabHint)
	if err == nil {
		d.remember(sessionKey, drv)
		return id, nil
	}
	if transport == TransportAuto && drv.Name() == "chrome-relay" && d.Magpie != nil && d.Magpie.Available(ctx) {
		mid, merr := d.Magpie.EnsureTab(ctx, sessionKey, targetURL, "")
		if merr == nil {
			d.remember(sessionKey, d.Magpie)
			return mid, nil
		}
	}
	return "", fmt.Errorf("%s driver: %w", drv.Name(), err)
}

func (d *AutoDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	d.mu.Lock()
	last := d.session[sessionKey]
	d.mu.Unlock()
	var order []BrowserDriver
	if last == "magpie-browser" {
		order = []BrowserDriver{d.Magpie, d.Chrome}
	} else {
		order = []BrowserDriver{d.Chrome, d.Magpie}
	}
	var lastErr error
	for _, drv := range order {
		if drv == nil || !drv.Available(ctx) {
			continue
		}
		if err := drv.CloseTab(ctx, sessionKey, tabID); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func (d *AutoDriver) Eval(ctx context.Context, sessionKey, tabID, script string) (string, error) {
	d.mu.Lock()
	last := d.session[sessionKey]
	d.mu.Unlock()
	var order []BrowserDriver
	if last == "magpie-browser" {
		order = []BrowserDriver{d.Magpie, d.Chrome}
	} else {
		order = []BrowserDriver{d.Chrome, d.Magpie}
	}
	var lastErr error
	for _, drv := range order {
		if drv == nil || !drv.Available(ctx) {
			continue
		}
		out, err := drv.Eval(ctx, sessionKey, tabID, script)
		if err == nil {
			d.remember(sessionKey, drv)
			return out, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", ErrExtensionNotInstalled
}

// Available reports whether at least one bridge is connected.
func (d *AutoDriver) Available(ctx context.Context) bool {
	return (d.Chrome != nil && d.Chrome.Available(ctx)) || (d.Magpie != nil && d.Magpie.Available(ctx))
}

// bridgeForTransport wraps AutoDriver with a fixed transport from Config so
// the provider's BrowserDriver interface calls carry the chosen transport.
type transportDriver struct {
	auto      *AutoDriver
	transport string
}

func (t transportDriver) Name() string { return t.transport }
func (t transportDriver) Available(ctx context.Context) bool {
	return t.auto.Available(ctx)
}
func (t transportDriver) EnsureTab(ctx context.Context, sessionKey, targetURL, tabHint string) (string, error) {
	return t.auto.ensureWithTransport(ctx, t.transport, sessionKey, targetURL, tabHint)
}
func (t transportDriver) CloseTab(ctx context.Context, sessionKey, tabID string) error {
	return t.auto.CloseTab(ctx, sessionKey, tabID)
}
func (t transportDriver) Eval(ctx context.Context, sessionKey, tabID, script string) (string, error) {
	// Eval re-routes through remembered session stack inside AutoDriver.
	return t.auto.Eval(ctx, sessionKey, tabID, script)
}

// parseConversationIdentity parses a Gemini Web conversation URL into its
// optional numeric account segment and canonical conversation path.
func parseConversationIdentity(raw string) (acct string, convPath string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "gemini.google.com") {
		return "", "", false
	}
	p := strings.TrimRight(u.Path, "/")
	rest := p
	if strings.HasPrefix(p, "/u/") {
		rem := strings.TrimPrefix(p, "/u/")
		slash := strings.Index(rem, "/")
		if slash <= 0 {
			return "", "", false
		}
		digits := rem[:slash]
		for i := 0; i < len(digits); i++ {
			if digits[i] < '0' || digits[i] > '9' {
				return "", "", false
			}
		}
		acct = digits
		rest = rem[slash:]
	}
	if strings.HasPrefix(rest, "/app/tasks/") {
		id := strings.TrimPrefix(rest, "/app/tasks/")
		if id == "" || strings.Contains(id, "/") {
			return "", "", false
		}
		return acct, rest, true
	}
	if strings.HasPrefix(rest, "/app/") {
		id := strings.TrimPrefix(rest, "/app/")
		if id == "" || id == "tasks" || strings.Contains(id, "/") {
			return "", "", false
		}
		return acct, rest, true
	}
	if strings.HasPrefix(rest, "/gem/") {
		parts := strings.Split(strings.TrimPrefix(rest, "/gem/"), "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			return acct, rest, true
		}
		return "", "", false
	}
	if strings.HasPrefix(rest, "/notebook/") {
		id := strings.TrimPrefix(rest, "/notebook/")
		if id != "" && !strings.Contains(id, "/") {
			return acct, rest, true
		}
		return "", "", false
	}
	return "", "", false
}

// sameConversationURL compares two Gemini URLs by canonical conversation path
// and non-conflicting account index. Bare /app never matches.
func sameConversationURL(tabURL, targetURL string) bool {
	if strings.TrimSpace(targetURL) == "" {
		return false
	}
	acctA, pathA, okA := parseConversationIdentity(tabURL)
	if !okA {
		return false
	}
	acctB, pathB, okB := parseConversationIdentity(targetURL)
	if !okB || pathA != pathB {
		return false
	}
	if acctA != "" && acctB != "" && acctA != acctB {
		return false
	}
	return true
}
