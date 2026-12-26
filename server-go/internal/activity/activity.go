// Package activity is the Go port of the activity-recorder read routes
// (electron/server.ts over electron/services/activityStore.ts and
// activityContext.ts; server-go/PLAN.md "B34 design" §1).
//
// The recorder, analyzer and embedder stay in Node: they are the activity
// tables' only writers and hold the screen capture, input monitor, OCR and
// embedding model. Go reads the shared SQLite file with the store's own
// SQL and maps rows the way the store's rowTo* functions do. What the
// routes branch on in Node memory (does the store exist, the recorder's
// status and config) comes from POST /__alma_go/activity/state, which can
// run ensureActivityServices() first.
//
// B87a moved config GET/PUT, start, stop, DELETE sessions/:id, the summary
// POSTs and the permission routes here (control.go, summarygen.go): Go
// merges and normalizes the config, aggregates and writes the summaries
// and asks the tool model; Node keeps only the recorder's native half
// behind POST /__alma_go/activity/control.
package activity

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/team"
)

// Group is the kill-switch name.
const Group = "activity-recorder"

var errDefer = httpx.ErrDefer

// State is the bridge's answer (POST /__alma_go/activity/state).
type State = nodebridge.ActivityState

// Service serves the routes.
type Service struct {
	DB func() *sql.DB
	// State is POST /__alma_go/activity/state.
	State func(ctx context.Context, ensure bool) (State, error)
	// Now is the digest's clock (time.Now when nil).
	Now func() time.Time
	// Control is POST /__alma_go/activity/control (B87a).
	Control func(ctx context.Context, req *jsonx.Object) (*jsonx.Object, error)
	// Gen is the tool model's generateText.
	Gen TextGen
	// OpenURL is shell.openExternal (macOS `open`).
	OpenURL func(ctx context.Context, url string) error
	// GOOS is runtime.GOOS unless a test sets it.
	GOOS string
	// Model holds the B87b routes' dependencies (model.go).
	Model
	// IdleConfig (G22) is GET /config's answer while the lazy Node child is
	// idle; ok=false asks Node.
	IdleConfig func(ctx context.Context) (*jsonx.Object, bool)
	// Analyzer (G24) is the analyzer loop Go runs, after ensure; nil (or a
	// nil answer) while the analyzer is Node's, which then serves
	// sessions/retry-failed.
	Analyzer func() *AnalyzerLoop
	// SemanticGo (G266) is the embedding model search/semantic runs in Go;
	// nil (or a nil answer) while the search is Node's.
	SemanticGo func() *SemanticRun
	// IngestOutputDir returns the directory where server-side ingested snapshot
	// JPEGs are stored (defaults to ~/.alma/activity-recorder).
	IngestOutputDir func(ctx context.Context) string
	// OnIngestActivity is called after a remote client ingests a session or
	// snapshot so the server can lazily start AnalyzerLoop / Embedder even in
	// headless mode.
	OnIngestActivity func(ctx context.Context, sessionClosed bool)
	ingestMu      sync.Mutex
	ingestDevices map[string]DeviceHeartbeat
}

// Register adds the group's Go routes.
func (s *Service) Register(r *router.Registry) {
	const p = "/api/activity-recorder"
	r.Handle(http.MethodGet, p+"/status", Group, false, s.status)
	r.Handle(http.MethodGet, p+"/digest", Group, false, s.digest)
	r.Handle(http.MethodGet, p+"/sessions", Group, false, s.sessions)
	r.Handle(http.MethodGet, p+"/sessions/:id", Group, false, s.session)
	r.Handle(http.MethodGet, p+"/snapshot-file", Group, false, s.snapshotFile)
	r.Handle(http.MethodGet, p+"/search/keyword", Group, false, s.keyword)
	r.Handle(http.MethodGet, p+"/search/semantic", Group, false, s.semantic)
	r.Handle(http.MethodGet, p+"/summary/daily/:dateKey", Group, false, s.summary("daily"))
	r.Handle(http.MethodGet, p+"/summary/weekly/:weekKey", Group, false, s.summary("weekly"))
	r.Handle(http.MethodPost, p+"/summary/daily/:dateKey", Group, false, s.generateRoute("daily"))
	r.Handle(http.MethodPost, p+"/summary/weekly/:weekKey", Group, false, s.generateRoute("weekly"))
	r.Handle(http.MethodGet, p+"/config", Group, false, s.getConfig)
	r.Handle(http.MethodPut, p+"/config", Group, true, s.putConfig)
	r.Handle(http.MethodPost, p+"/start", Group, false, s.start)
	r.Handle(http.MethodPost, p+"/stop", Group, false, s.stop)
	r.Handle(http.MethodGet, p+"/permissions", Group, false, s.permissions)
	r.Handle(http.MethodPost, p+"/permissions/open", Group, false, s.openPermissions)
	r.Handle(http.MethodDelete, p+"/sessions/:id", Group, false, s.deleteSession)
	r.Handle(http.MethodPost, p+"/sessions/retry-failed", Group, false, s.retryFailed) // G24
	r.Handle(http.MethodPost, p+"/ingest/session", Group, true, s.ingestSession)
	r.Handle(http.MethodPost, p+"/ingest/events", Group, true, s.ingestEvents)
	r.Handle(http.MethodPost, p+"/ingest/snapshot", Group, false, s.ingestSnapshot)
	r.Handle(http.MethodPost, p+"/ingest/heartbeat", Group, true, s.ingestHeartbeat)
	r.Handle(http.MethodGet, p+"/ingest/policy", Group, false, s.ingestPolicy)
	s.registerModel(r, p)
}

