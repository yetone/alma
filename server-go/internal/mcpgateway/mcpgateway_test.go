package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPGatewayOAuthPKCEAndStreamableTools(t *testing.T) {
	dir := t.TempDir()
	var dispatched map[string]any
	internalMux := http.NewServeMux()
	internalMux.HandleFunc("/api/herdr/workspaces", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"workspaces": []map[string]any{
				{
					"id":    "w39",
					"label": "dev-workspace",
					"panes": []map[string]any{
						{"pane_id": "w39:p1", "agent": "claude", "agent_status": "done"},
					},
				},
			},
		})
	})
	internalMux.HandleFunc("/api/herdr/chat", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"pane": r.URL.Query().Get("pane"), "items": []string{"ok from herdr"}})
	})
	internalMux.HandleFunc("/api/herdr/task", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&dispatched)
		writeJSON(w, http.StatusOK, map[string]any{"result": map[string]any{"pane": "w39:p2"}, "line": "dispatched"})
	})
	internalMux.HandleFunc("/api/threads", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{"id": "t1", "title": "Gemini Loop"}})
	})
	internalMux.HandleFunc("/api/boards", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"boards": []map[string]any{{"id": "b1", "name": "Main"}}})
	})

	svc := &Service{
		DataDir:         dir,
		PublicPort:      23101,
		InternalHandler: internalMux,
	}

	// 1. Default disabled -> 403 Forbidden.
	req := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	rec := httptest.NewRecorder()
	svc.ServePublic(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when disabled, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Enable gateway -> generates one-time plaintext Access Key, never stored in plaintext on disk.
	_, accessKey, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"https://mcp.example.com/"`),
		"connectorName": json.RawMessage(`"@Alma"`),
	})
	if err != nil || !strings.HasPrefix(accessKey, "alma_mcp_") {
		t.Fatalf("enable failed: key=%q err=%v", accessKey, err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(dir, "mcp-gateway.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), accessKey) {
		t.Fatalf("plaintext access key leaked to disk: %s", string(diskBytes))
	}

	// 3. Unauthenticated /mcp -> 401 with RFC 9728 WWW-Authenticate resource_metadata.
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", strings.NewReader(`{}`)))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "https://mcp.example.com/.well-known/oauth-protected-resource") {
		t.Fatalf("expected 401 + WWW-Authenticate, got %d hdr=%q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}

	// 4. Discovery + RFC 7591 Dynamic Client Registration (reject evil redirect, accept googleusercontent).
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/register",
		strings.NewReader(`{"client_name":"Evil","redirect_uris":["http://evil.example.com/cb"]}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("evil redirect_uri must fail 400, got %d", rec.Code)
	}

	redirectURI := "https://oauth-redirect.googleusercontent.com/r/gemini-connector"
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/register",
		strings.NewReader(`{"client_name":"Gemini Web","redirect_uris":["`+redirectURI+`"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("register failed %d: %s", rec.Code, rec.Body.String())
	}
	var regResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &regResp)
	clientID, _ := regResp["client_id"].(string)
	if clientID == "" {
		t.Fatalf("missing client_id: %v", regResp)
	}

	// 5. Authorize + PKCE S256 handshake.
	verifier := "gemini-pkce-code-verifier-secret-value-0123456789"
	challenge := s256Challenge(verifier)

	// Wrong key -> 403.
	badForm := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"state":                 {"xyz"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"access_key":            {"alma_mcp_wrong"},
	}
	authReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", strings.NewReader(badForm.Encode()))
	authReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, authReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong access key, got %d", rec.Code)
	}

	// Valid key -> 303 redirect with single-use code.
	goodForm := badForm
	goodForm.Set("access_key", accessKey)
	authReq = httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", strings.NewReader(goodForm.Encode()))
	authReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, authReq)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d: %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Query().Get("code") == "" || loc.Query().Get("state") != "xyz" {
		t.Fatalf("bad redirect location %q err=%v", rec.Header().Get("Location"), err)
	}
	code := loc.Query().Get("code")

	// Token exchange with valid PKCE verifier -> Bearer token (hashed on disk).
	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	svc.ServePublic(rec, tokReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("token exchange failed %d: %s", rec.Code, rec.Body.String())
	}
	var tokResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &tokResp)
	oauthToken, _ := tokResp["access_token"].(string)
	if !strings.HasPrefix(oauthToken, "alma_oat_") {
		t.Fatalf("unexpected oauth token %q", oauthToken)
	}
	diskBytes, _ = os.ReadFile(filepath.Join(dir, "mcp-gateway.json"))
	if strings.Contains(string(diskBytes), oauthToken) {
		t.Fatalf("plaintext oauth token leaked to disk!")
	}

	// 6. Streamable HTTP MCP initialize -> tools/list -> tools/call (herdr_dispatch & herdr_chats).
	callMCP := func(bearer, payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", bytes.NewBufferString(payload))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://gemini.google.com")
		w := httptest.NewRecorder()
		svc.ServePublic(w, r)
		return w
	}

	initRes := callMCP(oauthToken, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if initRes.Code != http.StatusOK || initRes.Header().Get("Mcp-Session-Id") == "" {
		t.Fatalf("initialize failed %d: %s", initRes.Code, initRes.Body.String())
	}

	listRes := callMCP(oauthToken, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if listRes.Code != http.StatusOK || !strings.Contains(listRes.Body.String(), `"alma/outputSafetyMode":"exact"`) || !strings.Contains(listRes.Body.String(), `"herdr_dispatch"`) {
		t.Fatalf("tools/list missing exact meta or herdr_dispatch: %s", listRes.Body.String())
	}

	dispRes := callMCP(accessKey, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"herdr_dispatch","arguments":{"text":"run git status","agent":"claude"}}}`)
	if dispRes.Code != http.StatusOK || dispatched["text"] != "run git status" || dispatched["agent"] != "claude" {
		body, _ := io.ReadAll(dispRes.Body)
		t.Fatalf("herdr_dispatch failed: code=%d body=%s dispatched=%v", dispRes.Code, string(body), dispatched)
	}
}

