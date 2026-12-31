package devices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const (
	WSPath = "/ws/devices"
	Group  = "devices"

	PolicyAsk    = "ask"
	PolicyAlways = "always"
	PolicyNever  = "never"

	maxStdoutBytes     = 32 * 1024
	maxStderrBytes     = 16 * 1024
	defaultTimeoutSec  = 30
	minTimeoutSec      = 5
	maxTimeoutSec      = 120
	approvalTimeoutSec = 120
	helloTimeout       = 15 * time.Second
	defaultLogLimit    = 30
)

var (
	ErrNotFound     = errors.New("未找到目标设备")
	ErrDeviceOnline = errors.New("在线设备不能直接移除，请先断开连接")
	ErrOffline      = errors.New("目标设备当前不在线")
	ErrPolicyNever  = errors.New("目标设备已禁止运行命令（永不允许）")
	ErrBadPolicy    = errors.New("执行策略必须是 ask、always 或 never")
	ErrBadDecision  = errors.New("审批结果必须是 allow_once、always_allow 或 deny")
	ErrNoPending    = errors.New("未找到待审批请求或已处理")
)

// Device describes a desktop computer connected to this Pix server.
type Device struct {
	ID         string `json:"id"`
	AccountID  string `json:"accountId,omitempty"`
	Name       string `json:"name"`
	Hostname   string `json:"hostname"`
	Platform   string `json:"platform"`
	Arch       string `json:"arch"`
	AppVersion string `json:"appVersion"`
	ExecPolicy string `json:"execPolicy"`
	RouteTraffic    bool  `json:"routeTraffic"`
	EgressConnected bool  `json:"egressConnected"`
	Online          bool  `json:"online"`
	LastSeenAt      int64 `json:"lastSeenAt"`
	CreatedAt       int64 `json:"createdAt"`
	UpdatedAt       int64 `json:"updatedAt"`
}

