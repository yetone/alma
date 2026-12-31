package easytier

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Tunnel struct {
	cfg          *Config
	coreBin      string
	tmpDir       string
	tomlPath     string
	rpcAddr      string
	fwdAddr      string
	localBaseURL string
	proxyServer  *http.Server
	proxyLn      net.Listener

	cancel   context.CancelFunc
	done     chan struct{}
	stopOnce sync.Once

	mu      sync.Mutex
	pid     int
	lastErr string
	sessionMu    sync.RWMutex
	sessionToken string
}

func (t *Tunnel) SetSessionToken(tok string) {
	if t == nil {
		return
	}
	t.sessionMu.Lock()
	t.sessionToken = strings.TrimSpace(tok)
	t.sessionMu.Unlock()
}

func (t *Tunnel) SessionToken() string {
	if t == nil {
		return ""
	}
	t.sessionMu.RLock()
	defer t.sessionMu.RUnlock()
	return t.sessionToken
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return addr.Port, nil
}

func Start(parentCtx context.Context, cfg *Config) (*Tunnel, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	coreBin, err := FindCoreBin()
	if err != nil {
		return nil, err
	}
	rpcPort, err := freeLoopbackPort()
	if err != nil {
		return nil, fmt.Errorf("allocate rpc port: %w", err)
	}
	fwdPort, err := freeLoopbackPort()
	if err != nil {
		return nil, fmt.Errorf("allocate forward port: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "alma-easytier-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	_ = os.Chmod(tmpDir, 0o700)
	tomlPath := filepath.Join(tmpDir, "client.toml")
	tomlBody := RenderRuntimeTOML(cfg, fwdPort)
	if err := os.WriteFile(tomlPath, []byte(tomlBody), 0o600); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("write runtime config: %w", err)
	}

	fwdAddr := fmt.Sprintf("127.0.0.1:%d", fwdPort)
	tunnel := &Tunnel{
		cfg:      cfg,
		coreBin:  coreBin,
		tmpDir:   tmpDir,
		tomlPath: tomlPath,
		rpcAddr:  fmt.Sprintf("127.0.0.1:%d", rpcPort),
		fwdAddr:  fwdAddr,
		done:     make(chan struct{}),
	}
	proxyLn, proxySrv, err := startAuthProxyWithSession(fwdAddr, cfg.AuthUsername, cfg.AuthPassword, tunnel.SessionToken)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("start local auth proxy: %w", err)
	}

	ctx, cancel := context.WithCancel(parentCtx)
	tunnel.cancel = cancel
	tunnel.localBaseURL = "http://" + proxyLn.Addr().String()
	tunnel.proxyServer = proxySrv
	tunnel.proxyLn = proxyLn

	go func() {
		if serveErr := proxySrv.Serve(proxyLn); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("[alma-easytier] auth proxy error: %v", serveErr)
		}
	}()
	go tunnel.supervise(ctx)
	return tunnel, nil
}

func startAuthProxy(targetAddr, username, password string) (net.Listener, *http.Server, error) {
	return startAuthProxyWithSession(targetAddr, username, password, nil)
}

func startAuthProxyWithSession(targetAddr, username, password string, sessionFn func() string) (net.Listener, *http.Server, error) {
	targetURL, err := url.Parse("http://" + targetAddr)
	if err != nil {
		return nil, nil, err
	}
	authHeader := ""
	if username != "" || password != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		authHeader = "Basic " + creds
	}
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 0,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Transport:     transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.Out.Host = targetURL.Host
			pr.Out.Header.Set("X-Alma-Client-Role", "client")
			if authHeader != "" {
				pr.Out.Header.Set("Authorization", authHeader)
			}
			if sessionFn != nil && pr.Out.Header.Get("X-Pix-Session") == "" {
				if tok := sessionFn(); tok != "" {
					pr.Out.Header.Set("X-Pix-Session", tok)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, `{"error":"easytier tunnel unavailable"}`)
		},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	srv := &http.Server{
		Handler:           proxy,
		ReadHeaderTimeout: 30 * time.Second,
	}
	return ln, srv, nil
}

func (t *Tunnel) LocalBaseURL() string { return t.localBaseURL }
func (t *Tunnel) ForwardAddr() string  { return t.fwdAddr }
func (t *Tunnel) RPCAddr() string      { return t.rpcAddr }
func (t *Tunnel) TempDir() string      { return t.tmpDir }

type PeerInfo struct {
	ID          string `json:"id"`
	Hostname    string `json:"hostname"`
	IPv4        string `json:"ipv4"`
	CIDR        string `json:"cidr"`
	Cost        string `json:"cost"`
	LatMS       string `json:"lat_ms"`
	LossRate    string `json:"loss_rate"`
	TunnelProto string `json:"tunnel_proto"`
	NATType     string `json:"nat_type"`
	Version     string `json:"version"`
}

