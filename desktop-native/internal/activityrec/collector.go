package activityrec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// CollectorStatus is the live state shown in Settings -> Activity Recorder.
type CollectorStatus struct {
	Running          bool       `json:"running"`
	ScreenLocked     bool       `json:"screenLocked"`
	CurrentSessionID string     `json:"currentSessionId"`
	FrontApp         string     `json:"frontApp"`
	FrontBundleID    string     `json:"frontBundleId"`
	SessionCount     int        `json:"sessionCount"`
	SnapshotCount    int        `json:"snapshotCount"`
	SpoolPending     int        `json:"spoolPending"`
	Route            RouteKind  `json:"route"`
	UploadMode       UploadMode `json:"uploadMode"`
	DeviceID         string     `json:"deviceId"`
	LastError        string     `json:"lastError,omitempty"`
}

// CollectorOptions configures a pure-Go GUI Activity Collector.
type CollectorOptions struct {
	DeviceID    string
	DeviceName  string
	DataDir     string
	PrebuiltDir string
	// HostShot captures the primary display as JPEG bytes (Windows GDI / Linux X11 / tests).
	HostShot func(ctx context.Context, maxWidth int, quality float64) ([]byte, error)
	// CUDaemon is the macOS ScreenCaptureKit helper daemon (optional on non-macOS).
	CUDaemon *CUDaemon
	// IdleTime returns system idle duration (optional; falls back to capture activity).
	IdleTime func() (time.Duration, bool)
	// Permissions returns macOS screen recording & accessibility grant status (optional).
	Permissions func() (screen bool, accessibility bool)
	// RunOCR overrides platform OCR (used in tests).
	RunOCR func(ctx context.Context, imgBytes []byte, languages []string) (string, error)
	// Now overrides time.Now (used in tests).
	Now func() time.Time
	// Sink delivers spooled sessions/events/snapshots to the target alma-server.
	Sink *IngestSink
	Logf func(string, ...any)
}

// Collector runs screen capture, visual diffing, on-device OCR, PII redaction,
// and spools ingest payloads to the connected alma-server (local or remote).
type Collector struct {
	opt CollectorOptions

	mu           sync.Mutex
	cfg          Config
	running      bool
	screenLocked bool
	cancel       context.CancelFunc
	wg           sync.WaitGroup

	// Active session state
	sessionID       string
	sessionStartMs  int64
	sessionSnaps    int
	sessionApps     map[string]bool
	totalSessions   int
	totalSnapshots  int
	lastActivityAt  time.Time
	lastSnapAt      time.Time
	lastError       string

	// Visual dedup state
	prevThumb []byte
	prevHist  []float64
	prevHash  string

	// Foreground app state
	frontApp    string
	frontBundle string
	frontTitle  string

	// Platform OCR helpers
	winOCR    *winOcrRunner
	ocrBin    string
	ocrOnce   sync.Once
	flushCh   chan struct{}
}

// NewCollector builds a Collector with initial cfg.
func NewCollector(opt CollectorOptions, cfg Config) *Collector {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.DeviceName == "" {
		opt.DeviceName, _ = os.Hostname()
	}
	if opt.DeviceID == "" {
		opt.DeviceID = LoadOrCreateDeviceID(opt.DataDir)
	}
	return &Collector{
		opt:         opt,
		cfg:         cfg,
		sessionApps: make(map[string]bool),
		flushCh:     make(chan struct{}, 1),
	}
}

func (c *Collector) logf(format string, args ...any) {
	if c.opt.Logf != nil {
		c.opt.Logf(format, args...)
	}
}

// UpdateConfig updates the collector's live configuration.
func (c *Collector) UpdateConfig(cfg Config) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	c.TriggerFlush()
}

// Config returns a copy of the current configuration.
func (c *Collector) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// TriggerFlush wakes the background spool flusher (e.g. when tunnel route changes).
func (c *Collector) TriggerFlush() {
	select {
	case c.flushCh <- struct{}{}:
	default:
	}
}

