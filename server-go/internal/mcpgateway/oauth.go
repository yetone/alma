package mcpgateway

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func cleanPublicPath(p string) string {
	return strings.ToLower(path.Clean("/" + p))
}

// IsPublicPath reports whether p belongs to the self-authenticated MCP Gateway
// surface (/mcp, /mcp/oauth/*, and OAuth discovery .well-known paths).
func IsPublicPath(p string) bool {
	switch cleanPublicPath(p) {
	case "/mcp",
		"/mcp/oauth/register",
		"/mcp/oauth/authorize",
		"/mcp/oauth/token",
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp":
		return true
	}
	return false
}

func (s *Service) issuerBase(r *http.Request, cfg Config) string {
	if cfg.PublicBaseURL != "" {
		return cfg.PublicBaseURL
	}
	scheme := "http"
	trusted := isTrustedProxyPeer(r.RemoteAddr)
	if r.TLS != nil || (trusted && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	host := ""
	if trusted {
		host = strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	}
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		port := s.PublicPort
		if port <= 0 {
			port = 23001
		}
		host = "127.0.0.1:" + strconv.Itoa(port)
	}
	return scheme + "://" + host
}

func isLoopbackOrigin(u *url.URL) bool {
	if u == nil {
		return false
	}
	switch u.Scheme {
	case "alma", "vscode-webview":
		return true
	case "http", "https":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	}
	return false
}

func canonicalURLHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if u.Port() == "" || (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return strings.ToLower(u.Host)
}

func sameOrigin(originRaw, targetBase string) bool {
	o, err := url.Parse(strings.TrimSpace(originRaw))
	if err != nil || o.Scheme == "" || o.Host == "" {
		return false
	}
	t, err := url.Parse(strings.TrimSpace(targetBase))
	if err != nil || t.Scheme == "" || t.Host == "" {
		return false
	}
	return strings.EqualFold(o.Scheme, t.Scheme) && strings.EqualFold(canonicalURLHost(o), canonicalURLHost(t))
}

func checkPublicOrigin(r *http.Request, issuer string) (allowedOrigin string, ok bool) {
	raw := strings.TrimSpace(r.Header.Get("Origin"))
	if raw == "" {
		return "", true
	}
	if strings.EqualFold(raw, "null") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || (u.Host == "" && u.Scheme != "alma") {
		return "", false
	}
	canon := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	if r.Method == http.MethodPost && cleanPublicPath(r.URL.Path) == "/mcp/oauth/authorize" {
		if sameOrigin(raw, issuer) || isLoopbackOrigin(u) {
			return canon, true
		}
		return "", false
	}
	if sameOrigin(raw, issuer) || isLoopbackOrigin(u) || u.Scheme == "chrome-extension" || u.Scheme == "moz-extension" {
		return canon, true
	}
	switch canon {
	case "https://gemini.google.com", "https://claude.ai", "https://chatgpt.com", "https://chat.openai.com", "https://inspector.modelcontextprotocol.io":
		return canon, true
	}
	return "", false
}

