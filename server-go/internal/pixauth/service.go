package pixauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	HeaderSession = "X-Pix-Session"
	QuerySession  = "pix_session"
	Group         = "pixauth"

	CodeTTL           = 10 * time.Minute
	ResendCooldown    = 60 * time.Second
	MaxCodesPerHour   = 10
	MaxVerifyAttempts = 5
	SessionTTL        = 30 * 24 * time.Hour
)

var (
	ErrInvalidEmail   = errors.New("请输入有效的邮箱地址")
	ErrNotAllowed     = errors.New("该邮箱不在允许登录的白名单中")
	ErrSMTPUnready    = errors.New("服务端尚未配置 SMTP 凭据，请先在服务端主机运行 setup-smtp-from-alimail.sh")
	ErrCooldown       = errors.New("验证码发送过于频繁，请稍后再试")
	ErrRateLimited    = errors.New("1 小时内发送验证码次数已达上限，请稍后再试")
	ErrInvalidCode    = errors.New("验证码不正确或已过期")
	ErrTooManyRetries = errors.New("错误次数过多，请重新获取验证码")
	ErrUnauthorized   = errors.New("请先登录账号")
)

// Account represents a verified Pix user account.
type Account struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	CreatedAt   int64  `json:"createdAt"`
	LastLoginAt int64  `json:"lastLoginAt"`
}

func (a *Account) IsAdmin() bool {
	return a != nil && strings.EqualFold(a.Role, "admin")
}

// PublicConfig is exposed via GET /api/auth/config with zero secrets.
type PublicConfig struct {
	Enabled          bool   `json:"enabled"`
	RequireLogin     bool   `json:"requireLogin"`
	SMTPConfigured   bool   `json:"smtpConfigured"`
	PendingSMTPSetup bool   `json:"pendingSmtpSetup"`
	FromEmail        string `json:"fromEmail,omitempty"`
	AllowlistCount   int    `json:"allowlistCount"`
}

type Config struct {
	DB         func() *sql.DB
	ConfigPath string
	RequireEnv bool
	SendFunc   func(context.Context, SMTPConfig, string, string) error
}

type ctxKey struct{}

func WithAccount(ctx context.Context, acc *Account) context.Context {
	if acc == nil {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, acc)
}

func AccountFromContext(ctx context.Context) *Account {
	if ctx == nil {
		return nil
	}
	acc, _ := ctx.Value(ctxKey{}).(*Account)
	return acc
}

// Service manages email allowlist OTP login, sessions, and hot-reloaded SMTP config.
type Service struct {
	cfg Config

	mu          sync.Mutex
	inited      bool
	cachedCfg   SMTPConfig
	cachedMtime time.Time
	cachedSize  int64
	cachedRead  bool
}

func NewService(cfg Config) *Service {
	if strings.TrimSpace(cfg.ConfigPath) == "" {
		cfg.ConfigPath = DefaultConfigPath
	}
	return &Service{cfg: cfg}
}

