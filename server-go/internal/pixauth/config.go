package pixauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

const DefaultConfigPath = "/home/alma/.config/alma/smtp.json"

// SMTPConfig describes AliMail (or any standard SMTP) settings plus the email
// allowlist and optional login enforcement override.
type SMTPConfig struct {
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	TLSMode       string   `json:"tlsMode"` // "ssl" | "starttls" | "none"
	Username      string   `json:"username"`
	Password      string   `json:"password"`
	FromEmail     string   `json:"fromEmail"`
	FromName      string   `json:"fromName"`
	AllowedEmails []string `json:"allowedEmails"`
	AdminEmails   []string `json:"adminEmails,omitempty"`
	RequireLogin  *bool    `json:"requireLogin,omitempty"`
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// LoadConfig reads SMTPConfig from path (if it exists) and merges
// ALMA_AUTH_ALLOWED_EMAILS without failing on a missing file.
func LoadConfig(path string) SMTPConfig {
	var cfg SMTPConfig
	if strings.TrimSpace(path) != "" {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	if cfg.Port <= 0 {
		cfg.Port = 465
	}
	cfg.TLSMode = strings.ToLower(strings.TrimSpace(cfg.TLSMode))
	if cfg.TLSMode == "" {
		if cfg.Port == 465 {
			cfg.TLSMode = "ssl"
		} else if cfg.Port == 587 {
			cfg.TLSMode = "starttls"
		} else {
			cfg.TLSMode = "ssl"
		}
	}
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.FromEmail = normalizeEmail(cfg.FromEmail)
	if cfg.FromEmail == "" && strings.Contains(cfg.Username, "@") {
		cfg.FromEmail = normalizeEmail(cfg.Username)
	}
	cfg.FromName = strings.TrimSpace(cfg.FromName)
	if cfg.FromName == "" {
		cfg.FromName = "Pix"
	}
	seen := map[string]bool{}
	var allowed []string
	add := func(raw string) {
		e := normalizeEmail(raw)
		if e == "" || seen[e] {
			return
		}
		seen[e] = true
		allowed = append(allowed, e)
	}
	for _, e := range cfg.AllowedEmails {
		add(e)
	}
	if envList := strings.TrimSpace(os.Getenv("ALMA_AUTH_ALLOWED_EMAILS")); envList != "" {
		for _, part := range strings.Split(envList, ",") {
			add(part)
		}
	}
	cfg.AllowedEmails = allowed
	seenAdmin := map[string]bool{}
	var admins []string
	addAdmin := func(raw string) {
		e := normalizeEmail(raw)
		if e == "" || seenAdmin[e] {
			return
		}
		seenAdmin[e] = true
		admins = append(admins, e)
	}
	for _, e := range cfg.AdminEmails {
		addAdmin(e)
	}
	if envList := strings.TrimSpace(os.Getenv("ALMA_AUTH_ADMIN_EMAILS")); envList != "" {
		for _, part := range strings.Split(envList, ",") {
			addAdmin(part)
		}
	}
	cfg.AdminEmails = admins
	return cfg
}

func (c SMTPConfig) IsSMTPConfigured() bool {
	return c.Host != "" && c.Username != "" && c.Password != "" && c.FromEmail != ""
}

// IsEmailAllowed checks an email address against the allowlist (exact address
// or "@domain" suffix). An empty allowlist denies everyone by default.
func (c SMTPConfig) IsEmailAllowed(email string) bool {
	return matchEmailRules(email, c.AllowedEmails)
}

func (c SMTPConfig) IsAdminEmail(email string) bool {
	return matchEmailRules(email, c.AdminEmails)
}

func (c SMTPConfig) PrimaryAdminEmail() string {
	for _, e := range c.AdminEmails {
		if !strings.HasPrefix(e, "@") && strings.Contains(e, "@") {
			return e
		}
	}
	for _, e := range c.AllowedEmails {
		if !strings.HasPrefix(e, "@") && strings.Contains(e, "@") {
			return e
		}
	}
	return ""
}

func matchEmailRules(email string, rules []string) bool {
	e := normalizeEmail(email)
	if e == "" || !strings.Contains(e, "@") {
		return false
	}
	for _, rule := range rules {
		if strings.HasPrefix(rule, "@") {
			if strings.HasSuffix(e, rule) {
				return true
			}
			continue
		}
		if e == rule {
			return true
		}
	}
	return false
}

// loginAuth implements SMTP AUTH LOGIN as a fallback for providers that reject PLAIN.
type loginAuth struct {
	username, password string
}

func (a *loginAuth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "user"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	default:
		return nil, errors.New("unexpected SMTP LOGIN challenge")
	}
}

func senderDomain(email string) string {
	if at := strings.LastIndex(email, "@"); at >= 0 && at+1 < len(email) {
		if domain := strings.ToLower(strings.TrimSpace(email[at+1:])); domain != "" {
			return domain
		}
	}
	return "pix.local"
}

func randomMIMEHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func isSimpleASCIIHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		ok := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == ' ' || ch == '-' || ch == '_' || ch == '.'
		if !ok {
			return false
		}
	}
	return true
}

