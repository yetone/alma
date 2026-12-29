package api

import (
	"context"
	"errors"
	"net/http"
)

// AgentVersion is one coding agent on the computer: the version it has, the
// latest one, and the update or install under way (server: AgentLine).
type AgentVersion struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Installed   bool   `json:"installed"`
	Installable bool   `json:"installable"`
	Version     string `json:"version"`
	Latest      string `json:"latest"`
	// Update: Latest is newer than Version.
	Update bool `json:"update"`
	// Phase is queued, installing, updating, failed or "".
	Phase    string   `json:"phase"`
	Progress *float64 `json:"progress"`
	Error    string   `json:"error"`
	Code     string   `json:"code"`
	Log      string   `json:"log"`
	// Daemon 是 Codex 共享 app-server daemon 的状态，只有 Codex 行会带。
	Daemon *AgentDaemon `json:"daemon"`
}

// AgentDaemon 是 Codex 共享 app-server daemon 的版本与同步状态。
type AgentDaemon struct {
	Running    bool   `json:"running"`
	Version    string `json:"version"`
	CliVersion string `json:"cliVersion"`
	Outdated   bool   `json:"outdated"`
	CanUpdate  bool   `json:"canUpdate"`
	CanRetry   bool   `json:"canRetry"`
	Sessions   int    `json:"sessions"`
	Phase      string `json:"phase"`
	Error      string `json:"error"`
	Code       string `json:"code"`
	Log        string `json:"log"`
}

// Busy 表示 daemon 同步任务正在排队或运行。
func (d AgentDaemon) Busy() bool {
	return d.Phase == "queued" || d.Phase == "updating"
}

// Busy is whether something is being done to it.
func (v AgentVersion) Busy() bool {
	return v.Phase == "queued" || v.Phase == "installing" || v.Phase == "updating" ||
		(v.Daemon != nil && v.Daemon.Busy())
}

// ErrNoAgentVersions: the computer's Alma is older than the agents' updates.
var ErrNoAgentVersions = errors.New("this Alma doesn't know its agents' versions")

type agentVersions struct {
	Agents []AgentVersion `json:"agents"`
}

func (c *Client) agentVersions(ctx context.Context, method, path string, body any) ([]AgentVersion, error) {
	var r agentVersions
	if err := c.do(ctx, method, path, body, &r); err != nil {
		var e *Error
		if errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed) {
			return nil, ErrNoAgentVersions
		}
		return nil, err
	}
	if r.Agents == nil {
		return nil, ErrNoAgentVersions
	}
	return r.Agents, nil
}

// AgentVersions is the coding agents of the computer.
func (c *Client) AgentVersions(ctx context.Context) ([]AgentVersion, error) {
	return c.agentVersions(ctx, http.MethodGet, "/api/herdr/agents/versions", nil)
}

// UpdateAgents updates kinds one after another, and installs the ones that
// aren't there. It answers at once: AgentVersions says how it goes.
func (c *Client) UpdateAgents(ctx context.Context, kinds []string) ([]AgentVersion, error) {
	return c.agentVersions(ctx, http.MethodPost, "/api/herdr/agents/update", map[string]any{"kinds": kinds})
}

// UpdateCodexDaemon 用当前 CLI 包同步并重启 Codex 共享 daemon；打开着 Codex 会话时需要 force 确认。
func (c *Client) UpdateCodexDaemon(ctx context.Context, force bool) ([]AgentVersion, error) {
	return c.agentVersions(ctx, http.MethodPost, "/api/herdr/agents/codex-daemon/update", map[string]any{"force": force})
}