func (t *Tunnel) Config() *Config {
	if t == nil || t.cfg == nil {
		return nil
	}
	cp := *t.cfg
	if t.cfg.Peers != nil {
		cp.Peers = append([]string(nil), t.cfg.Peers...)
	}
	if t.cfg.Listeners != nil {
		cp.Listeners = append([]string(nil), t.cfg.Listeners...)
	}
	return &cp
}

func (t *Tunnel) IsRunning() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pid > 0
}

func (t *Tunnel) PID() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pid
}

func (t *Tunnel) LastError() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastErr
}

func (t *Tunnel) Peers(ctx context.Context) ([]PeerInfo, error) {
	if t == nil {
		return nil, errors.New("tunnel is nil")
	}
	cli := FindCLIBin()
	if cli == "" {
		return nil, errors.New("easytier-cli binary not found")
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, cli, "-p", t.rpcAddr, "-o", "json", "peer")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(t.scrub(msg))
	}
	var peers []PeerInfo
	if err := json.Unmarshal(stdout.Bytes(), &peers); err != nil {
		return nil, err
	}
	return peers, nil
}

func (t *Tunnel) supervise(ctx context.Context) {
	defer close(t.done)
	backoff := time.Second
	const maxBackoff = 8 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		startedAt, err := t.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			t.setLastErr(err.Error())
		}
		if !startedAt.IsZero() && time.Since(startedAt) >= 30*time.Second {
			backoff = time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func (t *Tunnel) runOnce(ctx context.Context) (time.Time, error) {
	args := []string{
		"-c", t.tomlPath,
		"--rpc-portal", t.rpcAddr,
		"--console-log-level", "info",
	}
	cmd := exec.Command(t.coreBin, args...)
	setProcGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return time.Time{}, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return time.Time{}, err
	}
	startedAt := time.Now()
	pid := cmd.Process.Pid
	t.mu.Lock()
	t.pid = pid
	t.mu.Unlock()
	log.Printf("[alma-easytier] started easytier-core pid=%d target=%s fwd=%s", pid, t.cfg.TargetAddr, t.fwdAddr)

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		t.captureLogs(stdout)
	}()
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-waitCh:
	case <-ctx.Done():
		stopProcGroup(pid, waitCh, 2*time.Second)
	}
	<-readerDone

	t.mu.Lock()
	t.pid = 0
	t.mu.Unlock()
	if waitErr != nil && ctx.Err() == nil {
		msg := t.scrub(waitErr.Error())
		log.Printf("[alma-easytier] exited pid=%d err=%s", pid, msg)
		return startedAt, errors.New(msg)
	}
	return startedAt, nil
}

func stopProcGroup(pid int, waitCh <-chan error, grace time.Duration) {
	signalProcGroup(pid, syscall.SIGTERM)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-waitCh:
		return
	case <-timer.C:
		signalProcGroup(pid, syscall.SIGKILL)
		killTimer := time.NewTimer(time.Second)
		defer killTimer.Stop()
		select {
		case <-waitCh:
		case <-killTimer.C:
		}
	}
}

func (t *Tunnel) scrub(line string) string {
	out := RedactSecrets(line)
	if t.cfg.NetworkSecret != "" {
		out = strings.ReplaceAll(out, t.cfg.NetworkSecret, "<REDACTED>")
	}
	if t.cfg.AuthPassword != "" {
		out = strings.ReplaceAll(out, t.cfg.AuthPassword, "<REDACTED>")
	}
	return out
}

func (t *Tunnel) captureLogs(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		log.Printf("[alma-easytier] %s", t.scrub(scanner.Text()))
	}
}

func (t *Tunnel) setLastErr(msg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastErr = t.scrub(msg)
}

func (t *Tunnel) WaitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 3 * time.Second}
	healthURL := t.localBaseURL + "/api/health"
	var lastErr error
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			if resp.StatusCode == http.StatusUnauthorized {
				return errors.New("EasyTier tunnel reached server, but Basic Auth was rejected (401)")
			}
			lastErr = fmt.Errorf("health check returned HTTP %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		if !time.Now().Before(deadline) {
			t.mu.Lock()
			sidecarErr := t.lastErr
			t.mu.Unlock()
			if sidecarErr != "" {
				return fmt.Errorf("timed out waiting for EasyTier tunnel (%s): %v (sidecar: %s)", t.cfg.TargetAddr, lastErr, sidecarErr)
			}
			return fmt.Errorf("timed out waiting for EasyTier tunnel (%s): %v", t.cfg.TargetAddr, lastErr)
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (t *Tunnel) Stop() {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() {
		t.cancel()
		if t.proxyServer != nil {
			sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = t.proxyServer.Shutdown(sctx)
			scancel()
		}
		select {
		case <-t.done:
		case <-time.After(4 * time.Second):
		}
		if t.tmpDir != "" {
			_ = os.RemoveAll(t.tmpDir)
		}
	})
}