// ApprovalRequest is broadcast to all connected clients when a command targets
// a device whose exec policy is "ask".
type ApprovalRequest struct {
	ExecID              string `json:"execId"`
	AccountID           string `json:"accountId,omitempty"`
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

// ExecLog persists a cross-device command execution request and result.
type ExecLog struct {
	ID                 string `json:"id"`
	AccountID          string `json:"accountId,omitempty"`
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

// ComputerStatus reports health and capacity for Bot's shared cloud computer.
type ComputerStatus struct {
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

// ExecRequest asks the hub to run a shell command on a connected device.
type ExecRequest struct {
	Device              string `json:"device"`
	Command             string `json:"command"`
	Cwd                 string `json:"cwd,omitempty"`
	TimeoutSec          int    `json:"timeoutSec,omitempty"`
	RequestedBy         string `json:"requestedBy,omitempty"`
	RequestedByDeviceID string `json:"requestedByDeviceId,omitempty"`
	Async               bool   `json:"async,omitempty"`
}

// Config wires Hub into the server.
type Config struct {
	DB            func() *sql.DB
	ServerVersion string
	BwrapEnabled  bool
	AccountIDFromRequest func(*http.Request) string
	VNCStatus            func() (running, takeover, available bool)
	VNCReset             func() (any, error)
	VNCRestart           func(ctx context.Context) (any, error)
	VNCStatusForAccount  func(accountID string) (running, takeover, available bool)
	VNCResetForAccount   func(accountID string) (any, error)
	VNCRestartForAccount func(ctx context.Context, accountID string) (any, error)
	DiskPath      string
}

type deviceConn struct {
	deviceID string
	accountID string
	ws       *websocket.Conn
	writeMu  sync.Mutex
}

func (dc *deviceConn) sendJSON(ctx context.Context, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	dc.writeMu.Lock()
	defer dc.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return dc.ws.Write(wctx, websocket.MessageText, data)
}

type pendingExec struct {
	req        ApprovalRequest
	async      bool
	decisionCh chan approvalOutcome
	timer      *time.Timer
}

type approvalOutcome struct {
	approved           bool
	approvedByDeviceID string
	denied             bool
	expired            bool
}

type runningExec struct {
	execID   string
	deviceID string
	async    bool
	log      ExecLog
	resultCh chan ExecLog
	timer    *time.Timer
}

type wsInbound struct {
	Type              string `json:"type"`
	DeviceID          string `json:"deviceId"`
	Name              string `json:"name"`
	Hostname          string `json:"hostname"`
	Platform          string `json:"platform"`
	Arch              string `json:"arch"`
	AppVersion        string `json:"appVersion"`
	ExecID            string `json:"execId"`
	ExitCode          *int   `json:"exitCode"`
	Stdout            string `json:"stdout"`
	Stderr            string `json:"stderr"`
	Error             string `json:"error"`
	Decision          string `json:"decision"`
	DecidedByDeviceID string `json:"decidedByDeviceId"`
}

// Hub manages connected user devices, cross-device approvals, and execution logs.
type Hub struct {
	cfg       Config
	startedAt time.Time

	mu      sync.Mutex
	inited  bool
	conns   map[string]*deviceConn
	pending map[string]*pendingExec
	running map[string]*runningExec
	egress              *egressSession
	egressByAccount     map[string]*egressSession
	acctProxies         map[string]*accountEgressProxy
	egressProxyLn       net.Listener
	egressProxySrv      *http.Server
	egressProxyAddr     string
	egressBlockedCount  int
	allowPrivateForTest bool
	closed  bool
}

func NewHub(cfg Config) *Hub {
	if strings.TrimSpace(cfg.DiskPath) == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cfg.DiskPath = home
		} else {
			cfg.DiskPath = "/"
		}
	}
	return &Hub{
		cfg:             cfg,
		startedAt:       time.Now(),
		conns:           make(map[string]*deviceConn),
		pending:         make(map[string]*pendingExec),
		running:         make(map[string]*runningExec),
		egressByAccount: make(map[string]*egressSession),
		acctProxies:     make(map[string]*accountEgressProxy),
	}
}

func (h *Hub) db() (*sql.DB, error) {
	if h.cfg.DB == nil {
		return nil, errors.New("devices database unavailable")
	}
	db := h.cfg.DB()
	if db == nil {
		return nil, errors.New("devices database unavailable")
	}
	h.mu.Lock()
	already := h.inited
	h.mu.Unlock()
	if !already {
		if err := ensureSchema(db); err != nil {
			return nil, err
		}
		h.mu.Lock()
		h.inited = true
		h.mu.Unlock()
	}
	return db, nil
}

func ensureSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS pix_devices (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			hostname TEXT NOT NULL DEFAULT '',
			platform TEXT NOT NULL DEFAULT 'darwin',
			arch TEXT NOT NULL DEFAULT 'arm64',
			app_version TEXT NOT NULL DEFAULT '',
			exec_policy TEXT NOT NULL DEFAULT 'ask',
			route_traffic INTEGER NOT NULL DEFAULT 0,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS pix_device_exec_log (
			id TEXT PRIMARY KEY,
			device_id TEXT NOT NULL,
			device_name TEXT NOT NULL,
			requested_by TEXT NOT NULL,
			command TEXT NOT NULL,
			cwd TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			approved_by_device_id TEXT NOT NULL DEFAULT '',
			exit_code INTEGER,
			stdout TEXT NOT NULL DEFAULT '',
			stderr TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			finished_at INTEGER NOT NULL DEFAULT 0
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`ALTER TABLE pix_devices ADD COLUMN route_traffic INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE pix_devices ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE pix_device_exec_log ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	return nil
}

func (h *Hub) accountIDFrom(r *http.Request) string {
	if h.cfg.AccountIDFromRequest == nil || r == nil {
		return ""
	}
	return strings.TrimSpace(h.cfg.AccountIDFromRequest(r))
}

func validPolicy(p string) bool {
	return p == PolicyAsk || p == PolicyAlways || p == PolicyNever
}

func newExecID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "exec_" + hex.EncodeToString(b[:])
}

func clampString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n...[truncated]"
}

func clampTimeout(sec int) int {
	if sec <= 0 {
		return defaultTimeoutSec
	}
	if sec < minTimeoutSec {
		return minTimeoutSec
	}
	if sec > maxTimeoutSec {
		return maxTimeoutSec
	}
	return sec
}

func nowMS() int64 { return time.Now().UnixMilli() }

// ServeWS accepts a device agent WebSocket connection and registers it on the hub.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	defer func() { _ = ws.Close(websocket.StatusNormalClosure, "") }()

	ctx := r.Context()
	hctx, cancel := context.WithTimeout(ctx, helloTimeout)
	_, raw, err := ws.Read(hctx)
	cancel()
	if err != nil {
		return
	}
	var hello wsInbound
	if err := json.Unmarshal(raw, &hello); err != nil || hello.Type != "hello" {
		return
	}
	deviceID := strings.TrimSpace(hello.DeviceID)
	if deviceID == "" {
		return
	}
	name := strings.TrimSpace(hello.Name)
	if name == "" {
		name = strings.TrimSpace(hello.Hostname)
	}
	if name == "" {
		name = deviceID
	}
	accountID := h.accountIDFrom(r)
	if err := h.upsertConnectedDevice(deviceID, accountID, name, strings.TrimSpace(hello.Hostname), strings.TrimSpace(hello.Platform), strings.TrimSpace(hello.Arch), strings.TrimSpace(hello.AppVersion)); err != nil {
		return
	}

	dc := &deviceConn{deviceID: deviceID, accountID: accountID, ws: ws}
	var prev *deviceConn
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	prev = h.conns[deviceID]
	h.conns[deviceID] = dc
	h.mu.Unlock()
	if prev != nil {
		_ = prev.ws.Close(websocket.StatusNormalClosure, "replaced by newer connection")
	}

	defer h.onDisconnect(deviceID, dc)

	devs, _ := h.ListDevicesForAccount(accountID)
	logs, _ := h.ListLogsForAccount(accountID, "", defaultLogLimit)
	_ = dc.sendJSON(ctx, map[string]any{
		"type":    "state",
		"devices": devs,
		"pending": h.ListPendingForAccount(accountID),
		"logs":    logs,
	})
	h.broadcastDevicesForAccount(accountID)

	for {
		_, msgRaw, rerr := ws.Read(ctx)
		if rerr != nil {
			return
		}
		var msg wsInbound
		if err := json.Unmarshal(msgRaw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "ping":
			h.touchLastSeen(deviceID)
			_ = dc.sendJSON(ctx, map[string]any{"type": "pong", "ts": nowMS()})
		case "exec_result":
			h.finishRunningExec(deviceID, msg)
		case "approval_decide":
			decider := strings.TrimSpace(msg.DecidedByDeviceID)
			if decider == "" {
				decider = deviceID
			}
			_, _ = h.DecideApprovalForAccount(accountID, strings.TrimSpace(msg.ExecID), strings.TrimSpace(msg.Decision), decider)
		}
	}
}

func (h *Hub) onDisconnect(deviceID string, dc *deviceConn) {
	var offlineRuns []*runningExec
	h.mu.Lock()
	if cur, ok := h.conns[deviceID]; ok && cur == dc {
		delete(h.conns, deviceID)
	}
	for id, re := range h.running {
		if re.deviceID == deviceID {
			offlineRuns = append(offlineRuns, re)
			delete(h.running, id)
		}
	}
	h.mu.Unlock()

	h.touchLastSeen(deviceID)
	for _, re := range offlineRuns {
		if re.timer != nil {
			re.timer.Stop()
		}
		re.log.Status = "offline"
		re.log.Error = "目标设备在执行期间断开连接"
		re.log.FinishedAt = nowMS()
		_ = h.saveExecLog(re.log)
		h.broadcastForAccount(re.log.AccountID, map[string]any{"type": "exec_finished", "log": re.log})
		select {
		case re.resultCh <- re.log:
		default:
		}
	}
	h.broadcastDevicesForAccount(dc.accountID)
}

func (h *Hub) upsertConnectedDevice(id, accountID, name, hostname, platform, arch, appVersion string) error {
	db, err := h.db()
	if err != nil {
		return err
	}
	if platform == "" {
		platform = "darwin"
	}
	if arch == "" {
		arch = "arm64"
	}
	ts := nowMS()
	_, err = db.Exec(`
		INSERT INTO pix_devices (id, account_id, name, hostname, platform, arch, app_version, exec_policy, last_seen_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			account_id = CASE WHEN excluded.account_id != '' THEN excluded.account_id ELSE pix_devices.account_id END,
			hostname = excluded.hostname,
			platform = excluded.platform,
			arch = excluded.arch,
			app_version = excluded.app_version,
			last_seen_at = excluded.last_seen_at,
			updated_at = excluded.updated_at
	`, id, accountID, name, hostname, platform, arch, appVersion, PolicyAsk, ts, ts, ts)
	return err
}

func (h *Hub) touchLastSeen(id string) {
	db, err := h.db()
	if err != nil {
		return
	}
	_, _ = db.Exec(`UPDATE pix_devices SET last_seen_at = ? WHERE id = ?`, nowMS(), id)
}

func (h *Hub) broadcast(payload any) {
	h.broadcastForAccount("", payload)
}

func (h *Hub) broadcastForAccount(accountID string, payload any) {
	h.mu.Lock()
	targets := make([]*deviceConn, 0, len(h.conns))
	for _, dc := range h.conns {
		if accountID != "" && dc.accountID != "" && dc.accountID != accountID {
			continue
		}
		targets = append(targets, dc)
	}
	h.mu.Unlock()
	for _, dc := range targets {
		go func(c *deviceConn) {
			_ = c.sendJSON(context.Background(), payload)
		}(dc)
	}
}

func (h *Hub) broadcastDevices() {
	h.broadcastDevicesForAccount("")
}

func (h *Hub) broadcastDevicesForAccount(accountID string) {
	if accountID != "" {
		devs, err := h.ListDevicesForAccount(accountID)
		if err == nil {
			h.broadcastForAccount(accountID, map[string]any{"type": "devices_updated", "devices": devs})
		}
		return
	}
	h.mu.Lock()
	seen := map[string]bool{}
	var accounts []string
	for _, dc := range h.conns {
		if !seen[dc.accountID] {
			seen[dc.accountID] = true
			accounts = append(accounts, dc.accountID)
		}
	}
	h.mu.Unlock()
	for _, acc := range accounts {
		devs, err := h.ListDevicesForAccount(acc)
		if err == nil {
			h.mu.Lock()
			var targets []*deviceConn
			for _, dc := range h.conns {
				if dc.accountID == acc {
					targets = append(targets, dc)
				}
			}
			h.mu.Unlock()
			for _, dc := range targets {
				go func(c *deviceConn) {
					_ = c.sendJSON(context.Background(), map[string]any{"type": "devices_updated", "devices": devs})
				}(dc)
			}
		}
	}
}

// ListDevices returns all known devices ordered online-first, then most recently seen.
func (h *Hub) ListDevices() ([]Device, error) {
	return h.ListDevicesForAccount("")
}

// ListDevicesForAccount scopes results to accountID when non-empty.
func (h *Hub) ListDevicesForAccount(accountID string) ([]Device, error) {
	db, err := h.db()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if accountID != "" {
		rows, err = db.Query(`SELECT id, account_id, name, hostname, platform, arch, app_version, exec_policy, route_traffic, last_seen_at, created_at, updated_at FROM pix_devices WHERE account_id = ?`, accountID)
	} else {
		rows, err = db.Query(`SELECT id, account_id, name, hostname, platform, arch, app_version, exec_policy, route_traffic, last_seen_at, created_at, updated_at FROM pix_devices`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	h.mu.Lock()
	online := make(map[string]bool, len(h.conns))
	for id := range h.conns {
		online[id] = true
	}
	egressDev := ""
	if h.egress != nil {
		egressDev = h.egress.deviceID
	}
	egressByDev := make(map[string]bool, len(h.egressByAccount)+1)
	if egressDev != "" {
		egressByDev[egressDev] = true
	}
	for _, s := range h.egressByAccount {
		if s != nil && s.deviceID != "" {
			egressByDev[s.deviceID] = true
		}
	}
	h.mu.Unlock()

	out := make([]Device, 0)
	for rows.Next() {
		var d Device
		var routeInt int
		if err := rows.Scan(&d.ID, &d.AccountID, &d.Name, &d.Hostname, &d.Platform, &d.Arch, &d.AppVersion, &d.ExecPolicy, &routeInt, &d.LastSeenAt, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		if !validPolicy(d.ExecPolicy) {
			d.ExecPolicy = PolicyAsk
		}
		d.RouteTraffic = routeInt != 0
		d.EgressConnected = d.RouteTraffic && egressByDev[d.ID]
		d.Online = online[d.ID]
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].LastSeenAt != out[j].LastSeenAt {
			return out[i].LastSeenAt > out[j].LastSeenAt
		}
		return out[i].Name < out[j].Name
	})
	return out, rows.Err()
}

// GetDevice loads one device by ID.
func (h *Hub) GetDevice(id string) (*Device, error) {
	return h.GetDeviceForAccount("", id)
}

func (h *Hub) GetDeviceForAccount(accountID, id string) (*Device, error) {
	devs, err := h.ListDevicesForAccount(accountID)
	if err != nil {
		return nil, err
	}
	for i := range devs {
		if devs[i].ID == id {
			cp := devs[i]
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

// ResolveDevice locates a device by exact id, case-insensitive name/hostname,
// or picks the most recent online device when ref is empty or "auto".
func (h *Hub) ResolveDevice(ref string) (*Device, error) {
	return h.ResolveDeviceForAccount("", ref)
}

func (h *Hub) ResolveDeviceForAccount(accountID, ref string) (*Device, error) {
	devs, err := h.ListDevicesForAccount(accountID)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(ref)
	if key == "" || strings.EqualFold(key, "auto") {
		for i := range devs {
			if devs[i].Online {
				cp := devs[i]
				return &cp, nil
			}
		}
		return nil, ErrOffline
	}
	for i := range devs {
		if devs[i].ID == key {
			cp := devs[i]
			return &cp, nil
		}
	}
	low := strings.ToLower(key)
	for i := range devs {
		if strings.ToLower(devs[i].Name) == low || strings.ToLower(devs[i].Hostname) == low {
			cp := devs[i]
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

// UpdateDevice renames a device and/or changes its execution policy and notifies all clients.
func (h *Hub) UpdateDevice(id string, name *string, execPolicy *string, routeTraffic *bool) (*Device, error) {
	return h.UpdateDeviceForAccount("", id, name, execPolicy, routeTraffic)
}

func (h *Hub) UpdateDeviceForAccount(accountID, id string, name *string, execPolicy *string, routeTraffic *bool) (*Device, error) {
	cur, err := h.GetDeviceForAccount(accountID, id)
	if err != nil {
		return nil, err
	}
	nextName := cur.Name
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed != "" {
			if r := []rune(trimmed); len(r) > 64 {
				trimmed = string(r[:64])
			}
			nextName = trimmed
		}
	}
	nextPolicy := cur.ExecPolicy
	if execPolicy != nil {
		p := strings.ToLower(strings.TrimSpace(*execPolicy))
		if !validPolicy(p) {
			return nil, ErrBadPolicy
		}
		nextPolicy = p
	}
	db, err := h.db()
	if err != nil {
		return nil, err
	}
	ts := nowMS()
	if _, err := db.Exec(`UPDATE pix_devices SET name = ?, exec_policy = ?, updated_at = ? WHERE id = ?`, nextName, nextPolicy, ts, id); err != nil {
		return nil, err
	}
	if routeTraffic != nil {
		var toClose *egressSession
		if *routeTraffic {
			if cur.AccountID != "" {
				if _, err := db.Exec(`UPDATE pix_devices SET route_traffic = 0 WHERE account_id = ?`, cur.AccountID); err != nil {
					return nil, err
				}
			} else {
				if _, err := db.Exec(`UPDATE pix_devices SET route_traffic = 0`); err != nil {
					return nil, err
				}
			}
			if _, err := db.Exec(`UPDATE pix_devices SET route_traffic = 1, updated_at = ? WHERE id = ?`, ts, id); err != nil {
				return nil, err
			}
			h.mu.Lock()
			h.egressBlockedCount = 0
			if h.egress != nil && h.egress.deviceID != id {
				toClose = h.egress
				h.egress = nil
			}
			h.mu.Unlock()
		} else {
			if _, err := db.Exec(`UPDATE pix_devices SET route_traffic = 0, updated_at = ? WHERE id = ?`, ts, id); err != nil {
				return nil, err
			}
			h.mu.Lock()
			h.egressBlockedCount = 0
			if h.egress != nil && h.egress.deviceID == id {
				toClose = h.egress
				h.egress = nil
			}
			h.mu.Unlock()
		}
		if toClose != nil {
			toClose.close()
		}
	}
	updated, err := h.GetDeviceForAccount(accountID, id)
	if err != nil {
		return nil, err
	}
	h.broadcastDevicesForAccount(updated.AccountID)
	return updated, nil
}

// DeleteDevice removes an offline device record from the account.
func (h *Hub) DeleteDevice(id string) error {
	return h.DeleteDeviceForAccount("", id)
}

func (h *Hub) DeleteDeviceForAccount(accountID, id string) error {
	cur, err := h.GetDeviceForAccount(accountID, id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	_, online := h.conns[id]
	h.mu.Unlock()
	if online {
		return ErrDeviceOnline
	}
	db, err := h.db()
	if err != nil {
		return err
	}
	res, err := db.Exec(`DELETE FROM pix_devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	h.broadcastDevicesForAccount(cur.AccountID)
	return nil
}

func (h *Hub) saveExecLog(l ExecLog) error {
	db, err := h.db()
	if err != nil {
		return err
	}
	var exitCode any
	if l.ExitCode != nil {
		exitCode = *l.ExitCode
	}
	_, err = db.Exec(`
		INSERT INTO pix_device_exec_log (
			id, account_id, device_id, device_name, requested_by, command, cwd, status,
			approved_by_device_id, exit_code, stdout, stderr, error, created_at, finished_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			approved_by_device_id = excluded.approved_by_device_id,
			exit_code = excluded.exit_code,
			stdout = excluded.stdout,
			stderr = excluded.stderr,
			error = excluded.error,
			finished_at = excluded.finished_at
	`, l.ID, l.AccountID, l.DeviceID, l.DeviceName, l.RequestedBy, l.Command, l.Cwd, l.Status,
		l.ApprovedByDeviceID, exitCode, l.Stdout, l.Stderr, l.Error, l.CreatedAt, l.FinishedAt)
	return err
}

// ListPending returns all currently awaiting-approval command requests.
func (h *Hub) ListPending() []ApprovalRequest {
	return h.ListPendingForAccount("")
}

func (h *Hub) ListPendingForAccount(accountID string) []ApprovalRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ApprovalRequest, 0, len(h.pending))
	for _, p := range h.pending {
		if accountID != "" && p.req.AccountID != accountID {
			continue
		}
		out = append(out, p.req)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

// ListLogs returns recent command execution records, optionally filtered by device.
func (h *Hub) ListLogs(deviceID string, limit int) ([]ExecLog, error) {
	return h.ListLogsForAccount("", deviceID, limit)
}

func (h *Hub) ListLogsForAccount(accountID, deviceID string, limit int) ([]ExecLog, error) {
	db, err := h.db()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = defaultLogLimit
	}
	var rows *sql.Rows
	switch {
	case accountID != "" && strings.TrimSpace(deviceID) != "":
		rows, err = db.Query(`SELECT id, account_id, device_id, device_name, requested_by, command, cwd, status, approved_by_device_id, exit_code, stdout, stderr, error, created_at, finished_at FROM pix_device_exec_log WHERE account_id = ? AND device_id = ? ORDER BY created_at DESC LIMIT ?`, accountID, deviceID, limit)
	case accountID != "":
		rows, err = db.Query(`SELECT id, account_id, device_id, device_name, requested_by, command, cwd, status, approved_by_device_id, exit_code, stdout, stderr, error, created_at, finished_at FROM pix_device_exec_log WHERE account_id = ? ORDER BY created_at DESC LIMIT ?`, accountID, limit)
	case strings.TrimSpace(deviceID) != "":
		rows, err = db.Query(`SELECT id, account_id, device_id, device_name, requested_by, command, cwd, status, approved_by_device_id, exit_code, stdout, stderr, error, created_at, finished_at FROM pix_device_exec_log WHERE device_id = ? ORDER BY created_at DESC LIMIT ?`, deviceID, limit)
	default:
		rows, err = db.Query(`SELECT id, account_id, device_id, device_name, requested_by, command, cwd, status, approved_by_device_id, exit_code, stdout, stderr, error, created_at, finished_at FROM pix_device_exec_log ORDER BY created_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExecLog, 0)
	for rows.Next() {
		var l ExecLog
		var exit sql.NullInt64
		if err := rows.Scan(&l.ID, &l.AccountID, &l.DeviceID, &l.DeviceName, &l.RequestedBy, &l.Command, &l.Cwd, &l.Status, &l.ApprovedByDeviceID, &exit, &l.Stdout, &l.Stderr, &l.Error, &l.CreatedAt, &l.FinishedAt); err != nil {
			return nil, err
		}
		if exit.Valid {
			v := int(exit.Int64)
			l.ExitCode = &v
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Exec runs a command on a connected device, honoring its exec_policy ("ask", "always", or "never").
func (h *Hub) Exec(ctx context.Context, req ExecRequest) (*ExecLog, error) {
	return h.ExecForAccount(ctx, "", req)
}

func (h *Hub) ExecForAccount(ctx context.Context, accountID string, req ExecRequest) (*ExecLog, error) {
	cmd := strings.TrimSpace(req.Command)
	if cmd == "" {
		return nil, errors.New("command 不能为空")
	}
	dev, err := h.ResolveDeviceForAccount(accountID, req.Device)
	if err != nil {
		return nil, err
	}
	requestedBy := strings.TrimSpace(req.RequestedBy)
	if requestedBy == "" {
		requestedBy = "Bot"
	}
	cwd := strings.TrimSpace(req.Cwd)
	timeoutSec := clampTimeout(req.TimeoutSec)
	execID := newExecID()
	created := nowMS()

	logEntry := ExecLog{
		ID:          execID,
		AccountID:   dev.AccountID,
		DeviceID:    dev.ID,
		DeviceName:  dev.Name,
		RequestedBy: requestedBy,
		Command:     cmd,
		Cwd:         cwd,
		CreatedAt:   created,
	}

	if !dev.Online {
		logEntry.Status = "offline"
		logEntry.Error = ErrOffline.Error()
		logEntry.FinishedAt = nowMS()
		_ = h.saveExecLog(logEntry)
		return &logEntry, ErrOffline
	}
	if dev.ExecPolicy == PolicyNever {
		logEntry.Status = "denied"
		logEntry.Error = ErrPolicyNever.Error()
		logEntry.FinishedAt = nowMS()
		_ = h.saveExecLog(logEntry)
		h.broadcastForAccount(dev.AccountID, map[string]any{"type": "exec_finished", "log": logEntry})
		return &logEntry, ErrPolicyNever
	}
	if dev.ExecPolicy == PolicyAlways {
		re, err := h.dispatchRun(logEntry, timeoutSec, req.Async)
		if err != nil {
			return &logEntry, err
		}
		if req.Async {
			cp := re.log
			return &cp, nil
		}
		return h.waitRun(ctx, re)
	}

	// PolicyAsk: broadcast approval_requested to every connected device.
	appr := ApprovalRequest{
		ExecID:              execID,
		AccountID:           dev.AccountID,
		DeviceID:            dev.ID,
		DeviceName:          dev.Name,
		Command:             cmd,
		Cwd:                 cwd,
		RequestedBy:         requestedBy,
		RequestedByDeviceID: strings.TrimSpace(req.RequestedByDeviceID),
		TimeoutSec:          timeoutSec,
		CreatedAt:           created,
		ExpiresAt:           created + approvalTimeoutSec*1000,
	}
	logEntry.Status = "pending"
	if err := h.saveExecLog(logEntry); err != nil {
		return nil, err
	}
	pe := &pendingExec{
		req:        appr,
		async:      req.Async,
		decisionCh: make(chan approvalOutcome, 1),
	}
	pe.timer = time.AfterFunc(approvalTimeoutSec*time.Second, func() {
		h.expirePending(execID)
	})
	h.mu.Lock()
	h.pending[execID] = pe
	h.mu.Unlock()

	h.broadcastForAccount(dev.AccountID, map[string]any{"type": "approval_requested", "request": appr})
	if req.Async {
		return &logEntry, nil
	}

	select {
	case out := <-pe.decisionCh:
		if out.approved {
			logEntry.ApprovedByDeviceID = out.approvedByDeviceID
			re, err := h.dispatchRun(logEntry, timeoutSec, false)
			if err != nil {
				return &logEntry, err
			}
			return h.waitRun(ctx, re)
		}
		if out.expired {
			logEntry.Status = "timeout"
			logEntry.Error = "审批已超时"
		} else {
			logEntry.Status = "denied"
			logEntry.Error = "用户已拒绝在目标设备上运行此命令"
			logEntry.ApprovedByDeviceID = out.approvedByDeviceID
		}
		logEntry.FinishedAt = nowMS()
		_ = h.saveExecLog(logEntry)
		return &logEntry, nil
	case <-ctx.Done():
		h.expirePendingWithStatus(execID, "timeout", "请求已取消或超时")
		logEntry.Status = "timeout"
		logEntry.Error = "请求已取消或超时"
		logEntry.FinishedAt = nowMS()
		return &logEntry, ctx.Err()
	}
}

func (h *Hub) expirePending(execID string) {
	h.expirePendingWithStatus(execID, "timeout", "审批已超时")
}

func (h *Hub) expirePendingWithStatus(execID, status, errMsg string) {
	h.mu.Lock()
	pe, ok := h.pending[execID]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.pending, execID)
	h.mu.Unlock()
	if pe.timer != nil {
		pe.timer.Stop()
	}
	l := ExecLog{
		ID:          pe.req.ExecID,
		AccountID:   pe.req.AccountID,
		DeviceID:    pe.req.DeviceID,
		DeviceName:  pe.req.DeviceName,
		RequestedBy: pe.req.RequestedBy,
		Command:     pe.req.Command,
		Cwd:         pe.req.Cwd,
		Status:      status,
		Error:       errMsg,
		CreatedAt:   pe.req.CreatedAt,
		FinishedAt:  nowMS(),
	}
	_ = h.saveExecLog(l)
	h.broadcastForAccount(pe.req.AccountID, map[string]any{"type": "approval_resolved", "execId": execID, "status": status})
	h.broadcastForAccount(pe.req.AccountID, map[string]any{"type": "exec_finished", "log": l})
	select {
	case pe.decisionCh <- approvalOutcome{expired: true}:
	default:
	}
}

// DecideApproval resolves a pending command approval from any connected device.
func (h *Hub) DecideApproval(execID, decision, decidedByDeviceID string) (*ExecLog, error) {
	return h.DecideApprovalForAccount("", execID, decision, decidedByDeviceID)
}

func (h *Hub) DecideApprovalForAccount(accountID, execID, decision, decidedByDeviceID string) (*ExecLog, error) {
	dec := strings.ToLower(strings.TrimSpace(decision))
	if dec != "allow_once" && dec != "always_allow" && dec != "deny" {
		return nil, ErrBadDecision
	}
	h.mu.Lock()
	pe, ok := h.pending[execID]
	if !ok || (accountID != "" && pe.req.AccountID != accountID) {
		h.mu.Unlock()
		return nil, ErrNoPending
	}
	delete(h.pending, execID)
	h.mu.Unlock()
	if pe.timer != nil {
		pe.timer.Stop()
	}

	decider := strings.TrimSpace(decidedByDeviceID)
	if dec == "always_allow" {
		always := PolicyAlways
		_, _ = h.UpdateDeviceForAccount(pe.req.AccountID, pe.req.DeviceID, nil, &always, nil)
	}
	approved := dec == "allow_once" || dec == "always_allow"
	status := "denied"
	if approved {
		status = "approved"
	}
	h.broadcastForAccount(pe.req.AccountID, map[string]any{
		"type":      "approval_resolved",
		"execId":    execID,
		"status":    status,
		"decidedBy": decider,
	})

	l := ExecLog{
		ID:                 pe.req.ExecID,
		AccountID:          pe.req.AccountID,
		DeviceID:           pe.req.DeviceID,
		DeviceName:         pe.req.DeviceName,
		RequestedBy:        pe.req.RequestedBy,
		Command:            pe.req.Command,
		Cwd:                pe.req.Cwd,
		Status:             status,
		ApprovedByDeviceID: decider,
		CreatedAt:          pe.req.CreatedAt,
	}
	if !approved {
		l.Error = "用户已拒绝在目标设备上运行此命令"
		l.FinishedAt = nowMS()
		_ = h.saveExecLog(l)
		h.broadcastForAccount(pe.req.AccountID, map[string]any{"type": "exec_finished", "log": l})
		select {
		case pe.decisionCh <- approvalOutcome{denied: true, approvedByDeviceID: decider}:
		default:
		}
		return &l, nil
	}

	if pe.async {
		re, err := h.dispatchRun(l, pe.req.TimeoutSec, true)
		if err != nil {
			l.Status = "offline"
			l.Error = err.Error()
			l.FinishedAt = nowMS()
			_ = h.saveExecLog(l)
			h.broadcastForAccount(pe.req.AccountID, map[string]any{"type": "exec_finished", "log": l})
			return &l, err
		}
		cp := re.log
		return &cp, nil
	}

	_ = h.saveExecLog(l)
	select {
	case pe.decisionCh <- approvalOutcome{approved: true, approvedByDeviceID: decider}:
	default:
	}
	return &l, nil
}

func (h *Hub) dispatchRun(logEntry ExecLog, timeoutSec int, async bool) (*runningExec, error) {
	h.mu.Lock()
	dc, ok := h.conns[logEntry.DeviceID]
	if !ok {
		h.mu.Unlock()
		logEntry.Status = "offline"
		logEntry.Error = ErrOffline.Error()
		logEntry.FinishedAt = nowMS()
		_ = h.saveExecLog(logEntry)
		h.broadcastForAccount(logEntry.AccountID, map[string]any{"type": "exec_finished", "log": logEntry})
		return nil, ErrOffline
	}
	logEntry.Status = "running"
	re := &runningExec{
		execID:   logEntry.ID,
		deviceID: logEntry.DeviceID,
		async:    async,
		log:      logEntry,
		resultCh: make(chan ExecLog, 1),
	}
	re.timer = time.AfterFunc(time.Duration(timeoutSec+5)*time.Second, func() {
		h.timeoutRunningExec(logEntry.ID)
	})
	h.running[logEntry.ID] = re
	h.mu.Unlock()

	_ = h.saveExecLog(logEntry)
	err := dc.sendJSON(context.Background(), map[string]any{
		"type":       "exec_run",
		"execId":     logEntry.ID,
		"command":    logEntry.Command,
		"cwd":        logEntry.Cwd,
		"timeoutSec": timeoutSec,
	})
	if err != nil {
		h.mu.Lock()
		delete(h.running, logEntry.ID)
		h.mu.Unlock()
		if re.timer != nil {
			re.timer.Stop()
		}
		logEntry.Status = "offline"
		logEntry.Error = err.Error()
		logEntry.FinishedAt = nowMS()
		_ = h.saveExecLog(logEntry)
		h.broadcastForAccount(logEntry.AccountID, map[string]any{"type": "exec_finished", "log": logEntry})
		return nil, err
	}
	return re, nil
}

func (h *Hub) waitRun(ctx context.Context, re *runningExec) (*ExecLog, error) {
	select {
	case res := <-re.resultCh:
		return &res, nil
	case <-ctx.Done():
		h.timeoutRunningExec(re.execID)
		cp := re.log
		cp.Status = "timeout"
		cp.Error = "命令执行超时或请求已取消"
		cp.FinishedAt = nowMS()
		return &cp, ctx.Err()
	}
}

func (h *Hub) timeoutRunningExec(execID string) {
	h.mu.Lock()
	re, ok := h.running[execID]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.running, execID)
	h.mu.Unlock()
	if re.timer != nil {
		re.timer.Stop()
	}
	re.log.Status = "timeout"
	re.log.Error = "目标设备执行超时"
	re.log.FinishedAt = nowMS()
	_ = h.saveExecLog(re.log)
	h.broadcastForAccount(re.log.AccountID, map[string]any{"type": "exec_finished", "log": re.log})
	select {
	case re.resultCh <- re.log:
	default:
	}
}

func (h *Hub) finishRunningExec(deviceID string, msg wsInbound) {
	execID := strings.TrimSpace(msg.ExecID)
	h.mu.Lock()
	re, ok := h.running[execID]
	if !ok || re.deviceID != deviceID {
		h.mu.Unlock()
		return
	}
	delete(h.running, execID)
	h.mu.Unlock()
	if re.timer != nil {
		re.timer.Stop()
	}
	re.log.ExitCode = msg.ExitCode
	re.log.Stdout = clampString(msg.Stdout, maxStdoutBytes)
	re.log.Stderr = clampString(msg.Stderr, maxStderrBytes)
	re.log.Error = strings.TrimSpace(msg.Error)
	if re.log.Error != "" || (msg.ExitCode != nil && *msg.ExitCode != 0) {
		re.log.Status = "failed"
	} else {
		re.log.Status = "completed"
	}
	re.log.FinishedAt = nowMS()
	_ = h.saveExecLog(re.log)
	h.broadcastForAccount(re.log.AccountID, map[string]any{"type": "exec_finished", "log": re.log})
	select {
	case re.resultCh <- re.log:
	default:
	}
}

// ComputerStatus inspects Bot's shared cloud computer health & capacity.
func (h *Hub) ComputerStatus() ComputerStatus {
	return h.ComputerStatusForAccount("")
}

func (h *Hub) ComputerStatusForAccount(accountID string) ComputerStatus {
	hn, _ := os.Hostname()
	st := ComputerStatus{
		Hostname:      hn,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		UptimeSec:     int64(time.Since(h.startedAt).Seconds()),
		ServerVersion: h.cfg.ServerVersion,
		BwrapEnabled:  h.cfg.BwrapEnabled,
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(h.cfg.DiskPath, &fs); err == nil {
		st.DiskFreeBytes = fs.Bavail * uint64(fs.Bsize)
		st.DiskTotalBytes = fs.Blocks * uint64(fs.Bsize)
	}
	if accountID != "" && h.cfg.VNCStatusForAccount != nil {
		st.VNCRunning, st.VNCTakeover, st.VNCAvailable = h.cfg.VNCStatusForAccount(accountID)
	} else if h.cfg.VNCStatus != nil {
		st.VNCRunning, st.VNCTakeover, st.VNCAvailable = h.cfg.VNCStatus()
	}
	if devs, err := h.ListDevicesForAccount(accountID); err == nil {
		st.TotalDevices = len(devs)
		for _, d := range devs {
			if d.Online {
				st.OnlineDevices++
			}
			if d.RouteTraffic {
				st.RoutingDeviceID = d.ID
				st.RoutingDeviceName = d.Name
				st.EgressTunnelConnected = d.EgressConnected
			}
		}
	}
	h.mu.Lock()
	if accountID != "" && h.acctProxies[accountID] != nil {
		st.EgressProxyAddr = h.acctProxies[accountID].addr
	} else {
		st.EgressProxyAddr = h.egressProxyAddr
	}
	st.EgressBlockedCount = h.egressBlockedCount
	h.mu.Unlock()
	return st
}

// ResetBrowser clears the shared cloud browser profile and stops Chromium.
func (h *Hub) ResetBrowser() (any, error) {
	return h.ResetBrowserForAccount("")
}

func (h *Hub) ResetBrowserForAccount(accountID string) (any, error) {
	if accountID != "" && h.cfg.VNCResetForAccount != nil {
		return h.cfg.VNCResetForAccount(accountID)
	}
	if h.cfg.VNCReset == nil {
		return nil, errors.New("browser reset unavailable")
	}
	return h.cfg.VNCReset()
}

// RestartBrowser restarts the shared cloud browser keeping profile/URL/takeover.
func (h *Hub) RestartBrowser(ctx context.Context) (any, error) {
	return h.RestartBrowserForAccount(ctx, "")
}

func (h *Hub) RestartBrowserForAccount(ctx context.Context, accountID string) (any, error) {
	if accountID != "" && h.cfg.VNCRestartForAccount != nil {
		return h.cfg.VNCRestartForAccount(ctx, accountID)
	}
	if h.cfg.VNCRestart == nil {
		return nil, errors.New("browser restart unavailable")
	}
	return h.cfg.VNCRestart(ctx)
}

// Close shuts down all device WebSocket sessions and unblocks waiters.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	conns := make([]*deviceConn, 0, len(h.conns))
	for _, dc := range h.conns {
		conns = append(conns, dc)
	}
	h.conns = make(map[string]*deviceConn)
	pendings := make([]*pendingExec, 0, len(h.pending))
	for _, p := range h.pending {
		pendings = append(pendings, p)
	}
	h.pending = make(map[string]*pendingExec)
	runnings := make([]*runningExec, 0, len(h.running))
	for _, re := range h.running {
		runnings = append(runnings, re)
	}
	h.running = make(map[string]*runningExec)
	h.mu.Unlock()

	for _, dc := range conns {
		_ = dc.ws.Close(websocket.StatusGoingAway, "server shutting down")
	}
	for _, p := range pendings {
		if p.timer != nil {
			p.timer.Stop()
		}
		select {
		case p.decisionCh <- approvalOutcome{expired: true}:
		default:
		}
	}
	for _, re := range runnings {
		if re.timer != nil {
			re.timer.Stop()
		}
		select {
		case re.resultCh <- re.log:
		default:
		}
	}
	h.closeEgress()
}

// PromptSummary formats a concise prompt line list for bots.
func PromptSummary(devs []Device) string {
	if len(devs) == 0 {
		return ""
	}
	var lines []string
	for _, d := range devs {
		state := "offline"
		if d.Online {
			state = "online"
		}
		lines = append(lines, fmt.Sprintf("- %s (id=%s, %s/%s, %s, policy=%s)", d.Name, d.ID, d.Platform, d.Arch, state, d.ExecPolicy))
	}
	return strings.Join(lines, "\n")
}
