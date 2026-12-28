// Package acproutes serves the ACP agents' own routes of server.ts in Go:
// GET /api/acp/agy-usage (agy-usage.ts, G186), the Antigravity quota shown
// under an agy provider in Settings → Providers, and GET
// /api/acp/subagents/:toolUseId (acp-subagent-transcript.ts, G187).
package acproutes

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/router"
)

// Group is the routes' kill-switch name.
const Group = "acp-routes"

// Service serves the group.
type Service struct {
	Host acpsession.Host
	// Run runs a command and gives its output (exec; a test sets it).
	Run func(ctx context.Context, bin string, args, env []string) (stdout, stderr string, err error)
	// Timeout is readAgyUsage's 20s.
	Timeout time.Duration
	// Runs is readSubagentRun's state (G187); Now is Date.now() (a test
	// sets it).
	Runs SubagentRuns
	Now  func() time.Time
	// AccountDir resolves the folder of an AgentAccount (agent, id) for
	// per-account usage queries such as GET /api/acp/agy-usage?accountId=...
	AccountDir func(agent, accountID string) (string, bool)
}

func (s *Service) now() float64 {
	t := time.Now()
	if s.Now != nil {
		t = s.Now()
	}
	return float64(t.UnixNano()) / 1e6
}

// Register adds the routes, in Node's order.
func (s *Service) Register(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/acp/agy-usage", Group, false, s.agyUsage)
	r.Handle(http.MethodGet, "/api/acp/subagents/:toolUseId", Group, false, s.subagentRun) // G187
}

// Window is an AgyUsageWindow.
type Window struct {
	Group     string
	Window    string
	Remaining float64
	ResetsAt  string // "" when agy has none
}

// Object is the window as JSON.
func (w Window) Object() *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("group", w.Group)
	o.Set("window", w.Window)
	o.Set("remaining", w.Remaining)
	if w.ResetsAt != "" {
		o.Set("resetsAt", w.ResetsAt)
	}
	return o
}

var (
	pctRe      = lazyre.New(`^(\d+(?:\.\d+)?)\s*%$`)
	fiveHourRe = lazyre.New(`(?i)five\s*hour|5\s*h`)
	weekRe     = lazyre.New(`(?i)week`)
	agyEmailRe = lazyre.New(`(?i)signed in as\s+([^\s(]+)`)
)

