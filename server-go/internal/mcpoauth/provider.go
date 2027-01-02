package mcpoauth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"math"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/mcpclient"
)

// provider is MCPServerOAuthProvider: interactive for the HTTP-started
// flow, quiet (setInteractiveMode(false)) for a connection's (G163).
type provider struct {
	m        *Manager
	serverID string
	quiet    bool

	mu              sync.Mutex // the flow's goroutine and a revoke
	pendingVerifier string
	pendingState    string
	// wait is the callback registered as the URL is handed out, so a
	// browser faster than the flow's goroutine still finds it.
	wait chan callbackResult
}

// getState is state(): one per flow until clearPendingState.
func (p *provider) getState() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pendingState == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		p.pendingState = base64.RawURLEncoding.EncodeToString(b)
	}
	return p.pendingState
}

func (p *provider) clearPendingState() {
	p.mu.Lock()
	p.pendingVerifier, p.pendingState = "", ""
	p.mu.Unlock()
}

func (p *provider) clientInformation() (*clientInfo, error) {
	r, err := p.m.store.get(p.serverID)
	if err != nil || r == nil || r.clientID == "" {
		return nil, err
	}
	ci := &clientInfo{id: r.clientID}
	if r.clientSecret != "" {
		ci.secret, ci.hasSecret = decrypt(r.clientSecret), true
	}
	return ci, nil
}

func (p *provider) saveClientInformation(ci *clientInfo) error {
	var secret, issued, expires any
	if ci.secret != "" {
		secret = encrypt(ci.secret)
	}
	if ci.hasIssuedAt {
		issued = num(ci.issuedAt)
	}
	if ci.hasSecretExpires {
		expires = num(ci.secretExpires)
	}
	return p.m.store.save(p.serverID, []col{{"client_id", ci.id}, {"client_secret", secret}, {"client_id_issued_at", issued}, {"client_secret_expires_at", expires}})
}

// refreshToken is tokens()?.refresh_token: "" without an access token.
func (p *provider) refreshToken() (string, error) {
	r, err := p.m.store.get(p.serverID)
	if err != nil || r == nil || r.accessToken == "" || r.refreshToken == "" {
		return "", err
	}
	return decrypt(r.refreshToken), nil
}

func (p *provider) saveTokens(t *tokens) error {
	now := math.Floor(float64(time.Now().UnixMilli()) / 1000)
	var refresh, expires, scope any
	if t.refreshToken != "" {
		refresh = encrypt(t.refreshToken)
	}
	if t.expiresIn != 0 {
		expires = num(now + t.expiresIn)
	}
	if t.scope != "" {
		scope = t.scope
	}
	typ := t.tokenType
	if typ == "" {
		typ = "Bearer"
	}
	return p.m.store.save(p.serverID, []col{
		{"access_token", encrypt(t.accessToken)}, {"refresh_token", refresh}, {"token_type", typ},
		{"expires_at", expires}, {"scope", scope}, {"last_refresh_at", dbrow.Now()},
		{"last_error", nil}, {"last_error_at", nil},
	})
}

// redirect is redirectToAuthorization: the HTTP client's sink, else the
// headless shell.openExternal (a log line).
func (p *provider) redirect(u string) error {
	if p.quiet {
		log.Printf("[MCP OAuth:%s] Skipping browser redirect (non-interactive mode)", p.serverID)
		return mcpclient.ErrAuthRequired
	}
	ch := p.m.registerPending(p.getState(), p.serverID)
	p.mu.Lock()
	p.wait = ch
	p.mu.Unlock()
	if sink := p.m.takeSink(p.serverID); sink != nil {
		log.Printf("[MCP OAuth:%s] Handing authorization URL to the HTTP client", p.serverID)
		sink(u)
		return nil
	}
	log.Printf("[MCP OAuth:%s] Opening authorization URL: %s", p.serverID, u)
	return nil
}

func (p *provider) saveCodeVerifier(v string) error {
	p.mu.Lock()
	p.pendingVerifier = v
	p.mu.Unlock()
	return p.m.store.save(p.serverID, []col{{"code_verifier", v}})
}

func (p *provider) codeVerifier() (string, error) {
	p.mu.Lock()
	v := p.pendingVerifier
	p.mu.Unlock()
	if v != "" {
		return v, nil
	}
	r, err := p.m.store.get(p.serverID)
	if err != nil {
		return "", err
	}
	if r == nil || r.codeVerifier == "" {
		return "", errors.New("No code verifier available")
	}
	return r.codeVerifier, nil
}

func (p *provider) invalidate(scope string) error {
	log.Printf("[MCP OAuth:%s] Invalidating credentials: %s", p.serverID, scope)
	s := p.m.store
	switch scope {
	case "all":
		p.clearPendingState()
		return s.remove(p.serverID)
	case "client":
		return s.update(p.serverID, []col{{"client_id", nil}, {"client_secret", nil}, {"client_id_issued_at", nil}, {"client_secret_expires_at", nil}})
	case "tokens":
		return s.update(p.serverID, []col{{"access_token", nil}, {"refresh_token", nil}, {"token_type", nil}, {"expires_at", nil}, {"scope", nil}})
	case "verifier":
		p.mu.Lock()
		p.pendingVerifier = ""
		p.mu.Unlock()
		return s.update(p.serverID, []col{{"code_verifier", nil}})
	}
	return nil
}
