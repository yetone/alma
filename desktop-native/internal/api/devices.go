package api

import (
	"context"
	"net/url"
)

type PixDevice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Hostname   string `json:"hostname"`
	Platform   string `json:"platform"`
	Arch       string `json:"arch"`
	AppVersion string `json:"appVersion"`
	ExecPolicy string `json:"execPolicy"` // "ask" | "always" | "never"
	RouteTraffic    bool  `json:"routeTraffic"`
	EgressConnected bool  `json:"egressConnected"`
	Online          bool  `json:"online"`
	LastSeenAt      int64 `json:"lastSeenAt"`
	CreatedAt       int64 `json:"createdAt"`
	UpdatedAt       int64 `json:"updatedAt"`
}

type PixDeviceApproval struct {
	ExecID              string `json:"execId"`
	DeviceID            string `json:"deviceId"`
	DeviceName          string `json:"deviceName"`
	Command             string `json:"command"`
	Cwd                 string `json:"cwd,omitempty"`
	RequestedBy         string `json:"requestedBy"`
	RequestedByDeviceID string `json:"requestedByDeviceId,omitempty"`
	TimeoutSec          int    `json:"timeoutSec"`
	CreatedAt           int64  `json:"createdAt"`
	ExpiresAt           int64  `json:"expiresAt"`
}

type PixDeviceExecLog struct {
	ID                 string `json:"id"`
	DeviceID           string `json:"deviceId"`
	DeviceName         string `json:"deviceName"`
	RequestedBy        string `json:"requestedBy"`
	Command            string `json:"command"`
	Cwd                string `json:"cwd,omitempty"`
	Status             string `json:"status"`
	ApprovedByDeviceID string `json:"approvedByDeviceId,omitempty"`
	ExitCode           *int   `json:"exitCode,omitempty"`
	Stdout             string `json:"stdout,omitempty"`
	Stderr             string `json:"stderr,omitempty"`
	Error              string `json:"error,omitempty"`
	CreatedAt          int64  `json:"createdAt"`
	FinishedAt         int64  `json:"finishedAt,omitempty"`
}

type PixDevicesSnapshot struct {
	Devices []PixDevice         `json:"devices"`
	Pending []PixDeviceApproval `json:"pending"`
	Logs    []PixDeviceExecLog  `json:"logs"`
}

type PixComputerStatus struct {
	Hostname       string `json:"hostname"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	UptimeSec      int64  `json:"uptimeSec"`
	DiskFreeBytes  uint64 `json:"diskFreeBytes"`
	DiskTotalBytes uint64 `json:"diskTotalBytes"`
	ServerVersion  string `json:"serverVersion"`
	BwrapEnabled   bool   `json:"bwrapEnabled"`
	VNCRunning     bool   `json:"vncRunning"`
	VNCTakeover    bool   `json:"vncTakeover"`
	VNCAvailable   bool   `json:"vncAvailable"`
	OnlineDevices  int    `json:"onlineDevices"`
	TotalDevices   int    `json:"totalDevices"`
	EgressProxyAddr       string `json:"egressProxyAddr,omitempty"`
	RoutingDeviceID       string `json:"routingDeviceId,omitempty"`
	RoutingDeviceName     string `json:"routingDeviceName,omitempty"`
	EgressBlockedCount    int    `json:"egressBlockedCount"`
	EgressTunnelConnected bool   `json:"egressTunnelConnected"`
}

type PixDeviceExecRequest struct {
	Device              string `json:"device"`
	Command             string `json:"command"`
	Cwd                 string `json:"cwd,omitempty"`
	TimeoutSec          int    `json:"timeoutSec,omitempty"`
	RequestedBy         string `json:"requestedBy,omitempty"`
	RequestedByDeviceID string `json:"requestedByDeviceId,omitempty"`
	Async               bool   `json:"async,omitempty"`
}

func (c *Client) PixDevicesList(ctx context.Context) (*PixDevicesSnapshot, error) {
	var out PixDevicesSnapshot
	if err := c.do(ctx, "GET", "/api/devices", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixDeviceUpdate(ctx context.Context, id string, name *string, execPolicy *string) (*PixDevice, error) {
	body := map[string]any{}
	if name != nil {
		body["name"] = *name
	}
	if execPolicy != nil {
		body["execPolicy"] = *execPolicy
	}
	var out PixDevice
	if err := c.do(ctx, "PUT", "/api/devices/"+url.PathEscape(id), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixDeviceSetRouteTraffic(ctx context.Context, id string, on bool) (*PixDevice, error) {
	var out PixDevice
	if err := c.do(ctx, "PUT", "/api/devices/"+url.PathEscape(id), map[string]any{"routeTraffic": on}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixDeviceDelete(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/api/devices/"+url.PathEscape(id), nil, nil)
}

func (c *Client) PixDeviceExec(ctx context.Context, req PixDeviceExecRequest) (*PixDeviceExecLog, error) {
	var out PixDeviceExecLog
	if err := c.do(ctx, "POST", "/api/devices/exec", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixDeviceDecideApproval(ctx context.Context, execID, decision, decidedByDeviceID string) (*PixDeviceExecLog, error) {
	var out PixDeviceExecLog
	body := map[string]any{
		"decision":          decision,
		"decidedByDeviceId": decidedByDeviceID,
	}
	if err := c.do(ctx, "POST", "/api/devices/approvals/"+url.PathEscape(execID)+"/decide", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixComputerStatus(ctx context.Context) (*PixComputerStatus, error) {
	var out PixComputerStatus
	if err := c.do(ctx, "GET", "/api/computer/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PixComputerResetBrowser(ctx context.Context) (*VNCStatus, error) {
	var out struct {
		OK  bool      `json:"ok"`
		VNC VNCStatus `json:"vnc"`
	}
	if err := c.do(ctx, "POST", "/api/computer/reset-browser", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out.VNC, nil
}

func (c *Client) PixComputerRestartBrowser(ctx context.Context) (*VNCStatus, error) {
	var out struct {
		OK  bool      `json:"ok"`
		VNC VNCStatus `json:"vnc"`
	}
	if err := c.do(ctx, "POST", "/api/computer/restart-browser", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out.VNC, nil
}
