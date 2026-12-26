package server

// G24: the activity recorder runs in Go on a lazy launch. Node's
// initializeActivityRecorder upgraded the stored settings and started the
// recorder, the analyzer and the embedder at every native macOS/Windows
// launch, so a lazy Go server had to wake Node at once (lazyBootNeed's
// "activityRecorder settings", nodeServiceReason's "activityRecorder").
// Now Go does the boot (recorderBoot), runs the capture pipeline
// (activity/recorder: the computer-use daemon's display shot, OCR, the
// input monitor, the rotator) and the analyzer's loop
// (activity.AnalyzerLoop), and keeps the embedder's schedule.
//
// Ownership is decided once, at startup: a lazy launch on macOS or
// Windows with the activity group on, unless ALMA_NODE_GEN_LAZY_RECORDER=1.
// The Node child is then started with ALMA_GO_ACTIVITY_RECORDER=1, which
// keeps its recorder, analyzer and embedder from ever starting (one
// recorder: no second daemon client, no duplicate sessions).
//
// What stays Node's, on demand only:
//   - the local embedding model: a pass that comes due while Node is idle
//     waits (embedDue) and runs when Node is up for another reason; a
//     semantic search drains every pending frame in Node first;
//   - an analysis only a model in Node can run (processSession defers):
//     Node's attempt() when Node is up, else the session waits, pending;
//   - the memory push of an analysis with memory candidates.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/activity"
	"github.com/yetone/alma/server-go/internal/activity/recorder"
	"github.com/yetone/alma/server-go/internal/capturehost"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
)

// recorderEnv tells the Node child the recorder is Go's.
const recorderEnv = "ALMA_GO_ACTIVITY_RECORDER"

// goRec is the recorder stack Go runs.
type goRec struct {
	on bool // decided at startup (recorderInGo)

	mu  sync.Mutex
	rec *recorder.Recorder
	cu  *recorder.CUDaemon
	an  *activity.AnalyzerLoop
	// The embedder's schedule.
	embedStop func()
	embedDue  bool
	// ingestRotatorOnce starts the server-side ingested-image quota pruner once.
	ingestRotatorOnce sync.Once
	// embedRun is ActivityEmbedder.running: one pass at a time (G266).
	embedRun sync.Mutex
}

// recorderInGo is the startup decision: a lazy launch of the native app
// (ALMA_NATIVE_BUNDLE=1 in the child's env, the one headless launch whose
// Node auto-starts the recorder) on macOS, Windows or Linux (G433: Linux
// launches with the recorder on booted Node for it).
func recorderInGo(r *router.Registry, childEnv []string) bool {
	native := false
	for _, kv := range childEnv {
		if v, ok := strings.CutPrefix(kv, "ALMA_NATIVE_BUNDLE="); ok {
			native = v == "1" // the last one wins, as in exec
		}
	}
	return native && lazyOn() && r.Enabled(activity.Group) && (runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux") &&
		os.Getenv("ALMA_NODE_GEN_LAZY_RECORDER") != "1"
}

// recorderChildEnv sets ALMA_GO_ACTIVITY_RECORDER for the Node child.
func recorderChildEnv(env []string, on bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, recorderEnv+"=") {
			out = append(out, kv)
		}
	}
	if on {
		out = append(out, recorderEnv+"=1")
	}
	return out
}

func (s *Server) recOwned() bool { return s.recGo.on }

// guiOwnsRecorder reports whether the native GUI shell runs the activity collector
// and pushes data via /api/activity-recorder/ingest/* instead of server-side capture.
func (s *Server) guiOwnsRecorder() bool {
	return s.nodeEnvOn("ALMA_GUI_ACTIVITY_RECORDER") || os.Getenv("ALMA_GUI_ACTIVITY_RECORDER") == "1"
}

// nativeRecorderInNode is nodeServiceReason's native: Node auto-starts the
// recorder on a native launch, unless the recorder is Go's.
func (s *Server) nativeRecorderInNode() bool {
	return s.nodeEnvOn("ALMA_NATIVE_BUNDLE") && !s.recOwned()
}

