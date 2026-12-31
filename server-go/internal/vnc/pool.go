package vnc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

const (
	defaultPoolMaxSlots    = 100
	defaultPoolBaseDisplay = 100
	defaultPoolBaseRFBPort = 5910
	defaultPoolBaseCDPPort = 9230
	defaultPoolIdleTimeout = 15 * time.Minute
)

// PoolConfig configures VNC V1 per-account pooled isolated Chromium browsers.
type PoolConfig struct {
	BaseProfileDir        string
	LegacyProfileDir      string
	PrimaryAdminAccountID string
	NoVNCDir              string
	ProxyURLForAccount    func(accountID string) string
	IdleTimeout           time.Duration
	BaseDisplayNum        int
	BaseRFBPort           int
	BaseCDPPort           int
	MaxSlots              int
}

type poolEntry struct {
	accountID  string
	slot       int
	mgr        *Manager
	lastActive time.Time
	activeWS   int
}

// Pool runs an isolated Xvfb + x11vnc + Chromium browser instance per account
// and reclaims idle browsers automatically while preserving profile dirs.
type Pool struct {
	mu         sync.Mutex
	cfg        PoolConfig
	entries    map[string]*poolEntry
	usedSlots  map[int]bool
	stopCh     chan struct{}
	closed     bool
	reaperOnce sync.Once
}

func NewPool(cfg PoolConfig) *Pool {
	home, _ := os.UserHomeDir()
	if strings.TrimSpace(cfg.BaseProfileDir) == "" {
		if home != "" {
			cfg.BaseProfileDir = filepath.Join(home, "browser-profiles")
		} else {
			cfg.BaseProfileDir = "/tmp/pix-browser-profiles"
		}
	}
	if strings.TrimSpace(cfg.LegacyProfileDir) == "" {
		if env := strings.TrimSpace(os.Getenv("ALMA_VNC_PROFILE_DIR")); env != "" {
			cfg.LegacyProfileDir = env
		} else if home != "" {
			cfg.LegacyProfileDir = filepath.Join(home, "browser-profile")
		}
	}
	if strings.TrimSpace(cfg.NoVNCDir) == "" {
		if env := strings.TrimSpace(os.Getenv("ALMA_NOVNC_DIR")); env != "" {
			cfg.NoVNCDir = env
		} else {
			cfg.NoVNCDir = "/usr/share/novnc"
		}
	}
	if cfg.IdleTimeout <= 0 {
		if raw := strings.TrimSpace(os.Getenv("ALMA_VNC_IDLE_TIMEOUT_MIN")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				cfg.IdleTimeout = time.Duration(n) * time.Minute
			}
		}
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultPoolIdleTimeout
	}
	if cfg.BaseDisplayNum <= 0 {
		cfg.BaseDisplayNum = defaultPoolBaseDisplay
	}
	if cfg.BaseRFBPort <= 0 {
		cfg.BaseRFBPort = defaultPoolBaseRFBPort
	}
	if cfg.BaseCDPPort <= 0 {
		cfg.BaseCDPPort = defaultPoolBaseCDPPort
	}
	if cfg.MaxSlots <= 0 {
		cfg.MaxSlots = defaultPoolMaxSlots
	}
	p := &Pool{
		cfg:       cfg,
		entries:   make(map[string]*poolEntry),
		usedSlots: make(map[int]bool),
		stopCh:    make(chan struct{}),
	}
	p.reaperOnce.Do(func() {
		go p.reapLoop()
	})
	return p
}

func (p *Pool) SetPrimaryAdminAccountID(accountID string) {
	p.mu.Lock()
	p.cfg.PrimaryAdminAccountID = strings.TrimSpace(accountID)
	p.mu.Unlock()
}

func (p *Pool) SetProxyURLForAccount(fn func(accountID string) string) {
	p.mu.Lock()
	p.cfg.ProxyURLForAccount = fn
	p.mu.Unlock()
}

func sanitizeAccountKey(accountID string) string {
	raw := strings.TrimSpace(accountID)
	if raw == "" {
		return "default"
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		ok := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '_' || ch == '-'
		if ok {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return "default"
	}
	return out
}

func copyDirFallback(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDirFallback(s, d); err != nil {
				return err
			}
			continue
		}
		in, err := os.Open(s)
		if err != nil {
			continue
		}
		out, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			_ = in.Close()
			continue
		}
		_, _ = io.Copy(out, in)
		_ = out.Close()
		_ = in.Close()
	}
	return nil
}