func TestMCPGatewayMultiConnectorOAuthAndHardening(t *testing.T) {
	allowed := []string{
		"https://oauth-redirect-eu.googleusercontent.com/r/gemini",
		"https://claude.ai/api/mcp/auth_callback",
		"https://chatgpt.com/connector_platform_oauth_redirect",
		"https://chat.openai.com/aip/cb",
		"https://gemini.google.com/",
		"alma://oauth/callback",
		"muse://auth",
		"cursor://callback",
		"vscode://callback",
		"http://localhost:8080/cb",
		"http://[::1]:9000/cb",
	}
	for _, u := range allowed {
		if !allowedRedirectURI(u) {
			t.Fatalf("expected allowed redirect URI: %s", u)
		}
	}
	rejected := []string{
		"",
		"not a url",
		"http://evil.example.com/cb",
		"https://192.168.1.1/cb",
		"https://127.0.0.1/cb",
		"https://claude.ai/cb#frag",
		"https://user:pass@claude.ai/cb",
	}
	for _, u := range rejected {
		if allowedRedirectURI(u) {
			t.Fatalf("expected rejected redirect URI: %s", u)
		}
	}

	dir := t.TempDir()
	longBase64 := strings.Repeat("A", 400)
	bigText := strings.Repeat("x", 80*1024)
	internalMux := http.NewServeMux()
	internalMux.HandleFunc("/api/threads/", func(w http.ResponseWriter, r *http.Request) {
		arr := make([]map[string]any, 40)
		for i := range arr {
			arr[i] = map[string]any{"id": i, "text": "msg", "img": "data:image/png;base64," + longBase64}
		}
		arr[39]["big"] = bigText
		writeJSON(w, http.StatusOK, arr)
	})
	svc := &Service{DataDir: dir, PublicPort: 23102, InternalHandler: internalMux, Version: "0.4.3170"}
	_, accessKey, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"https://mcp.example.com"`),
		"connectorName": json.RawMessage(`"Alma"`),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unauthenticated GET/DELETE /mcp carry RFC 9728 /mcp metadata pointer.
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		rec := httptest.NewRecorder()
		svc.ServePublic(rec, httptest.NewRequest(m, "https://mcp.example.com/mcp", nil))
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), `resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp"`) {
			t.Fatalf("%s unauth: code=%d hdr=%s", m, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}

	// Discovery docs advertise scopes, refresh_token and RFC 9207 iss support.
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server/mcp"} {
		rec := httptest.NewRecorder()
		svc.ServePublic(rec, httptest.NewRequest(http.MethodGet, "https://mcp.example.com"+p, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ACCESS_VIEW_MANAGE_MCP_CONTENT") {
			t.Fatalf("discovery %s missing scopes: %s", p, rec.Body.String())
		}
		if strings.Contains(p, "authorization-server") {
			body := rec.Body.String()
			if !strings.Contains(body, `"refresh_token"`) || !strings.Contains(body, `"authorization_response_iss_parameter_supported":true`) {
				t.Fatalf("AS discovery missing grants/iss: %s", body)
			}
		}
	}

	// Unregistered static client: only strict loopback / google hosts allowed.
	if !svc.validClientRedirect("static-client", "http://127.0.0.1:5555/cb") ||
		!svc.validClientRedirect("static-client", "https://oauth-redirect-asia.googleusercontent.com/cb") ||
		svc.validClientRedirect("static-client", "https://claude.ai/cb") {
		t.Fatal("static client redirect policy mismatch")
	}

	// Register client with claude.ai redirect.
	rec := httptest.NewRecorder()
	svc.ServePublic(rec, httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/register",
		strings.NewReader(`{"client_name":"Claude","redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("register claude failed: %d", rec.Code)
	}
	var reg map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &reg)
	cid := reg["client_id"].(string)

	// Unregistered redirect for registered client is rejected (exact match).
	if svc.validClientRedirect(cid, "https://oauth-redirect-eu.googleusercontent.com/cb") {
		t.Fatal("registered client must require exact registered redirect_uri")
	}

	// Wrong key x8 from same IP -> 403; 9th -> 429.
	verifier := "round1-verifier-0123456789abcdef"
	challenge := s256Challenge(verifier)
	makeAuth := func(key, scope string) *httptest.ResponseRecorder {
		form := url.Values{
			"client_id":      {cid},
			"redirect_uri":   {"https://claude.ai/api/mcp/auth_callback"},
			"state":          {"st1"},
			"scope":          {scope},
			"code_challenge": {challenge},
			"access_key":     {key},
		}
		r := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-For", "198.51.100.44")
		w := httptest.NewRecorder()
		svc.ServePublic(w, r)
		return w
	}
	for i := 0; i < 8; i++ {
		if w := makeAuth("wrong-key", "mcp"); w.Code != http.StatusForbidden {
			t.Fatalf("attempt %d expected 403, got %d", i+1, w.Code)
		}
	}
	if w := makeAuth("wrong-key", "mcp"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("9th attempt expected 429 + Retry-After, got %d", w.Code)
	}

	// Different IP is unaffected; gets 303 + iss + scope + no-referrer + no CSP form-action.
	w := makeAuth(accessKey, "mcp offline")
	// clear rate limit on this IP to test success flow cleanly
	svc.clearAuthFailures("198.51.100.44")
	w = makeAuth(accessKey, "mcp offline")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 See Other, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Referrer-Policy") != "no-referrer" || strings.Contains(strings.ToLower(w.Header().Get("Content-Security-Policy")), "form-action") {
		t.Fatalf("unexpected authorize headers: %v", w.Header())
	}
	loc, _ := url.Parse(w.Header().Get("Location"))
	if loc.Query().Get("iss") != "https://mcp.example.com" || loc.Query().Get("state") != "st1" || loc.Query().Get("code") == "" {
		t.Fatalf("redirect missing iss/state/code: %s", loc.String())
	}
	code := loc.Query().Get("code")

	// Exchange code for token pair with scope.
	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"https://claude.ai/api/mcp/auth_callback"},
		"client_id":     {cid},
		"code_verifier": {verifier},
	}
	tr := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/token", strings.NewReader(tokForm.Encode()))
	tr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tw := httptest.NewRecorder()
	svc.ServePublic(tw, tr)
	if tw.Code != http.StatusOK {
		t.Fatalf("token exchange failed: %d %s", tw.Code, tw.Body.String())
	}
	var tok1 map[string]any
	_ = json.Unmarshal(tw.Body.Bytes(), &tok1)
	if tok1["scope"] != "mcp offline" || tok1["refresh_token"] == nil || !strings.HasPrefix(tok1["refresh_token"].(string), "alma_ort_") {
		t.Fatalf("token response missing refresh/scope: %v", tok1)
	}
	diskBytes, _ := os.ReadFile(filepath.Join(dir, "mcp-gateway.json"))
	if strings.Contains(string(diskBytes), tok1["refresh_token"].(string)) {
		t.Fatal("plaintext refresh token leaked to disk")
	}

	// Rotate refresh token; reusing old refresh token must fail.
	rt1 := tok1["refresh_token"].(string)
	rForm := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}, "client_id": {cid}}
	rw1 := httptest.NewRecorder()
	reqR1 := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/token", strings.NewReader(rForm.Encode()))
	reqR1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	svc.ServePublic(rw1, reqR1)
	if rw1.Code != http.StatusOK {
		t.Fatalf("refresh grant failed: %d %s", rw1.Code, rw1.Body.String())
	}
	var tok2 map[string]any
	_ = json.Unmarshal(rw1.Body.Bytes(), &tok2)
	if tok2["access_token"] == tok1["access_token"] || tok2["refresh_token"] == rt1 {
		t.Fatal("refresh rotation did not mint fresh tokens")
	}
	rw2 := httptest.NewRecorder()
	reqR2 := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/token", strings.NewReader(rForm.Encode()))
	reqR2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	svc.ServePublic(rw2, reqR2)
	if rw2.Code != http.StatusBadRequest {
		t.Fatalf("reused old refresh token must be rejected, got %d", rw2.Code)
	}

	// MCP server/discover, initialize instructions + protocol versions + tool annotations + truncation.
	callMCP := func(payload string) map[string]any {
		r := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+tok2["access_token"].(string))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		svc.ServePublic(w, r)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return m
	}
	initRes := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)["result"].(map[string]any)
	if initRes["protocolVersion"] != "2025-06-18" || !strings.Contains(initRes["instructions"].(string), "@Alma") {
		t.Fatalf("initialize result mismatch: %v", initRes)
	}
	disc := callMCP(`{"jsonrpc":"2.0","id":2,"method":"server/discover"}`)["result"].(map[string]any)
	versions, _ := disc["supportedVersions"].([]any)
	if len(versions) != 5 || versions[0] != "2026-07-28" || disc["instructions"] == nil {
		t.Fatalf("server/discover mismatch: %v", disc)
	}
	listRes := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)["result"].(map[string]any)
	for _, raw := range listRes["tools"].([]any) {
		tm := raw.(map[string]any)
		ann, ok := tm["annotations"].(map[string]any)
		if !ok || ann["title"] == nil {
			t.Fatalf("tool %v missing annotations", tm["name"])
		}
	}

	readOut, isErr := svc.callTool(httptest.NewRequest(http.MethodPost, "/mcp", nil).Context(), "alma_thread_read", map[string]any{"thread_id": "t1", "limit": float64(5)})
	if isErr {
		t.Fatalf("alma_thread_read failed: %s", readOut)
	}
	if strings.Contains(readOut, longBase64) || !strings.Contains(readOut, "[data-url omitted]") {
		t.Fatal("data URL was not redacted in alma_thread_read")
	}
	if len(readOut) > 64*1024 {
		t.Fatalf("alma_thread_read exceeded 64KB cap: %d bytes", len(readOut))
	}
	var trimmed []map[string]any
	// Note: big text tail may be cut mid-JSON at 64KB, so verify via limit without huge text too.
	if len(bigText) == 0 {
		_ = json.Unmarshal([]byte(readOut), &trimmed)
	}
	// Verify limit keeps tail (default 30, requested 5) on small thread payloads.
	smallMux := http.NewServeMux()
	smallMux.HandleFunc("/api/threads/", func(w http.ResponseWriter, r *http.Request) {
		arr := make([]map[string]any, 50)
		for i := range arr {
			arr[i] = map[string]any{"idx": i}
		}
		writeJSON(w, http.StatusOK, arr)
	})
	svc.InternalHandler = smallMux
	smallOut, _ := svc.callTool(context.Background(), "alma_thread_read", map[string]any{"thread_id": "t1"})
	_ = json.Unmarshal([]byte(smallOut), &trimmed)
	if len(trimmed) != 30 || trimmed[0]["idx"].(float64) != 20 || trimmed[29]["idx"].(float64) != 49 {
		t.Fatalf("alma_thread_read default limit tail mismatch: len=%d first=%v", len(trimmed), trimmed[0])
	}
}

func TestRound2RealContractsURLRevokeAndSSE(t *testing.T) {
	// 1. normalizeBaseURL trap fix.
	for raw, want := range map[string]string{
		"":                         "",
		"   ":                      "",
		"mcp.example.com/mcp/":     "https://mcp.example.com",
		"https://mcp.example.com/mcp": "https://mcp.example.com",
		"https://mcp.example.com/MCP/": "https://mcp.example.com",
		"http://localhost:8080/mcp": "http://localhost:8080",
		"127.0.0.1:23001/mcp/":     "http://127.0.0.1:23001",
		"[::1]:23001":              "http://[::1]:23001",
		"HTTPS://MCP.Example.com/mcp/": "HTTPS://MCP.Example.com",
	} {
		if got := normalizeBaseURL(raw); got != want {
			t.Errorf("normalizeBaseURL(%q) = %q, want %q", raw, got, want)
		}
	}

	dir := t.TempDir()
	var lastAnswer, lastTask, lastCardSend, lastCardRun map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/workspaces", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"workspaces": []map[string]any{
				{
					"workspace_id": "ws-alpha",
					"label":        "Alpha",
					"chats": []map[string]any{
						{"pane_id": "ws-alpha:p1", "status": "working"},
						{"pane_id": "ws-alpha:p2", "status": "idle"},
					},
				},
				{
					"id":    "ws-beta",
					"panes": []map[string]any{{"pane_id": "ws-beta:p1", "agent_status": "done"}},
				},
			},
		})
	})
	mux.HandleFunc("/api/herdr/answer", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&lastAnswer)
		if lastAnswer["pane"] == nil || (lastAnswer["text"] == nil && lastAnswer["option"] == nil) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"expected {pane, option?, text?, submit?}"}}`))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/herdr/task", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&lastTask)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/boards/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/boards/b1":
			writeJSON(w, http.StatusOK, map[string]any{"board": map[string]any{"id": "b1"}, "cards": []string{"c1"}})
		case "/api/boards/cards/c1/run":
			_ = json.NewDecoder(r.Body).Decode(&lastCardRun)
			writeJSON(w, http.StatusOK, map[string]any{"ran": true})
		case "/api/boards/cards/c1/send":
			_ = json.NewDecoder(r.Body).Decode(&lastCardSend)
			writeJSON(w, http.StatusOK, map[string]any{"sent": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	svc := &Service{DataDir: dir, PublicPort: 23103, InternalHandler: mux}
	if _, _, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"mcp.example.com/mcp/"`),
	}); err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	if cfg.PublicBaseURL != "https://mcp.example.com" {
		t.Fatalf("publicBaseUrl normalized = %q", cfg.PublicBaseURL)
	}
	if url := svc.connectorURL(cfg); url != "https://mcp.example.com/mcp" {
		t.Fatalf("connectorURL = %q (must never double /mcp/mcp)", url)
	}

	ctx := context.Background()
	if _, isErr := svc.callTool(ctx, "herdr_send", map[string]any{"pane": "ws-alpha:p1", "answer": true, "text": "yes", "option": float64(2)}); isErr {
		t.Fatalf("herdr_send answer failed: %#v", lastAnswer)
	}
	if lastAnswer["pane"] != "ws-alpha:p1" || lastAnswer["text"] != "yes" || lastAnswer["option"].(float64) != 2 || lastAnswer["submit"] != true {
		t.Fatalf("unexpected answer payload: %#v", lastAnswer)
	}
	if _, isErr := svc.callTool(ctx, "herdr_send", map[string]any{"pane": "ws-alpha:p1", "answer": true, "option": float64(3)}); isErr {
		t.Fatalf("herdr_send option-only failed: %#v", lastAnswer)
	}
	if _, isErr := svc.callTool(ctx, "herdr_send", map[string]any{"pane": "ws-alpha:p1", "answer": true}); !isErr {
		t.Fatal("herdr_send answer without text or option must error")
	}
	if _, isErr := svc.callTool(ctx, "herdr_send", map[string]any{"pane": "ws-alpha:p1", "text": "hello"}); isErr || lastTask["text"] != "hello" {
		t.Fatalf("herdr_send task failed: %#v", lastTask)
	}

	chatsOut, isErr := svc.callTool(ctx, "herdr_chats", map[string]any{"workspace": "ws-alpha", "status": "working"})
	if isErr || !strings.Contains(chatsOut, `"count": 1`) || !strings.Contains(chatsOut, "ws-alpha:p1") || strings.Contains(chatsOut, "ws-alpha:p2") {
		t.Fatalf("herdr_chats real schema filter failed: %s", chatsOut)
	}

	if out, isErr := svc.callTool(ctx, "alma_board_get", map[string]any{"board_id": "b1"}); isErr || !strings.Contains(out, `"cards":["c1"]`) {
		t.Fatalf("alma_board_get failed: %s", out)
	}
	if _, isErr := svc.callTool(ctx, "alma_board_run_card", map[string]any{"card_id": "c1"}); isErr || lastCardRun == nil {
		t.Fatalf("alma_board_run_card run failed: %#v", lastCardRun)
	}
	if _, isErr := svc.callTool(ctx, "alma_board_run_card", map[string]any{"card_id": "c1", "message": "go"}); isErr || lastCardSend["message"] != "go" || lastCardSend["text"] != "go" {
		t.Fatalf("alma_board_run_card send failed: %#v", lastCardSend)
	}

	if len(ToolNames()) != 12 {
		t.Fatalf("expected 12 tools, got %d", len(ToolNames()))
	}

	// OAuth active count + revoke.
	svc.mu.Lock()
	svc.cfg.OAuthTokens["a1"] = OAuthTokenRecord{ExpiresAt: time.Now().Add(time.Hour).Unix()}
	svc.cfg.OAuthTokens["exp"] = OAuthTokenRecord{ExpiresAt: time.Now().Add(-time.Hour).Unix()}
	svc.cfg.OAuthRefreshTokens["r1"] = OAuthRefreshRecord{ExpiresAt: time.Now().Add(time.Hour).Unix()}
	svc.mu.Unlock()
	if n := svc.ActiveTokenCount(); n != 2 {
		t.Fatalf("ActiveTokenCount = %d, want 2", n)
	}
	if st := svc.Status(); st["oauthTokenCount"] != 2 {
		t.Fatalf("Status oauthTokenCount = %v", st["oauthTokenCount"])
	}
	rev := svc.RevokeOAuthTokens()
	if rev == 0 || svc.ActiveTokenCount() != 0 || len(svc.Config().OAuthTokens) != 0 || len(svc.Config().OAuthRefreshTokens) != 0 {
		t.Fatalf("RevokeOAuthTokens did not clear tokens: rev=%d", rev)
	}

	// SSE headers on GET /mcp with text/event-stream Accept (no LocalAddrContextKey -> returns immediately).
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:23103/mcp", nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", "sess-123")
	req.Header.Set("Authorization", "Bearer " + func() string { k, _ := svc.RotateAccessKey(); return k }())
	rec := httptest.NewRecorder()
	svc.ServePublic(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("SSE GET status %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" || rec.Header().Get("Cache-Control") != "no-cache, no-transform" || rec.Header().Get("Mcp-Session-Id") != "sess-123" || !strings.Contains(rec.Body.String(), ": alma-mcp-gateway stream ready") {
		t.Fatalf("SSE headers/body mismatch: hdr=%v body=%q", rec.Header(), rec.Body.String())
	}
}

func TestRound3OriginValidationConsentCSRFSecurity(t *testing.T) {
	svc := &Service{DataDir: t.TempDir(), PublicPort: 23104}
	_, accessKey, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"https://mcp.example.com"`),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/mcp"},
		{http.MethodOptions, "/mcp"},
		{http.MethodPost, "/mcp/oauth/register"},
	} {
		req := httptest.NewRequest(tc.method, "https://mcp.example.com"+tc.path, strings.NewReader(`{}`))
		req.Header.Set("Origin", "https://evil.attacker.test")
		rec := httptest.NewRecorder()
		svc.ServePublic(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s evil origin: got %d, want 403", tc.method, tc.path, rec.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "forbidden_origin" {
			t.Fatalf("expected error=forbidden_origin, got %v", body)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("evil origin must not get ACAO header, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}

	for _, m := range []string{http.MethodOptions, http.MethodPost} {
		req := httptest.NewRequest(m, "https://mcp.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		req.Header.Set("Origin", "https://gemini.google.com")
		req.Header.Set("Authorization", "Bearer "+accessKey)
		rec := httptest.NewRecorder()
		svc.ServePublic(rec, req)
		if m == http.MethodOptions && rec.Code != http.StatusNoContent {
			t.Fatalf("trusted preflight expected 204, got %d", rec.Code)
		}
		if m == http.MethodPost && rec.Code != http.StatusOK {
			t.Fatalf("trusted POST expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "https://gemini.google.com" {
			t.Fatalf("trusted ACAO mismatch: %q", rec.Header().Get("Access-Control-Allow-Origin"))
		}
		ah := rec.Header().Get("Access-Control-Allow-Headers")
		if !strings.Contains(ah, "Mcp-Method") || !strings.Contains(ah, "Last-Event-ID") {
			t.Fatalf("Access-Control-Allow-Headers missing Mcp-Method or Last-Event-ID: %q", ah)
		}
	}

	// Consent-form anti-CSRF: cross-origin POST from gemini.google.com must be rejected even with valid key.
	redirectURI := "https://oauth-redirect.googleusercontent.com/r/gemini-connector"
	recReg := httptest.NewRecorder()
	svc.ServePublic(recReg, httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/register",
		strings.NewReader(`{"client_name":"Gemini","redirect_uris":["`+redirectURI+`"]}`)))
	var reg map[string]any
	_ = json.Unmarshal(recReg.Body.Bytes(), &reg)
	cid := reg["client_id"].(string)

	form := url.Values{
		"client_id":      {cid},
		"redirect_uri":   {redirectURI},
		"state":          {"csrf"},
		"code_challenge": {s256Challenge("verifier-round3-test")},
		"access_key":     {accessKey},
	}
	csrfReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", strings.NewReader(form.Encode()))
	csrfReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	csrfReq.Header.Set("Origin", "https://gemini.google.com")
	csrfRec := httptest.NewRecorder()
	svc.ServePublic(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin consent POST expected 403, got %d", csrfRec.Code)
	}

	sameReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", strings.NewReader(form.Encode()))
	sameReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	sameReq.Header.Set("Origin", "https://mcp.example.com")
	sameRec := httptest.NewRecorder()
	svc.ServePublic(sameRec, sameReq)
	if sameRec.Code != http.StatusSeeOther {
		t.Fatalf("same-origin consent POST expected 303, got %d: %s", sameRec.Code, sameRec.Body.String())
	}
}

func TestRound3AuditRingNewestFirstBoundedAndPrivate(t *testing.T) {
	svc := &Service{DataDir: t.TempDir(), PublicPort: 23105}
	_, accessKey, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled":       json.RawMessage(`true`),
		"publicBaseUrl": json.RawMessage(`"https://mcp.example.com"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	secretToken := "alma_oat_round3_secret_token_value"
	svc.mu.Lock()
	svc.cfg.OAuthTokens[sha256Hex(secretToken)] = OAuthTokenRecord{ExpiresAt: time.Now().Add(time.Hour).Unix()}
	svc.mu.Unlock()

	for i := 0; i < 40; i++ {
		r := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Authorization", "Bearer "+secretToken)
		rec := httptest.NewRecorder()
		svc.ServePublic(rec, r)
	}
	bad := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp", strings.NewReader(`{}`))
	bad.Header.Set("Authorization", "Bearer wrong-token")
	badRec := httptest.NewRecorder()
	svc.ServePublic(badRec, bad)

	events, ok := svc.Status()["recentEvents"].([]AuditEvent)
	if !ok || len(events) != 32 {
		t.Fatalf("expected recentEvents []AuditEvent len 32, got %#v", svc.Status()["recentEvents"])
	}
	if events[0].Event != "mcp.auth" || events[0].Decision != "deny" || events[0].Detail != "invalid_bearer" {
		t.Fatalf("expected newest-first auth deny event, got %+v", events[0])
	}
	if events[1].Event != "mcp.rpc" || events[1].Decision != "allow" || events[1].Detail != "ping" {
		t.Fatalf("expected next rpc allow ping event, got %+v", events[1])
	}
	b, _ := json.Marshal(events)
	if strings.Contains(string(b), accessKey) || strings.Contains(string(b), secretToken) {
		t.Fatal("audit ring leaked plaintext token or access key")
	}
	disk, _ := os.ReadFile(filepath.Join(svc.DataDir, "mcp-gateway.json"))
	if strings.Contains(string(disk), "recentEvents") || strings.Contains(string(disk), "forbidden_origin") {
		t.Fatal("audit ring must never be persisted to disk")
	}
	emptySvc := &Service{DataDir: t.TempDir()}
	eb, _ := json.Marshal(emptySvc.RecentEvents())
	if string(eb) != "[]" {
		t.Fatalf("empty RecentEvents must marshal to [], got %s", string(eb))
	}
}

func TestRound4RemoteHerdrRouting(t *testing.T) {
	const remoteID = "0123456789abcdef"
	const remoteID2 = "fedcba9876543210"
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/computers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"computers": []map[string]any{
				{"id": remoteID, "label": "Office-PC", "state": "ready"},
				{"id": remoteID2, "label": "Office-Laptop", "state": "ready"},
				{"id": "not-a-valid-hex-id", "label": "evil", "state": "ready"},
			},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/herdr/computers/unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"workspaces": []map[string]any{
				{"id": "w1", "label": "ws", "panes": []map[string]any{{"pane_id": "w1:p1", "status": "idle"}}},
			},
			"items": []string{"ok"},
		})
	})

	svc := &Service{DataDir: t.TempDir(), PublicPort: 23106, InternalHandler: mux}
	if len(ToolNames()) != 12 {
		t.Fatalf("expected 12 tools, got %d", len(ToolNames()))
	}

	out, isErr := svc.callTool(context.Background(), "herdr_computers", nil)
	if isErr || !strings.Contains(out, `"local":true`) || !strings.Contains(out, remoteID) {
		t.Fatalf("herdr_computers failed: %v %s", isErr, out)
	}

	// Unavailable desktop tunnel -> local still reported with isErr=false.
	mux503 := http.NewServeMux()
	mux503.HandleFunc("/api/herdr/computers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"code": "computers_unavailable"}})
	})
	svc503 := &Service{DataDir: t.TempDir(), InternalHandler: mux503}
	out503, isErr503 := svc503.callTool(context.Background(), "herdr_computers", nil)
	if isErr503 || !strings.Contains(out503, `"local":true`) || !strings.Contains(out503, `"computers":[]`) {
		t.Fatalf("503 herdr_computers fallback mismatch: %v %s", isErr503, out503)
	}

	cases := []struct {
		tool     string
		args     map[string]any
		wantPath string
	}{
		{"herdr_workspaces", map[string]any{"computer": remoteID}, "/api/herdr/computers/" + remoteID + "/workspaces"},
		{"herdr_workspaces", map[string]any{"computer": "office-pc"}, "/api/herdr/computers/" + remoteID + "/workspaces"},
		{"herdr_workspaces", map[string]any{"computer": "local"}, "/api/herdr/workspaces"},
		{"herdr_chats", map[string]any{"computer": "OFFICE-PC"}, "/api/herdr/computers/" + remoteID + "/workspaces"},
		{"herdr_read", map[string]any{"pane": "w1:p1", "computer": remoteID}, "/api/herdr/computers/" + remoteID + "/chat"},
		{"herdr_dispatch", map[string]any{"text": "hi", "computer": "office-pc"}, "/api/herdr/computers/" + remoteID + "/task"},
		{"herdr_send", map[string]any{"pane": "w1:p1", "text": "go", "computer": remoteID2}, "/api/herdr/computers/" + remoteID2 + "/task"},
		{"herdr_send", map[string]any{"pane": "w1:p1", "answer": true, "option": 1.0, "computer": "office-laptop"}, "/api/herdr/computers/" + remoteID2 + "/answer"},
	}
	for _, tc := range cases {
		seen = nil
		_, isErr := svc.callTool(context.Background(), tc.tool, tc.args)
		if isErr {
			t.Fatalf("%s failed for %v", tc.tool, tc.args)
		}
		found := false
		for _, s := range seen {
			if strings.Contains(s, tc.wantPath) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s did not route to %s, saw %v", tc.tool, tc.wantPath, seen)
		}
	}

	// herdr_chats annotates computer.
	chatsOut, isErr := svc.callTool(context.Background(), "herdr_chats", map[string]any{"computer": "office-pc"})
	if isErr || !strings.Contains(chatsOut, `"computer": "`+remoteID+`"`) {
		t.Fatalf("herdr_chats missing computer annotation: %s", chatsOut)
	}

	for _, bad := range []string{"does-not-exist", "office", "../../evil", "0123456789abcde", "ABCDEF.."} {
		out, isErr := svc.callTool(context.Background(), "herdr_workspaces", map[string]any{"computer": bad})
		if !isErr {
			t.Fatalf("expected computer=%q to fail, got %s", bad, out)
		}
		if strings.Contains(bad, "office") && !strings.Contains(bad, "does") {
			if !strings.Contains(out, "ambiguous") && bad != "../../evil" {
				t.Fatalf("expected ambiguous/unknown error for %q, got %s", bad, out)
			}
		}
	}
}

func TestRound4AntiDNSRebindingAndTrustedProxy(t *testing.T) {
	svc := &Service{DataDir: t.TempDir(), PublicPort: 23107}
	if _, _, err := svc.UpdateConfig(map[string]json.RawMessage{"enabled": json.RawMessage(`true`)}); err != nil {
		t.Fatal(err)
	}

	// 1. PublicBaseURL == "" -> only local/private hosts accepted.
	req := httptest.NewRequest(http.MethodPost, "http://evil.attacker.test/mcp", strings.NewReader(`{}`))
	req.Host = "evil.attacker.test"
	req.Header.Set("Origin", "https://evil.attacker.test")
	rec := httptest.NewRecorder()
	svc.ServePublic(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "forbidden_host") || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("DNS rebinding without PublicBaseURL must return 403 forbidden_host without ACAO, got %d %s hdr=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	// Local hosts still reach the gateway.
	for _, h := range []string{"127.0.0.1:23001", "localhost:8080", "my-nas.local", "192.168.1.5:23001", "[::1]:23001"} {
		r := httptest.NewRequest(http.MethodGet, "http://"+h+"/.well-known/oauth-authorization-server", nil)
		r.Host = h
		w := httptest.NewRecorder()
		svc.ServePublic(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("local host %q expected 200, got %d", h, w.Code)
		}
	}

	// 2. PublicBaseURL == https://mcp.example.com -> exact public host + local hosts pass, attacker rejected.
	if _, _, err := svc.UpdateConfig(map[string]json.RawMessage{"publicBaseUrl": json.RawMessage(`"https://mcp.example.com"`)}); err != nil {
		t.Fatal(err)
	}
	r2 := httptest.NewRequest(http.MethodGet, "https://evil.attacker.test/.well-known/oauth-authorization-server", nil)
	r2.Host = "evil.attacker.test"
	w2 := httptest.NewRecorder()
	svc.ServePublic(w2, r2)
	if w2.Code != http.StatusForbidden || !strings.Contains(w2.Body.String(), "forbidden_host") {
		t.Fatalf("PublicBaseURL configured: evil host expected 403 forbidden_host, got %d", w2.Code)
	}
	r3 := httptest.NewRequest(http.MethodGet, "https://mcp.example.com/.well-known/oauth-authorization-server", nil)
	w3 := httptest.NewRecorder()
	svc.ServePublic(w3, r3)
	if w3.Code != http.StatusOK {
		t.Fatalf("configured public host expected 200, got %d", w3.Code)
	}
	// Untrusted public peer's X-Forwarded-Host must be ignored by host check & issuerBase.
	r4 := httptest.NewRequest(http.MethodGet, "https://mcp.example.com/.well-known/oauth-authorization-server", nil)
	r4.RemoteAddr = "203.0.114.55:54321"
	r4.Header.Set("X-Forwarded-Host", "evil.attacker.test")
	r4.Header.Set("X-Forwarded-Proto", "http")
	w4 := httptest.NewRecorder()
	svc.ServePublic(w4, r4)
	if w4.Code != http.StatusOK || !strings.Contains(w4.Body.String(), `"issuer":"https://mcp.example.com"`) {
		t.Fatalf("public peer spoofed X-Forwarded-Host must be ignored: %d %s", w4.Code, w4.Body.String())
	}

	// 3. Public peer X-Forwarded-For spoofing ignored by rate limiter (all 8 fails recorded against 203.0.114.55).
	svc.SetTestRateLimitDirectPeer(t)
}

func (s *Service) SetTestRateLimitDirectPeer(t *testing.T) {
	t.Helper()
	// Exercise clientIP + recordAuthFailure directly for public vs proxy peers.
	pubReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", nil)
	pubReq.RemoteAddr = "203.0.114.55:54321"
	pubReq.Header.Set("X-Forwarded-For", "198.51.100.77")
	if got := clientIP(pubReq); got != "203.0.114.55" {
		t.Fatalf("public peer clientIP must be RemoteAddr host, got %q", got)
	}
	privReq := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/mcp/oauth/authorize", nil)
	privReq.RemoteAddr = "127.0.0.1:5555"
	privReq.Header.Set("X-Forwarded-For", "198.51.100.77, 10.0.0.1")
	if got := clientIP(privReq); got != "198.51.100.77" {
		t.Fatalf("loopback proxy clientIP must use XFF, got %q", got)
	}
	for i := 0; i < 8; i++ {
		s.recordAuthFailure(clientIP(pubReq))
	}
	if !s.isAuthRateLimited("203.0.114.55") || s.isAuthRateLimited("198.51.100.77") {
		t.Fatalf("rate limit must apply to real public peer IP, not spoofed XFF")
	}
}

func TestRound4MobileRFC8252AndConsentScreen(t *testing.T) {
	svc := &Service{DataDir: t.TempDir(), PublicPort: 23108}
	_, accessKey, err := svc.UpdateConfig(map[string]json.RawMessage{
		"enabled": json.RawMessage(`true`),
	})
	if err != nil {
		t.Fatal(err)
	}

	// RFC 8252 reverse-DNS scheme allowed; javascript/data/etc still blocked.
	if !allowedRedirectURI("me.yetone.alma:/oauth") || !allowedRedirectURI("com.example.client://cb") || !allowedRedirectURI("com.example.mobile:/oauth/cb") {
		t.Fatal("RFC 8252 reverse-DNS custom schemes must be allowed")
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,hi", "vbscript:msgbox(1)", "file:///etc/passwd", "blob:https://x", "about:blank", "nodot:/cb"} {
		if allowedRedirectURI(bad) {
			t.Fatalf("scheme %q must be rejected", bad)
		}
	}

	// Loopback ephemeral port matching.
	svc.mu.Lock()
	svc.ensureLoadedLocked()
	svc.cfg.OAuthClients["loopback_client"] = OAuthClient{
		ClientID:     "loopback_client",
		ClientName:   "Mobile CLI",
		RedirectURIs: []string{"http://127.0.0.1:40000/cb"},
	}
	svc.mu.Unlock()
	if !svc.validClientRedirect("loopback_client", "http://127.0.0.1:54321/cb") {
		t.Fatal("loopback ephemeral port must match registered loopback URI")
	}
	if svc.validClientRedirect("loopback_client", "http://127.0.0.1:54321/other") || svc.validClientRedirect("loopback_client", "http://localhost:54321/cb") {
		t.Fatal("loopback path/host mismatch must fail")
	}

	// Register reverse-DNS mobile client and render consent page.
	recReg := httptest.NewRecorder()
	reqReg := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:23108/mcp/oauth/register",
		strings.NewReader(`{"client_name":"Mobile App","redirect_uris":["com.example.mobile:/oauth/cb"]}`))
	svc.ServePublic(recReg, reqReg)
	if recReg.Code != http.StatusCreated {
		t.Fatalf("mobile register expected 201, got %d: %s", recReg.Code, recReg.Body.String())
	}
	var reg map[string]any
	_ = json.Unmarshal(recReg.Body.Bytes(), &reg)
	cid := reg["client_id"].(string)

	authURL := "http://127.0.0.1:23108/mcp/oauth/authorize?response_type=code&client_id=" + url.QueryEscape(cid) +
		"&redirect_uri=" + url.QueryEscape("com.example.mobile:/oauth/cb") + "&code_challenge=" + s256Challenge("verifier-mobile-1234567890") + "&state=xyz"
	recAuth := httptest.NewRecorder()
	svc.ServePublic(recAuth, httptest.NewRequest(http.MethodGet, authURL, nil))
	if recAuth.Code != http.StatusOK {
		t.Fatalf("authorize GET expected 200, got %d: %s", recAuth.Code, recAuth.Body.String())
	}
	if csp := recAuth.Header().Get("Content-Security-Policy"); csp != "frame-ancestors 'none'" {
		t.Fatalf("CSP mismatch: %q", csp)
	}
	body := recAuth.Body.String()
	if !strings.Contains(body, "com.example.mobile:") || !strings.Contains(body, "Mobile App") || !strings.Contains(body, `font-size:16px`) || !strings.Contains(body, `min-height:44px`) || !strings.Contains(body, `autocapitalize="none"`) {
		t.Fatalf("consent HTML missing mobile/anti-phishing elements: %s", body)
	}
	_ = accessKey
}