// recHome is os.homedir() as the child sees it.
func (s *Server) recHome() string {
	if h := s.nodeGetenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// cuHelperPath is resolveHelperBinary() in the headless child.
func (s *Server) cuHelperPath() string {
	if p, ok := s.helperPathCandidates(); ok && p != nil {
		return *p
	}
	return ""
}

// goRecorder is ensureActivityServices() for the stack Go runs: built
// once, from settings.activityRecorder.
func (s *Server) goRecorder(ctx context.Context) (*recorder.Recorder, error) {
	g := &s.recGo
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rec != nil {
		return g.rec, nil
	}
	if s.DB() == nil || s.Settings == nil || s.Activity == nil {
		return nil, errors.New("Database not initialized — activity recorder cannot start")
	}
	st, err := s.Settings.Stored(ctx)
	if err != nil {
		return nil, err
	}
	var section any
	if st != nil {
		section = st.Val("activityRecorder")
	}
	home := s.recHome()
	cfg, ok := activity.RecorderConfig(home, section)
	if !ok {
		cfg, _ = activity.RecorderConfig(home, nil)
	}
	g.cu = &recorder.CUDaemon{Helper: s.cuHelperPath, UserData: store.DataDir(), Logf: log.Printf}
	if s.NativePower != nil {
		g.cu.Grants = s.NativePower.Grants
	}
	cu := g.cu
	opt := recorder.Options{
		DB: s.DB, Home: home, Logf: log.Printf,
		Shot: func(_ context.Context, out string, maxWidth int, quality float64) (string, error) {
			return cu.ShotDisplay(out, maxWidth, quality)
		},
		ShotAvailable: cu.Available,
		// Off macOS the native app takes the picture (Discord: bennyshi2020).
		HostShot: func(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
			if s.Capture == nil {
				return nil, capturehost.ErrNoHost
			}
			return s.Capture.ScreenShot(ctx, maxWidth, quality)
		},
		DailySummary: func(ctx context.Context, key string) error {
			if err := s.Activity.DailySummary(ctx, key); errors.Is(err, activity.ErrDeferred) {
				return recorder.ErrSummaryDeferred
			} else {
				return err
			}
		},
		// Contract tests stand fakes in for the compiled Swift helpers.
		OCRBinary:          os.Getenv("ALMA_TEST_ACTIVITY_OCR_HELPER"),
		InputMonitorBinary: os.Getenv("ALMA_TEST_ACTIVITY_INPUT_MONITOR"),
		BrowserTabBinary:   os.Getenv("ALMA_TEST_ACTIVITY_BROWSER_TAB"),
	}
	if res := s.nodeGetenv("ALMA_RESOURCES_PATH"); res != "" {
		opt.PrebuiltDir = filepath.Join(res, "activity-helpers")
	}
	// G433: grim and the compositor's focused window on wlroots Wayland.
	opt.Wlroots = recorderWlroots(runtime.GOOS, nil)
	// G434: battery, Low Power Mode, throttling and nobody at the computer
	// slow or pause the timed captures.
	opt.Power = recorderHostPower(runtime.GOOS)
	if np := s.NativePower; np != nil {
		opt.SystemIdle = np.SystemIdleTime
	}
	rec := recorder.New(opt, cfg)
	g.rec = rec
	g.an = &activity.AnalyzerLoop{
		Svc:          s.Activity,
		IsUserActive: func() bool { return s.isActivityUserActive(6 * time.Second) },
		NodeAttempt:  s.analyzeAttemptNode,
	}
	if ms := testMs("ALMA_TEST_ACTIVITY_ANALYZER_MS"); ms > 0 {
		g.an.FirstPass, g.an.Interval, g.an.Pause = ms, ms, -1
	}
	return rec, nil
}

func testMs(env string) time.Duration {
	n, err := strconv.Atoi(os.Getenv(env))
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Millisecond
}

// recorderState is the bridge's state answer for the stack Go runs.
func (s *Server) recorderState(ctx context.Context, ensure bool) (nodebridge.ActivityState, error) {
	if !ensure && !s.activityOwed.Load() {
		s.recGo.mu.Lock()
		rec := s.recGo.rec
		s.recGo.mu.Unlock()
		if rec == nil {
			// No ensure yet: no activity services, unless a route Node
			// served built them.
			if s.nodeIdle() || s.Bridge == nil {
				return nodebridge.ActivityState{}, nil
			}
			st, err := s.Bridge.ActivityState(ctx, false)
			if err != nil || !st.Store {
				return nodebridge.ActivityState{}, err
			}
		}
	}
	rec, err := s.goRecorder(ctx)
	if err != nil {
		return nodebridge.ActivityState{EnsureError: err.Error()}, nil
	}
	s.activityOwed.Store(true) // a woken Node builds its store (activityPrime)
	return nodebridge.ActivityState{Store: true, Recorder: rec.Status()}, nil
}

// recorderAnalyzer is the analyzer loop Go runs (built by goRecorder);
// nil while the analyzer is Node's.
func (s *Server) recorderAnalyzer() *activity.AnalyzerLoop {
	s.recGo.mu.Lock()
	defer s.recGo.mu.Unlock()
	return s.recGo.an
}

// isActivityUserActive checks local recorder, native power idle time, and any
// recently-heartbeating remote GUI client devices.
func (s *Server) isActivityUserActive(window time.Duration) bool {
	s.recGo.mu.Lock()
	rec := s.recGo.rec
	s.recGo.mu.Unlock()
	if rec != nil && rec.IsUserActive(float64(window.Milliseconds())) {
		return true
	}
	if s.Activity != nil && s.Activity.IsAnyRemoteDeviceActive(window) {
		return true
	}
	return false
}

// ingestOutputDir resolves where server-side ingested snapshot JPEGs are stored.
func (s *Server) ingestOutputDir(ctx context.Context) string {
	home := s.recHome()
	if s.Settings != nil {
		if st, err := s.Settings.Stored(ctx); err == nil && st != nil {
			if cfg, ok := activity.RecorderConfig(home, st.Val("activityRecorder")); ok && cfg != nil {
				if dir, ok := cfg.Val("outputDir").(string); ok && strings.TrimSpace(dir) != "" {
					return strings.TrimSpace(dir)
				}
			}
		}
	}
	return filepath.Join(home, ".alma", "activity-recorder")
}

// ensureIngestPipeline lazily starts AnalyzerLoop and Embedder when a remote
// client ingests sessions/snapshots — even on headless servers where recOwned() is false.
func (s *Server) ensureIngestPipeline(ctx context.Context, _ bool) {
	if s.DB() == nil || s.Activity == nil {
		return
	}
	g := &s.recGo
	g.mu.Lock()
	if g.an == nil {
		g.an = &activity.AnalyzerLoop{
			Svc:          s.Activity,
			IsUserActive: func() bool { return s.isActivityUserActive(6 * time.Second) },
			NodeAttempt:  s.analyzeAttemptNode,
		}
		if ms := testMs("ALMA_TEST_ACTIVITY_ANALYZER_MS"); ms > 0 {
			g.an.FirstPass, g.an.Interval, g.an.Pause = ms, ms, -1
		}
	}
	an := g.an
	g.mu.Unlock()
	an.Start()
	s.embedStart()
	s.startIngestRotator()
}

// startIngestRotator periodically enforces maxStorageBytes on server-managed ingested images.
func (s *Server) startIngestRotator() {
	s.recGo.ingestRotatorOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(30 * time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				s.pruneIngestStorage(context.Background())
			}
		}()
	})
}