func (p *Pool) seedLegacyProfileIfAdmin(accountID, profileDir string) {
	if accountID == "" || p.cfg.PrimaryAdminAccountID == "" || accountID != p.cfg.PrimaryAdminAccountID {
		return
	}
	legacy := strings.TrimSpace(p.cfg.LegacyProfileDir)
	if legacy == "" || legacy == profileDir {
		return
	}
	if _, err := os.Stat(profileDir); err == nil {
		return
	}
	st, err := os.Stat(legacy)
	if err != nil || !st.IsDir() {
		return
	}
	if err := os.MkdirAll(filepath.Dir(profileDir), 0o700); err != nil {
		return
	}
	if err := os.Rename(legacy, profileDir); err != nil {
		_ = copyDirFallback(legacy, profileDir)
	}
}

func (p *Pool) Get(accountID string) (*Manager, error) {
	key := sanitizeAccountKey(accountID)
	now := time.Now()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("vnc pool closed")
	}
	if ex := p.entries[key]; ex != nil {
		ex.lastActive = now
		mgr := ex.mgr
		p.mu.Unlock()
		return mgr, nil
	}
	slot := -1
	for i := 0; i < p.cfg.MaxSlots; i++ {
		if !p.usedSlots[i] {
			slot = i
			break
		}
	}
	if slot < 0 {
		p.mu.Unlock()
		return nil, errors.New("no free cloud browser slots available")
	}
	profileDir := filepath.Join(p.cfg.BaseProfileDir, key)
	p.seedLegacyProfileIfAdmin(strings.TrimSpace(accountID), profileDir)
	proxyFn := p.cfg.ProxyURLForAccount
	baseDisp := p.cfg.BaseDisplayNum
	baseRFB := p.cfg.BaseRFBPort
	baseCDP := p.cfg.BaseCDPPort
	novncDir := p.cfg.NoVNCDir
	p.usedSlots[slot] = true
	p.mu.Unlock()

	proxyURL := ""
	if proxyFn != nil {
		proxyURL = strings.TrimSpace(proxyFn(strings.TrimSpace(accountID)))
	}
	mgr := &Manager{
		Display:    fmt.Sprintf(":%d", baseDisp+slot),
		RFBAddr:    fmt.Sprintf("127.0.0.1:%d", baseRFB+slot),
		CDPAddr:    fmt.Sprintf("127.0.0.1:%d", baseCDP+slot),
		Width:      DefaultWidth,
		Height:     DefaultHeight,
		ProfileDir: profileDir,
		NoVNCDir:   novncDir,
		ProxyURL:   proxyURL,
	}
	p.mu.Lock()
	if p.closed {
		delete(p.usedSlots, slot)
		p.mu.Unlock()
		return nil, errors.New("vnc pool closed")
	}
	if ex := p.entries[key]; ex != nil {
		delete(p.usedSlots, slot)
		ex.lastActive = time.Now()
		mgr = ex.mgr
		p.mu.Unlock()
		return mgr, nil
	}
	p.entries[key] = &poolEntry{
		accountID:  strings.TrimSpace(accountID),
		slot:       slot,
		mgr:        mgr,
		lastActive: time.Now(),
	}
	p.mu.Unlock()
	return mgr, nil
}

func (p *Pool) StatusFor(accountID string) Status {
	key := sanitizeAccountKey(accountID)
	p.mu.Lock()
	ex := p.entries[key]
	p.mu.Unlock()
	if ex != nil {
		return ex.mgr.Status()
	}
	_, _, _, _, missing := detectBinaries()
	return Status{
		Running:     false,
		Takeover:    false,
		CDPURL:      "",
		Width:       DefaultWidth,
		Height:      DefaultHeight,
		ViewerPath:  ViewerPath,
		WSPath:      WSPath,
		Available:   len(missing) == 0,
		MissingBins: missing,
	}
}

func (p *Pool) CDPURLFor(accountID string) string {
	key := sanitizeAccountKey(accountID)
	p.mu.Lock()
	ex := p.entries[key]
	p.mu.Unlock()
	if ex != nil {
		return "http://" + ex.mgr.CDPAddr
	}
	if mgr, err := p.Get(accountID); err == nil && mgr != nil {
		return "http://" + mgr.CDPAddr
	}
	return ""
}

func (p *Pool) reapLoop() {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case now := <-ticker.C:
			p.ReapIdle(now)
		}
	}
}

func (p *Pool) ReapIdle(now time.Time) int {
	p.mu.Lock()
	var victims []*poolEntry
	for key, ex := range p.entries {
		if ex.activeWS > 0 {
			continue
		}
		if now.Sub(ex.lastActive) < p.cfg.IdleTimeout {
			continue
		}
		victims = append(victims, ex)
		delete(p.entries, key)
		delete(p.usedSlots, ex.slot)
	}
	p.mu.Unlock()
	for _, v := range victims {
		_ = v.mgr.Stop()
	}
	return len(victims)
}

