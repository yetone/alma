package geminiweb

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Transport names.
const (
	TransportAuto          = "auto"
	TransportChromeRelay   = "chrome-relay"
	TransportMagpieBrowser = "magpie-browser"
)

// DefaultMagpieMCPURL is the local Magpie browser MCP endpoint.
const DefaultMagpieMCPURL = "http://127.0.0.1:3425/mcp/magpie/browser"

// Config is persisted in <dataDir>/gemini-web-config.json.
type Config struct {
	Transport       string `json:"transport"`
	MagpieMCPUrl    string `json:"magpieMcpUrl,omitempty"`
	MagpieAPIKey    string `json:"magpieApiKey,omitempty"`
	AutoMention     string `json:"autoMention"`
	AutoMentionSet  bool   `json:"autoMentionSet,omitempty"`
	AutoApproveMcp  bool   `json:"autoApproveMcp"`
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`   // optional override: low/medium/high
	MagpieBrowserID string `json:"magpieBrowserId,omitempty"` // "" = Magpie default (*), or e.g. "b1", "b2"
	AccountIndex    string `json:"accountIndex,omitempty"`    // "" = default signed-in account, or "0".."9" -> /u/<n>/app
}

// DefaultConfig returns the default config (transport auto, autoApproveMcp true).
func DefaultConfig() Config {
	return Config{Transport: TransportAuto, MagpieMCPUrl: DefaultMagpieMCPURL, AutoApproveMcp: true}
}

func normalizeAccountIndex(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "https://gemini.google.com")
	if strings.HasPrefix(v, "/u/") {
		v = strings.TrimPrefix(v, "/u/")
	} else if strings.HasPrefix(v, "u/") {
		v = strings.TrimPrefix(v, "u/")
	}
	v = strings.Trim(v, "/")
	if len(v) == 1 && v[0] >= '0' && v[0] <= '9' {
		return v
	}
	return ""
}

func normalizeConfig(c *Config) {
	if c.Transport != TransportAuto && c.Transport != TransportChromeRelay && c.Transport != TransportMagpieBrowser {
		c.Transport = TransportAuto
	}
	if c.MagpieMCPUrl == "" {
		c.MagpieMCPUrl = DefaultMagpieMCPURL
	}
	c.MagpieBrowserID = strings.TrimSpace(c.MagpieBrowserID)
	c.AccountIndex = normalizeAccountIndex(c.AccountIndex)
	c.AutoMention = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(c.AutoMention), "@"))
}

// Session maps one Alma threadID to its Gemini Web conversation.
type Session struct {
	ConversationURL string `json:"conversationUrl"`
	TabID           string `json:"tabId,omitempty"`
	Transport       string `json:"transport,omitempty"`
	BrowserID       string `json:"browserId,omitempty"`
	AccountIndex    string `json:"accountIndex,omitempty"`
	UpdatedAt       string `json:"updatedAt"`
}

type store struct {
	mu         sync.Mutex
	configPath string
	sessPath   string
	cfg        Config
	cfgLoaded  bool
	sessions   map[string]Session
	sessLoaded bool
}

func newStore(dataDir string) *store {
	return &store{
		configPath: filepath.Join(dataDir, "gemini-web-config.json"),
		sessPath:   filepath.Join(dataDir, "gemini-web-sessions.json"),
		sessions:   map[string]Session{},
	}
}

func (s *store) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfgLoaded {
		s.loadConfigLocked()
	}
	return s.cfg
}

func (s *store) loadConfigLocked() {
	s.cfgLoaded = true
	s.cfg = DefaultConfig()
	b, err := os.ReadFile(s.configPath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			// keep defaults on unreadable file
		}
		return
	}
	// Unmarshal onto defaults so omitted autoApproveMcp keeps default true on
	// legacy files; explicit false in JSON overwrites it.
	type rawCfg struct {
		Transport       *string `json:"transport"`
		MagpieMCPUrl    *string `json:"magpieMcpUrl"`
		MagpieAPIKey    *string `json:"magpieApiKey"`
		AutoMention     *string `json:"autoMention"`
		AutoMentionSet  *bool   `json:"autoMentionSet"`
		AutoApproveMcp  *bool   `json:"autoApproveMcp"`
		ThinkingLevel   *string `json:"thinkingLevel"`
		MagpieBrowserID *string `json:"magpieBrowserId"`
		AccountIndex    *string `json:"accountIndex"`
	}
	var r rawCfg
	if json.Unmarshal(b, &r) != nil {
		return
	}
	if r.Transport != nil {
		s.cfg.Transport = *r.Transport
	}
	if r.MagpieMCPUrl != nil {
		s.cfg.MagpieMCPUrl = *r.MagpieMCPUrl
	}
	if r.MagpieAPIKey != nil {
		s.cfg.MagpieAPIKey = *r.MagpieAPIKey
	}
	if r.AutoMention != nil {
		s.cfg.AutoMention = *r.AutoMention
	}
	if r.AutoMentionSet != nil {
		s.cfg.AutoMentionSet = *r.AutoMentionSet
	} else if r.AutoMention != nil && strings.TrimSpace(*r.AutoMention) != "" {
		s.cfg.AutoMentionSet = true
	}
	if r.AutoApproveMcp != nil {
		s.cfg.AutoApproveMcp = *r.AutoApproveMcp
	}
	if r.ThinkingLevel != nil {
		s.cfg.ThinkingLevel = *r.ThinkingLevel
	}
	if r.MagpieBrowserID != nil {
		s.cfg.MagpieBrowserID = *r.MagpieBrowserID
	}
	if r.AccountIndex != nil {
		s.cfg.AccountIndex = *r.AccountIndex
	}
	normalizeConfig(&s.cfg)
}

// updateConfig merges a partial JSON patch (only present keys apply) and saves.
func (s *store) updateConfig(patch map[string]json.RawMessage) (Config, error) {
	if s == nil {
		return Config{}, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfgLoaded {
		s.loadConfigLocked()
	}
	next := s.cfg
	strField := func(k string, dst *string) {
		if raw, ok := patch[k]; ok {
			var v string
			if json.Unmarshal(raw, &v) == nil {
				*dst = v
			}
		}
	}
	strField("transport", &next.Transport)
	strField("magpieMcpUrl", &next.MagpieMCPUrl)
	strField("magpieApiKey", &next.MagpieAPIKey)
	strField("autoMention", &next.AutoMention)
	if _, ok := patch["autoMention"]; ok {
		next.AutoMentionSet = true
	}
	strField("thinkingLevel", &next.ThinkingLevel)
	strField("magpieBrowserId", &next.MagpieBrowserID)
	strField("accountIndex", &next.AccountIndex)
	if raw, ok := patch["autoApproveMcp"]; ok {
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			next.AutoApproveMcp = b
		}
	}
	normalizeConfig(&next)
	if err := writeJSONAtomic(s.configPath, next); err != nil {
		return next, err
	}
	s.cfg = next
	return next, nil
}

func (s *store) loadSessionsLocked() {
	if s.sessLoaded {
		return
	}
	s.sessLoaded = true
	if s.sessions == nil {
		s.sessions = map[string]Session{}
	}
	b, err := os.ReadFile(s.sessPath)
	if err != nil {
		return
	}
	var m map[string]Session
	if json.Unmarshal(b, &m) != nil {
		return
	}
	for k, v := range m {
		if _, exists := s.sessions[k]; !exists {
			s.sessions[k] = v
		}
	}
}

func (s *store) session(threadID string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadSessionsLocked()
	sess, ok := s.sessions[threadID]
	return sess, ok
}

func (s *store) sessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadSessionsLocked()
	return len(s.sessions)
}

func (s *store) deleteSession(threadID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadSessionsLocked()
	_, existed := s.sessions[threadID]
	if existed {
		delete(s.sessions, threadID)
		if err := writeJSONAtomic(s.sessPath, s.sessions); err != nil {
			return 0
		}
		return 1
	}
	return 0
}

func (s *store) clearSessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadSessionsLocked()
	n := len(s.sessions)
	s.sessions = map[string]Session{}
	_ = writeJSONAtomic(s.sessPath, s.sessions)
	return n
}

func (s *store) saveSession(threadID string, sess Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]Session{}
	}
	sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.sessions[threadID] = sess
	// Merge with what's on disk so other processes' threads survive.
	disk := map[string]Session{}
	if b, err := os.ReadFile(s.sessPath); err == nil {
		_ = json.Unmarshal(b, &disk)
	}
	for k, v := range s.sessions {
		disk[k] = v
	}
	s.sessions = disk
	return writeJSONAtomic(s.sessPath, disk)
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