func (s *Server) pruneIngestStorage(ctx context.Context) {
	db := s.DB()
	if db == nil {
		return
	}
	maxBytes := int64(10 * 1024 * 1024 * 1024)
	if s.Settings != nil {
		if st, err := s.Settings.Stored(ctx); err == nil && st != nil {
			if cfg, ok := activity.RecorderConfig(s.recHome(), st.Val("activityRecorder")); ok && cfg != nil {
				if n := jsonx.ToNumber(cfg.Val("maxStorageBytes")); n > 0 {
					maxBytes = int64(n)
				}
			}
		}
	}
	var total int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM activity_snapshots WHERE file_path != ''`).Scan(&total); err != nil || total <= maxBytes {
		return
	}
	target := maxBytes * 85 / 100
	rows, err := db.QueryContext(ctx, `SELECT id, file_path, size_bytes FROM activity_snapshots WHERE file_path != '' ORDER BY timestamp ASC LIMIT 500`)
	if err != nil {
		return
	}
	type victim struct {
		id, path string
		size     int64
	}
	var victims []victim
	for rows.Next() {
		var v victim
		if rows.Scan(&v.id, &v.path, &v.size) == nil {
			victims = append(victims, v)
		}
	}
	_ = rows.Close()
	for _, v := range victims {
		if total <= target {
			break
		}
		_ = os.Remove(v.path)
		if _, err := db.ExecContext(ctx, `UPDATE activity_snapshots SET file_path = '', size_bytes = 0, storage_tier = 'pruned' WHERE id = ?`, v.id); err == nil {
			total -= v.size
		}
	}
}

// startStack is the start route's three start()s.
func (s *Server) startStack(rec *recorder.Recorder) {
	if !s.guiOwnsRecorder() {
		rec.Start()
	}
	s.recGo.mu.Lock()
	an := s.recGo.an
	s.recGo.mu.Unlock()
	an.Start()
	s.embedStart()
	s.startIngestRotator()
}
func (s *Server) stopStack() {
	s.recGo.mu.Lock()
	rec, an := s.recGo.rec, s.recGo.an
	s.recGo.mu.Unlock()
	if rec != nil {
		rec.Stop()
	}
	if an != nil {
		an.Stop()
	}
	s.embedStopNow()
}

// recorderControl answers the control ops for the stack Go runs.
func (s *Server) recorderControl(ctx context.Context, req *jsonx.Object) (*jsonx.Object, error) {
	switch req.Val("op") {
	case "start":
		rec, err := s.goRecorder(ctx)
		if err != nil {
			o := jsonx.NewObject()
			o.Set("ensureError", err.Error())
			return o, nil
		}
		s.activityOwed.Store(true)
		s.startStack(rec)
		return okObject(), nil
	case "stop":
		s.stopStack()
		return okObject(), nil
	case "update-config":
		cfg, ok := jsonx.AsObject(req.Val("config"))
		if !ok {
			cfg = jsonx.NewObject()
		}
		if _, err := s.goRecorder(ctx); err != nil {
			o := jsonx.NewObject()
			o.Set("ensureError", err.Error())
			return o, nil
		}
		s.activityOwed.Store(true)
		if err := s.saveRecorderConfig(ctx, cfg); err != nil {
			o := jsonx.NewObject()
			o.Set("error", err.Error())
			return o, nil
		}
		return okObject(), nil
	case "permissions":
		screen, ax := true, false
		if s.NativePower != nil {
			screen, ax = s.NativePower.Grants()
		}
		o := jsonx.NewObject()
		if screen {
			o.Set("screen", "granted")
		} else {
			o.Set("screen", "denied")
		}
		o.Set("accessibility", ax)
		return o, nil
	}
	return s.Bridge.ActivityControl(ctx, req)
}

// saveRecorderConfig is saveActivityRecorderConfig: the section merged and
// saved under the settings lock, settings_updated broadcast when it
// changed, and the recorder follows the section.
func (s *Server) saveRecorderConfig(ctx context.Context, partial *jsonx.Object) error {
	var section any
	saved, err := s.Settings.Mutate(ctx, func(st *jsonx.Object) error {
		changed := activity.MergeRecorderSettings(st, partial)
		section = st.Val("activityRecorder")
		if !changed {
			return errNoChange
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	if err == nil {
		s.Settings.Broadcast("settings_updated", saved)
	}
	s.recorderFollow(section)
	return nil
}

// recorderFollow is updateConfig(section) of the built recorder.
func (s *Server) recorderFollow(section any) {
	switch section.(type) {
	case *jsonx.Object, []any: // typeof 'object'
	default:
		return
	}
	s.recGo.mu.Lock()
	rec := s.recGo.rec
	s.recGo.mu.Unlock()
	if rec == nil {
		return
	}
	next, _, ok := activity.FollowConfig(rec.Config(), section)
	if !ok {
		log.Printf("[ActivityRecorder] settings section not followed: %s", jsonx.MarshalString(section))
		return
	}
	rec.UpdateConfig(next)
}

// recorderSettingsWritten is restartSettingsDependents' recorder line.
func (s *Server) recorderSettingsWritten(previous, current *jsonx.Object) {
	if current == nil {
		return
	}
	section := current.Val("activityRecorder")
	var was any
	if previous != nil {
		was = previous.Val("activityRecorder")
	}
	if jsonx.MarshalString(was) == jsonx.MarshalString(section) {
		return
	}
	s.recorderFollow(section)
}

// recorderBoot is initializeActivityRecorder: the stored section upgraded
// in place, then the stack started when shouldAutoStartActivityRecorder.
func (s *Server) recorderBoot(ctx context.Context) {
	if !s.recOwned() || s.Settings == nil || s.DB() == nil {
		return
	}
	st, err := s.Settings.Stored(ctx)
	if err != nil {
		log.Printf("[ActivityRecorder] Init error: %v", err)
		return
	}
	ar, isObj := jsonx.AsObject(field(st, "activityRecorder"))
	if legacyRecorderOptIn(runtime.GOOS, ar, hasActivityRecords(ctx, s.DB())) {
		// Recording since the default-on days: written down as opted in,
		// once, so the opt-in default doesn't switch it off.
		on := jsonx.NewObject()
		on.Set("enabled", true)
		if err := s.saveRecorderConfig(ctx, on); err != nil {
			log.Printf("[ActivityRecorder] settings upgrade failed: %v", err)
			return
		}
		if ar == nil {
			ar = jsonx.NewObject()
		} else {
			ar = ar.Clone()
		}
		ar.Set("enabled", true)
	} else if isObj {
		if err := s.saveRecorderConfig(ctx, jsonx.NewObject()); err != nil {
			log.Printf("[ActivityRecorder] settings upgrade failed: %v", err)
		}
	}
	if !s.recorderAutoStart(ar) {
		return
	}
	rec, err := s.goRecorder(ctx)
	if err != nil {
		log.Printf("[ActivityRecorder] Init error: %v", err)
		return
	}
	s.activityOwed.Store(true)
	s.startStack(rec)
	log.Printf("[ActivityRecorder] Auto-started from settings")
}

// recorderAutoStart is shouldAutoStartActivityRecorder(platform, ar):
// opt-in everywhere, only an explicit enabled=true starts it. It records
// the screen and analyzes it with the chat model in the background, which
// nobody should find out about from their proxy log (X: @AnderLu29).
func (s *Server) recorderAutoStart(ar *jsonx.Object) bool {
	if s.nodeGetenv("ALMA_HEADLESS") == "1" && !s.nodeEnvOn("ALMA_NATIVE_BUNDLE") {
		return false
	}
	return field(ar, "enabled") == true
}

// legacyRecorderOptIn is legacyActivityRecorderOptIn: macOS/Windows, no
// explicit choice stored, and the recorder has recorded — an install from
// the default-on days, written down as opted in.
func legacyRecorderOptIn(goos string, ar *jsonx.Object, hasRecords bool) bool {
	if goos == "linux" {
		return false
	}
	if _, ok := field(ar, "enabled").(bool); ok {
		return false
	}
	return hasRecords
}

// hasActivityRecords is hasActivityRecords: the store holds a session.
func hasActivityRecords(ctx context.Context, db *sql.DB) bool {
	if db == nil {
		return false
	}
	var one int
	return db.QueryRowContext(ctx, `SELECT 1 FROM activity_sessions LIMIT 1`).Scan(&one) == nil
}

// ── The embedder's schedule ──────────────────────────────────────

const (
	embedCheckInterval = 5 * time.Minute
	embedBusyRetry     = 30 * time.Second
)

func embedInterval() time.Duration {
	if d := testMs("ALMA_TEST_ACTIVITY_EMBED_INTERVAL_MS"); d > 0 {
		return d
	}
	return embedCheckInterval
}

// embedStart is ActivityEmbedder.start(): a first pass after the warmup,
// then one every interval, put off while the user is active.
func (s *Server) embedStart() {
	g := &s.recGo
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.embedStop != nil {
		return
	}
	var mu sync.Mutex
	stopped := false
	var t *time.Timer
	var schedule func(d time.Duration)
	schedule = func(d time.Duration) {
		t = time.AfterFunc(d, func() {
			mu.Lock()
			if stopped {
				mu.Unlock()
				return
			}
			mu.Unlock()
			if s.isActivityUserActive(6 * time.Second) {
				mu.Lock()
				if !stopped {
					schedule(embedBusyRetry)
				}
				mu.Unlock()
				return
			}
			s.embedTick()
			mu.Lock()
			if !stopped {
				schedule(embedInterval())
			}
			mu.Unlock()
		})
	}
	mu.Lock()
	schedule(embedInterval())
	mu.Unlock()
	g.embedStop = func() {
		mu.Lock()
		stopped = true
		if t != nil {
			t.Stop()
		}
		mu.Unlock()
	}
}

func (s *Server) embedStopNow() {
	g := &s.recGo
	g.mu.Lock()
	stop := g.embedStop
	g.embedStop = nil
	g.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// embedTick is a scheduled pass: in Go when it runs the model (G264), else
// in Node when it is up, else due.
func (s *Server) embedTick() {
	if s.embedInGo() {
		return
	}
	if s.nodeIdle() || s.Child == nil || s.Child.Addr() == "" {
		s.recGo.mu.Lock()
		s.recGo.embedDue = true
		s.recGo.mu.Unlock()
		return
	}
	s.embedOp("embed-pass")
}

// embedInGo runs a pass with Go's model (G264): the multilingual model
// downloaded and readable. false: the pass is Node's (the model is not
// downloaded or did not load).
func (s *Server) embedInGo() bool {
	db := s.DB()
	if db == nil || !s.localEmbed.Runs(activity.EmbedModel) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	embed := func(ctx context.Context, text string) ([]float32, error) {
		return s.localEmbed.Embed(ctx, activity.EmbedModel, text)
	}
	s.recGo.embedRun.Lock()
	_, err := activity.EmbedPass(ctx, db, embed, s.embedSleep, log.Printf)
	s.recGo.embedRun.Unlock()
	if errors.Is(err, activity.ErrEmbedModel) {
		return false
	}
	if err != nil {
		log.Printf("[ActivityEmbedder] periodic error: %v", err)
	}
	return true
}

func (s *Server) embedOp(op string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	req := jsonx.NewObject()
	req.Set("op", op)
	o, err := s.Bridge.ActivityControl(ctx, req)
	if err != nil {
		log.Printf("[ActivityEmbedder] %s: %v", op, err)
		return
	}
	if e, ok := o.Val("error").(string); ok {
		log.Printf("[ActivityEmbedder] periodic error: %s", e)
	}
}

// recorderNodeUp runs when the Node child is ready: a pass that came due
// while it was idle runs now (until nothing is pending).
func (s *Server) recorderNodeUp() {
	if !s.recOwned() {
		return
	}
	g := &s.recGo
	g.mu.Lock()
	due := g.embedDue && g.embedStop != nil
	g.embedDue = false
	g.mu.Unlock()
	if due {
		s.embedOp("embed-drain")
	}
}

// recorderPrime is childPrime's line: once the woken Node is ready, a
// pass that came due while it was idle runs.
func (s *Server) recorderPrime() {
	if !s.recOwned() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if s.Child.WaitReady(ctx) != nil {
			return
		}
		s.recorderNodeUp()
	}()
}

// analyzeAttemptNode is the analyzer loop's NodeAttempt: Node's attempt()
// on a session Go's processSession deferred, only when Node is up.
func (s *Server) analyzeAttemptNode(ctx context.Context, id string) (string, bool) {
	if s.nodeIdle() || s.Child == nil || s.Child.Addr() == "" {
		return "", false
	}
	req := jsonx.NewObject()
	req.Set("op", "analyze-attempt")
	req.Set("sessionId", id)
	o, err := s.Bridge.ActivityControl(ctx, req)
	if err != nil {
		log.Printf("[ActivityAnalyzer] Node attempt %s: %v", id, err)
		return "", false
	}
	r, ok := o.Val("result").(string)
	return r, ok
}

// recorderClose ends the stack at shutdown.
func (s *Server) recorderClose() {
	g := &s.recGo
	g.mu.Lock()
	rec, an, cu := g.rec, g.an, g.cu
	g.mu.Unlock()
	s.embedStopNow()
	if an != nil {
		an.Close()
	}
	if rec != nil {
		rec.Close()
	}
	if cu != nil {
		cu.Close()
	}
}

// recorderHostPower reads the power state for the recorder's pace (a
// test stands a fake in).
var recorderHostPower = recorder.HostPower

// recorderPower is the nativepower feed's Observe.
func (s *Server) recorderPower(event string) {
	s.recGo.mu.Lock()
	rec := s.recGo.rec
	s.recGo.mu.Unlock()
	if rec != nil {
		rec.PowerEvent(event)
	}
}
