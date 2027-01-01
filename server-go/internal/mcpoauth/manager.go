package mcpoauth

import (
	"context"
	"database/sql"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// authTimeout is AUTH_TIMEOUT_MS. 15 minutes, not 5: signing in to the
// provider first (Notion's emailed code, then picking a workspace) easily
// took longer, and the callback then met a state nobody waited for
// (Discord: Kotori0629).
const authTimeout = 15 * time.Minute

// endedKeep is how long a callback's state is remembered once its sign-in
// ended, so the browser coming back late, twice or to an older tab gets a
// page that says what happened instead of "Unknown authorization request".
const endedKeep = 30 * time.Minute

const (
	msgExpired  = "This sign-in took too long and expired. Go back to Alma and click Authorize again."
	msgReplaced = "This sign-in was cancelled or replaced by a newer one. Finish the newest sign-in page Alma opened, or go back to Alma and click Authorize again."
)

// ended is a state whose sign-in is over: the page its callback gets now.
type ended struct {
	status  int
	success bool
	msg     string
	at      time.Time
}

type callbackResult struct {
	code, err *string
}

type pending struct {
	serverID string
	ch       chan callbackResult
	timer    *time.Timer
}

// flow is a mcpOAuthHttpFlows entry.
type flow struct {
	done    bool
	success bool
	err     string
	hasErr  bool
	// authURL is the sign-in page handed out, and server the MCP server URL
	// it is for: Authorize clicked again while it waits gets the same page
	// rather than a new state that turns the open tab's into an unknown one.
	authURL string
	server  string
}

// Manager is mcpOAuthManager for the flows the HTTP routes start, plus the
// routes' flow table. Node keeps its own for connection-time OAuth and
// the periodic refresh; both read and write the same mcp_oauth_tokens rows.
type Manager struct {
	DB   func() *sql.DB
	HTTP *http.Client
	Port int // the redirect URI's port: the one this server listens on
	// Reconnect is mcpClientManager.reconnectServer(name).
	Reconnect func(ctx context.Context, name string) (bool, string)
	// NodeIdle (G463): the lazy Node child is not running, so it holds no
	// sign-in either; a callback for a state Go is not waiting on gets
	// Node's 400 "Unknown authorization request" in Go.
	NodeIdle func() bool

	store store
	once  sync.Once

	mu        sync.Mutex
	providers map[string]*provider
	conn      map[string]*provider // G163: the connections' own, non-interactive
	pending   map[string]*pending
	ended     map[string]ended
	flows     map[string]*flow
	sinks     map[string]func(string)
}

func (m *Manager) init() {
	m.once.Do(func() {
		m.store = store{db: m.DB}
		m.providers = map[string]*provider{}
		m.conn = map[string]*provider{}
		m.pending = map[string]*pending{}
		m.ended = map[string]ended{}
		m.flows = map[string]*flow{}
		m.sinks = map[string]func(string){}
	})
}

func (m *Manager) redirectURL() string {
	return "http://127.0.0.1:" + strconv.Itoa(m.Port) + "/mcp/oauth/callback"
}

func (m *Manager) provider(serverID string) *provider {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.providers[serverID]
	if p == nil {
		p = &provider{m: m, serverID: serverID}
		m.providers[serverID] = p
	}
	return p
}

// captureSink is captureNextAuthorizationUrl: the returned func releases it.
func (m *Manager) captureSink(serverID string, sink func(string)) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sinks[serverID] = sink
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		// release() drops whatever sink the id has, as the Node one does.
		delete(m.sinks, serverID)
	}
}

func (m *Manager) takeSink(serverID string) func(string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sinks[serverID]
	delete(m.sinks, serverID)
	return s
}

func (m *Manager) callback(state string, code, err *string) bool {
	m.mu.Lock()
	p := m.pending[state]
	if p != nil {
		p.timer.Stop()
		delete(m.pending, state)
		if err != nil && *err != "" {
			m.endLocked(state, http.StatusOK, false, "Authorization failed: "+*err)
		} else {
			m.endLocked(state, http.StatusOK, true, "Authorization successful! You can close this window.")
		}
	}
	m.mu.Unlock()
	if p == nil {
		return false
	}
	p.ch <- callbackResult{code: code, err: err}
	return true
}