// Status returns a snapshot of the collector's live state.
func (c *Collector) Status() CollectorStatus {
	c.mu.Lock()
	st := CollectorStatus{
		Running:          c.running,
		ScreenLocked:     c.screenLocked,
		CurrentSessionID: c.sessionID,
		FrontApp:         c.frontApp,
		FrontBundleID:    c.frontBundle,
		SessionCount:     c.totalSessions,
		SnapshotCount:    c.totalSnapshots,
		DeviceID:         c.opt.DeviceID,
		LastError:        c.lastError,
	}
	c.mu.Unlock()

	if c.opt.Sink != nil {
		st.Route = c.opt.Sink.CurrentRoute()
		st.UploadMode = c.opt.Sink.CurrentMode()
		if c.opt.Sink.Spool != nil {
			st.SpoolPending = c.opt.Sink.Spool.Count()
		}
	}
	return st
}

// Start starts the background capture, focus polling, heartbeat, and spool flush loops.
func (c *Collector) Start() {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.running = true
	c.lastError = ""
	if winOcrSupported() && c.winOCR == nil {
		c.winOCR = newWinOcrRunner(c.logf)
	}
	c.mu.Unlock()

	c.wg.Add(4)
	go func() { defer c.wg.Done(); c.captureLoop(ctx) }()
	go func() { defer c.wg.Done(); c.focusLoop(ctx) }()
	go func() { defer c.wg.Done(); c.heartbeatLoop(ctx) }()
	go func() { defer c.wg.Done(); c.flushLoop(ctx) }()
	c.logf("[activityrec] collector started (deviceId=%s)", c.opt.DeviceID)
}

// Stop halts capture, closes any open session, flushes pending items best-effort, and releases OCR helpers.
func (c *Collector) Stop() {
	c.mu.Lock()
	if !c.running {
		c.mu.Unlock()
		return
	}
	cancel := c.cancel
	c.cancel = nil
	c.running = false
	winOCR := c.winOCR
	c.winOCR = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	c.wg.Wait()

	c.closeActiveSession()
	if c.opt.Sink != nil {
		fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
		c.opt.Sink.Flush(fctx)
		fcancel()
	}
	if winOCR != nil {
		winOCR.closeAsync()
		winOCR.wait()
	}
	c.logf("[activityrec] collector stopped")
}

// NotifyPowerEvent handles OS lock-screen, unlock-screen, suspend, and resume events.
func (c *Collector) NotifyPowerEvent(event string) {
	switch event {
	case "lock-screen", "suspend":
		c.mu.Lock()
		c.screenLocked = true
		c.mu.Unlock()
		c.closeActiveSession()
	case "unlock-screen", "resume":
		c.mu.Lock()
		c.screenLocked = false
		c.mu.Unlock()
		c.TriggerFlush()
	}
}

