package activity

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	ingestMaxSnapshotBytes = 16 << 20 // 16 MiB cap for snapshot metadata + JPEG
	ingestActiveWindow     = 90 * time.Second
	ingestDeviceTTL        = 5 * time.Minute
)

// DeviceHeartbeat is the latest liveness/activity report from a GUI client
// (local or remote client-only).
type DeviceHeartbeat struct {
	DeviceID     string         `json:"deviceId"`
	DeviceName   string         `json:"deviceName,omitempty"`
	Platform     string         `json:"platform,omitempty"`
	Recording    bool           `json:"recording"`
	IdleMs       int64          `json:"idleMs"`
	ScreenLocked bool           `json:"screenLocked,omitempty"`
	Route        string         `json:"route,omitempty"`     // "local" | "lan" | "tailnet" | "relay"
	Transport    string         `json:"transport,omitempty"` // "text_and_images" | "text_only" | "paused"
	Permissions  map[string]any `json:"permissions,omitempty"`
	LastSeenAt   int64          `json:"lastSeenAt"`
}

func (s *Service) nowTime() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// RecordDeviceHeartbeat updates the in-memory heartbeat state for a client device.
func (s *Service) RecordDeviceHeartbeat(hb DeviceHeartbeat) {
	if s == nil || hb.DeviceID == "" {
		return
	}
	if hb.LastSeenAt == 0 {
		hb.LastSeenAt = s.nowTime().UnixMilli()
	}
	s.ingestMu.Lock()
	if s.ingestDevices == nil {
		s.ingestDevices = make(map[string]DeviceHeartbeat)
	}
	s.ingestDevices[hb.DeviceID] = hb
	s.ingestMu.Unlock()
}

// RemoteDevices returns devices that have sent a heartbeat within ingestDeviceTTL.
func (s *Service) RemoteDevices() []DeviceHeartbeat {
	if s == nil {
		return nil
	}
	cutoff := s.nowTime().Add(-ingestDeviceTTL).UnixMilli()
	s.ingestMu.Lock()
	var out []DeviceHeartbeat
	for id, d := range s.ingestDevices {
		if d.LastSeenAt < cutoff {
			delete(s.ingestDevices, id)
			continue
		}
		out = append(out, d)
	}
	s.ingestMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// IsAnyRemoteDeviceActive reports whether any recently-heartbeating client device
// is actively recording and not idle within idleWindow.
func (s *Service) IsAnyRemoteDeviceActive(idleWindow time.Duration) bool {
	if s == nil {
		return false
	}
	cutoff := s.nowTime().Add(-ingestActiveWindow).UnixMilli()
	winMs := idleWindow.Milliseconds()
	s.ingestMu.Lock()
	defer s.ingestMu.Unlock()
	for _, d := range s.ingestDevices {
		if d.LastSeenAt >= cutoff && d.Recording && !d.ScreenLocked && d.IdleMs < winMs {
			return true
		}
	}
	return false
}

// AnyRemoteRecording reports whether any recently-heartbeating client device is recording.
func (s *Service) AnyRemoteRecording() bool {
	if s == nil {
		return false
	}
	cutoff := s.nowTime().Add(-ingestActiveWindow).UnixMilli()
	s.ingestMu.Lock()
	defer s.ingestMu.Unlock()
	for _, d := range s.ingestDevices {
		if d.LastSeenAt >= cutoff && d.Recording {
			return true
		}
	}
	return false
}

func (s *Service) notifyIngest(ctx context.Context, sessionClosed bool) {
	if s != nil && s.OnIngestActivity != nil {
		s.OnIngestActivity(ctx, sessionClosed)
	}
}

func (s *Service) ingestOutputDir(ctx context.Context) string {
	if s != nil && s.IngestOutputDir != nil {
		if d := strings.TrimSpace(s.IngestOutputDir(ctx)); d != "" {
			return d
		}
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home = os.TempDir()
	}
	return filepath.Join(home, ".alma", "activity-recorder")
}

// safePathSegment keeps only [a-zA-Z0-9._-] and prevents path traversal.
func safePathSegment(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" || strings.Contains(out, "..") {
		return fallback
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func normalizeDeviceID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "local"
	}
	return id
}