// endLocked remembers how state's sign-in ended (m.mu held), dropping the
// ones kept past endedKeep.
func (m *Manager) endLocked(state string, status int, success bool, msg string) {
	now := time.Now()
	for s, e := range m.ended {
		if now.Sub(e.at) > endedKeep {
			delete(m.ended, s)
		}
	}
	m.ended[state] = ended{status: status, success: success, msg: msg, at: now}
}

// endedPage is the page for a state whose sign-in is over, if it is one.
func (m *Manager) endedPage(state string) (ended, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.ended[state]
	if ok && time.Since(e.at) > endedKeep {
		delete(m.ended, state)
		ok = false
	}
	return e, ok
}

// pendingFor: a callback of serverID's is waited on (m.mu held).
func (m *Manager) pendingFor(serverID string) bool {
	for _, p := range m.pending {
		if p.serverID == serverID {
			return true
		}
	}
	return false
}

func (m *Manager) isPending(state string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending[state] != nil
}

func (m *Manager) registerPending(state, serverID string) chan callbackResult {
	ch := make(chan callbackResult, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	p := &pending{serverID: serverID, ch: ch}
	p.timer = time.AfterFunc(authTimeout, func() {
		m.mu.Lock()
		if m.pending[state] == p {
			delete(m.pending, state)
			m.endLocked(state, http.StatusBadRequest, false, msgExpired)
		} else {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		e := "Authorization timed out"
		ch <- callbackResult{err: &e}
	})
	m.pending[state] = p
	return ch
}

// cancel is cancelPendingAuthorization: the first pending callback of the
// server (map order is insertion order in Node; a server has one at most
// unless two flows overlap).
func (m *Manager) cancel(serverID string) bool {
	m.mu.Lock()
	var hit *pending
	for state, p := range m.pending {
		if p.serverID == serverID {
			p.timer.Stop()
			delete(m.pending, state)
			m.endLocked(state, http.StatusBadRequest, false, msgReplaced)
			hit = p
			break
		}
	}
	m.mu.Unlock()
	if hit == nil {
		return false
	}
	e := "Authorization cancelled"
	hit.ch <- callbackResult{err: &e}
	return true
}

// status is getOAuthStatus.
func (m *Manager) status(serverID string) (*jsonx.Object, error) {
	r, err := m.store.get(serverID)
	if err != nil {
		return nil, err
	}
	o := jsonx.NewObject()
	if r == nil {
		o.Set("isAuthorized", false)
		o.Set("needsReauth", false)
		return o, nil
	}
	now := math.Floor(float64(time.Now().UnixMilli()) / 1000)
	valid := r.accessToken != "" && (!r.hasExpires || r.expiresAt > now)
	soon := r.hasExpires && r.expiresAt-now < 300
	o.Set("isAuthorized", valid)
	o.Set("needsReauth", !valid || soon)
	if r.hasExpires {
		o.Set("expiresAt", r.expiresAt*1000)
	}
	if r.scope != "" {
		o.Set("scope", r.scope)
	}
	if r.lastError != "" {
		o.Set("error", r.lastError)
	}
	return o, nil
}

// revoke is revokeOAuth.
func (m *Manager) revoke(serverID string) error {
	m.mu.Lock()
	p := m.providers[serverID]
	delete(m.providers, serverID)
	delete(m.conn, serverID)
	m.mu.Unlock()
	if p != nil {
		return p.invalidate("all")
	}
	return m.store.remove(serverID)
}

// SeedClientCredentials persists static OAuth client credentials (e.g. from a
// marketplace install template) for serverID so the OAuth flow uses them
// instead of dynamic client registration.
func (m *Manager) SeedClientCredentials(serverID, clientID, clientSecret string) error {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if serverID == "" || clientID == "" {
		return nil
	}
	if m.DB == nil || m.DB() == nil {
		return errorString("database not initialized")
	}
	m.init()
	p := m.provider(serverID)
	if r, err := m.store.get(serverID); err != nil {
		return err
	} else if r != nil && r.clientID != "" && r.clientID != clientID {
		if err := p.invalidate("tokens"); err != nil {
			return err
		}
	}
	if err := p.saveClientInformation(&clientInfo{
		id:        clientID,
		secret:    clientSecret,
		hasSecret: clientSecret != "",
	}); err != nil {
		return err
	}
	return m.clearError(serverID)
}

func (m *Manager) recordError(serverID, msg string) error {
	return m.store.update(serverID, []col{{"last_error", msg}, {"last_error_at", dbrow.Now()}})
}

func (m *Manager) reconnect(ctx context.Context, serverID string) {
	name, ok := m.store.serverName(serverID)
	if !ok {
		log.Printf("[MCP OAuth] Cannot reconnect: server %s not found in database", serverID)
		return
	}
	log.Printf("[MCP OAuth] Reconnecting MCP server %q after OAuth authorization", name)
	if m.Reconnect == nil {
		return
	}
	if ok, e := m.Reconnect(ctx, name); ok {
		log.Printf("[MCP OAuth] Successfully reconnected MCP server %q", name)
	} else {
		log.Printf("[MCP OAuth] Failed to reconnect MCP server %q: %s", name, e)
	}
}

// startOAuth is mcpOAuthManager.startOAuth(serverId, serverUrl): it
// returns success and, on failure, the error message.
func (m *Manager) startOAuth(ctx context.Context, serverID string, serverURL wurl, retry bool) (bool, string) {
	p := m.provider(serverID)
	if !retry {
		if st, err := m.status(serverID); err == nil {
			if e, _ := st.Val("error").(string); strings.Contains(e, "redirect_uri") || strings.Contains(e, "invalid_client") {
				log.Printf("[MCP OAuth] Clearing client info for %s due to previous error: %s", serverID, e)
				if err := p.invalidate("client"); err == nil {
					_ = m.store.update(serverID, []col{{"last_error", nil}, {"last_error_at", nil}})
				}
			}
		}
	}
	err := m.runFlow(ctx, p, serverURL, retry)
	if err == nil {
		return true, ""
	}
	if r, ok := err.(retryErr); ok {
		return r.ok, r.msg
	}
	msg := err.Error()
	log.Printf("[MCP OAuth] Error starting OAuth for %s: %s", serverID, msg)
	if strings.Contains(msg, "invalid_redirect_uri") && !retry {
		if err := p.invalidate("client"); err == nil {
			p.clearPendingState()
			return m.startOAuth(ctx, serverID, serverURL, true)
		}
	}
	if strings.Contains(msg, "does not support dynamic client registration") {
		msg = "This server does not support automatic OAuth client registration. " +
			`Configure an access token in the server headers instead (e.g. "Authorization: Bearer <token>").`
	}
	_ = m.recordError(serverID, msg)
	return false, msg
}

// retryErr carries the result of the retry runFlow started itself (Node's
// `return this.startOAuth(…, true)` inside the try).
type retryErr struct {
	ok  bool
	msg string
}

func (retryErr) Error() string { return "retry" }

func (m *Manager) runFlow(ctx context.Context, p *provider, serverURL wurl, retry bool) error {
	p.clearPendingState()
	res, err := m.auth(ctx, p, serverURL, authOpts{})
	if err != nil {
		return err
	}
	log.Printf("[MCP OAuth] Auth result for %s: %s", p.serverID, res)
	if res == "AUTHORIZED" {
		m.reconnect(ctx, p.serverID)
		return nil
	}
	p.mu.Lock()
	wait := p.wait
	p.wait = nil
	p.mu.Unlock()
	if wait == nil {
		return errorString("No state available after redirect")
	}
	cb := <-wait
	if cb.err != nil && *cb.err != "" {
		if strings.Contains(*cb.err, "invalid_redirect_uri") && !retry {
			if err := p.invalidate("client"); err != nil {
				return err
			}
			p.clearPendingState()
			ok, msg := m.startOAuth(ctx, p.serverID, serverURL, true)
			return retryErr{ok, msg}
		}
		return errorString(*cb.err)
	}
	if cb.code == nil || *cb.code == "" {
		return errorString("No authorization code received")
	}
	res, err = m.auth(ctx, p, serverURL, authOpts{code: cb.code})
	if err != nil {
		return err
	}
	if res == "AUTHORIZED" {
		m.reconnect(ctx, p.serverID)
		return nil
	}
	return errorString("Failed to exchange authorization code for tokens")
}

type errorString string

func (e errorString) Error() string { return string(e) }
