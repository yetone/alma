package easytier

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const Group = "easytier"

const maxRecentLogs = 50

var (
	secretTOMLRE = regexp.MustCompile(`(?im)(network_secret\s*=\s*)("[^"]*"|'[^']*'|[^\s#]+)`)
	secretKVRE   = regexp.MustCompile(`(?i)(network_secret["']?\s*[:=]\s*["']?)([^"',\s}]+)`)
)

type Config struct {
	ConfigPath string
	CoreBin    string
	CLIBin     string
	RPCPortal  string
	LogLevel   string
}

func ConfigFromEnv(execPath string) Config {
	rpc := strings.TrimSpace(os.Getenv("ALMA_EASYTIER_RPC_PORTAL"))
	if rpc == "" {
		rpc = "127.0.0.1:15888"
	}
	level := strings.TrimSpace(os.Getenv("ALMA_EASYTIER_LOG_LEVEL"))
	if level == "" {
		level = "info"
	}
	return Config{
		ConfigPath: strings.TrimSpace(os.Getenv("ALMA_EASYTIER_CONFIG")),
		CoreBin:    findBinary("ALMA_EASYTIER_CORE_BIN", "easytier-core", execPath),
		CLIBin:     findBinary("ALMA_EASYTIER_CLI_BIN", "easytier-cli", execPath),
		RPCPortal:  rpc,
		LogLevel:   level,
	}
}

func findBinary(envKey, name, execPath string) string {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		return v
	}
	candidates := make([]string, 0, 2)
	if home := strings.TrimSpace(os.Getenv("ALMA_SERVER_HOME")); home != "" {
		candidates = append(candidates, filepath.Join(home, "resources", "easytier", name))
	}
	if execPath != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(execPath), "..", "resources", "easytier", name))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found
	}
	return ""
}

func RedactTOML(raw string) string {
	return secretTOMLRE.ReplaceAllString(raw, `${1}"<REDACTED>"`)
}

func RedactSecrets(line string) string {
	out := secretTOMLRE.ReplaceAllString(line, `${1}"<REDACTED>"`)
	out = secretKVRE.ReplaceAllString(out, `${1}<REDACTED>`)
	return out
}

func sanitizeValue(val any) any {
	switch typed := val.(type) {
	case string:
		return RedactSecrets(typed)
	case []any:
		out := make([]any, len(typed))
		for idx, item := range typed {
			out[idx] = sanitizeValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if strings.EqualFold(key, "config") || strings.EqualFold(key, "network_secret") {
				continue
			}
			out[key] = sanitizeValue(item)
		}
		return out
	default:
		return val
	}
}

func sanitizeNodeJSON(raw []byte) any {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	return sanitizeValue(parsed)
}

type Supervisor struct {
	cfg Config

	mu           sync.Mutex
	started      bool
	closed       bool
	cancel       context.CancelFunc
	done         chan struct{}
	restartCh    chan struct{}
	cmd          *exec.Cmd
	running      bool
	pid          int
	startedAt    time.Time
	restartCount int
	lastError    string
	recentLogs   []string
}

func New(cfg Config) *Supervisor {
	if cfg.RPCPortal == "" {
		cfg.RPCPortal = "127.0.0.1:15888"
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	return &Supervisor{
		cfg:       cfg,
		restartCh: make(chan struct{}, 1),
	}
}

func (s *Supervisor) Enabled() bool {
	return s != nil && s.cfg.ConfigPath != ""
}

func (s *Supervisor) Start(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	s.mu.Lock()
	if s.started || s.closed {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.started = true
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()

	go s.loop(runCtx, done)
}

func (s *Supervisor) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	backoff := time.Second
	const maxBackoff = 15 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		ranAt, requestedRestart, err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.setError(err.Error())
		}
		if requestedRestart {
			backoff = time.Second
			continue
		}
		if !ranAt.IsZero() && time.Since(ranAt) >= 30*time.Second {
			backoff = time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.restartCh:
			timer.Stop()
			backoff = time.Second
		case <-timer.C:
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func (s *Supervisor) runOnce(ctx context.Context) (time.Time, bool, error) {
	if s.cfg.CoreBin == "" {
		return time.Time{}, false, errors.New("easytier-core binary not found")
	}
	if _, err := os.Stat(s.cfg.ConfigPath); err != nil {
		return time.Time{}, false, fmt.Errorf("easytier config unavailable: %w", err)
	}
	args := []string{
		"-c", s.cfg.ConfigPath,
		"--rpc-portal", s.cfg.RPCPortal,
		"--console-log-level", s.cfg.LogLevel,
	}
	cmd := exec.Command(s.cfg.CoreBin, args...)
	setProcGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return time.Time{}, false, err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return time.Time{}, false, err
	}
	startedAt := time.Now()
	pid := cmd.Process.Pid

	s.mu.Lock()
	s.cmd = cmd
	s.running = true
	s.pid = pid
	s.startedAt = startedAt
	s.lastError = ""
	s.mu.Unlock()

	log.Printf("[easytier] started pid=%d rpc=%s", pid, s.cfg.RPCPortal)

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		s.captureLogs(stdout)
	}()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	requestedRestart := false
	var waitErr error
	select {
	case waitErr = <-waitCh:
	case <-ctx.Done():
		stopProcGroup(pid, waitCh, 2*time.Second)
	case <-s.restartCh:
		requestedRestart = true
		stopProcGroup(pid, waitCh, 1500*time.Millisecond)
	}
	<-readerDone

	s.mu.Lock()
	s.cmd = nil
	s.running = false
	s.pid = 0
	if ctx.Err() == nil {
		s.restartCount++
	}
	s.mu.Unlock()

	if waitErr != nil && !requestedRestart && ctx.Err() == nil {
		log.Printf("[easytier] exited pid=%d err=%s", pid, RedactSecrets(waitErr.Error()))
		return startedAt, false, errors.New(RedactSecrets(waitErr.Error()))
	}
	return startedAt, requestedRestart, nil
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

func (s *Supervisor) captureLogs(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := RedactSecrets(scanner.Text())
		log.Printf("[easytier] %s", line)
		s.appendLog(line)
	}
}

