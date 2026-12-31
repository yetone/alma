package pixauth

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/yetone/alma/server-go/internal/router"
)

func startMockSMTP(t *testing.T) (addr string, lastBody func() string, lastHelo func() string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	var body string
	var helo string
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				_, _ = c.Write([]byte("220 mock SMTP ready\r\n"))
				inData := false
				var buf strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if strings.TrimRight(line, "\r\n") == "." {
							mu.Lock()
							body = buf.String()
							mu.Unlock()
							buf.Reset()
							inData = false
							_, _ = c.Write([]byte("250 OK\r\n"))
						} else {
							buf.WriteString(line)
						}
						continue
					}
					up := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						parts := strings.Fields(strings.TrimSpace(line))
						if len(parts) >= 2 {
							mu.Lock()
							helo = parts[1]
							mu.Unlock()
						}
						_, _ = c.Write([]byte("250-mock\r\n250 OK\r\n"))
					case strings.HasPrefix(up, "MAIL FROM"), strings.HasPrefix(up, "RCPT TO"):
						_, _ = c.Write([]byte("250 OK\r\n"))
					case strings.HasPrefix(up, "DATA"):
						inData = true
						_, _ = c.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
					case strings.HasPrefix(up, "QUIT"):
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 OK\r\n"))
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String(), func() string {
			mu.Lock()
			defer mu.Unlock()
			return body
		}, func() string {
			mu.Lock()
			defer mu.Unlock()
			return helo
		}
}

func TestPixAuthSMTPAllowlistOTPAndSessions(t *testing.T) {
	smtpAddr, lastBody, lastHelo := startMockSMTP(t)
	_, portStr, _ := net.SplitHostPort(smtpAddr)
	port := 0
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "smtp.json")
	cfgBytes, _ := json.Marshal(map[string]any{
		"host":          "127.0.0.1",
		"port":          port,
		"tlsMode":       "none",
		"fromEmail":     "noreply@example.com",
		"fromName":      "Pix",
		"allowedEmails": []string{"noreply@example.com"},
	})
	if err := os.WriteFile(cfgPath, cfgBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite3", filepath.Join(tmp, "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewService(Config{
		DB:         func() *sql.DB { return db },
		ConfigPath: cfgPath,
		RequireEnv: true,
		SendFunc: func(ctx context.Context, cfg SMTPConfig, to, code string) error {
			return SendOTPEmail(ctx, cfg, to, code)
		},
	})

	reg := router.New("")
	Register(reg, svc)
	do := func(method, path string, body any, tok string) (int, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set(HeaderSession, tok)
		}
		rt := reg.Lookup(req)
		if rt == nil {
			t.Fatalf("no route for %s %s", method, path)
		}
		rec := httptest.NewRecorder()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(req.Body)
		_ = rt.Handler(rec, req, buf.Bytes(), body != nil)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Non-allowlisted email rejected with 403.
	if code, _ := do("POST", "/api/auth/send-code", map[string]any{"email": "stranger@example.com"}, ""); code != 403 {
		t.Fatalf("expected 403 for non-allowlisted email, got %d", code)
	}

	// Allowlisted email sends real SMTP OTP message.
	if code, out := do("POST", "/api/auth/send-code", map[string]any{"email": "noreply@example.com"}, ""); code != 200 {
		t.Fatalf("send-code failed: %d %v", code, out)
	}
	if got := lastHelo(); got != "example.com" {
		t.Fatalf("expected EHLO domain example.com, got %q", got)
	}
	rawMsg := lastBody()
	for _, want := range []string{
		"Message-ID: <pix-",
		"@example.com>",
		"From: Pix <noreply@example.com>",
		"To: noreply@example.com",
		"Auto-Submitted: auto-generated",
		"Content-Transfer-Encoding: quoted-printable",
		`boundary="pix-alt-`,
	} {
		if !strings.Contains(rawMsg, want) {
			t.Fatalf("expected message to contain %q, got:\n%s", want, rawMsg)
		}
	}
	for _, forbid := range []string{
		"=?UTF-8?B?UGl4?=",
		"pix-otp-boundary-2026",
	} {
		if strings.Contains(rawMsg, forbid) {
			t.Fatalf("expected message NOT to contain %q, got:\n%s", forbid, rawMsg)
		}
	}
	re := regexp.MustCompile(`\b(\d{6})\b`)
	m := re.FindStringSubmatch(rawMsg)
	if len(m) < 2 {
		t.Fatalf("expected 6-digit OTP in SMTP message: %q", rawMsg)
	}
	otp := m[1]
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(rawMsg)))
	if err != nil || !strings.Contains(string(decoded), otp) {
		t.Fatalf("expected decoded quoted-printable message to contain OTP %s (err=%v)", otp, err)
	}

	// Resend inside 60s cooldown returns 429.
	if code, _ := do("POST", "/api/auth/send-code", map[string]any{"email": "noreply@example.com"}, ""); code != 429 {
		t.Fatalf("expected 429 cooldown, got %d", code)
	}

	// Wrong code increments attempts and returns 401.
	if code, _ := do("POST", "/api/auth/verify-code", map[string]any{"email": "noreply@example.com", "code": "000000"}, ""); code != 401 {
		t.Fatalf("expected 401 wrong code, got %d", code)
	}

	// Correct code issues session token.
	code, out := do("POST", "/api/auth/verify-code", map[string]any{"email": "noreply@example.com", "code": otp, "deviceName": "Work Mac"}, "")
	if code != 200 {
		t.Fatalf("verify-code failed: %d %v", code, out)
	}
	tok, _ := out["token"].(string)
	if !strings.HasPrefix(tok, "pix_") {
		t.Fatalf("expected pix_ token, got %q", tok)
	}

	// /api/auth/me works with token and updates display name.
	if c, _ := do("GET", "/api/auth/me", nil, tok); c != 200 {
		t.Fatalf("expected 200 /api/auth/me, got %d", c)
	}
	if c, up := do("PUT", "/api/auth/me", map[string]any{"displayName": "Alice"}, tok); c != 200 || up["account"].(map[string]any)["displayName"] != "Alice" {
		t.Fatalf("update displayName failed: %d %v", c, up)
	}

	// Enforcement: client role enforced, internal loopback bypassed.
	clientReq := httptest.NewRequest("GET", "/api/bots", nil)
	clientReq.Header.Set("X-Alma-Client-Role", "client")
	if !svc.ShouldEnforceOnRequest(clientReq) {
		t.Fatal("expected ShouldEnforceOnRequest true for client role")
	}
	internalReq := httptest.NewRequest("GET", "/api/bots", nil)
	if svc.ShouldEnforceOnRequest(internalReq) {
		t.Fatal("expected ShouldEnforceOnRequest false for internal loopback")
	}

	// Logout revokes token.
	if c, _ := do("POST", "/api/auth/logout", map[string]any{}, tok); c != 200 {
		t.Fatalf("logout failed: %d", c)
	}
	if c, _ := do("GET", "/api/auth/me", nil, tok); c != 401 {
		t.Fatalf("expected 401 after logout, got %d", c)
	}
}