func mergeAppNamesJSON(existingJSON string, additions []string) string {
	var list []string
	seen := make(map[string]bool)
	if existingJSON != "" {
		var raw []string
		if json.Unmarshal([]byte(existingJSON), &raw) == nil {
			for _, a := range raw {
				a = strings.TrimSpace(a)
				if a != "" && !seen[a] {
					seen[a] = true
					list = append(list, a)
				}
			}
		}
	}
	for _, a := range additions {
		a = strings.TrimSpace(a)
		if a != "" && !seen[a] {
			seen[a] = true
			list = append(list, a)
		}
	}
	if list == nil {
		return "[]"
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return string(b)
}

type ingestSessionReq struct {
	ID          string   `json:"id"`
	DeviceID    string   `json:"deviceId"`
	TriggerKind string   `json:"triggerKind"`
	StartedAt   int64    `json:"startedAt"`
	EndedAt     *int64   `json:"endedAt"`
	DurationMs  *int64   `json:"durationMs"`
	AppNames    []string `json:"appNames"`
}

func (s *Service) ingestSession(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, "request body too large")
		return nil
	}
	var req ingestSessionReq
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON")
		return nil
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		httpx.Error(w, r, http.StatusBadRequest, "id is required")
		return nil
	}
	db, err := s.db()
	if err != nil {
		return err
	}
	nowMs := s.nowTime().UnixMilli()
	deviceID := normalizeDeviceID(req.DeviceID)
	trigger := strings.TrimSpace(req.TriggerKind)
	if trigger == "" {
		trigger = "idle"
	}
	startedAt := req.StartedAt
	if startedAt <= 0 {
		startedAt = nowMs
	}
	appsJSON := mergeAppNamesJSON("[]", req.AppNames)

	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	defer tx.Rollback()

	var curStarted int64
	var curApps sql.NullString
	err = tx.QueryRowContext(r.Context(), `SELECT started_at, app_names FROM activity_sessions WHERE id = ?`, req.ID).Scan(&curStarted, &curApps)
	if errors.Is(err, sql.ErrNoRows) {
		var endedArg, durArg any
		if req.EndedAt != nil && *req.EndedAt > 0 {
			endedArg = *req.EndedAt
			d := *req.EndedAt - startedAt
			if req.DurationMs != nil && *req.DurationMs >= 0 {
				d = *req.DurationMs
			}
			if d < 0 {
				d = 0
			}
			durArg = d
		}
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO activity_sessions (
				id, started_at, ended_at, duration_ms, trigger_kind, app_names,
				event_count, snapshot_count, total_bytes, analysis_status,
				worth_memory, worth_knowledge, is_meeting, storage_tier,
				created_at, updated_at, device_id
			) VALUES (?, ?, ?, ?, ?, ?, 0, 0, 0, 'pending', 0, 0, 0, 'hot', ?, ?, ?)`,
			req.ID, startedAt, endedArg, durArg, trigger, appsJSON, nowMs, nowMs, deviceID); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
	} else if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	} else {
		mergedApps := mergeAppNamesJSON(curApps.String, req.AppNames)
		if req.EndedAt != nil && *req.EndedAt > 0 {
			d := *req.EndedAt - curStarted
			if req.DurationMs != nil && *req.DurationMs >= 0 {
				d = *req.DurationMs
			}
			if d < 0 {
				d = 0
			}
			if _, err := tx.ExecContext(r.Context(), `UPDATE activity_sessions
				SET ended_at = ?, duration_ms = ?, app_names = ?, updated_at = ?
				WHERE id = ?`, *req.EndedAt, d, mergedApps, nowMs, req.ID); err != nil {
				httpx.Error(w, r, http.StatusInternalServerError, err.Error())
				return nil
			}
		} else if len(req.AppNames) > 0 {
			if _, err := tx.ExecContext(r.Context(), `UPDATE activity_sessions
				SET app_names = ?, updated_at = ?
				WHERE id = ?`, mergedApps, nowMs, req.ID); err != nil {
				httpx.Error(w, r, http.StatusInternalServerError, err.Error())
				return nil
			}
		}
	}

	if err := tx.Commit(); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}

	closed := req.EndedAt != nil && *req.EndedAt > 0
	s.notifyIngest(r.Context(), closed)

	o := jsonx.NewObject()
	o.Set("ok", true)
	o.Set("id", req.ID)
	o.Set("deviceId", deviceID)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

type ingestEventItem struct {
	ID        string          `json:"id"`
	Timestamp int64           `json:"timestamp"`
	Kind      string          `json:"kind"`
	AppName   *string         `json:"appName"`
	Data      json.RawMessage `json:"data"`
}

type ingestEventsReq struct {
	SessionID string            `json:"sessionId"`
	DeviceID  string            `json:"deviceId"`
	Events    []ingestEventItem `json:"events"`
}

func (s *Service) ingestEvents(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, "request body too large")
		return nil
	}
	var req ingestEventsReq
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON")
		return nil
	}
	req.SessionID = strings.TrimSpace(req.SessionID)
	if req.SessionID == "" {
		httpx.Error(w, r, http.StatusBadRequest, "sessionId is required")
		return nil
	}
	db, err := s.db()
	if err != nil {
		return err
	}

	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	defer tx.Rollback()

	var curApps sql.NullString
	if err := tx.QueryRowContext(r.Context(), `SELECT app_names FROM activity_sessions WHERE id = ?`, req.SessionID).Scan(&curApps); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.Error(w, r, http.StatusNotFound, "session not found")
			return nil
		}
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}

	nowMs := s.nowTime().UnixMilli()
	var inserted int64
	var newApps []string
	for _, ev := range req.Events {
		id := strings.TrimSpace(ev.ID)
		kind := strings.TrimSpace(ev.Kind)
		if id == "" || kind == "" {
			continue
		}
		ts := ev.Timestamp
		if ts <= 0 {
			ts = nowMs
		}
		dataStr := "{}"
		if len(bytes.TrimSpace(ev.Data)) > 0 {
			dataStr = string(bytes.TrimSpace(ev.Data))
		}
		var appArg any
		if ev.AppName != nil && strings.TrimSpace(*ev.AppName) != "" {
			appArg = strings.TrimSpace(*ev.AppName)
		}
		res, err := tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO activity_events
			(id, session_id, timestamp, kind, app_name, data, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, req.SessionID, ts, kind, appArg, dataStr, nowMs)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted += n
			if sApp, ok := appArg.(string); ok {
				newApps = append(newApps, sApp)
			}
		}
	}

	if inserted > 0 {
		mergedApps := mergeAppNamesJSON(curApps.String, newApps)
		if _, err := tx.ExecContext(r.Context(), `UPDATE activity_sessions
			SET event_count = event_count + ?, app_names = ?, updated_at = ?
			WHERE id = ?`, inserted, mergedApps, nowMs, req.SessionID); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
	}

	if err := tx.Commit(); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}

	o := jsonx.NewObject()
	o.Set("ok", true)
	o.Set("inserted", float64(inserted))
	o.Set("total", float64(len(req.Events)))
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

type ingestOcrPayload struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type ingestSnapshotMeta struct {
	ID          string            `json:"id"`
	SessionID   string            `json:"sessionId"`
	DeviceID    string            `json:"deviceId"`
	Timestamp   int64             `json:"timestamp"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	SizeBytes   int64             `json:"sizeBytes"`
	Trigger     string            `json:"trigger"`
	AppName     *string           `json:"appName"`
	WindowTitle *string           `json:"windowTitle"`
	HashHex     string            `json:"hashHex"`
	Histogram   []float64         `json:"histogram"`
	DiffPct     *float64          `json:"diffPct"`
	ImageBase64 string            `json:"imageBase64,omitempty"`
	OCR         *ingestOcrPayload `json:"ocr,omitempty"`
}