func (s *Supervisor) appendLog(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recentLogs = append(s.recentLogs, line)
	if len(s.recentLogs) > maxRecentLogs {
		s.recentLogs = append([]string(nil), s.recentLogs[len(s.recentLogs)-maxRecentLogs:]...)
	}
}

func (s *Supervisor) setError(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastError = RedactSecrets(msg)
}

func (s *Supervisor) Restart() error {
	if !s.Enabled() {
		return errors.New("easytier is not enabled")
	}
	s.mu.Lock()
	started := s.started
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errors.New("easytier supervisor is closed")
	}
	if !started {
		return errors.New("easytier supervisor has not started")
	}
	select {
	case s.restartCh <- struct{}{}:
	default:
	}
	return nil
}

func (s *Supervisor) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(4 * time.Second):
		}
	}
}

func (s *Supervisor) RedactedConfig() (map[string]any, error) {
	if !s.Enabled() {
		return nil, errors.New("easytier is not enabled")
	}
	data, err := os.ReadFile(s.cfg.ConfigPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"configPath": s.cfg.ConfigPath,
		"content":    RedactTOML(string(data)),
	}, nil
}

func (s *Supervisor) Status(ctx context.Context) map[string]any {
	if s == nil {
		return map[string]any{"enabled": false, "running": false}
	}
	s.mu.Lock()
	running := s.running
	pid := s.pid
	startedAt := s.startedAt
	restartCount := s.restartCount
	lastError := s.lastError
	logs := append([]string(nil), s.recentLogs...)
	s.mu.Unlock()

	startedStr := ""
	if !startedAt.IsZero() && running {
		startedStr = startedAt.UTC().Format(time.RFC3339)
	}
	out := map[string]any{
		"enabled":      s.Enabled(),
		"running":      running,
		"pid":          pid,
		"startedAt":    startedStr,
		"restartCount": restartCount,
		"lastError":    lastError,
		"configPath":   s.cfg.ConfigPath,
		"rpcPortal":    s.cfg.RPCPortal,
		"coreBin":      s.cfg.CoreBin,
		"recentLogs":   logs,
	}
	if !running || s.cfg.CLIBin == "" {
		return out
	}
	var cliErrors []string
	if raw, err := s.runCLI(ctx, "node"); err != nil {
		cliErrors = append(cliErrors, "node: "+RedactSecrets(err.Error()))
	} else if sanitized := sanitizeNodeJSON(raw); sanitized != nil {
		out["node"] = sanitized
	}
	if raw, err := s.runCLI(ctx, "peer"); err != nil {
		cliErrors = append(cliErrors, "peer: "+RedactSecrets(err.Error()))
	} else {
		var peers any
		if json.Unmarshal(raw, &peers) == nil {
			out["peers"] = sanitizeValue(peers)
		}
	}
	if raw, err := s.runCLI(ctx, "route"); err != nil {
		cliErrors = append(cliErrors, "route: "+RedactSecrets(err.Error()))
	} else {
		var routes any
		if json.Unmarshal(raw, &routes) == nil {
			out["routes"] = sanitizeValue(routes)
		}
	}
	if len(cliErrors) > 0 {
		out["cliError"] = strings.Join(cliErrors, "; ")
	}
	return out
}

func (s *Supervisor) runCLI(ctx context.Context, subcmd string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, s.cfg.CLIBin, "-p", s.cfg.RPCPortal, "-o", "json", subcmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}
