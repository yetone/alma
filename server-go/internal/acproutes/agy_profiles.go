package acproutes

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

const errProfile = errString("could not read the Antigravity account")

// AgyProfile contains only the identity and directories for a native agy
// login. The quota reader must never run a provider's command or inherit
// arbitrary arguments, API keys, MCP servers or environment overrides.
type AgyProfile struct {
	ID, Name  string
	Dir, Data string
}

// Valid rejects network shares and paths outside the two supported agy layouts.
func (p AgyProfile) Valid() bool {
	return p.ID != "" && filepath.IsAbs(p.Dir) && len(filepath.VolumeName(p.Dir)) == 2 &&
		(p.Data == "antigravity-cli" || p.Data == "antigravity-acp")
}

// ReadAgyProfile never starts agy in a missing directory, where it could
// inadvertently create a new profile.
func (s *Service) ReadAgyProfile(ctx context.Context, p AgyProfile) ([]Window, error) {
	if s.Host.GOOS != "windows" || !p.Valid() {
		return nil, errProfile
	}
	if fi, err := os.Stat(filepath.Join(p.Dir, p.Data)); err != nil || !fi.IsDir() {
		return nil, errProfile
	}
	rows, err := s.sharedAgyUsage(ctx, p)
	if err != nil {
		return nil, errProfile
	}
	return rows, nil
}

func (p AgyProfile) key() string {
	return p.ID + "\x00" + filepath.Join(p.Dir, p.Data)
}