func parseSnapshotRequest(r *http.Request) (ingestSnapshotMeta, []byte, int, string) {
	var meta ingestSnapshotMeta
	ct := r.Header.Get("Content-Type")
	mediaType, params, _ := mime.ParseMediaType(ct)

	limited := io.LimitReader(r.Body, ingestMaxSnapshotBytes+1)
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return meta, nil, http.StatusBadRequest, "missing multipart boundary"
		}
		mr := multipart.NewReader(limited, boundary)
		var metaBytes, imgBytes []byte
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return meta, nil, http.StatusBadRequest, "invalid multipart body"
			}
			name := part.FormName()
			data, err := io.ReadAll(part)
			_ = part.Close()
			if err != nil {
				return meta, nil, http.StatusBadRequest, "failed reading multipart part"
			}
			switch name {
			case "meta":
				metaBytes = data
			case "image":
				imgBytes = data
			}
		}
		if len(metaBytes) == 0 {
			return meta, nil, http.StatusBadRequest, "missing meta part"
		}
		if err := json.Unmarshal(metaBytes, &meta); err != nil {
			return meta, nil, http.StatusBadRequest, "invalid meta JSON"
		}
		return meta, imgBytes, 0, ""
	}

	raw, err := io.ReadAll(limited)
	if err != nil {
		return meta, nil, http.StatusBadRequest, "failed reading body"
	}
	if len(raw) > ingestMaxSnapshotBytes {
		return meta, nil, http.StatusRequestEntityTooLarge, "request body too large"
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return meta, nil, http.StatusBadRequest, "invalid JSON"
	}
	var imgBytes []byte
	if meta.ImageBase64 != "" {
		dec, err := base64.StdEncoding.DecodeString(meta.ImageBase64)
		if err != nil {
			return meta, nil, http.StatusBadRequest, "invalid imageBase64"
		}
		imgBytes = dec
	}
	return meta, imgBytes, 0, ""
}