func formatFromHeader(fromName, fromEmail string) string {
	name := strings.TrimSpace(fromName)
	if name == "" {
		return fromEmail
	}
	if isSimpleASCIIHeaderName(name) {
		return fmt.Sprintf("%s <%s>", name, fromEmail)
	}
	return (&mail.Address{Name: name, Address: fromEmail}).String()
}

func encodeQuotedPrintable(s string) string {
	var buf bytes.Buffer
	qw := quotedprintable.NewWriter(&buf)
	_, _ = qw.Write([]byte(s))
	_ = qw.Close()
	return buf.String()
}

func encodeMIMEHeader(s string) string {
	if isSimpleASCIIHeaderName(s) {
		return s
	}
	return mime.BEncoding.Encode("UTF-8", s)
}

func buildOTPMIMEMessage(fromEmail, fromName, toEmail, code string) []byte {
	domain := senderDomain(fromEmail)
	boundary := "pix-alt-" + randomMIMEHex(12)
	msgID := fmt.Sprintf("<pix-%s@%s>", randomMIMEHex(12), domain)
	subject := encodeMIMEHeader("Pix 登录验证码：" + code)
	fromHeader := formatFromHeader(fromName, fromEmail)
	plain := fmt.Sprintf("你好，\r\n\r\n你正在登录 Pix，一次性验证码为：\r\n\r\n%s\r\n\r\n该验证码 10 分钟内有效，请勿泄露给他人。如非本人操作，请忽略此邮件。\r\n", code)
	html := fmt.Sprintf(
		`<!DOCTYPE html><html><body style="margin:0;padding:0;background:#ffffff;">`+
			`<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;max-width:440px;margin:24px auto;padding:28px;border:1px solid #e5e7eb;border-radius:14px;color:#111827;">`+
			`<h2 style="margin:0 0 8px;font-size:18px;">Pix 登录验证码</h2>`+
			`<p style="margin:0 0 18px;font-size:14px;color:#4b5563;">请在客户端输入以下 6 位一次性验证码完成登录：</p>`+
			`<div style="font-size:32px;font-weight:700;letter-spacing:8px;padding:14px 18px;background:#f3f4f6;border-radius:10px;text-align:center;color:#111827;">%s</div>`+
			`<p style="margin:18px 0 0;font-size:12px;color:#6b7280;">验证码 10 分钟内有效，请勿转发他人。如非本人操作，可忽略此邮件。</p>`+
			`</div></body></html>`,
		code,
	)
	var b strings.Builder
	b.WriteString("From: " + fromHeader + "\r\n")
	b.WriteString("To: " + toEmail + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + msgID + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	b.WriteString("\r\n--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	b.WriteString(encodeQuotedPrintable(plain))
	b.WriteString("\r\n--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	b.WriteString(encodeQuotedPrintable(html))
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return []byte(b.String())
}

// SendOTPEmail sends a 6-digit login verification email via AliMail or standard SMTP.
func SendOTPEmail(ctx context.Context, cfg SMTPConfig, toEmail, code string) error {
	if cfg.Host == "" || cfg.FromEmail == "" {
		return errors.New("SMTP 尚未配置")
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	dialer := &net.Dialer{Timeout: 12 * time.Second}

	var conn net.Conn
	var err error
	tlsCfg := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	switch cfg.TLSMode {
	case "ssl", "tls":
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	case "starttls", "none":
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	default:
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	}

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("初始化 SMTP 会话失败: %w", err)
	}
	defer func() { _ = client.Quit() }()
	if err := client.Hello(senderDomain(cfg.FromEmail)); err != nil {
		return fmt.Errorf("SMTP EHLO 失败: %w", err)
	}

	if cfg.TLSMode == "starttls" {
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("SMTP STARTTLS 失败: %w", err)
		}
	}
	if cfg.Username != "" && cfg.Password != "" {
		if err := client.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			if err2 := client.Auth(&loginAuth{username: cfg.Username, password: cfg.Password}); err2 != nil {
				return fmt.Errorf("SMTP 认证失败: %w", err)
			}
		}
	}
	if err := client.Mail(cfg.FromEmail); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	if err := client.Rcpt(toEmail); err != nil {
		return fmt.Errorf("SMTP RCPT TO 失败: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}
	msg := buildOTPMIMEMessage(cfg.FromEmail, cfg.FromName, toEmail, code)
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("提交邮件失败: %w", err)
	}
	return nil
}
