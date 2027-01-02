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

// tokenRow is the part of getMCPOAuthTokenByServerId refreshTokenIfNeeded
// reads; ok=false for a column type the drizzle row would carry that Go
// does not reproduce (a number for a token, text for expires_at).
func tokenRow(db *sql.DB, serverID string) (at, rt string, exp float64, ok bool, err error) {
	var a, r, e any
	const query = `SELECT access_token, refresh_token, expires_at FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`
	err = db.QueryRow(query, serverID).Scan(&a, &r, &e)
	if err == sql.ErrNoRows {
		// Older UI-started flows wrote the row under the server's UUID; the
		// connection passes its name. Fall back without migrating the row.
		// A missing mcp_servers table (unit tests) just means no legacy row.
		if db.QueryRow(`SELECT access_token, refresh_token, expires_at FROM mcp_oauth_tokens WHERE server_id = (SELECT id FROM mcp_servers WHERE name = ? LIMIT 1) LIMIT 1`, serverID).Scan(&a, &r, &e) != nil {
			return "", "", 0, true, nil
		}
		err = nil
	}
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
	if left > 300 {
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