// resetTime is Date.parse of the reset column for the forms agy prints (an
// ISO time with a zone, or a date); ok=false for one Go does not read as
// Node would.
func resetTime(s string) (t time.Time, ok bool) {
	if s == "" {
		return time.Time{}, true
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseAgyUsage is parseAgyUsage: one window per tab-separated row with a
// percentage; ok=false when a reset time is in a form Go does not read.
func ParseAgyUsage(out string) (rows []Window, ok bool) {
	rows = []Window{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		raw := strings.Split(line, "\t")
		cols := make([]string, len(raw))
		for i, c := range raw {
			cols[i] = jsonx.TrimJS(c)
		}
		if len(cols) < 3 {
			continue
		}
		m := pctRe.FindStringSubmatch(cols[2])
		if m == nil || cols[0] == "" {
			continue
		}
		label := cols[1]
		win := label
		if fiveHourRe.MatchString(label) {
			win = "fiveHour"
		} else if weekRe.MatchString(label) {
			win = "weekly"
		}
		pct, _ := strconv.ParseFloat(m[1], 64)
		row := Window{Group: cols[0], Window: win, Remaining: math.Max(0, math.Min(100, pct))}
		if len(cols) > 3 {
			t, good := resetTime(cols[3])
			if !good {
				return nil, false
			}
			if !t.IsZero() && t.UnixMilli() > 0 {
				row.ResetsAt = t.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
		rows = append(rows, row)
	}
	return rows, true
}

// withEnv is {...process.env, [key]: value}.
func withEnv(environ []string, key, value string, win bool) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if name == key || (win && strings.EqualFold(name, key)) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}

func runCommand(ctx context.Context, bin string, args, env []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// agyNoUpdateEnv keeps `agy usage` from starting agy's background
// updater. When its last check is over 15 minutes old, agy spawns the
// updater, which opens a console window of its own on Windows (no flag
// of ours hides it), so opening an Antigravity provider in Settings
// flashed a window (X: @Xezn_w). Chat sessions (`agy acp`) still update.
const agyNoUpdateEnv = "AGY_CLI_DISABLE_AUTO_UPDATE"

type deferErr struct{}

func (deferErr) Error() string { return "left to Node" }

// ReadAgyUsage is readAgyUsage: `agy usage`'s windows for the default login,
// or why there are none.
func (s *Service) ReadAgyUsage(ctx context.Context) ([]Window, error) {
	return s.ReadAgyUsageIn(ctx, "")
}

// ReadAgentLoginStatusIn checks the CLI's login status for agent ("claude",
// "codex", or "agy") isolated to dir.
func (s *Service) ReadAgentLoginStatusIn(ctx context.Context, agent, dir string) (signedIn bool, email string) {
	switch agent {
	case "agy":
		return s.ReadAgyLoginStatusIn(ctx, dir)
	case "claude":
		return s.readClaudeLoginStatusIn(ctx, dir)
	case "codex":
		return s.readCodexLoginStatusIn(ctx, dir)
	default:
		return false, ""
	}
}

// RunAgentLoginIn launches the CLI's interactive browser OAuth sign-in for
// agent ("claude", "codex", or "agy") isolated to dir.
func (s *Service) RunAgentLoginIn(ctx context.Context, agent, dir string) error {
	switch agent {
	case "agy":
		return s.RunAgyLoginIn(ctx, dir)
	case "claude":
		return s.runClaudeLoginIn(ctx, dir)
	case "codex":
		return s.runCodexLoginIn(ctx, dir)
	default:
		return errString("unsupported agent for login: " + agent)
	}
}

func (s *Service) cliBaseEnv() (environ []string, win bool) {
	key, value := s.Host.AugmentedAcpPath()
	if s.Host.Environ != nil {
		environ = s.Host.Environ()
	}
	win = s.Host.GOOS == "windows"
	environ = withEnv(environ, key, value, win)
	return environ, win
}

func (s *Service) readClaudeLoginStatusIn(ctx context.Context, dir string) (bool, string) {
	bin := s.Host.FindCommand("claude")
	if bin == "" {
		return false, ""
	}
	timeout := s.Timeout
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	environ, win := s.cliBaseEnv()
	for _, g := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"} {
		environ = withEnv(environ, g, "", win)
	}
	if dir != "" {
		environ = withEnv(environ, "CLAUDE_CONFIG_DIR", dir, win)
	}
	run := s.Run
	if run == nil {
		run = runCommand
	}
	stdout, _, err := run(ctx, bin, []string{"auth", "status"}, environ)
	if err != nil && strings.TrimSpace(stdout) == "" {
		return false, ""
	}
	v, perr := jsonx.Parse([]byte(stdout))
	if perr != nil {
		return false, ""
	}
	o, ok := jsonx.AsObject(v)
	if !ok || o == nil || o.Val("loggedIn") != true {
		return false, ""
	}
	email, _ := o.Val("email").(string)
	return true, strings.TrimSpace(email)
}

func (s *Service) runClaudeLoginIn(ctx context.Context, dir string) error {
	bin := s.Host.FindCommand("claude")
	if bin == "" {
		return errString("claude is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	environ, win := s.cliBaseEnv()
	for _, g := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"} {
		environ = withEnv(environ, g, "", win)
	}
	if dir != "" {
		environ = withEnv(environ, "CLAUDE_CONFIG_DIR", dir, win)
	}
	run := s.Run
	if run == nil {
		run = runCommand
	}
	_, stderr, err := run(ctx, bin, []string{"auth", "login"}, environ)
	if err != nil {
		lines := strings.Split(jsonx.TrimJS(stderr), "\n")
		if last := lines[len(lines)-1]; last != "" {
			return errString(last)
		}
		return err
	}
	return nil
}

func (s *Service) readCodexLoginStatusIn(ctx context.Context, dir string) (bool, string) {
	bin := s.Host.FindCommand("codex")
	if bin == "" {
		return false, ""
	}
	timeout := s.Timeout
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	environ, win := s.cliBaseEnv()
	if dir != "" {
		environ = withEnv(environ, "CODEX_HOME", dir, win)
	}
	run := s.Run
	if run == nil {
		run = runCommand
	}
	stdout, stderr, err := run(ctx, bin, []string{"login", "status"}, environ)
	combined := strings.ToLower(stdout + "\n" + stderr)
	if err != nil || strings.Contains(combined, "not logged in") {
		return false, ""
	}
	return strings.TrimSpace(stdout+stderr) != "", ""
}

func (s *Service) runCodexLoginIn(ctx context.Context, dir string) error {
	bin := s.Host.FindCommand("codex")
	if bin == "" {
		return errString("codex is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	environ, win := s.cliBaseEnv()
	if dir != "" {
		environ = withEnv(environ, "CODEX_HOME", dir, win)
	}
	run := s.Run
	if run == nil {
		run = runCommand
	}
	_, stderr, err := run(ctx, bin, []string{"login"}, environ)
	if err != nil {
		lines := strings.Split(jsonx.TrimJS(stderr), "\n")
		if last := lines[len(lines)-1]; last != "" {
			return errString(last)
		}
		return err
	}
	return nil
}

// ReadAgyLoginStatusIn checks `agy login --status` isolated to homeDir (""
// for the default login) and returns whether it is signed in and its email.
func (s *Service) ReadAgyLoginStatusIn(ctx context.Context, homeDir string) (signedIn bool, email string) {
	bin, environ, win := s.agyCommandEnv()
	if bin == "" {
		return false, ""
	}
	timeout := s.Timeout
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmdEnv := s.agyIsolatedEnv(environ, homeDir, win)
	run := s.Run
	if run == nil {
		run = runCommand
	}
	stdout, stderr, err := run(ctx, bin, []string{"login", "--status"}, cmdEnv)
	if err != nil {
		return false, ""
	}
	combined := stdout + "\n" + stderr
	if m := agyEmailRe.FindStringSubmatch(combined); m != nil {
		return true, strings.TrimSpace(m[1])
	}
	return true, ""
}

// RunAgyLoginIn runs `agy login` isolated to homeDir (opening the system
// browser for Google OAuth) and waits until sign-in completes or ctx ends.
func (s *Service) RunAgyLoginIn(ctx context.Context, homeDir string) error {
	bin, environ, win := s.agyCommandEnv()
	if bin == "" {
		return errString("agy is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmdEnv := s.agyIsolatedEnv(environ, homeDir, win)
	run := s.Run
	if run == nil {
		run = runCommand
	}
	_, stderr, err := run(ctx, bin, []string{"login"}, cmdEnv)
	if err != nil {
		lines := strings.Split(jsonx.TrimJS(stderr), "\n")
		if last := lines[len(lines)-1]; last != "" {
			return errString(last)
		}
		return err
	}
	return nil
}

func (s *Service) agyCommandEnv() (bin string, environ []string, win bool) {
	key, value := s.Host.AugmentedAcpPath()
	env := map[string]string{"AGY_BIN": ""}
	if s.Host.Getenv != nil {
		env["AGY_BIN"] = s.Host.Getenv("AGY_BIN")
	}
	bin = s.Host.ResolveAgyCliPath(value, env)
	if s.Host.Environ != nil {
		environ = s.Host.Environ()
	}
	win = s.Host.GOOS == "windows"
	environ = withEnv(withEnv(environ, key, value, win), agyNoUpdateEnv, "true", win)
	return bin, environ, win
}

func (s *Service) agyIsolatedEnv(environ []string, homeDir string, win bool) []string {
	if homeDir == "" {
		return environ
	}
	homeKey := "HOME"
	if win {
		homeKey = "USERPROFILE"
	}
	return withEnv(withEnv(environ, homeKey, homeDir, win), "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1", win)
}

// ReadAgyUsageIn runs `agy usage` isolated to homeDir ("" for the default
// login): on Unix it sets HOME=homeDir, on Windows USERPROFILE=homeDir.
func (s *Service) ReadAgyUsageIn(ctx context.Context, homeDir string) ([]Window, error) {
	bin, environ, win := s.agyCommandEnv()
	if bin == "" {
		return nil, errString("agy is not installed")
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := s.Run
	if run == nil {
		run = runCommand
	}
	cmdEnv := s.agyIsolatedEnv(environ, homeDir, win)
	stdout, stderr, err := run(ctx, bin, []string{"usage"}, cmdEnv)
	rows, ok := ParseAgyUsage(stdout)
	if !ok {
		return nil, deferErr{}
	}
	if len(rows) > 0 {
		return rows, nil
	}
	lines := strings.Split(jsonx.TrimJS(stderr), "\n")
	why := lines[len(lines)-1]
	if why == "" {
		why = "no quota in agy usage"
		var exit *exec.ExitError
		if errors.As(err, &exit) || (err != nil && ctx.Err() != nil) {
			why = "Command failed: " + bin + " usage\n" // execFile's message, stderr empty
		} else if err != nil {
			why = err.Error()
		}
	}
	return nil, errString(why)
}

type errString string

func (e errString) Error() string { return string(e) }

// GET /api/acp/agy-usage[?accountId=...] → {windows}, or 500 {error}.
func (s *Service) agyUsage(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	homeDir := ""
	if acctID := strings.TrimSpace(r.URL.Query().Get("accountId")); acctID != "" {
		if s.AccountDir == nil {
			httpx.Error(w, r, http.StatusBadRequest, "no such account")
			return nil
		}
		dir, ok := s.AccountDir("agy", acctID)
		if !ok || dir == "" {
			httpx.Error(w, r, http.StatusBadRequest, "no such account")
			return nil
		}
		homeDir = dir
	}
	rows, err := s.ReadAgyUsageIn(r.Context(), homeDir)
	if _, ok := err.(deferErr); ok {
		return httpx.ErrDefer
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	list := make([]any, len(rows))
	for i, row := range rows {
		list[i] = row.Object()
	}
	o := jsonx.NewObject()
	o.Set("windows", list)
	httpx.JSON(w, r, 200, o)
	return nil
}