func setCORS(w http.ResponseWriter, r *http.Request, allowedOrigin string) {
	if allowedOrigin != "" {
		w.Header().Add("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
	} else if strings.HasPrefix(cleanPublicPath(r.URL.Path), "/.well-known/") {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Mcp-Session-Id, MCP-Protocol-Version, Mcp-Method, Mcp-Name, Last-Event-ID")
	w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id, WWW-Authenticate")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var reverseDNSSchemeRE = regexp.MustCompile(`^[a-z][a-z0-9+.-]*\.[a-z0-9+.-]+$`)

func allowedRedirectURI(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Fragment != "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch u.Scheme {
	case "https":
		if host == "" {
			return false
		}
		if ip := net.ParseIP(host); ip != nil {
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
				return false
			}
		}
		return strings.Contains(host, ".") || host == "localhost"
	case "http":
		if host == "localhost" {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	default:
		switch u.Scheme {
		case "alma", "muse", "cursor", "vscode":
			return u.Host != "" || u.Path != ""
		case "javascript", "data", "vbscript", "file", "blob", "about":
			return false
		}
		// RFC 8252 reverse-DNS native mobile/desktop callback schemes (e.g. me.yetone.alma).
		if reverseDNSSchemeRE.MatchString(strings.ToLower(u.Scheme)) {
			return u.Host != "" || u.Path != ""
		}
		return false
	}
}

func isStrictLoopbackRedirect(redirectURI string) bool {
	u, err := url.Parse(strings.TrimSpace(redirectURI))
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var (
	trustedCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")
	httptestPeerPrefix = netip.MustParsePrefix("192.0.2.0/24")
)

// isTrustedProxyPeer reports whether X-Forwarded-* headers from the direct peer
// may be trusted (loopback, RFC1918 private, link-local, Tailscale CGNAT, and
// TEST-NET-1 reserved for httptest). Public internet peers cannot spoof them.
func isTrustedProxyPeer(remoteAddr string) bool {
	if strings.TrimSpace(remoteAddr) == "" {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = strings.Trim(strings.TrimSpace(remoteAddr), "[]")
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		trustedCGNATPrefix.Contains(addr) || httptestPeerPrefix.Contains(addr)
}

func splitHostName(rawHost string) string {
	rawHost = strings.TrimSpace(rawHost)
	host, _, err := net.SplitHostPort(rawHost)
	if err == nil {
		return strings.ToLower(strings.TrimSuffix(host, "."))
	}
	if strings.HasPrefix(rawHost, "[") {
		if end := strings.IndexByte(rawHost, ']'); end > 0 {
			return strings.ToLower(strings.TrimSuffix(rawHost[1:end], "."))
		}
	}
	return strings.ToLower(strings.TrimSuffix(rawHost, "."))
}

func isLocalOrPrivateHost(rawHost string) bool {
	h := splitHostName(rawHost)
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		u := ip.Unmap()
		return u.IsLoopback() || u.IsPrivate() || ip.IsLinkLocalUnicast() || trustedCGNATPrefix.Contains(u)
	}
	return false
}

// checkPublicHost defends against DNS-rebinding (CVE-2026-42559 / CVE-2026-11624)
// by restricting the Host header (and forwarded host behind trusted proxies).
func checkPublicHost(r *http.Request, cfg Config) bool {
	var hosts []string
	if strings.TrimSpace(r.Host) != "" {
		hosts = append(hosts, r.Host)
	}
	if isTrustedProxyPeer(r.RemoteAddr) {
		if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			first := strings.TrimSpace(strings.Split(xfh, ",")[0])
			if first != "" {
				hosts = append(hosts, first)
			}
		}
	}
	if len(hosts) == 0 {
		return isLocalOrPrivateHost(r.Host)
	}
	var pubHost string
	if cfg.PublicBaseURL != "" {
		if pubU, err := url.Parse(cfg.PublicBaseURL); err == nil {
			pubHost = strings.ToLower(pubU.Hostname())
		}
	}
	for _, h := range hosts {
		if isLocalOrPrivateHost(h) {
			continue
		}
		if pubHost != "" && strings.EqualFold(splitHostName(h), pubHost) {
			continue
		}
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); isTrustedProxyPeer(r.RemoteAddr) && xff != "" {
		if idx := strings.Index(xff, ","); idx >= 0 {
			xff = xff[:idx]
		}
		if v := strings.TrimSpace(xff); v != "" {
			return v
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (s *Service) isAuthRateLimited(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-time.Minute)
	var recent []time.Time
	for _, t := range s.authFails[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	s.authFails[ip] = recent
	return len(recent) >= 8
}

func (s *Service) recordAuthFailure(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authFails == nil {
		s.authFails = map[string][]time.Time{}
	}
	cutoff := time.Now().Add(-time.Minute)
	var recent []time.Time
	for _, t := range s.authFails[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	s.authFails[ip] = append(recent, time.Now())
}

func (s *Service) clearAuthFailures(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.authFails, ip)
}

func (s *Service) issueTokensLocked(clientID, scope string) (map[string]any, error) {
	tokHex, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	refHex, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	plainToken := "alma_oat_" + tokHex
	plainRefresh := "alma_ort_" + refHex
	const accessTTLSec = 30 * 24 * 3600
	const refreshTTLSec = 90 * 24 * 3600
	now := time.Now().UTC()
	s.ensureLoadedLocked()
	s.cfg.OAuthTokens[sha256Hex(plainToken)] = OAuthTokenRecord{
		ClientID:  clientID,
		Scope:     scope,
		ExpiresAt: now.Unix() + accessTTLSec,
		CreatedAt: now.Format(time.RFC3339),
	}
	s.cfg.OAuthRefreshTokens[sha256Hex(plainRefresh)] = OAuthRefreshRecord{
		ClientID:  clientID,
		Scope:     scope,
		ExpiresAt: now.Unix() + refreshTTLSec,
		CreatedAt: now.Format(time.RFC3339),
	}
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	resp := map[string]any{
		"access_token":  plainToken,
		"refresh_token": plainRefresh,
		"token_type":    "Bearer",
		"expires_in":    accessTTLSec,
	}
	if scope != "" {
		resp["scope"] = scope
	}
	return resp, nil
}

func s256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ServePublic handles /mcp, /mcp/oauth/*, and /.well-known/oauth-* endpoints.
func (s *Service) ServePublic(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	if !checkPublicHost(r, cfg) {
		s.recordEvent("host.check", "deny", "forbidden_host")
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":             "forbidden_host",
			"error_description": "Host header is not permitted by Alma MCP Gateway",
		})
		return
	}
	issuer := s.issuerBase(r, cfg)
	allowedOrigin, ok := checkPublicOrigin(r, issuer)
	if !ok {
		s.recordEvent("origin.check", "deny", "forbidden_origin")
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":             "forbidden_origin",
			"error_description": "Origin header is not permitted by Alma MCP Gateway",
		})
		return
	}
	setCORS(w, r, allowedOrigin)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !cfg.Enabled {
		s.recordEvent("gateway.disabled", "deny", cleanPublicPath(r.URL.Path))
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":   "mcp_gateway_disabled",
			"message": "Alma MCP Gateway is disabled in Settings -> MCP.",
		})
		return
	}

	switch cleanPublicPath(r.URL.Path) {
	case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":                 issuer + "/mcp",
			"authorization_servers":    []string{issuer},
			"bearer_methods_supported": []string{"header"},
			"scopes_supported":         []string{"mcp", "ACCESS_VIEW_MANAGE_MCP_CONTENT"},
		})
	case "/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server/mcp":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                   issuer,
			"authorization_endpoint":   issuer + "/mcp/oauth/authorize",
			"token_endpoint":           issuer + "/mcp/oauth/token",
			"registration_endpoint":    issuer + "/mcp/oauth/register",
			"response_types_supported": []string{"code"},
			"grant_types_supported":    []string{"authorization_code", "refresh_token"},
			"scopes_supported":         []string{"mcp", "ACCESS_VIEW_MANAGE_MCP_CONTENT"},
			"authorization_response_iss_parameter_supported": true,
			"code_challenge_methods_supported":               []string{"S256"},
			"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_post"},
		})
	case "/mcp/oauth/register":
		s.serveOAuthRegister(w, r)
	case "/mcp/oauth/authorize":
		s.serveOAuthAuthorize(w, r)
	case "/mcp/oauth/token":
		s.serveOAuthToken(w, r)
	case "/mcp":
		tok := extractBearer(r.Header.Get("Authorization"))
		if !s.verifyBearer(tok) {
			s.recordEvent("mcp.auth", "deny", "invalid_bearer")
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, issuer))
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":             "unauthorized",
				"error_description": "Valid Bearer Access Key or OAuth 2.1 access token required",
			})
			return
		}
		s.serveMCP(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	}
}

func extractBearer(hdr string) string {
	hdr = strings.TrimSpace(hdr)
	if len(hdr) > 7 && strings.EqualFold(hdr[:7], "Bearer ") {
		return strings.TrimSpace(hdr[7:])
	}
	return ""
}

func (s *Service) serveOAuthRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client_metadata"})
		return
	}
	var req struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.RedirectURIs) == 0 {
		s.recordEvent("oauth.register", "deny", "invalid_redirect_uri")
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":             "invalid_redirect_uri",
			"error_description": "redirect_uris is required",
		})
		return
	}
	cleanURIs := make([]string, 0, len(req.RedirectURIs))
	for _, u := range req.RedirectURIs {
		u = strings.TrimSpace(u)
		if !allowedRedirectURI(u) {
			s.recordEvent("oauth.register", "deny", "invalid_redirect_uri")
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":             "invalid_redirect_uri",
				"error_description": "redirect_uri host is not allowlisted",
			})
			return
		}
		cleanURIs = append(cleanURIs, u)
	}
	cidHex, err := randomHex(12)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
		return
	}
	cid := "alma_client_" + cidHex
	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	s.ensureLoadedLocked()
	s.cfg.OAuthClients[cid] = OAuthClient{
		ClientID:     cid,
		ClientName:   strings.TrimSpace(req.ClientName),
		RedirectURIs: cleanURIs,
		CreatedAt:    now,
	}
	_ = s.saveLocked()
	s.mu.Unlock()
	s.recordEvent("oauth.register", "allow", "client_registered")

	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  cid,
		"client_name":                req.ClientName,
		"redirect_uris":              cleanURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func (s *Service) validClientRedirect(clientID, redirectURI string) bool {
	if !allowedRedirectURI(redirectURI) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	if cl, ok := s.cfg.OAuthClients[clientID]; ok {
		if slices.Contains(cl.RedirectURIs, redirectURI) {
			return true
		}
		// RFC 8252 §7.3: loopback native redirects match by scheme, hostname, and path
		// regardless of the client's ephemeral listening port.
		if isStrictLoopbackRedirect(redirectURI) {
			ru, err := url.Parse(strings.TrimSpace(redirectURI))
			if err == nil {
				for _, reg := range cl.RedirectURIs {
					if !isStrictLoopbackRedirect(reg) {
						continue
					}
					gu, err := url.Parse(strings.TrimSpace(reg))
					if err == nil && gu.Scheme == ru.Scheme && strings.EqualFold(gu.Hostname(), ru.Hostname()) && gu.Path == ru.Path {
						return true
					}
				}
			}
		}
		return false
	}
	// Unregistered/static client IDs only get strict loopback or Google first-party callbacks.
	if clientID == "" {
		return false
	}
	if isStrictLoopbackRedirect(redirectURI) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(redirectURI))
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "gemini.google.com" || host == "googleusercontent.com" || strings.HasSuffix(host, ".googleusercontent.com")
}

func (s *Service) serveOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	issuer := s.issuerBase(r, s.Config())
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		respType := q.Get("response_type")
		clientID := strings.TrimSpace(q.Get("client_id"))
		redirectURI := strings.TrimSpace(q.Get("redirect_uri"))
		state := q.Get("state")
		scope := strings.TrimSpace(q.Get("scope"))
		challenge := strings.TrimSpace(q.Get("code_challenge"))
		method := strings.TrimSpace(q.Get("code_challenge_method"))
		if method == "" {
			method = "S256"
		}
		if respType != "code" || clientID == "" || !s.validClientRedirect(clientID, redirectURI) || challenge == "" || !strings.EqualFold(method, "S256") {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":             "invalid_request",
				"error_description": "valid response_type=code, client_id, allowlisted redirect_uri, and S256 code_challenge are required",
			})
			return
		}
		s.renderAuthorizeHTML(w, clientID, redirectURI, state, challenge, scope, "")
	case http.MethodPost:
		ip := clientIP(r)
		if s.isAuthRateLimited(ip) {
			s.recordEvent("oauth.authorize", "deny", "rate_limited")
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":             "too_many_requests",
				"error_description": "too many failed authorization attempts; retry after 60 seconds",
			})
			return
		}
		if err := r.ParseForm(); err != nil {
			s.recordEvent("oauth.authorize", "deny", "invalid_request")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		clientID := strings.TrimSpace(r.FormValue("client_id"))
		redirectURI := strings.TrimSpace(r.FormValue("redirect_uri"))
		state := r.FormValue("state")
		scope := strings.TrimSpace(r.FormValue("scope"))
		challenge := strings.TrimSpace(r.FormValue("code_challenge"))
		method := strings.TrimSpace(r.FormValue("code_challenge_method"))
		if method == "" {
			method = "S256"
		}
		accessKey := strings.TrimSpace(r.FormValue("access_key"))
		if clientID == "" || !s.validClientRedirect(clientID, redirectURI) || challenge == "" || !strings.EqualFold(method, "S256") {
			s.recordEvent("oauth.authorize", "deny", "invalid_request")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		if !s.verifyAccessKey(accessKey) {
			s.recordEvent("oauth.authorize", "deny", "invalid_access_key")
			s.recordAuthFailure(ip)
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			s.renderAuthorizeHTML(w, clientID, redirectURI, state, challenge, scope, "Invalid Alma MCP Access Key.")
			return
		}
		s.clearAuthFailures(ip)
		codeHex, err := randomHex(20)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
			return
		}
		code := "alma_code_" + codeHex
		s.mu.Lock()
		s.ensureLoadedLocked()
		now := time.Now()
		for k, v := range s.authCodes {
			if now.After(v.ExpiresAt) {
				delete(s.authCodes, k)
			}
		}
		s.authCodes[code] = authCodeRecord{
			ClientID:      clientID,
			RedirectURI:   redirectURI,
			CodeChallenge: challenge,
			Scope:         scope,
			ExpiresAt:     now.Add(5 * time.Minute),
		}
		s.mu.Unlock()

		u, err := url.Parse(redirectURI)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_redirect_uri"})
			return
		}
		qv := u.Query()
		qv.Set("code", code)
		if state != "" {
			qv.Set("state", state)
		}
		qv.Set("iss", issuer)
		u.RawQuery = qv.Encode()
		s.recordEvent("oauth.authorize", "allow", "code_issued")
		http.Redirect(w, r, u.String(), http.StatusSeeOther)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
	}
}

func (s *Service) renderAuthorizeHTML(w http.ResponseWriter, clientID, redirectURI, state, challenge, scope, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")

	clientName := ""
	s.mu.Lock()
	s.ensureLoadedLocked()
	if cl, ok := s.cfg.OAuthClients[clientID]; ok {
		clientName = cl.ClientName
	}
	s.mu.Unlock()
	if clientName == "" {
		clientName = clientID
	}

	callbackTarget := redirectURI
	if u, err := url.Parse(redirectURI); err == nil && u.Scheme != "" {
		if u.Host != "" {
			callbackTarget = u.Scheme + "://" + u.Host
		} else if u.Path != "" {
			callbackTarget = u.Scheme + ":/" + strings.TrimPrefix(u.Path, "/")
		} else {
			callbackTarget = u.Scheme + ":"
		}
	}

	errBlock := ""
	if errMsg != "" {
		errBlock = `<p style="color:#dc2626;font-size:13px;margin:0 0 12px;">` + html.EscapeString(errMsg) + `</p>`
	}
	page := fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Authorize Alma MCP Gateway</title></head>
<body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;background:#0f1115;color:#f3f4f6;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:16px;box-sizing:border-box;">
<form method="POST" action="/mcp/oauth/authorize" style="background:#181b22;border:1px solid #2b303c;border-radius:12px;padding:24px;width:min(380px,100%%);box-sizing:border-box;">
<h2 style="margin:0 0 8px;font-size:18px;">Authorize Alma MCP Gateway</h2>
<p style="margin:0 0 12px;font-size:13px;color:#9ca3af;">Connecting client: <strong style="color:#f3f4f6;">%s</strong></p>
<div style="background:#1f2937;border:1px solid #374151;border-radius:8px;padding:10px 12px;margin:0 0 16px;font-size:12px;color:#d1d5db;line-height:1.5;word-break:break-all;">
Only continue if you started this connection. After approving, your browser returns to:<br>
<code style="color:#93c5fd;">%s</code>
</div>
<p style="margin:0 0 16px;font-size:13px;color:#9ca3af;">Enter your Alma MCP Access Key from Alma Settings &rarr; MCP to connect.</p>
%s
<input type="hidden" name="client_id" value="%s">
<input type="hidden" name="redirect_uri" value="%s">
<input type="hidden" name="state" value="%s">
<input type="hidden" name="code_challenge" value="%s">
<input type="hidden" name="code_challenge_method" value="S256">
<input type="hidden" name="scope" value="%s">
<input type="password" name="access_key" placeholder="alma_mcp_..." autocapitalize="none" autocorrect="off" spellcheck="false" autocomplete="off" required autofocus style="width:100%%;padding:12px;border-radius:8px;border:1px solid #374151;background:#0f1115;color:#fff;box-sizing:border-box;margin-bottom:14px;font-family:monospace;font-size:16px;">
<button type="submit" style="width:100%%;min-height:44px;font-size:15px;padding:10px;border-radius:8px;border:0;background:#3b82f6;color:#fff;font-weight:600;cursor:pointer;">Allow Connector</button>
</form></body></html>`,
		html.EscapeString(clientName),
		html.EscapeString(callbackTarget),
		errBlock,
		html.EscapeString(clientID),
		html.EscapeString(redirectURI),
		html.EscapeString(state),
		html.EscapeString(challenge),
		html.EscapeString(scope),
	)
	_, _ = io.WriteString(w, page)
}

func (s *Service) serveOAuthToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	var grantType, code, redirectURI, clientID, verifier, refreshToken string
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		var body map[string]string
		if json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		grantType = body["grant_type"]
		code = body["code"]
		redirectURI = body["redirect_uri"]
		clientID = body["client_id"]
		verifier = body["code_verifier"]
		refreshToken = body["refresh_token"]
	} else {
		if err := r.ParseForm(); err != nil {
			s.recordEvent("oauth.authorize", "deny", "invalid_request")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		grantType = r.FormValue("grant_type")
		code = r.FormValue("code")
		redirectURI = r.FormValue("redirect_uri")
		clientID = r.FormValue("client_id")
		verifier = r.FormValue("code_verifier")
		refreshToken = r.FormValue("refresh_token")
	}

	if grantType == "refresh_token" {
		if strings.TrimSpace(refreshToken) == "" {
			s.recordEvent("oauth.token", "deny", "invalid_grant")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "refresh_token is required"})
			return
		}
		h := sha256Hex(strings.TrimSpace(refreshToken))
		s.mu.Lock()
		s.ensureLoadedLocked()
		rec, ok := s.cfg.OAuthRefreshTokens[h]
		if ok {
			delete(s.cfg.OAuthRefreshTokens, h) // single-use rotation
		}
		if !ok || time.Now().Unix() >= rec.ExpiresAt || (clientID != "" && clientID != rec.ClientID) {
			_ = s.saveLocked()
			s.mu.Unlock()
			s.recordEvent("oauth.token", "deny", "invalid_grant")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "invalid or expired refresh_token"})
			return
		}
		resp, err := s.issueTokensLocked(rec.ClientID, rec.Scope)
		s.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
			return
		}
		s.recordEvent("oauth.token", "allow", "refresh_token")
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, resp)
		return
	}

	if grantType != "authorization_code" || code == "" || verifier == "" {
		s.recordEvent("oauth.token", "deny", "unsupported_grant_type")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}

	s.mu.Lock()
	s.ensureLoadedLocked()
	rec, ok := s.authCodes[code]
	delete(s.authCodes, code) // single-use
	s.mu.Unlock()

	if !ok || time.Now().After(rec.ExpiresAt) {
		s.recordEvent("oauth.token", "deny", "invalid_grant")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "expired or unknown code"})
		return
	}
	if (clientID != "" && clientID != rec.ClientID) || (redirectURI != "" && redirectURI != rec.RedirectURI) {
		s.recordEvent("oauth.token", "deny", "invalid_grant")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "client or redirect mismatch"})
		return
	}
	computed := s256Challenge(verifier)
	if subtle.ConstantTimeCompare([]byte(computed), []byte(rec.CodeChallenge)) != 1 {
		s.recordEvent("oauth.token", "deny", "invalid_grant")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "PKCE S256 verification failed"})
		return
	}

	s.mu.Lock()
	resp, err := s.issueTokensLocked(rec.ClientID, rec.Scope)
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
		return
	}
	s.recordEvent("oauth.token", "allow", "authorization_code")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}