// CaptureOnce executes one capture + visual diff + OCR + spool enqueue cycle.
// Exported for deterministic unit tests and manual trigger.
func (c *Collector) CaptureOnce(ctx context.Context, trigger string) error {
	c.mu.Lock()
	cfg := c.cfg
	locked := c.screenLocked
	frontApp := c.frontApp
	frontBundle := c.frontBundle
	frontTitle := c.frontTitle
	c.mu.Unlock()

	if locked {
		return nil
	}
	if cfg.IsSensitive(frontBundle, frontApp) {
		return nil
	}

	// Check idle threshold to close stale session.
	if c.opt.IdleTime != nil {
		if idle, ok := c.opt.IdleTime(); ok && idle.Milliseconds() >= int64(cfg.IdleThresholdMs) {
			c.closeActiveSession()
			return nil
		}
	}

	imgBytes, err := c.takeScreenshot(ctx, 1920, float64(cfg.JPEGQuality)/100.0)
	if err != nil {
		c.setLastError(err)
		return err
	}
	if len(imgBytes) == 0 {
		return nil
	}

	bmp := decodeImage(imgBytes)
	if bmp.empty() {
		return errors.New("failed to decode captured screenshot")
	}

	thumbBmp := resizeCmp(bmp)
	hashHex := fnv1aGrayscaleHash(thumbBmp.pix)
	hist := computeGrayHistogram(thumbBmp.pix)

	c.mu.Lock()
	dup := isDuplicate(
		c.prevThumb, c.prevHist, c.prevHash,
		hashHex, hist, thumbBmp.pix,
		cfg.HistogramChangeThreshold, cfg.PixelDiffThreshold, float64(cfg.PixelTolerance),
	)
	if dup != nil && dup.isDup && trigger != "heartbeat" {
		c.mu.Unlock()
		return nil
	}
	c.prevThumb = thumbBmp.pix
	c.prevHist = hist
	c.prevHash = hashHex
	c.mu.Unlock()

	sessID := c.ensureActiveSession(trigger, frontApp)
	if sessID == "" {
		return nil
	}

	c.mu.Lock()
	c.sessionSnaps++
	snapIdx := c.sessionSnaps
	c.totalSnapshots++
	c.lastActivityAt = c.opt.Now()
	c.lastSnapAt = c.lastActivityAt
	c.lastError = ""
	c.mu.Unlock()

	// Run on-device OCR if enabled and cadence matches (always run on first snapshot of session).
	var ocrPayload *OCRPayload
	if cfg.EnableOCR && (snapIdx == 1 || cfg.OCREveryN <= 1 || snapIdx%cfg.OCREveryN == 0) {
		text, ocrErr := c.runPlatformOCR(ctx, imgBytes, bmp, cfg.OCRLanguages)
		if ocrErr != nil {
			c.logf("[activityrec] OCR error: %v", ocrErr)
		} else {
			text = strings.TrimSpace(cfg.RedactText(text))
			if text != "" {
				ocrPayload = &OCRPayload{
					ID:   "ocr_" + randomUUID(),
					Text: text,
				}
			}
		}
	}

	nowMs := c.opt.Now().UnixMilli()
	snapID := "snap_" + randomUUID()
	var appPtr, titlePtr *string
	if frontApp != "" {
		a := frontApp
		appPtr = &a
	}
	if frontTitle != "" {
		t := frontTitle
		titlePtr = &t
	}
	var diffPtr *float64
	if dup != nil {
		d := dup.diffPct
		diffPtr = &d
	}
	snap := SnapshotPayload{
		ID:          snapID,
		SessionID:   sessID,
		DeviceID:    c.opt.DeviceID,
		Timestamp:   nowMs,
		Width:       bmp.w,
		Height:      bmp.h,
		SizeBytes:   int64(len(imgBytes)),
		Trigger:     trigger,
		AppName:     appPtr,
		WindowTitle: titlePtr,
		HashHex:     hashHex,
		Histogram:   hist,
		DiffPct:     diffPtr,
		OCR:         ocrPayload,
	}

	if c.opt.Sink != nil {
		if err := c.opt.Sink.SubmitSnapshot(snap, imgBytes); err != nil {
			c.setLastError(err)
			return err
		}
		c.TriggerFlush()
	}
	return nil
}

func (c *Collector) setLastError(err error) {
	c.mu.Lock()
	if err != nil {
		c.lastError = err.Error()
	} else {
		c.lastError = ""
	}
	c.mu.Unlock()
}

func (c *Collector) ensureActiveSession(trigger, frontApp string) string {
	c.mu.Lock()
	if c.sessionID != "" {
		if frontApp != "" {
			c.sessionApps[frontApp] = true
		}
		id := c.sessionID
		c.mu.Unlock()
		return id
	}
	id := "sess_" + randomUUID()
	nowMs := c.opt.Now().UnixMilli()
	c.sessionID = id
	c.sessionStartMs = nowMs
	c.sessionSnaps = 0
	c.sessionApps = make(map[string]bool)
	var apps []string
	if frontApp != "" {
		c.sessionApps[frontApp] = true
		apps = []string{frontApp}
	}
	c.totalSessions++
	c.mu.Unlock()

	if c.opt.Sink != nil {
		_ = c.opt.Sink.SubmitSession(SessionPayload{
			ID:          id,
			DeviceID:    c.opt.DeviceID,
			TriggerKind: trigger,
			StartedAt:   nowMs,
			AppNames:    apps,
		})
		c.TriggerFlush()
	}
	return id
}