func (s *Service) db() (*sql.DB, error) {
	if s == nil || s.DB == nil || s.DB() == nil {
		return nil, httpx.DeferBecause("no DB")
	}
	return s.DB(), nil
}

func (s *Service) state(r *http.Request, ensure bool) (State, error) {
	if s == nil || s.State == nil {
		return State{}, httpx.DeferBecause("no activity state")
	}
	st, err := s.State(r.Context(), ensure)
	if err != nil || st.EnsureError != "" {
		// Node runs ensureActivityServices() again and throws it.
		return State{}, httpx.DeferBecause("activity state")
	}
	return st, nil
}

// query is req.query for the keys a route reads, as strings. A key Express
// would turn into an array or object (repeated, bracketed), a value that
// does not decode, or a decoded value that is not UTF-8 defers.
type query map[string]string

func parseQuery(r *http.Request) (query, error) {
	raw := r.URL.RawQuery
	if strings.ContainsAny(raw, "[]") {
		return nil, httpx.DeferBecause("query shape")
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return nil, httpx.DeferBecause("query shape")
	}
	q := query{}
	for k, vs := range v {
		if len(vs) != 1 || !utf8.ValidString(k) || !utf8.ValidString(vs[0]) {
			return nil, httpx.DeferBecause("query shape")
		}
		q[k] = vs[0]
	}
	return q, nil
}

func (q query) get(k string) (string, bool) { v, ok := q[k]; return v, ok }

// parseInt is parseInt(s, 10); ok is false for NaN and for a result whose
// float rounding this port does not reproduce (beyond 2^53).
func parseInt(s string) (float64, bool) {
	s = strings.TrimLeftFunc(s, jsonx.IsJSSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.NaN(), false
	}
	n, ok := new(big.Int).SetString(s[:i], 10)
	if !ok || n.BitLen() > 53 {
		return 0, false
	}
	f := float64(n.Int64())
	if neg {
		f = -f
	}
	return f, true
}

// intArg is parseInt(String(q[k] ?? def), 10).
func (q query) intArg(k, def string) (float64, bool) {
	v, ok := q.get(k)
	if !ok {
		v = def
	}
	return parseInt(v)
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }

// sqlNum binds a JS number the way better-sqlite3 does for the integers
// these routes pass.
func sqlNum(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) <= 1<<53 {
		return int64(f)
	}
	return f
}

