package api

import (
	"context"
	"errors"
	"net/http"
)

// The plugin UI host channel (server-patches/plugins-channel.patch,
// electron/plugins/uiHost.ts): what the native app uses in place of the
// renderer's plugin IPC. GET /api/plugins/ui-host is the capability probe;
// /ws/plugins pushes the frames; the routes below answer them.

// BrPlHost is GET /api/plugins/ui-host.
type BrPlHost struct {
	Version   int    `json:"version"`
	Socket    string `json:"socket"`
	StatusBar struct {
		Socket string `json:"socket"`
	} `json:"statusBar"`
}

// SocketPath leaves browser tabs disconnected on servers that only offer the desktop host.
func (h *BrPlHost) SocketPath(statusBarOnly bool) string {
	if statusBarOnly {
		return h.StatusBar.Socket
	}
	return h.Socket
}

// BrPlStatusItem is StatusBarItemState.
type BrPlStatusItem struct {
	ID        string `json:"id"`
	PluginID  string `json:"pluginId"`
	Text      string `json:"text"`
	Color     string `json:"color,omitempty"`
	Tooltip   string `json:"tooltip,omitempty"`
	Command   string `json:"command,omitempty"`
	Alignment string `json:"alignment"`
	Priority  int    `json:"priority"`
	Visible   bool   `json:"visible"`
	// ThreadID is the thread the hook that set the text was about.
	ThreadID string `json:"threadId,omitempty"`
	// Icon is SVG markup. Kind "button" is a toolbar button: the icon
	// alone, named by Tooltip.
	Icon string `json:"icon,omitempty"`
	Kind string `json:"kind,omitempty"`
}

// BrPlPanel is PluginPanelState (electron/plugins/panelManager.ts): a
// plugin's own page. Instance changes when the plugin makes the panel anew.
type BrPlPanel struct {
	ID       string `json:"id"`
	PluginID string `json:"pluginId"`
	Title    string `json:"title"`
	Icon     string `json:"icon,omitempty"`
	HTML     string `json:"html"`
	Instance string `json:"instance"`
}

// BrPlCommand is one GET /api/plugins/commands entry.
type BrPlCommand struct {
	ID          string `json:"id"`
	PluginID    string `json:"pluginId"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// ErrBrPlNoHost means the server has no plugin UI host channel (an
// alma-server without the patch): GET /api/plugins/ui-host falls through to
// /api/plugins/:id and answers 404.
var ErrBrPlNoHost = errors.New("alma-server has no plugin UI host channel")

// BrPlUIHost probes the channel. ErrBrPlNoHost when the route is missing.
func (c *Client) BrPlUIHost(ctx context.Context) (*BrPlHost, error) {
	var out BrPlHost
	if err := c.do(ctx, http.MethodGet, "/api/plugins/ui-host", nil, &out); err != nil {
		var e *Error
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			return nil, ErrBrPlNoHost
		}
		return nil, err
	}
	if out.Version < 1 || out.Socket == "" {
		return nil, ErrBrPlNoHost
	}
	return &out, nil
}

// BrPlRespond answers an input box / quick pick / confirm request; value
// nil is a cancel. ok is false when the request was already settled.
func (c *Client) BrPlRespond(ctx context.Context, requestID string, value any) (bool, error) {
	var out struct {
		Success bool `json:"success"`
	}
	err := c.do(ctx, http.MethodPost, "/api/plugins/respond", map[string]any{"requestId": requestID, "value": value}, &out)
	return out.Success, err
}

// BrPlCommands lists the registered plugin commands.
func (c *Client) BrPlCommands(ctx context.Context) ([]BrPlCommand, error) {
	var out []BrPlCommand
	return out, c.do(ctx, http.MethodGet, "/api/plugins/commands", nil, &out)
}

// BrPlExecuteCommand runs a plugin command. With detach the server answers
// at once (the command may wait on a modal the user has not answered).
func (c *Client) BrPlExecuteCommand(ctx context.Context, commandID string, args []any, detach bool) (any, error) {
	if args == nil {
		args = []any{}
	}
	var out struct {
		Result any `json:"result"`
	}
	err := c.do(ctx, http.MethodPost, "/api/plugins/execute-command", map[string]any{"commandId": commandID, "args": args, "detach": detach}, &out)
	return out.Result, err
}

// BrPlStatusBarExecute is a status bar item's click, in the conversation
// threadID ("" for none).
func (c *Client) BrPlStatusBarExecute(ctx context.Context, pluginID, command, threadID string) error {
	body := map[string]any{"pluginId": pluginID, "command": command}
	if threadID != "" {
		body["threadId"] = threadID
	}
	return c.do(ctx, http.MethodPost, "/api/plugins/statusbar/execute", body, nil)
}