// The sidebar and an open provider can start a read together. Share only
// the in-flight result for this exact login, including the default login.
func (s *Service) sharedAgyUsage(ctx context.Context, p AgyProfile) ([]Window, error) {
	type read struct {
		done chan struct{}
		rows []Window
		err  error
	}
	key := p.key()
	r := &read{done: make(chan struct{})}
	if other, ok := s.profileReads.LoadOrStore(key, r); ok {
		r = other.(*read)
		select {
		case <-r.done:
			return r.rows, r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer s.profileReads.Delete(key)
	defer close(r.done)
	if p.ID != "" {
		// The sidebar asks every provider at once. Bound the number of
		// extra CLI processes, especially for the heavier ACP layout.
		s.profileOnce.Do(func() { s.profileSlots = make(chan struct{}, 2) })
		select {
		case s.profileSlots <- struct{}{}:
			defer func() { <-s.profileSlots }()
		case <-ctx.Done():
			r.err = ctx.Err()
			return nil, r.err
		}
	}
	r.rows, r.err = s.readAgyUsage(ctx, p)
	return r.rows, r.err
}

func (p AgyProfile) standardLayout() bool {
	return strings.EqualFold(filepath.Base(p.Dir), ".gemini") && p.Data == "antigravity-cli"
}

func (p AgyProfile) environment(in []string) []string {
	var env []string
	for _, pair := range in {
		k, _, _ := strings.Cut(pair, "=")
		k = strings.ToUpper(k)
		if strings.HasPrefix(k, "GEMINI_") || strings.HasPrefix(k, "AGY_") || strings.HasPrefix(k, "ANTIGRAVITY_") ||
			k == "GOOGLE_API_KEY" || k == "GOOGLE_APPLICATION_CREDENTIALS" || k == "GOOGLE_GENAI_USE_VERTEXAI" {
			continue
		}
		env = append(env, pair)
	}
	if p.standardLayout() {
		// Unlike acp, 'agy usage' always looks under the user's .gemini.
		home := filepath.Dir(p.Dir)
		env = withEnv(withEnv(env, "HOME", home, true), "USERPROFILE", home, true)
	}
	return append(env, "GEMINI_HOME="+p.Dir, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		"AGY_ACP_FORCE_FILE_STORAGE=1", agyNoUpdateEnv+"=true")
}

// Older manually configured accounts can live outside .gemini or use
// antigravity-acp. Only ACP can address those directories without moving
// credentials. Ask its local /usage command, never a chat model.
func (s *Service) acpUsage(ctx context.Context, p AgyProfile, bin string, env []string) ([]Window, error) {
	cmd := exec.CommandContext(ctx, bin, "acp", "--gemini-dir", p.Dir, "--app-data-dir", p.Data,
		"--include-default-customizations=false", "--log-file", os.DevNull)
	cmd.Dir, cmd.Env = os.TempDir(), env
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errProfile
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errProfile
	}
	if err := cmd.Start(); err != nil {
		out.Close()
		return nil, errProfile
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	return s.readACPUsage(ctx, p.key(), cmd.Dir, out, in)
}

// agy persists even a local /usage session. Resume our own session without
// replaying history instead of creating a conversation on every refresh.
// Never list, load or resume a user's chat.
func (s *Service) usageSession(ctx context.Context, conn *acp.ClientSideConnection, key, cwd string) (string, error) {
	init, err := conn.Initialize(ctx, jsjson.Obj("protocolVersion", acp.ProtocolVersion, "clientCapabilities", jsjson.Obj()))
	if err != nil {
		return "", errProfile
	}
	raw, _ := init.Get("agentCapabilities")
	caps, _ := raw.(*jsjson.Object)
	raw, _ = caps.Get("sessionCapabilities")
	sessions, _ := raw.(*jsjson.Object)
	params := jsjson.Obj("cwd", cwd, "mcpServers", []any{})
	if sessions.Has("resume") {
		if previous, ok := s.usageSessions.Load(key); ok {
			resume := params.Clone()
			resume.Set("sessionId", previous)
			if _, err := conn.ResumeSession(ctx, resume); err == nil {
				return previous.(string), nil
			}
			s.usageSessions.Delete(key)
			if ctx.Err() != nil {
				return "", errProfile
			}
		}
	}
	session, err := conn.NewSession(ctx, params)
	id := session.GetString("sessionId")
	if err != nil || id == "" {
		return "", errProfile
	}
	if sessions.Has("resume") {
		s.usageSessions.Store(key, id)
	}
	return id, nil
}

func (s *Service) readACPUsage(ctx context.Context, key, cwd string, out io.Reader, in io.Writer) ([]Window, error) {
	client := &acp.AISDKClient{}
	client.SetPermissionRequestHandler(func(context.Context, *jsjson.Object) (any, error) {
		return jsjson.Obj("outcome", jsjson.Obj("outcome", "cancelled")), nil
	})
	ready := make(chan string, 1)
	var mu sync.Mutex
	var result strings.Builder
	var active string
	client.SetSessionUpdateHandler(func(note *jsjson.Object) {
		raw, _ := note.Get("update")
		u, _ := raw.(*jsjson.Object)
		switch u.GetString("sessionUpdate") {
		case "available_commands_update":
			value, _ := u.Get("availableCommands")
			cmds, _ := value.([]any)
			for _, entry := range cmds {
				c, _ := entry.(*jsjson.Object)
				if c.GetString("name") == "usage" {
					select {
					case ready <- note.GetString("sessionId"):
					default:
					}
				}
			}
		case "agent_message_chunk":
			mu.Lock()
			defer mu.Unlock()
			value, _ := u.Get("content")
			content, _ := value.(*jsjson.Object)
			text := content.GetString("text")
			if active != "" && note.GetString("sessionId") == active && result.Len()+len(text) <= 64*1024 {
				result.WriteString(text)
			}
		}
	})
	conn := acp.NewClientSideConnection(client, out, in)
	id, err := s.usageSession(ctx, conn, key, cwd)
	if err != nil {
		return nil, errProfile
	}
	select {
	case sid := <-ready:
		if sid != id {
			return nil, errProfile
		}
	case <-ctx.Done():
		return nil, errProfile
	case <-conn.Done():
		return nil, errProfile
	}
	mu.Lock()
	active = id
	mu.Unlock()
	_, err = conn.Prompt(ctx, jsjson.Obj("sessionId", id, "prompt", []any{jsjson.Obj("type", "text", "text", "/usage")}))
	client.SetSessionUpdateHandler(nil)
	if err != nil {
		return nil, errProfile
	}
	closeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _ = conn.ExtMethod(closeCtx, "session/close", jsjson.Obj("sessionId", id))
	mu.Lock()
	defer mu.Unlock()
	return parseAgyACP(result.String())
}

var agyLimit = lazyre.New("(?i)^- (Weekly|Five Hour) Limit Remaining: ([0-9]+(?:[.][0-9]+)?)%(?: [(]resets ([^)]+)[)])?$")

func parseAgyACP(msg string) ([]Window, error) {
	var rows []Window
	var group string
	quota := false
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "### ") {
			quota, group = line == "### Quota", ""
			continue
		}
		if !quota {
			continue
		}
		if strings.HasPrefix(line, "- **") && strings.HasSuffix(line, "**") {
			group = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "- **"), "**"))
			continue
		}
		m := agyLimit.FindStringSubmatch(line)
		if m == nil || group == "" {
			continue
		}
		pct, err := strconv.ParseFloat(m[2], 64)
		if err != nil || pct > 100 {
			continue
		}
		w := Window{Group: group, Window: "weekly", Remaining: pct}
		if fiveHourRe.MatchString(m[1]) {
			w.Window = "fiveHour"
		}
		if m[3] != "" {
			// The ACP rendering uses the local clock and an optional zone.
			for _, layout := range []string{"2006-01-02 15:04 -0700", "2006-01-02 15:04 -07:00", "2006-01-02 15:04 MST", "2006-01-02 15:04"} {
				if t, err := time.ParseInLocation(layout, m[3], time.Local); err == nil {
					w.ResetsAt = t.UTC().Format(time.RFC3339)
					break
				}
			}
		}
		rows = append(rows, w)
	}
	if len(rows) == 0 {
		return nil, errProfile
	}
	return rows, nil
}
