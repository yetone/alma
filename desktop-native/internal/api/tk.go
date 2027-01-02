package api

// Task tool and composer gaps (app/tk_*.go): the agent task registry, ACP
// slash commands and the plugins' contributed commands.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// TkTaskResult is an agent task's final result.
type TkTaskResult struct {
	Success bool   `json:"success"`
	Result  string `json:"result"`
	Error   string `json:"error"`
}

// TkTask is the live status of an agent task (getAgentTaskDetail's task).
type TkTask struct {
	ID        string        `json:"id"`
	Status    string        `json:"status"`
	UpdatedAt string        `json:"updatedAt"`
	Result    *TkTaskResult `json:"result"`
}

// TkAgentTask is GET /api/agents/tasks/:taskId. A task the registry no
// longer knows is a 404 "Task not found".
func (c *Client) TkAgentTask(ctx context.Context, id string) (*TkTask, error) {
	var out struct {
		Task *TkTask `json:"task"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/agents/tasks/"+url.PathEscape(id), nil, &out); err != nil {
		return nil, err
	}
	if out.Task == nil {
		out.Task = &TkTask{ID: id}
	}
	return out.Task, nil
}

// TkResumeAgentTask is POST /api/agents/tasks/:taskId/resume: an
// interrupted task runs again as a new run. Returns the newly created
// running task when the server includes it in the response body.
func (c *Client) TkResumeAgentTask(ctx context.Context, id string) (*TkTask, error) {
	var out struct {
		Task *TkTask `json:"task"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/agents/tasks/"+url.PathEscape(id)+"/resume", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return out.Task, nil
}

// TkACPCommand is an ACP agent's slash command.
type TkACPCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input,omitempty"`
	Meta json.RawMessage `json:"_meta,omitempty"`
}

// TkACPCommands is GET /api/threads/:threadId/providers/:providerId/acp-commands.
func (c *Client) TkACPCommands(ctx context.Context, threadID, providerID string) ([]TkACPCommand, error) {
	var out struct {
		Commands []TkACPCommand `json:"commands"`
	}
	err := c.do(ctx, http.MethodGet, "/api/threads/"+url.PathEscape(threadID)+"/providers/"+url.PathEscape(providerID)+"/acp-commands", nil, &out)
	return out.Commands, err
}

// TkPluginCommand is a command an enabled plugin contributes.
type TkPluginCommand struct {
	ID, PluginID, Title, Description string
}

// TkPluginCommands lists the enabled plugins' manifest
// contributes.commands from GET /api/plugins. Electron reads the
// registered commands over IPC (plugin-get-commands); the server has no
// route for them, so the manifests are the closest list.
func (c *Client) TkPluginCommands(ctx context.Context) ([]TkPluginCommand, error) {
	var plugins []struct {
		ID       string `json:"id"`
		Enabled  bool   `json:"enabled"`
		Manifest struct {
			Contributes *struct {
				Commands []struct {
					ID          string `json:"id"`
					Title       string `json:"title"`
					Description string `json:"description"`
				} `json:"commands"`
			} `json:"contributes"`
		} `json:"manifest"`
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/plugins", nil, &raw); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &plugins); err != nil {
		return nil, err
	}
	var out []TkPluginCommand
	for _, pl := range plugins {
		if !pl.Enabled || pl.Manifest.Contributes == nil {
			continue
		}
		for _, cmd := range pl.Manifest.Contributes.Commands {
			if cmd.ID == "" {
				continue
			}
			id := cmd.ID
			if !strings.HasPrefix(id, pl.ID+".") {
				id = pl.ID + "." + id
			}
			out = append(out, TkPluginCommand{ID: id, PluginID: pl.ID, Title: cmd.Title, Description: cmd.Description})
		}
	}
	return out, nil
}

// TkSubagentRun is a Claude Code subagent's run, read from its transcript.
type TkSubagentRun struct {
	Found    bool   `json:"found"`
	Finished bool   `json:"finished"`
	Parts    []Part `json:"parts"`
}

// TkSubagentRun is GET /api/acp/subagents/:toolUseId: what the subagent
// the Task call started said, thought and ran, also after the turn ended.
// sinceMs (the message's time) bounds the folders read.
func (c *Client) TkSubagentRun(ctx context.Context, toolUseID string, sinceMs int64) (*TkSubagentRun, error) {
	var out TkSubagentRun
	q := ""
	if sinceMs > 0 {
		q = "?since=" + url.QueryEscape(strconv.FormatInt(sinceMs, 10))
	}
	if err := c.do(ctx, http.MethodGet, "/api/acp/subagents/"+url.PathEscape(toolUseID)+q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