func (c *Collector) closeActiveSession() {
	c.mu.Lock()
	if c.sessionID == "" {
		c.mu.Unlock()
		return
	}
	id := c.sessionID
	startMs := c.sessionStartMs
	apps := make([]string, 0, len(c.sessionApps))
	for a := range c.sessionApps {
		apps = append(apps, a)
	}
	c.sessionID = ""
	c.sessionStartMs = 0
	c.sessionSnaps = 0
	c.sessionApps = make(map[string]bool)
	c.mu.Unlock()

	endMs := c.opt.Now().UnixMilli()
	dur := endMs - startMs
	if dur < 0 {
		dur = 0
	}
	if c.opt.Sink != nil {
		_ = c.opt.Sink.SubmitSession(SessionPayload{
			ID:         id,
			DeviceID:   c.opt.DeviceID,
			StartedAt:  startMs,
			EndedAt:    &endMs,
			DurationMs: &dur,
			AppNames:   apps,
		})
		c.TriggerFlush()
	}
}

func (c *Collector) captureLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg := c.Config()
			visualMs := cfg.VisualCheckIntervalMs
			if visualMs <= 0 {
				visualMs = cfg.HeartbeatIntervalMs
			}
			c.mu.Lock()
			sinceLast := c.opt.Now().Sub(c.lastSnapAt)
			c.mu.Unlock()

			if sinceLast >= time.Duration(cfg.HeartbeatIntervalMs)*time.Millisecond {
				_ = c.CaptureOnce(ctx, "heartbeat")
			} else if sinceLast >= time.Duration(visualMs)*time.Millisecond {
				_ = c.CaptureOnce(ctx, "visual")
			}
		}
	}
}

func (c *Collector) focusLoop(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			appName, winTitle, ok, err := frontmostWindowNative()
			if err != nil || !ok {
				continue
			}
			appName = strings.TrimSpace(appName)
			winTitle = strings.TrimSpace(winTitle)
			if appName == "" {
				continue
			}
			c.mu.Lock()
			changed := appName != c.frontApp || winTitle != c.frontTitle
			c.frontApp = appName
			c.frontTitle = winTitle
			sessID := c.sessionID
			locked := c.screenLocked
			cfg := c.cfg
			c.mu.Unlock()

			if !changed || locked || cfg.IsSensitive("", appName) {
				continue
			}
			if sessID == "" {
				sessID = c.ensureActiveSession("app_focus", appName)
			}
			if c.opt.Sink != nil && sessID != "" {
				a := appName
				_ = c.opt.Sink.SubmitEvents(EventsPayload{
					SessionID: sessID,
					DeviceID:  c.opt.DeviceID,
					Events: []EventItem{
						{
							ID:        "ev_" + randomUUID(),
							Timestamp: c.opt.Now().UnixMilli(),
							Kind:      "app_focus",
							AppName:   &a,
							Data:      map[string]any{"windowTitle": winTitle},
						},
					},
				})
				c.TriggerFlush()
			}
		}
	}
}

func (c *Collector) heartbeatLoop(ctx context.Context) {
	send := func() {
		if c.opt.Sink == nil {
			return
		}
		var idleMs int64
		if c.opt.IdleTime != nil {
			if d, ok := c.opt.IdleTime(); ok {
				idleMs = d.Milliseconds()
			}
		}
		c.mu.Lock()
		rec := c.running
		locked := c.screenLocked
		c.mu.Unlock()

		var perms map[string]any
		if c.opt.Permissions != nil {
			scr, ax := c.opt.Permissions()
			perms = map[string]any{"screen": scr, "accessibility": ax}
		}
		_ = c.opt.Sink.SendHeartbeat(ctx, HeartbeatPayload{
			DeviceID:     c.opt.DeviceID,
			DeviceName:   c.opt.DeviceName,
			Platform:     runtime.GOOS,
			Recording:    rec,
			IdleMs:       idleMs,
			ScreenLocked: locked,
			Permissions:  perms,
		})
	}

	send()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

func (c *Collector) flushLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.flushCh:
			if c.opt.Sink != nil {
				c.opt.Sink.Flush(ctx)
			}
		case <-ticker.C:
			if c.opt.Sink != nil {
				c.opt.Sink.Flush(ctx)
			}
		}
	}
}

