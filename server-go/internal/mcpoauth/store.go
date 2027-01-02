package mcpoauth

import (
	"database/sql"
	"encoding/base64"
	"math"
	"strings"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The mcp_oauth_tokens rows, as databaseService's getMCPOAuthTokenByServerId,
// saveMCPOAuthToken, updateMCPOAuthToken and deleteMCPOAuthToken keep them.
//
// Secret values are written as encryptString does: the Go server always
// runs with the headless Node server, whose safeStorage shim is never
// available, so a value is its base64 (decryptString: Buffer.from(…,
// 'base64')).

func encrypt(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// decrypt is Buffer.from(s, 'base64').toString('utf8'): both alphabets,
// other characters skipped, stopping at padding.
func decrypt(s string) string {
	var bits, n uint
	out := make([]byte, 0, len(s)*3/4)
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v byte
		switch {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			i = len(s)
			continue
		default:
			continue
		}
		bits = bits<<6 | uint(v)
		n += 6
		if n >= 8 {
			n -= 8
			out = append(out, byte(bits>>n))
			bits &= 1<<n - 1
		}
	}
	return jsonx.DecodeUTF8(out)
}

// row is the part of a token row the flow reads.
type row struct {
	clientID, clientSecret, accessToken, refreshToken, scope, codeVerifier, lastError string
	expiresAt                                                                         float64
	hasExpires                                                                        bool
}

type store struct{ db func() *sql.DB }

func text(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

// tokenKey maps a server UUID to its name: token rows are keyed by name (as
// connection-time OAuth uses), while the native UI calls
// /api/mcp-servers/:id/oauth/* with the server's UUID. Unknown keys (names,
// pending:<url>, test ids) stay unchanged.
func (s store) tokenKey(key string) string {
	if s.db == nil || s.db() == nil {
		return key
	}
	var name any
	if err := s.db().QueryRow(`SELECT name FROM mcp_servers WHERE id = ? LIMIT 1`, key).Scan(&name); err != nil {
		return key
	}
	if n := text(name); n != "" {
		return n
	}
	return key
}

// get is getMCPOAuthTokenByServerId: nil when there is none.
func (s store) get(serverID string) (*row, error) {
	var cid, cs, at, rt, sc, cv, le, exp any
	err := s.db().QueryRow(`SELECT client_id, client_secret, access_token, refresh_token, scope, code_verifier, last_error, expires_at FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, s.tokenKey(serverID)).
		Scan(&cid, &cs, &at, &rt, &sc, &cv, &le, &exp)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := &row{clientID: text(cid), clientSecret: text(cs), accessToken: text(at), refreshToken: text(rt), scope: text(sc), codeVerifier: text(cv), lastError: text(le)}
	switch e := exp.(type) {
	case int64:
		r.expiresAt, r.hasExpires = float64(e), e != 0
	case float64:
		r.expiresAt, r.hasExpires = e, e != 0
	}
	return r, nil
}

// col is one column write; a nil value writes NULL.
type col struct {
	name string
	v    any
}

// num is a JS number as better-sqlite3 binds it into an INTEGER column.
func num(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

func setClause(cols []col) (string, []any) {
	parts := make([]string, 0, len(cols)+1)
	args := make([]any, 0, len(cols)+2)
	for _, c := range cols {
		parts = append(parts, c.name+" = ?")
		args = append(args, c.v)
	}
	parts = append(parts, "updated_at = ?")
	args = append(args, dbrow.Now())
	return strings.Join(parts, ", "), args
}

// save is saveMCPOAuthToken: an update of the server's rows, or a new row.
func (s store) save(serverID string, cols []col) error {
	db := s.db()
	key := s.tokenKey(serverID)
	var one int
	err := db.QueryRow(`SELECT 1 FROM mcp_oauth_tokens WHERE server_id = ? LIMIT 1`, key).Scan(&one)
	if err == nil {
		set, args := setClause(cols)
		_, err = db.Exec(`UPDATE mcp_oauth_tokens SET `+set+` WHERE server_id = ?`, append(args, key)...)
		return err
	}
	if err != sql.ErrNoRows {
		return err
	}
	now := dbrow.Now()
	names := []string{"id", "server_id"}
	args := []any{dbrow.NewID(), key}
	for _, c := range cols {
		names = append(names, c.name)
		args = append(args, c.v)
	}
	names = append(names, "created_at", "updated_at")
	args = append(args, now, now)
	_, err = db.Exec(`INSERT INTO mcp_oauth_tokens (`+strings.Join(names, ", ")+`) VALUES (?`+strings.Repeat(", ?", len(names)-1)+`)`, args...)
	if err == nil && key != serverID {
		// Drop a legacy UUID row so a later revoke cannot resurrect it via g58's fallback.
		_, err = db.Exec(`DELETE FROM mcp_oauth_tokens WHERE server_id = ?`, serverID)
	}
	return err
}

// update is updateMCPOAuthToken: nothing when there is no row.
func (s store) update(serverID string, cols []col) error {
	set, args := setClause(cols)
	_, err := s.db().Exec(`UPDATE mcp_oauth_tokens SET `+set+` WHERE server_id = ?`, append(args, s.tokenKey(serverID))...)
	return err
}

// remove is deleteMCPOAuthToken: drop both the name row and any legacy UUID row.
func (s store) remove(serverID string) error {
	_, err := s.db().Exec(`DELETE FROM mcp_oauth_tokens WHERE server_id IN (?, ?)`, s.tokenKey(serverID), serverID)
	return err
}

// serverName is getMCPServerById(id)?.name ?? getMCPServerByName(id)?.name.
func (s store) serverName(id string) (string, bool) {
	var name any
	if err := s.db().QueryRow(`SELECT name FROM mcp_servers WHERE id = ? OR name = ? LIMIT 1`, id, id).Scan(&name); err != nil {
		return "", false
	}
	return text(name), true
}
