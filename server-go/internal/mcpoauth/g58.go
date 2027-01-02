package mcpoauth

// G58: the two connection-time OAuth calls that need no request, answered
// from mcp_oauth_tokens in Go. Every remote MCP server's connect ran
// Node's refreshTokenIfNeeded first (mcp-client.ts handleGoOAuth
// 'prepare'), and each request asked Node's provider for its access token
// ('tokens'): at launch, a remote server without a token woke Node just to
// read that it has none. Both are reads of the row (the headless
// safeStorage keeps tokens as base64); only a token to refresh runs the
// SDK's auth, which stays Node's.

import (
	"database/sql"
	"log"
	"strconv"
	"time"
)

// oauthRefreshLead is the seconds-before-expiry window used for tokens
// whose lifetime is longer than this. A shorter-lived token (IBKR's ~288s
// access token) would otherwise look "expiring soon" the moment it is
// issued, so its lead is half its lifetime instead.
const oauthRefreshLead = 300.0

func parseIssuedUnix(v any) (float64, bool) {
	s := text(v)
	if s == "" {
		return 0, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return float64(t.Unix()), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return float64(t.Unix()), true
	}
	return 0, false
}

func issuedUnix(vals ...any) (float64, bool) {
	for _, v := range vals {
		if u, ok := parseIssuedUnix(v); ok {
			return u, true
		}
	}
	return 0, false
}

// refreshLead is how many seconds before expiry a token is treated as
// expiring soon. Long-lived tokens keep the historical 300s window.
func refreshLead(expiresAt, issuedAt float64, hasIssued bool) float64 {
	if hasIssued {
		if ttl := expiresAt - issuedAt; ttl > 0 && ttl <= oauthRefreshLead {
			return ttl / 2
		}
	}
	return oauthRefreshLead
}

func tokenIssuedAt(db *sql.DB, serverID string) (float64, bool) {
	var last, upd, cre any
	err := db.QueryRow(`SELECT last_refresh_at, updated_at, created_at FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, serverID).Scan(&last, &upd, &cre)
	if err != nil {
		if err := db.QueryRow(`SELECT updated_at, created_at FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, serverID).Scan(&upd, &cre); err != nil {
			return 0, false
		}
		last = nil
	}
	return issuedUnix(last, upd, cre)
}

func tokenRefreshLead(db *sql.DB, serverID string, expiresAt float64) float64 {
	issued, ok := tokenIssuedAt(db, serverID)
	return refreshLead(expiresAt, issued, ok)
}

// tokenRow is the part of getMCPOAuthTokenByServerId refreshTokenIfNeeded
// reads; ok=false for a column type the drizzle row would carry that Go
// does not reproduce (a number for a token, text for expires_at).
func tokenRow(db *sql.DB, serverID string) (at, rt string, exp float64, ok bool, err error) {
	var a, r, e any
	err = db.QueryRow(`SELECT access_token, refresh_token, expires_at FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, serverID).Scan(&a, &r, &e)
	if err == sql.ErrNoRows {
		return "", "", 0, true, nil
	}
	if err != nil {
		return "", "", 0, false, err
	}
	str := func(v any) (string, bool) {
		switch v := v.(type) {
		case nil:
			return "", true
		case string:
			return v, true
		}
		return "", false
	}
	var okA, okR bool
	at, okA = str(a)
	rt, okR = str(r)
	switch e := e.(type) {
	case nil:
	case int64:
		exp = float64(e)
	case float64:
		exp = e
	default:
		return "", "", 0, false, nil
	}
	return at, rt, exp, okA && okR, nil
}

// PrepareState is refreshTokenIfNeeded(serverId) where it makes no
// request: "no_token", "valid", or "needs_reauth" for an expiring token
// with no refresh token, with Node's logs; "refresh" for one to refresh
// (Manager.Refresh, G163). ok=false: the row is not one Go reads the
// same way.
func PrepareState(db *sql.DB, serverID string, now time.Time) (string, bool) {
	at, rt, exp, ok, err := tokenRow(db, serverID)
	if err != nil || !ok {
		return "", false
	}
	if at == "" {
		log.Printf("[MCP OAuth:%s] No token found, authorization required", serverID)
		return "no_token", true
	}
	if exp == 0 {
		log.Printf("[MCP OAuth:%s] Token has no expiration, assuming valid", serverID)
		return "valid", true
	}
	left := exp - float64(now.Unix())
	if left > tokenRefreshLead(db, serverID, exp) {
		log.Printf("[MCP OAuth:%s] Token valid, expires in %ss", serverID, strconv.FormatFloat(left, 'f', -1, 64))
		return "valid", true
	}
	if rt != "" {
		return "refresh", true
	}
	log.Printf("[MCP OAuth:%s] Token expired or expiring soon (%ss left), attempting refresh...", serverID, strconv.FormatFloat(left, 'f', -1, 64))
	log.Printf("[MCP OAuth:%s] No refresh token available, re-authorization required", serverID)
	return "needs_reauth", true
}

// AccessToken is MCPServerOAuthProvider.tokens()?.access_token: "" when
// the row has none. ok=false for a row Go reads differently.
func AccessToken(db *sql.DB, serverID string) (string, bool) {
	at, _, _, ok, err := tokenRow(db, serverID)
	if err != nil || !ok {
		return "", false
	}
	if at == "" {
		return "", true
	}
	return decrypt(at), true
}

// HasRow is whether getMCPOAuthTokenByServerId finds a row: without one
// migrateMCPOAuthToken(serverID, …) returns false having done nothing.
// ok=false when the table cannot be read.
func HasRow(db *sql.DB, serverID string) (has, ok bool) {
	var one int
	err := db.QueryRow(`SELECT 1 FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, serverID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, true
	}
	return err == nil, err == nil
}