func (s *Service) currentConfig() SMTPConfig {
	path := strings.TrimSpace(s.cfg.ConfigPath)
	var mtime time.Time
	var size int64
	if info, err := os.Stat(path); err == nil {
		mtime = info.ModTime()
		size = info.Size()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cachedRead || !mtime.Equal(s.cachedMtime) || size != s.cachedSize {
		s.cachedCfg = LoadConfig(path)
		s.cachedMtime = mtime
		s.cachedSize = size
		s.cachedRead = true
	}
	return s.cachedCfg
}

func (s *Service) db() (*sql.DB, error) {
	if s.cfg.DB == nil {
		return nil, errors.New("pixauth database unavailable")
	}
	db := s.cfg.DB()
	if db == nil {
		return nil, errors.New("pixauth database unavailable")
	}
	s.mu.Lock()
	done := s.inited
	s.mu.Unlock()
	if !done {
		if err := ensureSchema(db); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.inited = true
		s.mu.Unlock()
	}
	return db, nil
}

func ensureSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS pix_accounts (
			id TEXT PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'member',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			last_login_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS pix_auth_codes (
			id TEXT PRIMARY KEY,
			email TEXT NOT NULL,
			code_hash TEXT NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 5,
			expires_at INTEGER NOT NULL,
			used_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pix_auth_codes_email_created ON pix_auth_codes(email, created_at)`,
		`CREATE TABLE IF NOT EXISTS pix_sessions (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			device_name TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			last_used_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			revoked_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pix_sessions_account ON pix_sessions(account_id)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) PublicConfig() PublicConfig {
	cfg := s.currentConfig()
	smtpReady := cfg.IsSMTPConfigured() || s.cfg.SendFunc != nil
	wantReq := s.cfg.RequireEnv || (cfg.RequireLogin != nil && *cfg.RequireLogin)
	return PublicConfig{
		Enabled:          wantReq || smtpReady || len(cfg.AllowedEmails) > 0,
		RequireLogin:     wantReq && smtpReady,
		SMTPConfigured:   smtpReady,
		PendingSMTPSetup: wantReq && !smtpReady,
		FromEmail:        cfg.FromEmail,
		AllowlistCount:   len(cfg.AllowedEmails),
	}
}

func (s *Service) RequireLoginActive() bool {
	return s.PublicConfig().RequireLogin
}

func (s *Service) RoleForEmail(email string) string {
	if s.currentConfig().IsAdminEmail(email) {
		return "admin"
	}
	return "member"
}

func (s *Service) PrimaryAdminEmail() string {
	return s.currentConfig().PrimaryAdminEmail()
}

func (s *Service) ConfigLists() (allowedEmails, adminEmails []string) {
	cfg := s.currentConfig()
	return append([]string(nil), cfg.AllowedEmails...), append([]string(nil), cfg.AdminEmails...)
}

func (s *Service) EnsureAccountByEmail(rawEmail string) (*Account, error) {
	email, ok := validEmail(rawEmail)
	if !ok {
		return nil, ErrInvalidEmail
	}
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	return s.upsertAccount(db, email, time.Now().UnixMilli())
}

type AdminAccountSummary struct {
	ID                 string `json:"id"`
	Email              string `json:"email"`
	DisplayName        string `json:"displayName"`
	Role               string `json:"role"`
	ActiveSessionCount int    `json:"activeSessionCount"`
	LastLoginAt        int64  `json:"lastLoginAt"`
	CreatedAt          int64  `json:"createdAt"`
}

func (s *Service) ListAdminAccounts() ([]AdminAccountSummary, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	rows, err := db.Query(`
		SELECT a.id, a.email, a.display_name, a.role, a.created_at, a.last_login_at,
		       (SELECT COUNT(*) FROM pix_sessions s WHERE s.account_id = a.id AND s.revoked_at = 0 AND s.expires_at > ?)
		FROM pix_accounts a
		ORDER BY a.created_at ASC
	`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cfg := s.currentConfig()
	out := []AdminAccountSummary{}
	for rows.Next() {
		var item AdminAccountSummary
		if err := rows.Scan(&item.ID, &item.Email, &item.DisplayName, &item.Role, &item.CreatedAt, &item.LastLoginAt, &item.ActiveSessionCount); err != nil {
			return nil, err
		}
		item.Role = "member"
		if cfg.IsAdminEmail(item.Email) {
			item.Role = "admin"
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) RevokeSessionsByEmail(rawEmail string) (int64, error) {
	email := normalizeEmail(rawEmail)
	if email == "" {
		return 0, ErrInvalidEmail
	}
	db, err := s.db()
	if err != nil {
		return 0, err
	}
	res, err := db.Exec(`DELETE FROM pix_sessions WHERE account_id IN (SELECT id FROM pix_accounts WHERE lower(email) = ?)`, email)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func IsPublicPath(path string) bool {
	p := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(path)), "/")
	if p == "" {
		p = "/"
	}
	switch p {
	case "/api/health", "/api/auth/config", "/api/auth/send-code", "/api/auth/verify-code":
		return true
	}
	return strings.HasPrefix(p, "/api/pix-updates/") || p == "/api/pix-updates" || strings.HasPrefix(p, "/api/cron/webhook/")
}

func ExtractSessionToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	if tok := strings.TrimSpace(r.Header.Get(HeaderSession)); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(r.URL.Query().Get(QuerySession)); tok != "" {
		return tok
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		cand := strings.TrimSpace(auth[7:])
		if strings.HasPrefix(cand, "pix_") {
			return cand
		}
	}
	return ""
}

// ShouldEnforceOnRequest returns true when auth must be verified on r.
// Internal loopback calls (no X-Alma-Client-Role=client and no session token)
// stay unrestricted so bots and Node bridges keep working.
func (s *Service) ShouldEnforceOnRequest(r *http.Request) bool {
	if !s.RequireLoginActive() {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Alma-Client-Role")), "client") {
		return true
	}
	return ExtractSessionToken(r) != ""
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randSixDigit() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "000000"
	}
	return fmt.Sprintf("%06d", n.Int64())
}

func validEmail(raw string) (string, bool) {
	e := normalizeEmail(raw)
	if e == "" {
		return "", false
	}
	parsed, err := mail.ParseAddress(e)
	if err != nil || normalizeEmail(parsed.Address) != e || !strings.Contains(e, ".") {
		return "", false
	}
	return e, true
}

func defaultDisplayName(email string) string {
	local, _, _ := strings.Cut(email, "@")
	local = strings.TrimSpace(local)
	if local == "" {
		return email
	}
	return local
}

// SendCode validates the allowlist and rate limits, persists a hashed 6-digit
// OTP code, and sends it over AliMail SMTP (or cfg.SendFunc in tests).
func (s *Service) SendCode(ctx context.Context, rawEmail string) (cooldownSec, expiresInSec int, err error) {
	email, ok := validEmail(rawEmail)
	if !ok {
		return 0, 0, ErrInvalidEmail
	}
	cfg := s.currentConfig()
	if !cfg.IsEmailAllowed(email) {
		return 0, 0, ErrNotAllowed
	}
	if s.cfg.SendFunc == nil && !cfg.IsSMTPConfigured() {
		return 0, 0, ErrSMTPUnready
	}
	db, err := s.db()
	if err != nil {
		return 0, 0, err
	}
	now := time.Now().UnixMilli()
	var lastCreated sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(created_at) FROM pix_auth_codes WHERE email = ?`, email).Scan(&lastCreated); err != nil {
		return 0, 0, err
	}
	if lastCreated.Valid && now-lastCreated.Int64 < ResendCooldown.Milliseconds() {
		rem := int((ResendCooldown.Milliseconds() - (now - lastCreated.Int64) + 999) / 1000)
		return rem, 0, ErrCooldown
	}
	var recentCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pix_auth_codes WHERE email = ? AND created_at > ?`, email, now-time.Hour.Milliseconds()).Scan(&recentCount); err != nil {
		return 0, 0, err
	}
	if recentCount >= MaxCodesPerHour {
		return 0, 0, ErrRateLimited
	}

	code := randSixDigit()
	codeID := "code_" + randHex(8)
	expiresAt := now + CodeTTL.Milliseconds()
	if _, err := db.Exec(
		`INSERT INTO pix_auth_codes (id, email, code_hash, attempts, max_attempts, expires_at, used_at, created_at) VALUES (?, ?, ?, 0, ?, ?, 0, ?)`,
		codeID, email, sha256Hex(email+":"+code), MaxVerifyAttempts, expiresAt, now,
	); err != nil {
		return 0, 0, err
	}

	sendFn := s.cfg.SendFunc
	if sendFn == nil {
		sendFn = SendOTPEmail
	}
	if err := sendFn(ctx, cfg, email, code); err != nil {
		_, _ = db.Exec(`DELETE FROM pix_auth_codes WHERE id = ?`, codeID)
		return 0, 0, err
	}
	return int(ResendCooldown.Seconds()), int(CodeTTL.Seconds()), nil
}

// VerifyCode validates a 6-digit OTP code, creates/updates the account row, and
// issues a persistent session token.
func (s *Service) VerifyCode(_ context.Context, rawEmail, rawCode, deviceName string) (string, *Account, error) {
	email, ok := validEmail(rawEmail)
	if !ok {
		return "", nil, ErrInvalidEmail
	}
	cfg := s.currentConfig()
	if !cfg.IsEmailAllowed(email) {
		return "", nil, ErrNotAllowed
	}
	code := strings.TrimSpace(rawCode)
	if len(code) != 6 {
		return "", nil, ErrInvalidCode
	}
	db, err := s.db()
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UnixMilli()
	var codeID, storedHash string
	var attempts, maxAttempts int
	var expiresAt int64
	err = db.QueryRow(
		`SELECT id, code_hash, attempts, max_attempts, expires_at FROM pix_auth_codes WHERE email = ? AND used_at = 0 AND expires_at > ? ORDER BY created_at DESC LIMIT 1`,
		email, now,
	).Scan(&codeID, &storedHash, &attempts, &maxAttempts, &expiresAt)
	if err != nil || expiresAt <= now {
		return "", nil, ErrInvalidCode
	}
	if attempts >= maxAttempts {
		return "", nil, ErrTooManyRetries
	}
	wantHash := sha256Hex(email + ":" + code)
	if subtle.ConstantTimeCompare([]byte(wantHash), []byte(storedHash)) != 1 {
		_, _ = db.Exec(`UPDATE pix_auth_codes SET attempts = attempts + 1 WHERE id = ?`, codeID)
		if attempts+1 >= maxAttempts {
			return "", nil, ErrTooManyRetries
		}
		return "", nil, ErrInvalidCode
	}
	_, _ = db.Exec(`UPDATE pix_auth_codes SET used_at = ? WHERE id = ?`, now, codeID)

	acc, err := s.upsertAccount(db, email, now)
	if err != nil {
		return "", nil, err
	}
	token := "pix_" + randHex(32)
	sessID := "sess_" + randHex(8)
	if _, err := db.Exec(
		`INSERT INTO pix_sessions (id, account_id, token_hash, device_name, created_at, last_used_at, expires_at, revoked_at) VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		sessID, acc.ID, sha256Hex(token), strings.TrimSpace(deviceName), now, now, now+SessionTTL.Milliseconds(),
	); err != nil {
		return "", nil, err
	}
	return token, acc, nil
}

func (s *Service) upsertAccount(db *sql.DB, email string, now int64) (*Account, error) {
	role := s.RoleForEmail(email)
	var acc Account
	err := db.QueryRow(`SELECT id, email, display_name, role, created_at, last_login_at FROM pix_accounts WHERE email = ?`, email).
		Scan(&acc.ID, &acc.Email, &acc.DisplayName, &acc.Role, &acc.CreatedAt, &acc.LastLoginAt)
	if err == sql.ErrNoRows {
		acc = Account{
			ID:          "acc_" + randHex(8),
			Email:       email,
			DisplayName: defaultDisplayName(email),
			Role:        role,
			CreatedAt:   now,
			LastLoginAt: now,
		}
		if _, ierr := db.Exec(
			`INSERT INTO pix_accounts (id, email, display_name, role, created_at, updated_at, last_login_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			acc.ID, acc.Email, acc.DisplayName, acc.Role, now, now, now,
		); ierr != nil {
			return nil, ierr
		}
		return &acc, nil
	}
	if err != nil {
		return nil, err
	}
	_, _ = db.Exec(`UPDATE pix_accounts SET role = ?, last_login_at = ?, updated_at = ? WHERE id = ?`, role, now, now, acc.ID)
	acc.Role = role
	acc.LastLoginAt = now
	return &acc, nil
}

func (s *Service) AuthenticateRequest(r *http.Request) (*Account, string, bool) {
	tok := ExtractSessionToken(r)
	if tok == "" {
		return nil, "", false
	}
	db, err := s.db()
	if err != nil {
		return nil, "", false
	}
	now := time.Now().UnixMilli()
	tokHash := sha256Hex(tok)
	var acc Account
	var sessID string
	err = db.QueryRow(`
		SELECT s.id, a.id, a.email, a.display_name, a.role, a.created_at, a.last_login_at
		FROM pix_sessions s
		JOIN pix_accounts a ON a.id = s.account_id
		WHERE s.token_hash = ? AND s.revoked_at = 0 AND s.expires_at > ?
	`, tokHash, now).Scan(&sessID, &acc.ID, &acc.Email, &acc.DisplayName, &acc.Role, &acc.CreatedAt, &acc.LastLoginAt)
	if err != nil {
		return nil, "", false
	}
	cfg := s.currentConfig()
	if len(cfg.AllowedEmails) > 0 && !cfg.IsEmailAllowed(acc.Email) {
		_, _ = db.Exec(`DELETE FROM pix_sessions WHERE token_hash = ?`, tokHash)
		return nil, "", false
	}
	acc.Role = "member"
	if cfg.IsAdminEmail(acc.Email) {
		acc.Role = "admin"
	}
	_, _ = db.Exec(`UPDATE pix_sessions SET last_used_at = ? WHERE id = ?`, now, sessID)
	return &acc, tok, true
}

func (s *Service) UpdateDisplayName(accountID, name string) (*Account, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("昵称不能为空")
	}
	if r := []rune(trimmed); len(r) > 48 {
		trimmed = string(r[:48])
	}
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`UPDATE pix_accounts SET display_name = ?, updated_at = ? WHERE id = ?`, trimmed, time.Now().UnixMilli(), accountID); err != nil {
		return nil, err
	}
	var acc Account
	err = db.QueryRow(`SELECT id, email, display_name, role, created_at, last_login_at FROM pix_accounts WHERE id = ?`, accountID).
		Scan(&acc.ID, &acc.Email, &acc.DisplayName, &acc.Role, &acc.CreatedAt, &acc.LastLoginAt)
	if err != nil {
		return nil, err
	}
	acc.Role = s.RoleForEmail(acc.Email)
	return &acc, nil
}

func (s *Service) LogoutToken(tok string) error {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return nil
	}
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE pix_sessions SET revoked_at = ? WHERE token_hash = ?`, time.Now().UnixMilli(), sha256Hex(tok))
	return err
}