func TestPixAuthRolesAdminRoutesAndInstantAllowlistRevocation(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "smtp.json")
	writeCfg := func(allowed, admins []string) {
		raw, _ := json.Marshal(map[string]any{
			"host":          "127.0.0.1",
			"port":          2525,
			"tlsMode":       "none",
			"fromEmail":     "noreply@example.com",
			"fromName":      "Pix",
			"allowedEmails": allowed,
			"adminEmails":   admins,
		})
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeCfg([]string{"admin@example.com", "alice@example.com"}, []string{"admin@example.com"})

	db, err := sql.Open("sqlite3", filepath.Join(tmp, "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	lastCode := ""
	svc := NewService(Config{
		DB:         func() *sql.DB { return db },
		ConfigPath: cfgPath,
		RequireEnv: true,
		SendFunc: func(_ context.Context, _ SMTPConfig, _, code string) error {
			lastCode = code
			return nil
		},
	})
	if svc.PrimaryAdminEmail() != "admin@example.com" {
		t.Fatalf("unexpected primary admin: %q", svc.PrimaryAdminEmail())
	}

	reg := router.New("")
	Register(reg, svc)
	do := func(method, path string, body any, tok string) (int, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set(HeaderSession, tok)
		}
		rt := reg.Lookup(req)
		if rt == nil {
			t.Fatalf("no route for %s %s", method, path)
		}
		rec := httptest.NewRecorder()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(req.Body)
		_ = rt.Handler(rec, req, buf.Bytes(), body != nil)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	login := func(email string) (string, string) {
		if c, out := do("POST", "/api/auth/send-code", map[string]any{"email": email}, ""); c != 200 {
			t.Fatalf("send-code %s: %d %v", email, c, out)
		}
		c, out := do("POST", "/api/auth/verify-code", map[string]any{"email": email, "code": lastCode}, "")
		if c != 200 {
			t.Fatalf("verify-code %s: %d %v", email, c, out)
		}
		acc := out["account"].(map[string]any)
		return out["token"].(string), acc["role"].(string)
	}

	adminTok, adminRole := login("admin@example.com")
	if adminRole != "admin" {
		t.Fatalf("expected admin role, got %q", adminRole)
	}
	aliceTok, aliceRole := login("alice@example.com")
	if aliceRole != "member" {
		t.Fatalf("expected member role, got %q", aliceRole)
	}

	// Member cannot access admin account routes.
	if c, _ := do("GET", "/api/auth/admin/accounts", nil, aliceTok); c != 403 {
		t.Fatalf("expected 403 for member admin/accounts, got %d", c)
	}
	if c, out := do("GET", "/api/auth/admin/accounts", nil, adminTok); c != 200 || len(out["accounts"].([]any)) != 2 {
		t.Fatalf("expected 2 accounts for admin, got %d %v", c, out)
	}

	// Admin revoke logs Alice out immediately.
	if c, out := do("POST", "/api/auth/admin/revoke", map[string]any{"email": "alice@example.com"}, adminTok); c != 200 {
		t.Fatalf("admin revoke failed: %d %v", c, out)
	}
	if c, _ := do("GET", "/api/auth/me", nil, aliceTok); c != 401 {
		t.Fatalf("expected 401 after admin revoke, got %d", c)
	}

	// Re-login Alice and remove her from allowedEmails -> instant session invalidation.
	_, _ = db.Exec(`DELETE FROM pix_auth_codes WHERE email = ?`, "alice@example.com")
	aliceTok2, _ := login("alice@example.com")
	if c, _ := do("GET", "/api/auth/me", nil, aliceTok2); c != 200 {
		t.Fatalf("expected 200 before removal, got %d", c)
	}
	// Rewrite with a different file size to guarantee hot-reload invalidates cache regardless of fs mtime granularity.
	writeCfg([]string{"admin@example.com"}, []string{"admin@example.com"})
	if c, _ := do("GET", "/api/auth/me", nil, aliceTok2); c != 401 {
		t.Fatalf("expected 401 immediately after allowlist removal, got %d", c)
	}
	if c, _ := do("GET", "/api/auth/me", nil, adminTok); c != 200 {
		t.Fatalf("expected admin session still valid, got %d", c)
	}
}
