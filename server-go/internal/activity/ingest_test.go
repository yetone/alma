package activity

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type ingestFixture struct {
	reg *router.Registry
	db  *sql.DB
	st  *State
	svc *Service
}

func newFixture(t *testing.T) *ingestFixture {
	t.Helper()
	ingestSchema := strings.Replace(schema, "updated_at INTEGER NOT NULL);", "updated_at INTEGER NOT NULL, device_id TEXT NOT NULL DEFAULT 'local');", 1)
	f := &ingestFixture{db: routetest.DB(t, ingestSchema), st: &State{Store: true}, reg: router.New("")}
	f.svc = &Service{
		DB: func() *sql.DB { return f.db },
		State: func(_ context.Context, _ bool) (State, error) {
			return *f.st, nil
		},
	}
	f.svc.Register(f.reg)
	return f
}

func (f *ingestFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func (f *ingestFixture) get(t *testing.T, path string, wantCode int) string {
	t.Helper()
	w, err := routetest.Do(t, f.reg, http.MethodGet, path, "")
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	if w.Code != wantCode {
		t.Fatalf("GET %s: code=%d want=%d body=%s", path, w.Code, wantCode, w.Body.String())
	}
	return w.Body.String()
}

func TestIngestSessionAndDeviceFilter(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	f.svc.Now = func() time.Time { return now }

	closedCalls := 0
	f.svc.OnIngestActivity = func(_ context.Context, closed bool) {
		if closed {
			closedCalls++
		}
	}

	// Open session on mac-1
	body := `{"id":"sess_mac1","deviceId":"mac-1","triggerKind":"app_switch","startedAt":1000,"appNames":["Cursor"]}`
	w, err := routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session", body)
	if err != nil || w.Code != 200 {
		t.Fatalf("open session: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}
	if closedCalls != 0 {
		t.Fatalf("expected 0 closed calls on open, got %d", closedCalls)
	}

	// Idempotent duplicate open with another app
	body2 := `{"id":"sess_mac1","deviceId":"mac-1","startedAt":1000,"appNames":["Safari","Cursor"]}`
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session", body2)
	if err != nil || w.Code != 200 {
		t.Fatalf("dup open: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}

	// Close session
	closeBody := `{"id":"sess_mac1","deviceId":"mac-1","startedAt":1000,"endedAt":6000,"appNames":["Terminal"]}`
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session", closeBody)
	if err != nil || w.Code != 200 {
		t.Fatalf("close session: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}
	if closedCalls != 1 {
		t.Fatalf("expected 1 closed call, got %d", closedCalls)
	}

	// Open another session on win-1
	winBody := `{"id":"sess_win1","deviceId":"win-1","startedAt":2000,"appNames":["VSCode"]}`
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session", winBody)
	if err != nil || w.Code != 200 {
		t.Fatalf("open win session: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}

	// Filter by deviceId=mac-1
	got := f.get(t, "/api/activity-recorder/sessions?deviceId=mac-1", 200)
	var listResp struct {
		Sessions []struct {
			ID         string   `json:"id"`
			DeviceID   string   `json:"deviceId"`
			DurationMs *float64 `json:"durationMs"`
			AppNames   []string `json:"appNames"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(got), &listResp); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].ID != "sess_mac1" || listResp.Sessions[0].DeviceID != "mac-1" {
		t.Fatalf("unexpected filtered sessions: %+v", listResp.Sessions)
	}
	if listResp.Sessions[0].DurationMs == nil || *listResp.Sessions[0].DurationMs != 5000 {
		t.Fatalf("expected durationMs=5000, got %v", listResp.Sessions[0].DurationMs)
	}
	if len(listResp.Sessions[0].AppNames) != 3 {
		t.Fatalf("expected 3 merged appNames, got %v", listResp.Sessions[0].AppNames)
	}
}

func TestIngestEventsIdempotent(t *testing.T) {
	f := newFixture(t)
	// Missing session -> 404
	w, err := routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/events",
		`{"sessionId":"sess_missing","events":[{"id":"ev_1","timestamp":100,"kind":"click"}]}`)
	if err != nil || w.Code != 404 {
		t.Fatalf("expected 404 for missing session, got err=%v code=%d", err, w.Code)
	}

	// Create session
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session",
		`{"id":"sess_ev","deviceId":"mac-1","startedAt":100}`)
	if err != nil || w.Code != 200 {
		t.Fatalf("create session: %v %d", err, w.Code)
	}

	evPayload := `{"sessionId":"sess_ev","events":[
		{"id":"ev_1","timestamp":110,"kind":"app_focus","appName":"Arc","data":{"url":"https://alma.now"}},
		{"id":"ev_2","timestamp":120,"kind":"click","appName":"Arc","data":{}}
	]}`
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/events", evPayload)
	if err != nil || w.Code != 200 || !strings.Contains(w.Body.String(), `"inserted":2`) {
		t.Fatalf("first events insert: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}

	// Retry exact same batch -> inserted:0, event_count stays 2
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/events", evPayload)
	if err != nil || w.Code != 200 || !strings.Contains(w.Body.String(), `"inserted":0`) {
		t.Fatalf("retry events insert: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}

	var count int
	if err := f.db.QueryRow(`SELECT event_count FROM activity_sessions WHERE id = 'sess_ev'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("expected event_count=2, got %d (err=%v)", count, err)
	}
}

func TestIngestSnapshotTextOnlyMultipartAndBackfill(t *testing.T) {
	f := newFixture(t)
	outDir := t.TempDir()
	f.svc.IngestOutputDir = func(context.Context) string { return outDir }

	// Enable legacy FTS v1 table in fixture to verify FTS sync on ingest
	f.exec(t, `CREATE TABLE IF NOT EXISTS fts_metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	f.exec(t, `CREATE VIRTUAL TABLE IF NOT EXISTS activity_ocr_fts USING fts5(frame_id UNINDEXED, text, tokenize='trigram')`)
	f.exec(t, `INSERT OR REPLACE INTO fts_metadata (key, value) VALUES ('ocr_fts_trigram', '1')`)

	// Create session with traversal-like deviceId to test path sanitization
	w, err := routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/session",
		`{"id":"sess_snap","deviceId":"../../evil-mac","startedAt":1700000000000}`)
	if err != nil || w.Code != 200 {
		t.Fatalf("create session: %v %d", err, w.Code)
	}

	// 1) Text-only snapshot (no image) + OCR
	textOnly := `{
		"id":"snap_1",
		"sessionId":"sess_snap",
		"deviceId":"../../evil-mac",
		"timestamp":1700000005000,
		"width":1920,
		"height":1080,
		"trigger":"heartbeat",
		"appName":"Cursor",
		"windowTitle":"ingest.go",
		"ocr":{"text":"Alma remote activity ingest pipeline"}
	}`
	w, err = routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/snapshot", textOnly)
	if err != nil || w.Code != 200 || !strings.Contains(w.Body.String(), `"hasImage":false`) {
		t.Fatalf("text-only snapshot: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}

	// Verify OCR frame and FTS entry exist
	var ftsCount int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM activity_ocr_fts WHERE frame_id = 'ocr_snap_1'`).Scan(&ftsCount); err != nil || ftsCount != 1 {
		t.Fatalf("expected FTS row for ocr_snap_1, got %d (err=%v)", ftsCount, err)
	}

	// 2) Deferred image backfill via multipart/form-data for snap_1
	jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xFF, 0xD9}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("meta", `{"id":"snap_1","sessionId":"sess_snap","deviceId":"../../evil-mac","timestamp":1700000005000,"width":1920,"height":1080}`)
	fw, _ := mw.CreateFormFile("image", "snap_1.jpg")
	_, _ = fw.Write(jpegBytes)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/activity-recorder/ingest/snapshot", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	if err := f.svc.ingestSnapshot(rec, req, nil, false); err != nil {
		t.Fatalf("multipart backfill serve error: %v", err)
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"hasImage":true`) {
		t.Fatalf("multipart backfill: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Verify snapshot_count is STILL 1 (not double-counted), total_bytes == len(jpegBytes),
	// and saved file is strictly inside outDir.
	var snapCount int
	var totalBytes int64
	if err := f.db.QueryRow(`SELECT snapshot_count, total_bytes FROM activity_sessions WHERE id = 'sess_snap'`).Scan(&snapCount, &totalBytes); err != nil {
		t.Fatalf("query session counters: %v", err)
	}
	if snapCount != 1 || totalBytes != int64(len(jpegBytes)) {
		t.Fatalf("expected snapshot_count=1 total_bytes=%d, got %d %d", len(jpegBytes), snapCount, totalBytes)
	}
	var savedPath string
	if err := f.db.QueryRow(`SELECT file_path FROM activity_snapshots WHERE id = 'snap_1'`).Scan(&savedPath); err != nil {
		t.Fatalf("query file_path: %v", err)
	}
	rel, err := filepath.Rel(outDir, savedPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("saved path escaped outDir: %s (outDir=%s)", savedPath, outDir)
	}
	diskBytes, err := os.ReadFile(savedPath)
	if err != nil || !bytes.Equal(diskBytes, jpegBytes) {
		t.Fatalf("saved image mismatch: err=%v len=%d", err, len(diskBytes))
	}
}

func TestIngestHeartbeatAndPolicy(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	f.svc.Now = func() time.Time { return now }

	// Headless status before heartbeat: running=false
	f.st.Recorder = nil
	got := f.get(t, "/api/activity-recorder/status", 200)
	if !strings.Contains(got, `"running":false`) {
		t.Fatalf("expected running:false before heartbeat, got %s", got)
	}

	// Send active heartbeat from Mac client
	hb := `{"deviceId":"mac-1","deviceName":"KayphoonMacBookPro","platform":"darwin","recording":true,"idleMs":1200,"route":"lan","transport":"text_and_images"}`
	w, err := routetest.Do(t, f.reg, http.MethodPost, "/api/activity-recorder/ingest/heartbeat", hb)
	if err != nil || w.Code != 200 {
		t.Fatalf("heartbeat: err=%v code=%d body=%s", err, w.Code, w.Body.String())
	}
	if !f.svc.IsAnyRemoteDeviceActive(6 * time.Second) {
		t.Fatalf("expected IsAnyRemoteDeviceActive=true")
	}

	// Status now reflects running:true and includes remoteDevices
	got = f.get(t, "/api/activity-recorder/status", 200)
	if !strings.Contains(got, `"running":true`) || !strings.Contains(got, `"mac-1"`) {
		t.Fatalf("expected running:true and mac-1 in status, got %s", got)
	}

	// Advance clock past active window -> no longer active
	f.svc.Now = func() time.Time { return now.Add(2 * time.Minute) }
	if f.svc.IsAnyRemoteDeviceActive(6 * time.Second) {
		t.Fatalf("expected IsAnyRemoteDeviceActive=false after window")
	}

	// Policy endpoint works even on headless server
	pol := f.get(t, "/api/activity-recorder/ingest/policy", 200)
	if !strings.Contains(pol, `"snapshotDebounceMs"`) || !strings.Contains(pol, `"jpegQuality"`) {
		t.Fatalf("unexpected policy response: %s", pol)
	}
}
