package mcpgateway

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultConnectorName = "Alma"

type OAuthClient struct {
	ClientID     string   `json:"clientId"`
	ClientName   string   `json:"clientName,omitempty"`
	RedirectURIs []string `json:"redirectUris"`
	CreatedAt    string   `json:"createdAt"`
}

type OAuthTokenRecord struct {
	ClientID  string `json:"clientId"`
	Scope     string `json:"scope,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
	CreatedAt string `json:"createdAt"`
}

type OAuthRefreshRecord struct {
	ClientID  string `json:"clientId"`
	Scope     string `json:"scope,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
	CreatedAt string `json:"createdAt"`
}

type Config struct {
	Enabled            bool                          `json:"enabled"`
	PublicBaseURL      string                        `json:"publicBaseUrl"`
	ConnectorName      string                        `json:"connectorName"`
	AccessKeyHash      string                        `json:"accessKeyHash,omitempty"`
	AccessKeyPrefix    string                        `json:"accessKeyPrefix,omitempty"`
	OAuthClients       map[string]OAuthClient        `json:"oauthClients,omitempty"`
	OAuthTokens        map[string]OAuthTokenRecord   `json:"oauthTokens,omitempty"`
	OAuthRefreshTokens map[string]OAuthRefreshRecord `json:"oauthRefreshTokens,omitempty"`
}

type authCodeRecord struct {
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	ExpiresAt     time.Time
}

// Service implements Alma's built-in OAuth 2.1 + Streamable HTTP MCP gateway.
type AuditEvent struct {
	Timestamp string `json:"ts"`
	Event     string `json:"event"`
	Decision  string `json:"decision"`
	Detail    string `json:"detail"`
}

type Service struct {
	DataDir         string
	PublicPort      int
	InternalHandler http.Handler
	Version         string

	mu        sync.Mutex
	loaded    bool
	cfg       Config
	authCodes map[string]authCodeRecord
	authFails map[string][]time.Time
	events    []AuditEvent
}

// recordEvent appends a privacy-safe decision audit event to the bounded
// in-memory ring (last 32 entries only, never persisted).
func (s *Service) recordEvent(event, decision, detail string) {
	if len(detail) > 80 {
		detail = detail[:80]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append([]AuditEvent{{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Event:     event,
		Decision:  decision,
		Detail:    detail,
	}}, s.events...)
	if len(s.events) > 32 {
		s.events = s.events[:32]
	}
}

// RecentEvents returns a newest-first copy of the in-memory audit ring.
func (s *Service) RecentEvents() []AuditEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return []AuditEvent{}
	}
	out := make([]AuditEvent, len(s.events))
	copy(out, s.events)
	return out
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func normalizeBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") || strings.HasPrefix(lower, "[::1]") {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
		lower = strings.ToLower(s)
	}
	s = strings.TrimRight(s, "/")
	if strings.HasSuffix(strings.ToLower(s), "/mcp") {
		s = s[:len(s)-len("/mcp")]
		s = strings.TrimRight(s, "/")
	}
	return s
}

func (s *Service) configPath() string {
	dir := s.DataDir
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "mcp-gateway.json")
}

func (s *Service) ensureLoadedLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.authCodes = map[string]authCodeRecord{}
	s.authFails = map[string][]time.Time{}
	s.cfg = Config{ConnectorName: DefaultConnectorName}
	b, err := os.ReadFile(s.configPath())
	if err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &s.cfg)
	}
	if strings.TrimSpace(s.cfg.ConnectorName) == "" {
		s.cfg.ConnectorName = DefaultConnectorName
	}
	s.cfg.PublicBaseURL = normalizeBaseURL(s.cfg.PublicBaseURL)
	if s.cfg.OAuthClients == nil {
		s.cfg.OAuthClients = map[string]OAuthClient{}
	}
	if s.cfg.OAuthTokens == nil {
		s.cfg.OAuthTokens = map[string]OAuthTokenRecord{}
	}
	if s.cfg.OAuthRefreshTokens == nil {
		s.cfg.OAuthRefreshTokens = map[string]OAuthRefreshRecord{}
	}
}

