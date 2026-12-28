package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/activityrec"
	"github.com/yetone/alma/desktop-native/internal/asdaemon"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type guiActivityManager struct {
	mu       sync.Mutex
	col      *activityrec.Collector
	sink     *activityrec.IngestSink
	spool    *activityrec.Spool
	cu       *activityrec.CUDaemon
	base     string
	hostID   string
	deviceID string
	cfg      activityrec.Config
	httpCli  *http.Client

	powerOnce sync.Once
}

var guiActivity = &guiActivityManager{
	cfg:     activityrec.DefaultConfig(),
	httpCli: &http.Client{Timeout: 30 * time.Second},
}

// guiActivityBind binds (or rebinds) the GUI-side Activity Recorder collector to
// either the local alma-server (hostID == "") or a remote host via herdr's loopback proxy.
func (a *App) guiActivityBind(base, hostID string, rawCfg map[string]any) {
	if webBuild || base == "" {
		return
	}
	base = strings.TrimRight(base, "/")

	// Merge any locally persisted remoteUpload/activityRecorder config if rawCfg is nil.
	if rawCfg == nil {
		rawCfg = guiActivityReadLocalSettings()
	}
	cfg := activityrec.ParseConfig(rawCfg)

	guiActivity.ensurePowerHooks()

	guiActivity.mu.Lock()
	defer guiActivity.mu.Unlock()

	// Ensure spool & device ID once.
	dataDir := asdaemon.DataDir()
	if guiActivity.deviceID == "" {
		guiActivity.deviceID = activityrec.LoadOrCreateDeviceID(dataDir)
	}
	if guiActivity.spool == nil {
		sp, err := activityrec.NewSpool(filepath.Join(dataDir, "activity-spool"), cfg.MaxSpoolBytes)
		if err != nil {
			log.Printf("[ActivityGUI] failed to init spool: %v", err)
			return
		}
		guiActivity.spool = sp
	}

	// If already bound to the same target, just update config and sync running state.
	if guiActivity.col != nil && guiActivity.base == base && guiActivity.hostID == hostID {
		guiActivity.cfg = cfg
		guiActivity.col.UpdateConfig(cfg)
		if cfg.Enabled {
			guiActivity.col.Start()
		} else {
			guiActivity.col.Stop()
		}
		return
	}

	// Rebinding to a new target: stop old collector cleanly first.
	if guiActivity.col != nil {
		old := guiActivity.col
		guiActivity.col = nil
		guiActivity.mu.Unlock()
		old.Stop()
		guiActivity.mu.Lock()
	}

	guiActivity.base = base
	guiActivity.hostID = hostID
	guiActivity.cfg = cfg

	sink := &activityrec.IngestSink{
		DeviceID: guiActivity.deviceID,
		Spool:    guiActivity.spool,
		Route: func() activityrec.RouteKind {
			return guiActivity.resolveRoute()
		},
		Policy: func() activityrec.UploadPolicy {
			guiActivity.mu.Lock()
			defer guiActivity.mu.Unlock()
			return guiActivity.cfg.UploadPolicy
		},
		Transport: func(ctx context.Context, method, path, contentType string, body []byte) (int, []byte, error) {
			return guiActivity.doIngestHTTP(ctx, method, path, contentType, body)
		},
		Logf: log.Printf,
	}
	guiActivity.sink = sink

	var hostShot func(ctx context.Context, maxWidth int, quality float64) ([]byte, error)
	if slwSupported {
		hostShot = func(_ context.Context, maxWidth int, quality float64) ([]byte, error) {
			jpg, _, _, err := slwShot(slwShotRequest{MaxWidth: maxWidth, Quality: quality})
			return jpg, err
		}
	}

	var cu *activityrec.CUDaemon
	if runtime.GOOS == "darwin" {
		if guiActivity.cu == nil {
			guiActivity.cu = &activityrec.CUDaemon{
				UserData: dataDir,
				Helper:   func() string { return asdaemon.ResolveHelper() },
				Logf:     log.Printf,
			}
		}
		cu = guiActivity.cu
	}

	col := activityrec.NewCollector(activityrec.CollectorOptions{
		DeviceID:    guiActivity.deviceID,
		DataDir:     dataDir,
		PrebuiltDir: guiActivityPrebuiltHelpersDir(),
		HostShot:    hostShot,
		CUDaemon:    cu,
		IdleTime:    fa6IdleTime,
		Permissions: func() (bool, bool) {
			scr, _ := slScreenAccess()
			ax, _ := slAXAccess()
			return scr, ax
		},
		Sink: sink,
		Logf: log.Printf,
	}, cfg)
	guiActivity.col = col

	if cfg.Enabled {
		col.Start()
	}
	log.Printf("[ActivityGUI] bound collector (host=%q, enabled=%v, deviceId=%s)", hostID, cfg.Enabled, guiActivity.deviceID)
}