func (c *Collector) takeScreenshot(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
	// Prefer injected HostShot (Windows Win32 GDI, Linux X11, or tests).
	if c.opt.HostShot != nil {
		return c.opt.HostShot(ctx, maxWidth, quality)
	}
	// macOS: capture via CUDaemon into a temporary file, read bytes, remove temp file.
	if c.opt.CUDaemon != nil && c.opt.CUDaemon.Available() {
		tmp := filepath.Join(os.TempDir(), "alma-gui-shot-"+randomUUID()+".jpg")
		defer os.Remove(tmp)
		outPath, err := c.opt.CUDaemon.ShotDisplay(tmp, maxWidth, quality)
		if err != nil {
			return nil, err
		}
		if outPath == "" {
			outPath = tmp
		}
		return os.ReadFile(outPath)
	}
	return nil, errors.New("no screen capture backend available")
}

func (c *Collector) runPlatformOCR(ctx context.Context, imgBytes []byte, bmp *bitmap, languages []string) (string, error) {
	if c.opt.RunOCR != nil {
		return c.opt.RunOCR(ctx, imgBytes, languages)
	}
	// Windows: zero-CGO WinRT Windows.Media.Ocr.OcrEngine.
	if winOcrSupported() {
		c.mu.Lock()
		runner := c.winOCR
		c.mu.Unlock()
		if runner != nil {
			langSpec := strings.Join(languages, ",")
			return runner.Recognize(ctx, bmp, langSpec, "")
		}
	}
	// macOS: Apple Vision Swift helper (alma-ocr).
	if runtime.GOOS == "darwin" {
		bin := c.resolveMacOCRBinary()
		if bin == "" {
			return "", nil
		}
		tmp := filepath.Join(os.TempDir(), "alma-ocr-"+randomUUID()+".jpg")
		if err := os.WriteFile(tmp, imgBytes, 0o600); err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		args := []string{tmp}
		if len(languages) > 0 {
			args = append(args, strings.Join(languages, ","))
		}
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(rctx, "/usr/sbin/taskpolicy", append([]string{"-c", "utility", bin}, args...)...)
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("alma-ocr: %w", err)
		}
		return stdout.String(), nil
	}
	return "", nil
}

func (c *Collector) resolveMacOCRBinary() string {
	c.ocrOnce.Do(func() {
		// 1. Prebuilt helper inside GUI bundle Resources/activity-helpers/alma-ocr
		if c.opt.PrebuiltDir != "" {
			cand := filepath.Join(c.opt.PrebuiltDir, "alma-ocr")
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				c.ocrBin = cand
				return
			}
		}
		// 2. Fallback: compile on demand into cache dir if swiftc exists
		if _, err := exec.LookPath("/usr/bin/swiftc"); err != nil {
			return
		}
		cacheDir := filepath.Join(os.TempDir(), "alma-activity-helpers")
		if c.opt.DataDir != "" {
			cacheDir = filepath.Join(c.opt.DataDir, "activity-helpers")
		}
		_ = os.MkdirAll(cacheDir, 0o755)
		srcPath := filepath.Join(cacheDir, "alma-ocr.swift")
		binPath := filepath.Join(cacheDir, "alma-ocr")
		if existing, err := os.ReadFile(srcPath); err == nil && string(existing) == ocrSwiftSource {
			if st, serr := os.Stat(binPath); serr == nil && !st.IsDir() {
				c.ocrBin = binPath
				return
			}
		}
		if err := os.WriteFile(srcPath, []byte(ocrSwiftSource), 0o644); err != nil {
			return
		}
		cmd := exec.Command("/usr/bin/swiftc", "-O", srcPath, "-o", binPath)
		if err := cmd.Run(); err != nil {
			c.logf("[activityrec] swiftc alma-ocr failed: %v", err)
			return
		}
		c.ocrBin = binPath
	})
	return c.ocrBin
}

// Unused json import guard (used when parsing future helper output).
var _ = json.Valid