func (s *Service) saveLocked() error {
	p := s.configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (s *Service) rotateKeyLocked() (string, error) {
	hx, err := randomHex(16)
	if err != nil {
		return "", err
	}
	plain := "alma_mcp_" + hx
	s.cfg.AccessKeyHash = sha256Hex(plain)
	s.cfg.AccessKeyPrefix = plain[:15]
	if err := s.saveLocked(); err != nil {
		return "", err
	}
	return plain, nil
}

func (s *Service) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	return s.cfg
}

func (s *Service) RotateAccessKey() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	return s.rotateKeyLocked()
}

// ActiveTokenCount returns the number of unexpired OAuth access and refresh
// token grants, pruning expired records as it goes.
func (s *Service) ActiveTokenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	now := time.Now().Unix()
	pruned := false
	n := 0
	for h, rec := range s.cfg.OAuthTokens {
		if rec.ExpiresAt <= now {
			delete(s.cfg.OAuthTokens, h)
			pruned = true
		} else {
			n++
		}
	}
	for h, rec := range s.cfg.OAuthRefreshTokens {
		if rec.ExpiresAt <= now {
			delete(s.cfg.OAuthRefreshTokens, h)
			pruned = true
		} else {
			n++
		}
	}
	if pruned {
		_ = s.saveLocked()
	}
	return n
}

// RevokeOAuthTokens clears all OAuth grants and pending authorization codes.
func (s *Service) RevokeOAuthTokens() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	n := 0
	now := time.Now().Unix()
	for _, rec := range s.cfg.OAuthTokens {
		if rec.ExpiresAt > now {
			n++
		}
	}
	for _, rec := range s.cfg.OAuthRefreshTokens {
		if rec.ExpiresAt > now {
			n++
		}
	}
	s.cfg.OAuthTokens = map[string]OAuthTokenRecord{}
	s.cfg.OAuthRefreshTokens = map[string]OAuthRefreshRecord{}
	s.authCodes = map[string]authCodeRecord{}
	_ = s.saveLocked()
	return n
}

func (s *Service) UpdateConfig(patch map[string]json.RawMessage) (Config, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()

	if raw, ok := patch["enabled"]; ok {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			return s.cfg, "", errors.New("enabled must be boolean")
		}
		s.cfg.Enabled = v
	}
	if raw, ok := patch["publicBaseUrl"]; ok {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return s.cfg, "", errors.New("publicBaseUrl must be string")
		}
		s.cfg.PublicBaseURL = normalizeBaseURL(v)
	}
	if raw, ok := patch["connectorName"]; ok {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return s.cfg, "", errors.New("connectorName must be string")
		}
		v = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(v), "@"))
		if v == "" {
			v = DefaultConnectorName
		}
		s.cfg.ConnectorName = v
	}
	generated := ""
	if s.cfg.Enabled && s.cfg.AccessKeyHash == "" {
		k, err := s.rotateKeyLocked()
		if err != nil {
			return s.cfg, "", err
		}
		generated = k
	} else if err := s.saveLocked(); err != nil {
		return s.cfg, "", err
	}
	return s.cfg, generated, nil
}

func (s *Service) verifyAccessKey(plain string) bool {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	if s.cfg.AccessKeyHash == "" {
		return false
	}
	h := sha256Hex(plain)
	return subtle.ConstantTimeCompare([]byte(h), []byte(s.cfg.AccessKeyHash)) == 1
}

func (s *Service) verifyBearer(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	h := sha256Hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	if s.cfg.AccessKeyHash != "" && subtle.ConstantTimeCompare([]byte(h), []byte(s.cfg.AccessKeyHash)) == 1 {
		return true
	}
	if rec, ok := s.cfg.OAuthTokens[h]; ok {
		if rec.ExpiresAt > time.Now().Unix() {
			return true
		}
		delete(s.cfg.OAuthTokens, h)
		_ = s.saveLocked()
	}
	return false
}
