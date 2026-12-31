package vnc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const (
	Group          = "vnc"
	WSPath         = "/ws/vnc"
	ViewerPath     = "/api/vnc/viewer/pix-vnc.html"
	DefaultDisplay = ":99"
	DefaultRFBAddr = "127.0.0.1:5900"
	DefaultCDPAddr = "127.0.0.1:9222"
	DefaultWidth   = 1280
	DefaultHeight  = 800
)

type Status struct {
	Running     bool     `json:"running"`
	Takeover    bool     `json:"takeover"`
	TakeoverBy  string   `json:"takeoverBy,omitempty"`
	CurrentURL  string   `json:"currentUrl,omitempty"`
	CDPURL      string   `json:"cdpUrl"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	StartedAt   string   `json:"startedAt,omitempty"`
	ViewerPath  string   `json:"viewerPath"`
	WSPath      string   `json:"wsPath"`
	Available   bool     `json:"available"`
	MissingBins []string `json:"missingBins,omitempty"`
}

type Manager struct {
	mu sync.Mutex

	Display    string
	RFBAddr    string
	CDPAddr    string
	Width      int
	Height     int
	ProfileDir string
	NoVNCDir   string
	ProxyURL   string

	xvfb       *exec.Cmd
	wm         *exec.Cmd
	x11vnc     *exec.Cmd
	browser    *exec.Cmd
	running    bool
	takeover   bool
	takeoverBy string
	currentURL string
	startedAt  time.Time
}

func NewManager() *Manager {
	profileDir := strings.TrimSpace(os.Getenv("ALMA_VNC_PROFILE_DIR"))
	if profileDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			profileDir = filepath.Join(home, "browser-profile")
		} else {
			profileDir = "/tmp/pix-browser-profile"
		}
	}
	novncDir := strings.TrimSpace(os.Getenv("ALMA_NOVNC_DIR"))
	if novncDir == "" {
		novncDir = "/usr/share/novnc"
	}
	return &Manager{
		Display:    DefaultDisplay,
		RFBAddr:    DefaultRFBAddr,
		CDPAddr:    DefaultCDPAddr,
		Width:      DefaultWidth,
		Height:     DefaultHeight,
		ProfileDir: profileDir,
		NoVNCDir:   novncDir,
	}
}

func validateURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("only http:// and https:// URLs are allowed")
	}
	if u.Host == "" {
		return "", errors.New("url host is required")
	}
	return u.String(), nil
}

func detectBinaries() (xvfbPath, x11vncPath, wmPath, browserPath string, missing []string) {
	var err error
	if xvfbPath, err = exec.LookPath("Xvfb"); err != nil {
		missing = append(missing, "Xvfb")
	}
	if x11vncPath, err = exec.LookPath("x11vnc"); err != nil {
		missing = append(missing, "x11vnc")
	}
	wmPath, _ = exec.LookPath("fluxbox")
	for _, cand := range []string{"chromium", "chromium-browser", "google-chrome"} {
		if p, e := exec.LookPath(cand); e == nil {
			browserPath = p
			break
		}
	}
	if browserPath == "" {
		missing = append(missing, "chromium")
	}
	return
}

func cmdAlive(cmd *exec.Cmd) bool {
	if cmd == nil || cmd.Process == nil {
		return false
	}
	return cmd.ProcessState == nil
}

func (m *Manager) refreshLocked() {
	if m.running && !cmdAlive(m.x11vnc) && !cmdAlive(m.xvfb) {
		m.running = false
		m.takeover = false
		m.takeoverBy = ""
		m.xvfb, m.wm, m.x11vnc, m.browser = nil, nil, nil, nil
	}
}

func (m *Manager) statusLocked() Status {
	m.refreshLocked()
	_, _, _, _, missing := detectBinaries()
	st := Status{
		Running:     m.running,
		Takeover:    m.takeover,
		TakeoverBy:  m.takeoverBy,
		CurrentURL:  m.currentURL,
		CDPURL:      "http://" + m.CDPAddr,
		Width:       m.Width,
		Height:      m.Height,
		ViewerPath:  ViewerPath,
		WSPath:      WSPath,
		Available:   len(missing) == 0,
		MissingBins: missing,
	}
	if m.running && !m.startedAt.IsZero() {
		st.StartedAt = m.startedAt.UTC().Format(time.RFC3339)
	}
	return st
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func displaySocketPath(display string) string {
	num := strings.TrimPrefix(display, ":")
	if i := strings.IndexByte(num, '.'); i >= 0 {
		num = num[:i]
	}
	return filepath.Join("/tmp/.X11-unix", "X"+num)
}

func displayLockPath(display string) string {
	num := strings.TrimPrefix(display, ":")
	if i := strings.IndexByte(num, '.'); i >= 0 {
		num = num[:i]
	}
	return filepath.Join("/tmp", ".X"+num+"-lock")
}

func waitForFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s", path)
}

func waitForTCP(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for TCP %s", addr)
}

func waitForCDP(cdpAddr string, timeout time.Duration) bool {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + cdpAddr + "/json/version")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

func stopCmd(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		_ = cmd.Process.Kill()
		<-done
	}
}

func (m *Manager) watchCmd(cmd *exec.Cmd) {
	go func() {
		_ = cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.x11vnc == cmd || m.xvfb == cmd {
			m.refreshLocked()
		}
	}()
}

func (m *Manager) Start(ctx context.Context, rawURL string, takeover bool) (Status, error) {
	cleanURL, err := validateURL(rawURL)
	if err != nil {
		return m.Status(), err
	}
	if cleanURL == "" {
		cleanURL = "https://www.google.com"
	}

	m.mu.Lock()
	m.refreshLocked()
	if m.running {
		m.takeover = takeover
		if !takeover {
			m.takeoverBy = ""
		}
		st := m.statusLocked()
		m.mu.Unlock()
		if strings.TrimSpace(rawURL) != "" {
			return m.Navigate(ctx, cleanURL)
		}
		return st, nil
	}
	xvfbPath, x11vncPath, wmPath, browserPath, missing := detectBinaries()
	if len(missing) > 0 {
		st := m.statusLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("missing VNC dependencies: %s", strings.Join(missing, ", "))
	}
	if err := os.MkdirAll(m.ProfileDir, 0o700); err != nil {
		st := m.statusLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("create browser profile dir: %w", err)
	}

	lockPath := displayLockPath(m.Display)
	sockPath := displaySocketPath(m.Display)
	if _, err := os.Stat(lockPath); err == nil {
		if _, serr := os.Stat(sockPath); serr != nil {
			_ = os.Remove(lockPath)
		}
	}

	cleanup := func() {
		stopCmd(m.browser)
		stopCmd(m.x11vnc)
		stopCmd(m.wm)
		stopCmd(m.xvfb)
		m.browser, m.x11vnc, m.wm, m.xvfb = nil, nil, nil, nil
		m.running = false
	}

	xvfb := exec.Command(xvfbPath, m.Display, "-screen", "0", fmt.Sprintf("%dx%dx24", m.Width, m.Height), "-ac", "-nolisten", "tcp")
	if err := xvfb.Start(); err != nil {
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("start Xvfb: %w", err)
	}
	m.xvfb = xvfb
	m.watchCmd(xvfb)
	if err := waitForFile(sockPath, 4*time.Second); err != nil {
		cleanup()
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("Xvfb display ready: %w", err)
	}

	env := append(os.Environ(), "DISPLAY="+m.Display)
	if wmPath != "" {
		wm := exec.Command(wmPath)
		wm.Env = env
		if err := wm.Start(); err == nil {
			m.wm = wm
			go func() { _ = wm.Wait() }()
		}
	}

	_, portStr, _ := net.SplitHostPort(m.RFBAddr)
	if portStr == "" {
		portStr = "5900"
	}
	x11vnc := exec.Command(x11vncPath,
		"-display", m.Display,
		"-rfbport", portStr,
		"-listen", "127.0.0.1",
		"-forever",
		"-shared",
		"-nopw",
		"-noxdamage",
		"-wait", "10",
		"-defer", "10",
	)
	x11vnc.Env = env
	if err := x11vnc.Start(); err != nil {
		cleanup()
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("start x11vnc: %w", err)
	}
	m.x11vnc = x11vnc
	m.watchCmd(x11vnc)
	if err := waitForTCP(m.RFBAddr, 5*time.Second); err != nil {
		cleanup()
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("x11vnc ready: %w", err)
	}

	cdpHost, cdpPortStr, _ := net.SplitHostPort(m.CDPAddr)
	if cdpHost == "" {
		cdpHost = "127.0.0.1"
	}
	if _, err := strconv.Atoi(cdpPortStr); err != nil {
		cdpPortStr = "9222"
	}
	browserArgs := []string{
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--remote-debugging-address="+cdpHost,
		"--remote-debugging-port="+cdpPortStr,
		"--user-data-dir="+m.ProfileDir,
		"--window-position=0,0",
		fmt.Sprintf("--window-size=%d,%d", m.Width, m.Height),
		"--start-maximized",
	}
	if p := strings.TrimSpace(m.ProxyURL); p != "" {
		browserArgs = append(browserArgs, "--proxy-server="+p, "--proxy-bypass-list=127.0.0.1;localhost")
	}
	browserArgs = append(browserArgs, cleanURL)
	browser := exec.Command(browserPath, browserArgs...)
	browser.Env = env
	if err := browser.Start(); err != nil {
		cleanup()
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("start chromium: %w", err)
	}
	m.browser = browser
	go func() { _ = browser.Wait() }()

	m.running = true
	m.takeover = takeover
	if takeover {
		m.takeoverBy = "user"
	} else {
		m.takeoverBy = ""
	}
	m.currentURL = cleanURL
	m.startedAt = time.Now()
	cdpAddr := m.CDPAddr
	st := m.statusLocked()
	m.mu.Unlock()

	if !waitForCDP(cdpAddr, 6*time.Second) {
		log.Printf("[vnc] warning: CDP endpoint %s not ready after 6s", cdpAddr)
	}
	return st, nil
}

func (m *Manager) Stop() Status {
	m.mu.Lock()
	browser, x11vnc, wm, xvfb := m.browser, m.x11vnc, m.wm, m.xvfb
	m.browser, m.x11vnc, m.wm, m.xvfb = nil, nil, nil, nil
	m.running = false
	m.takeover = false
	m.takeoverBy = ""
	m.startedAt = time.Time{}
	m.mu.Unlock()

	stopCmd(browser)
	stopCmd(x11vnc)
	stopCmd(wm)
	stopCmd(xvfb)
	return m.Status()
}

// ResetProfile stops the browser and clears all entries inside ProfileDir while
// preserving ProfileDir itself.
func (m *Manager) ResetProfile() (Status, error) {
	m.Stop()
	m.mu.Lock()
	profileDir := strings.TrimSpace(m.ProfileDir)
	m.mu.Unlock()
	if profileDir == "" {
		return m.Status(), nil
	}
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return m.Status(), err
	}
	entries, err := os.ReadDir(profileDir)
	if err != nil {
		return m.Status(), err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(profileDir, entry.Name())); err != nil {
			return m.Status(), err
		}
	}
	return m.Status(), nil
}

// Restart stops and restarts the shared browser while keeping the last URL and
// takeover state.
func (m *Manager) Restart(ctx context.Context) (Status, error) {
	m.mu.Lock()
	url := m.currentURL
	takeover := m.takeover
	m.mu.Unlock()
	m.Stop()
	return m.Start(ctx, url, takeover)
}

func (m *Manager) SetTakeover(active bool, by string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.takeover = active
	if active {
		if strings.TrimSpace(by) == "" {
			by = "user"
		}
		m.takeoverBy = by
	} else {
		m.takeoverBy = ""
	}
	return m.statusLocked()
}

func (m *Manager) Navigate(ctx context.Context, rawURL string) (Status, error) {
	cleanURL, err := validateURL(rawURL)
	if err != nil {
		return m.Status(), err
	}
	if cleanURL == "" {
		return m.Status(), errors.New("url is required")
	}
	st := m.Status()
	if !st.Running {
		return m.Start(ctx, cleanURL, st.Takeover)
	}
	if err := navigateViaCDP(ctx, m.CDPAddr, cleanURL); err != nil {
		return m.Status(), err
	}
	m.mu.Lock()
	m.currentURL = cleanURL
	out := m.statusLocked()
	m.mu.Unlock()
	return out, nil
}

func navigateViaCDP(ctx context.Context, cdpAddr, targetURL string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + cdpAddr + "/json/list")
	if err == nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		var targets []struct {
			Type                 string `json:"type"`
			WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
		}
		if json.Unmarshal(body, &targets) == nil {
			for _, tgt := range targets {
				if tgt.Type == "page" && tgt.WebSocketDebuggerURL != "" {
					nctx, cancel := context.WithTimeout(ctx, 5*time.Second)
					ws, _, derr := websocket.Dial(nctx, tgt.WebSocketDebuggerURL, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
					if derr == nil {
						msg, _ := json.Marshal(map[string]any{
							"id":     1,
							"method": "Page.navigate",
							"params": map[string]any{"url": targetURL},
						})
						werr := ws.Write(nctx, websocket.MessageText, msg)
						_ = ws.Close(websocket.StatusNormalClosure, "")
						cancel()
						if werr == nil {
							return nil
						}
					} else {
						cancel()
					}
					break
				}
			}
		}
	}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+cdpAddr+"/json/new?"+url.QueryEscape(targetURL), nil)
	if rerr != nil {
		return rerr
	}
	nresp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cdp navigate failed: %w", err)
	}
	_ = nresp.Body.Close()
	if nresp.StatusCode >= 300 {
		return fmt.Errorf("cdp navigate returned HTTP %d", nresp.StatusCode)
	}
	return nil
}