func (m *guiActivityManager) ensurePowerHooks() {
	m.powerOnce.Do(func() {
		if !mygo.App.IsReady() {
			return
		}
		for _, ev := range []struct {
			on   func(func()) func()
			name string
		}{
			{mygo.Power.OnLockScreen, "lock-screen"},
			{mygo.Power.OnUnlockScreen, "unlock-screen"},
			{mygo.Power.OnSuspend, "suspend"},
			{mygo.Power.OnResume, "resume"},
		} {
			name := ev.name
			ev.on(func() { guiActivityPowerEvent(name) })
		}
	})
}

func (m *guiActivityManager) resolveRoute() activityrec.RouteKind {
	m.mu.Lock()
	hostID := m.hostID
	m.mu.Unlock()

	if hostID == "" {
		return activityrec.RouteLocal
	}
	st, err := hdmRemote().Status(hostID)
	if err != nil || st.State != herdr.TunnelReady {
		return activityrec.RouteOffline
	}
	switch st.Route {
	case "direct":
		if st.Tailnet {
			return activityrec.RouteTailnet
		}
		return activityrec.RouteLan
	case "relay":
		return activityrec.RouteRelay
	default:
		return activityrec.RouteOffline
	}
}

func (m *guiActivityManager) doIngestHTTP(ctx context.Context, method, path, contentType string, body []byte) (int, []byte, error) {
	m.mu.Lock()
	base := m.base
	cli := m.httpCli
	m.mu.Unlock()
	if base == "" {
		return 0, nil, http.ErrHandlerTimeout
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, rb, nil
}

// guiActivityUpdateConfig pushes updated activityRecorder settings to the GUI collector.
func guiActivityUpdateConfig(rawCfg map[string]any) {
	cfg := activityrec.ParseConfig(rawCfg)
	guiActivity.mu.Lock()
	guiActivity.cfg = cfg
	col := guiActivity.col
	guiActivity.mu.Unlock()
	if col != nil {
		col.UpdateConfig(cfg)
		if cfg.Enabled {
			col.Start()
		} else {
			col.Stop()
		}
	}
}

// guiActivitySetEnabled starts or stops the GUI collector immediately.
func guiActivitySetEnabled(enabled bool) {
	guiActivity.mu.Lock()
	guiActivity.cfg.Enabled = enabled
	col := guiActivity.col
	cfg := guiActivity.cfg
	guiActivity.mu.Unlock()
	if col != nil {
		col.UpdateConfig(cfg)
		if enabled {
			col.Start()
		} else {
			col.Stop()
		}
	}
}

// guiActivityPowerEvent forwards lock/unlock/suspend/resume events to the GUI collector.
func guiActivityPowerEvent(event string) {
	guiActivity.mu.Lock()
	col := guiActivity.col
	guiActivity.mu.Unlock()
	if col != nil {
		col.NotifyPowerEvent(event)
	}
}

// guiActivityOnTunnelStatus wakes the spool flusher when the bound remote host's tunnel becomes ready.
func guiActivityOnTunnelStatus(hostID string, st herdr.TunnelStatus) {
	guiActivity.mu.Lock()
	boundHost := guiActivity.hostID
	col := guiActivity.col
	guiActivity.mu.Unlock()
	if col != nil && boundHost != "" && boundHost == hostID && st.State == herdr.TunnelReady {
		col.TriggerFlush()
	}
}

// guiActivityStatus returns the live GUI collector status, or nil if not bound.
func guiActivityStatus() *activityrec.CollectorStatus {
	guiActivity.mu.Lock()
	col := guiActivity.col
	guiActivity.mu.Unlock()
	if col == nil {
		return nil
	}
	st := col.Status()
	return &st
}

// guiActivityClose stops the GUI collector and closes any macOS CUDaemon connection on app exit.
func guiActivityClose() {
	guiActivity.mu.Lock()
	col := guiActivity.col
	cu := guiActivity.cu
	guiActivity.col = nil
	guiActivity.cu = nil
	guiActivity.mu.Unlock()
	if col != nil {
		col.Stop()
	}
	if cu != nil {
		cu.Close()
	}
}

func guiActivityReadLocalSettings() map[string]any {
	js := gd1ReadDirect()
	if js == "" {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(js), &root); err != nil {
		return nil
	}
	m, _ := root["activityRecorder"].(map[string]any)
	return m
}

// guiActivityPrebuiltHelpersDir locates prebuilt macOS activity-helpers in the GUI bundle,
// preferring Contents/Resources/activity-helpers and falling back to alma-server's old path.
func guiActivityPrebuiltHelpersDir() string {
	var cands []string
	if rp := os.Getenv("ALMA_RESOURCES_PATH"); rp != "" {
		cands = append(cands, filepath.Join(rp, "activity-helpers"))
	}
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		cands = append(cands,
			filepath.Join(d, "..", "Resources", "activity-helpers"),
			filepath.Join(d, "..", "Resources", "alma-server", "resources", "activity-helpers"),
		)
	}
	for _, p := range cands {
		if st, err := os.Stat(filepath.Join(p, "alma-ocr")); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