func (s *Service) status(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	st, err := s.state(r, false)
	if err != nil {
		return err
	}
	if st.Recorder == nil {
		o := jsonx.NewObject()
		devs := s.RemoteDevices()
		o.Set("running", len(devs) > 0 && s.AnyRemoteRecording())
		o.Set("config", nil)
		if len(devs) > 0 {
			o.Set("remoteDevices", devs)
		}
		httpx.JSON(w, r, http.StatusOK, o)
		return nil
	}
	o, err := s.fullStatus(st)
	if err != nil {
		return err
	}
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

// fullStatus is the recorder's getStatus(): the bridge's answer with
// totalBytes and sessionCount read here.
func (s *Service) fullStatus(st State) (*jsonx.Object, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var tb float64
	fastHit := false
	if os.Getenv("ALMA_NO_SNAPSHOT_SIZE_COUNTER") != "1" {
		var raw string
		if err := db.QueryRow(`SELECT value FROM fts_metadata WHERE key = 'activity_snapshots_total_bytes'`).Scan(&raw); err == nil {
			if n, perr := strconv.ParseFloat(raw, 64); perr == nil && !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 {
				tb = n
				fastHit = true
			}
		}
	}
	if !fastHit {
		total, err := queryRows(db, `SELECT COALESCE(SUM(size_bytes), 0) AS total FROM activity_snapshots`)
		if err != nil || len(total) != 1 {
			return nil, errDefer
		}
		v, err := orDefault(total[0].get("total"), 0.0)
		if err != nil {
			return nil, err
		}
		tb = v.(float64)
	}
	count, err := queryRows(db, `SELECT COUNT(*) AS c FROM activity_sessions`)
	if err != nil || len(count) != 1 {
		return nil, errDefer
	}
	o := st.Recorder.Clone()
	o.Set("totalBytes", tb)
	o.Set("sessionCount", count[0].get("c"))
	if devs := s.RemoteDevices(); len(devs) > 0 {
		o.Set("remoteDevices", devs)
	}
	return o, nil
}

// listSessions is ActivityStore.listSessions; since/until are nil when
// absent.
func listSessions(db *sql.DB, limit, offset float64, since, until *float64, status string) ([]row, error) {
	return listSessionsFiltered(db, limit, offset, since, until, status, "")
}

func listSessionsFiltered(db *sql.DB, limit, offset float64, since, until *float64, status, deviceID string) ([]row, error) {
	var where []string
	var args []any
	if since != nil {
		where = append(where, "started_at >= ?")
		args = append(args, sqlNum(*since))
	}
	if until != nil {
		where = append(where, "started_at < ?")
		args = append(args, sqlNum(*until))
	}
	if status != "" {
		where = append(where, "analysis_status = ?")
		args = append(args, status)
	}
	if deviceID != "" {
		where = append(where, "device_id = ?")
		args = append(args, deviceID)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}
	limit = clamp(limit, 1, 1000)
	offset = math.Max(offset, 0)
	args = append(args, sqlNum(limit), sqlNum(offset))
	return queryRows(db, `SELECT * FROM activity_sessions `+whereSQL+` ORDER BY started_at DESC LIMIT ? OFFSET ?`, args...)
}

func (s *Service) sessions(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, err := parseQuery(r)
	if err != nil {
		return err
	}
	st, err := s.state(r, false)
	if err != nil {
		return err
	}
	if !st.Store {
		o := jsonx.NewObject()
		o.Set("sessions", []any{})
		httpx.JSON(w, r, http.StatusOK, o)
		return nil
	}
	limit, ok1 := q.intArg("limit", "100")
	offset, ok2 := q.intArg("offset", "0")
	if !ok1 || !ok2 {
		return errDefer
	}
	// req.query.since ? parseInt(...) : undefined
	opt := func(k string) (*float64, bool) {
		v, ok := q.get(k)
		if !ok || v == "" {
			return nil, true
		}
		n, ok := parseInt(v)
		return &n, ok
	}
	since, ok1 := opt("since")
	until, ok2 := opt("until")
	if !ok1 || !ok2 {
		return errDefer
	}
	status, _ := q.get("analysisStatus")
	deviceID, _ := q.get("deviceId")
	db, err := s.db()
	if err != nil {
		return err
	}
	rows, err := listSessionsFiltered(db, limit, offset, since, until, status, deviceID)
	if err != nil {
		return err
	}
	list := make([]any, 0, len(rows))
	for _, rw := range rows {
		o, err := toSession(rw)
		if err != nil {
			return err
		}
		list = append(list, o)
	}
	o := jsonx.NewObject()
	o.Set("sessions", list)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// asciiPrefixRange turns a plain ASCII prefix (no LIKE wildcards % / _, bytes
// <= 0x7E) into an equivalent [lo, hi) half-open range over SQLite's built-in
// ASCII-only LOWER(id), so queries hit idx_activity_sessions_id_lower instead
// of scanning the full activity_sessions table.
func asciiPrefixRange(s string) (lo, hi string, ok bool) {
	if s == "" {
		return "", "", false
	}
	buf := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x7F || c == '%' || c == '_' {
			return "", "", false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	lo = string(buf)
	buf[len(buf)-1]++
	return lo, string(buf), true
}

// getSession is ActivityStore.getSession: the exact id, else (for 6+
// UTF-16 units) the only row whose id is LIKE id%.
func getSession(db *sql.DB, id string) (row, error) {
	rows, err := queryRows(db, `SELECT * FROM activity_sessions WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		return rows[0], nil
	}
	if utf16Len(id) >= 6 {
		var m []row
		if lo, hi, ok := asciiPrefixRange(id); ok {
			m, err = queryRows(db, `SELECT * FROM activity_sessions WHERE LOWER(id) >= ? AND LOWER(id) < ? LIMIT 2`, lo, hi)
		} else {
			m, err = queryRows(db, `SELECT * FROM activity_sessions WHERE id LIKE ? LIMIT 2`, id+"%")
		}
		if err != nil {
			return nil, err
		}
		if len(m) == 1 {
			return m[0], nil
		}
	}
	return nil, nil
}

// sessionID is session.id passed back as a bound parameter: better-sqlite3
// binds a string or number as itself.
func sessionID(rw row) (any, error) {
	switch v := rw.get("id").(type) {
	case string:
		return v, nil
	case float64:
		return sqlNum(v), nil
	}
	return nil, errDefer
}

func listOCR(db *sql.DB, sid any, limit int) ([]ocrFrame, error) {
	rows, err := queryRows(db, `SELECT f.* FROM activity_ocr_frames f
                 WHERE f.session_id = ?
                 ORDER BY f.created_at ASC LIMIT ?`, sid, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ocrFrame, 0, len(rows))
	for _, rw := range rows {
		f, err := toOCR(rw)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func (s *Service) session(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	st, err := s.state(r, false)
	if err != nil {
		return err
	}
	if !st.Store {
		httpx.Error(w, r, http.StatusNotFound, "not initialized")
		return nil
	}
	db, err := s.db()
	if err != nil {
		return err
	}
	rw, err := getSession(db, router.Param(r, "id"))
	if err != nil {
		return err
	}
	if rw == nil {
		httpx.Error(w, r, http.StatusNotFound, "not found")
		return nil
	}
	sess, err := toSession(rw)
	if err != nil {
		return err
	}
	sid, err := sessionID(rw)
	if err != nil {
		return err
	}
	evRows, err := queryRows(db, `SELECT * FROM activity_events WHERE session_id = ? ORDER BY timestamp ASC LIMIT ?`, sid, 500)
	if err != nil {
		return err
	}
	events := make([]any, 0, len(evRows))
	for _, e := range evRows {
		o, err := toEvent(e)
		if err != nil {
			return err
		}
		events = append(events, o)
	}
	snRows, err := queryRows(db, `SELECT * FROM activity_snapshots WHERE session_id = ? ORDER BY timestamp ASC LIMIT ?`, sid, 500)
	if err != nil {
		return err
	}
	snaps := make([]any, 0, len(snRows))
	for _, e := range snRows {
		o, err := toSnapshot(e)
		if err != nil {
			return err
		}
		snaps = append(snaps, o)
	}
	frames, err := listOCR(db, sid, 500)
	if err != nil {
		return err
	}
	ocr := make([]any, 0, len(frames))
	for _, f := range frames {
		m := newMapper()
		m.raw("id", f.r.get("id"))
		m.raw("snapshotId", f.r.get("snapshot_id"))
		m.raw("text", f.text)
		m.def("charCount", f.r.get("char_count"), 0.0)
		m.raw("createdAt", f.r.get("created_at"))
		m.put("hasEmbedding", f.hasEmbedding, nil)
		o, err := m.done()
		if err != nil {
			return err
		}
		ocr = append(ocr, o)
	}
	o := jsonx.NewObject()
	o.Set("session", sess)
	o.Set("events", events)
	o.Set("snapshots", snaps)
	o.Set("ocr", ocr)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

func (s *Service) keyword(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, err := parseQuery(r)
	if err != nil {
		return err
	}
	st, err := s.state(r, false)
	if err != nil {
		return err
	}
	empty := func() {
		o := jsonx.NewObject()
		o.Set("results", []any{})
		httpx.JSON(w, r, http.StatusOK, o)
	}
	if !st.Store {
		empty()
		return nil
	}
	text, _ := q.get("q")
	text = jsonx.TrimJS(text)
	if text == "" {
		empty()
		return nil
	}
	limit, ok := q.intArg("limit", "50")
	if !ok {
		return errDefer
	}
	db, err := s.db()
	if err != nil {
		return err
	}
	clamped := sqlNum(clamp(limit, 1, 500))
	var rows []row
	usedFts := false
	if !strings.Contains(text, "_") && len([]rune(text)) >= 3 {
		var ready string
		if db.QueryRow(`SELECT value FROM fts_metadata WHERE key = 'ocr_fts_trigram'`).Scan(&ready) == nil && (ready == "2" || ready == "1") {
			ftsQuery := `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
			joinCond := `f.id = idx.frame_id`
			if ready == "2" {
				joinCond = `f.rowid = idx.rowid`
			}
			if r, err := queryRows(db, `SELECT f.id, f.session_id, f.snapshot_id, f.text, f.created_at FROM activity_ocr_fts idx
				JOIN activity_ocr_frames f ON `+joinCond+`
				WHERE activity_ocr_fts MATCH ?
				ORDER BY f.created_at DESC LIMIT ?`, ftsQuery, clamped); err == nil {
				rows = r
				usedFts = true
			}
		}
	}
	if !usedFts {
		like := "%" + strings.ReplaceAll(text, "%", `\%`) + "%"
		rows, err = queryRows(db, `SELECT id, session_id, snapshot_id, text, created_at FROM activity_ocr_frames WHERE text LIKE ? ESCAPE '\' ORDER BY created_at DESC LIMIT ?`, like, clamped)
		if err != nil {
			return err
		}
	}
	results := make([]any, 0, len(rows))
	for _, rw := range rows {
		f, err := toOCR(rw)
		if err != nil {
			return err
		}
		m := newMapper()
		m.raw("id", rw.get("id"))
		m.raw("sessionId", rw.get("session_id"))
		m.raw("snapshotId", rw.get("snapshot_id"))
		m.raw("text", f.text)
		m.raw("createdAt", rw.get("created_at"))
		o, err := m.done()
		if err != nil {
			return err
		}
		results = append(results, o)
	}
	o := jsonx.NewObject()
	o.Set("results", results)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

func (s *Service) summary(kind string) router.Handler {
	param := "dateKey"
	if kind == "weekly" {
		param = "weekKey"
	}
	return func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		st, err := s.state(r, false)
		if err != nil {
			return err
		}
		if !st.Store {
			httpx.Error(w, r, http.StatusServiceUnavailable, "not initialized")
			return nil
		}
		db, err := s.db()
		if err != nil {
			return err
		}
		rows, err := queryRows(db, `SELECT * FROM activity_summaries WHERE kind = ? AND date_key = ?`, kind, router.Param(r, param))
		if err != nil {
			return err
		}
		var out any
		if len(rows) > 0 {
			o, err := toSummary(rows[0])
			if err != nil {
				return err
			}
			out = o
		}
		httpx.JSON(w, r, http.StatusOK, out)
		return nil
	}
}

func (s *Service) snapshotFile(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, err := parseQuery(r)
	if err != nil {
		return err
	}
	file, _ := q.get("path")
	if file == "" {
		httpx.Error(w, r, http.StatusBadRequest, "path required")
		return nil
	}
	st, err := s.state(r, false)
	if err != nil {
		return err
	}
	var root string
	if st.Recorder != nil {
		if cfg, ok := jsonx.AsObject(st.Recorder.Val("config")); ok {
			switch v := cfg.Val("outputDir").(type) {
			case string:
				root = v
			case nil:
			default:
				return errDefer
			}
		}
	}
	if root == "" {
		httpx.Error(w, r, http.StatusServiceUnavailable, "recorder not configured")
		return nil
	}
	if !nodeAbs(root) || !nodeAbs(file) {
		return errDefer // resolved against Node's cwd
	}
	resolved, ok, err := realPathWithin(root, file)
	if err != nil {
		return err
	}
	if !ok {
		httpx.Error(w, r, http.StatusForbidden, "forbidden path")
		return nil
	}
	if _, err := os.Stat(resolved); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			httpx.Error(w, r, http.StatusNotFound, "not found")
			return nil
		}
		return errDefer
	}
	return team.SendFileCC(w, r, resolved, httpx.Common, "public, max-age=0")
}