func writeSnapshotFile(outputDir, deviceID, snapID string, tsMs int64, imgBytes []byte) (string, error) {
	safeDev := safePathSegment(deviceID, "local")
	safeID := safePathSegment(snapID, "snap")
	day := time.UnixMilli(tsMs).UTC().Format("2006-01-02")
	dir := filepath.Join(outputDir, "snapshots", safeDev, day)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	finalPath := filepath.Join(dir, safeID+".jpg")
	tmpPath := finalPath + ".tmp"
	if err := os.WriteFile(tmpPath, imgBytes, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return finalPath, nil
}

func (s *Service) ingestSnapshot(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	meta, imgBytes, errCode, errMsg := parseSnapshotRequest(r)
	if errCode != 0 {
		httpx.Error(w, r, errCode, errMsg)
		return nil
	}
	meta.ID = strings.TrimSpace(meta.ID)
	meta.SessionID = strings.TrimSpace(meta.SessionID)
	if meta.ID == "" || meta.SessionID == "" {
		httpx.Error(w, r, http.StatusBadRequest, "id and sessionId are required")
		return nil
	}

	db, err := s.db()
	if err != nil {
		return err
	}

	nowMs := s.nowTime().UnixMilli()
	ts := meta.Timestamp
	if ts <= 0 {
		ts = nowMs
	}
	deviceID := normalizeDeviceID(meta.DeviceID)
	trigger := strings.TrimSpace(meta.Trigger)
	if trigger == "" {
		trigger = "heartbeat"
	}

	// Verify session exists before writing image files to disk.
	var curApps sql.NullString
	var sessDeviceID sql.NullString
	if err := db.QueryRowContext(r.Context(), `SELECT app_names, device_id FROM activity_sessions WHERE id = ?`, meta.SessionID).Scan(&curApps, &sessDeviceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.Error(w, r, http.StatusNotFound, "session not found")
			return nil
		}
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	if deviceID == "local" && sessDeviceID.Valid && sessDeviceID.String != "" {
		deviceID = sessDeviceID.String
	}

	filePath := ""
	sizeBytes := int64(0)
	if len(imgBytes) > 0 {
		outDir := s.ingestOutputDir(r.Context())
		p, err := writeSnapshotFile(outDir, deviceID, meta.ID, ts, imgBytes)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "failed to store snapshot image: "+err.Error())
			return nil
		}
		filePath = p
		sizeBytes = int64(len(imgBytes))
	}

	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	defer tx.Rollback()

	var existingPath sql.NullString
	snapErr := tx.QueryRowContext(r.Context(), `SELECT file_path FROM activity_snapshots WHERE id = ?`, meta.ID).Scan(&existingPath)
	if errors.Is(snapErr, sql.ErrNoRows) {
		var appArg, titleArg, hashArg, histArg, diffArg any
		var newApps []string
		if meta.AppName != nil && strings.TrimSpace(*meta.AppName) != "" {
			v := strings.TrimSpace(*meta.AppName)
			appArg = v
			newApps = append(newApps, v)
		}
		if meta.WindowTitle != nil {
			titleArg = *meta.WindowTitle
		}
		if meta.HashHex != "" {
			hashArg = meta.HashHex
		}
		if len(meta.Histogram) > 0 {
			if b, err := json.Marshal(meta.Histogram); err == nil {
				histArg = string(b)
			}
		}
		if meta.DiffPct != nil {
			diffArg = *meta.DiffPct
		}
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO activity_snapshots (
				id, session_id, timestamp, file_path, width, height, size_bytes,
				trigger, app_name, window_title, hash_hex, histogram, diff_pct,
				storage_tier, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'hot', ?)`,
			meta.ID, meta.SessionID, ts, filePath, meta.Width, meta.Height, sizeBytes,
			trigger, appArg, titleArg, hashArg, histArg, diffArg, nowMs); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		mergedApps := mergeAppNamesJSON(curApps.String, newApps)
		if _, err := tx.ExecContext(r.Context(), `UPDATE activity_sessions
			SET snapshot_count = snapshot_count + 1,
				total_bytes = total_bytes + ?,
				app_names = ?,
				updated_at = ?
			WHERE id = ?`, sizeBytes, mergedApps, nowMs, meta.SessionID); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
	} else if snapErr != nil {
		httpx.Error(w, r, http.StatusInternalServerError, snapErr.Error())
		return nil
	} else if existingPath.String == "" && filePath != "" {
		// Deferred image backfill for a snapshot previously ingested as text-only.
		if _, err := tx.ExecContext(r.Context(), `UPDATE activity_snapshots
			SET file_path = ?, size_bytes = ?, width = CASE WHEN width = 0 THEN ? ELSE width END,
				height = CASE WHEN height = 0 THEN ? ELSE height END
			WHERE id = ?`, filePath, sizeBytes, meta.Width, meta.Height, meta.ID); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE activity_sessions
			SET total_bytes = total_bytes + ?, updated_at = ?
			WHERE id = ?`, sizeBytes, nowMs, meta.SessionID); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
	} else if existingPath.String != "" {
		filePath = existingPath.String
	}

	ocrID := ""
	if meta.OCR != nil && meta.OCR.Text != "" {
		ocrID = strings.TrimSpace(meta.OCR.ID)
		if ocrID == "" {
			ocrID = "ocr_" + meta.ID
		}
		chars := int64(utf16Len(meta.OCR.Text))
		tokens := int64(math.Ceil(float64(chars) / 4))
		res, err := tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO activity_ocr_frames
			(id, snapshot_id, session_id, text, char_count, token_count, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			ocrID, meta.ID, meta.SessionID, meta.OCR.Text, chars, tokens, nowMs)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		if n, _ := res.RowsAffected(); n > 0 {
			var ready string
			if tx.QueryRowContext(r.Context(), `SELECT value FROM fts_metadata WHERE key = 'ocr_fts_trigram'`).Scan(&ready) == nil && ready == "1" {
				_, _ = tx.ExecContext(r.Context(), `INSERT INTO activity_ocr_fts (frame_id, text) VALUES (?, ?)`, ocrID, meta.OCR.Text)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}

	s.notifyIngest(r.Context(), false)

	o := jsonx.NewObject()
	o.Set("ok", true)
	o.Set("id", meta.ID)
	o.Set("hasImage", filePath != "")
	if filePath != "" {
		o.Set("filePath", filePath)
	}
	if ocrID != "" {
		o.Set("ocrId", ocrID)
	}
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

func (s *Service) ingestHeartbeat(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if over {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, "request body too large")
		return nil
	}
	var hb DeviceHeartbeat
	if err := json.Unmarshal(body, &hb); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "invalid JSON")
		return nil
	}
	hb.DeviceID = strings.TrimSpace(hb.DeviceID)
	if hb.DeviceID == "" {
		httpx.Error(w, r, http.StatusBadRequest, "deviceId is required")
		return nil
	}
	nowMs := s.nowTime().UnixMilli()
	hb.LastSeenAt = nowMs
	s.RecordDeviceHeartbeat(hb)

	o := jsonx.NewObject()
	o.Set("ok", true)
	o.Set("serverTime", float64(nowMs))
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

func (s *Service) ingestPolicy(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	if s.IdleConfig != nil {
		if cfg, ok := s.IdleConfig(r.Context()); ok && cfg != nil {
			httpx.JSON(w, r, http.StatusOK, cfg)
			return nil
		}
	}
	if cfg, err := s.recorderConfig(r); err == nil && cfg != nil {
		httpx.JSON(w, r, http.StatusOK, cfg)
		return nil
	}
	// Headless server with no local recorder still returns normalized defaults
	// so remote clients can fetch a valid policy.
	outDir := s.ingestOutputDir(r.Context())
	home := filepath.Dir(filepath.Dir(outDir))
	cfg, _ := RecorderConfig(home, nil)
	httpx.JSON(w, r, http.StatusOK, cfg)
	return nil
}