func (p *Pool) StopAll() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.stopCh)
	all := make([]*poolEntry, 0, len(p.entries))
	for k, ex := range p.entries {
		all = append(all, ex)
		delete(p.entries, k)
		delete(p.usedSlots, ex.slot)
	}
	p.mu.Unlock()
	for _, ex := range all {
		_ = ex.mgr.Stop()
	}
}

func (p *Pool) ServeWSForRequest(w http.ResponseWriter, r *http.Request, accountID string) {
	mgr, err := p.Get(accountID)
	if err != nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, err.Error())
		return
	}
	key := sanitizeAccountKey(accountID)
	p.mu.Lock()
	if ex := p.entries[key]; ex != nil {
		ex.activeWS++
		ex.lastActive = time.Now()
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if ex := p.entries[key]; ex != nil {
			if ex.activeWS > 0 {
				ex.activeWS--
			}
			ex.lastActive = time.Now()
		}
		p.mu.Unlock()
	}()
	mgr.ServeWS(w, r)
}

// RegisterPool registers per-account pooled VNC routes and static noVNC assets.
func RegisterPool(reg *router.Registry, pool *Pool, accountFromReq func(*http.Request) string) {
	acctOf := func(r *http.Request) string {
		if accountFromReq == nil {
			return ""
		}
		return strings.TrimSpace(accountFromReq(r))
	}

	reg.Handle(http.MethodGet, "/api/vnc/status", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, pool.StatusFor(acctOf(r)))
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/start", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			URL      string `json:"url"`
			Takeover *bool  `json:"takeover"`
		}
		if len(body) > 0 {
			_ = json.Unmarshal(body, &req)
		}
		takeover := true
		if req.Takeover != nil {
			takeover = *req.Takeover
		}
		mgr, err := pool.Get(acctOf(r))
		if err != nil {
			httpx.Error(w, r, http.StatusServiceUnavailable, err.Error())
			return nil
		}
		st, err := mgr.Start(r.Context(), req.URL, takeover)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, st)
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/stop", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		key := sanitizeAccountKey(acctOf(r))
		pool.mu.Lock()
		ex := pool.entries[key]
		pool.mu.Unlock()
		if ex == nil {
			httpx.JSON(w, r, http.StatusOK, pool.StatusFor(acctOf(r)))
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, ex.mgr.Stop())
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/navigate", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid JSON body")
			return nil
		}
		mgr, err := pool.Get(acctOf(r))
		if err != nil {
			httpx.Error(w, r, http.StatusServiceUnavailable, err.Error())
			return nil
		}
		st, err := mgr.Navigate(r.Context(), req.URL)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, st)
		return nil
	})

	reg.Handle(http.MethodPost, "/api/vnc/takeover", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Active bool   `json:"active"`
			By     string `json:"by"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid JSON body")
			return nil
		}
		mgr, err := pool.Get(acctOf(r))
		if err != nil {
			httpx.Error(w, r, http.StatusServiceUnavailable, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, mgr.SetTakeover(req.Active, req.By))
		return nil
	})

	serveHTML := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws: wss:; img-src 'self' data: blob:;")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pixVNCHTML)
	}

	reg.Handle(http.MethodGet, "/api/vnc/viewer", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		serveHTML(w)
		return nil
	})

	reg.Handle(http.MethodGet, "/api/vnc/viewer/{*filePath}", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		rel := strings.TrimPrefix(router.Param(r, "filePath"), "/")
		if rel == "" || rel == "pix-vnc.html" {
			serveHTML(w)
			return nil
		}
		if strings.Contains(rel, "..") || strings.ContainsRune(rel, 0) {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid path")
			return nil
		}
		for _, seg := range strings.Split(rel, "/") {
			if seg == "" || strings.HasPrefix(seg, ".") {
				httpx.Error(w, r, http.StatusBadRequest, "Invalid path")
				return nil
			}
		}
		baseAbs, err := filepath.EvalSymlinks(pool.cfg.NoVNCDir)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "noVNC assets not installed")
			return nil
		}
		cand := filepath.Join(baseAbs, filepath.FromSlash(rel))
		resolved, err := filepath.EvalSymlinks(cand)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		if resolved != baseAbs && !strings.HasPrefix(resolved, baseAbs+string(os.PathSeparator)) {
			httpx.Error(w, r, http.StatusForbidden, "Forbidden")
			return nil
		}
		f, err := os.Open(resolved)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			httpx.Error(w, r, http.StatusNotFound, "Asset not found")
			return nil
		}
		ext := strings.ToLower(filepath.Ext(resolved))
		switch ext {
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		default:
			if ct := mime.TypeByExtension(ext); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, f)
		return nil
	})
}
