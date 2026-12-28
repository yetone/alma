package activityrec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"sync"
	"time"
)

// TransportFunc executes an HTTP request against the target alma-server
// (either local 127.0.0.1 HTTP or remote E2E RemoteTunnel.Fetch).
type TransportFunc func(ctx context.Context, method, path, contentType string, body []byte) (status int, respBody []byte, err error)

type SessionPayload struct {
	ID          string   `json:"id"`
	DeviceID    string   `json:"deviceId"`
	TriggerKind string   `json:"triggerKind,omitempty"`
	StartedAt   int64    `json:"startedAt"`
	EndedAt     *int64   `json:"endedAt,omitempty"`
	DurationMs  *int64   `json:"durationMs,omitempty"`
	AppNames    []string `json:"appNames,omitempty"`
}

type EventItem struct {
	ID        string         `json:"id"`
	Timestamp int64          `json:"timestamp"`
	Kind      string         `json:"kind"`
	AppName   *string        `json:"appName,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

type EventsPayload struct {
	SessionID string      `json:"sessionId"`
	DeviceID  string      `json:"deviceId"`
	Events    []EventItem `json:"events"`
}

type OCRPayload struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type SnapshotPayload struct {
	ID          string      `json:"id"`
	SessionID   string      `json:"sessionId"`
	DeviceID    string      `json:"deviceId"`
	Timestamp   int64       `json:"timestamp"`
	Width       int         `json:"width"`
	Height      int         `json:"height"`
	SizeBytes   int64       `json:"sizeBytes"`
	Trigger     string      `json:"trigger"`
	AppName     *string     `json:"appName,omitempty"`
	WindowTitle *string     `json:"windowTitle,omitempty"`
	HashHex     string      `json:"hashHex,omitempty"`
	Histogram   []float64   `json:"histogram,omitempty"`
	DiffPct     *float64    `json:"diffPct,omitempty"`
	OCR         *OCRPayload `json:"ocr,omitempty"`
}

type HeartbeatPayload struct {
	DeviceID     string         `json:"deviceId"`
	DeviceName   string         `json:"deviceName,omitempty"`
	Platform     string         `json:"platform,omitempty"`
	Recording    bool           `json:"recording"`
	IdleMs       int64          `json:"idleMs"`
	ScreenLocked bool           `json:"screenLocked,omitempty"`
	Route        string         `json:"route,omitempty"`
	Transport    string         `json:"transport,omitempty"`
	Permissions  map[string]any `json:"permissions,omitempty"`
}

// IngestSink spools activity payloads to disk and flushes them to alma-server's
// /api/activity-recorder/ingest/* endpoints according to the current route's UploadPolicy.
type IngestSink struct {
	DeviceID  string
	Spool     *Spool
	Transport TransportFunc
	Route     func() RouteKind
	Policy    func() UploadPolicy
	Logf      func(string, ...any)

	flushMu sync.Mutex
}

func (s *IngestSink) logf(format string, args ...any) {
	if s != nil && s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *IngestSink) CurrentRoute() RouteKind {
	if s == nil || s.Route == nil {
		return RouteOffline
	}
	r := s.Route()
	if r == "" {
		return RouteOffline
	}
	return r
}

func (s *IngestSink) CurrentMode() UploadMode {
	route := s.CurrentRoute()
	pol := DefaultUploadPolicy()
	if s != nil && s.Policy != nil {
		pol = s.Policy()
	}
	return pol.ModeForRoute(route)
}

func (s *IngestSink) SubmitSession(p SessionPayload) error {
	if p.DeviceID == "" {
		p.DeviceID = s.DeviceID
	}
	return s.Spool.Enqueue(SpoolSession, p, nil)
}

func (s *IngestSink) SubmitEvents(p EventsPayload) error {
	if len(p.Events) == 0 {
		return nil
	}
	if p.DeviceID == "" {
		p.DeviceID = s.DeviceID
	}
	return s.Spool.Enqueue(SpoolEvents, p, nil)
}

func (s *IngestSink) SubmitSnapshot(p SnapshotPayload, imgBytes []byte) error {
	if p.DeviceID == "" {
		p.DeviceID = s.DeviceID
	}
	return s.Spool.Enqueue(SpoolSnapshot, p, imgBytes)
}

func (s *IngestSink) SendHeartbeat(ctx context.Context, hb HeartbeatPayload) error {
	if s == nil || s.Transport == nil {
		return nil
	}
	route := s.CurrentRoute()
	if route == RouteOffline {
		return nil
	}
	mode := s.CurrentMode()
	if hb.DeviceID == "" {
		hb.DeviceID = s.DeviceID
	}
	hb.Route = string(route)
	hb.Transport = string(mode)
	body, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, _, err := s.Transport(rctx, http.MethodPost, "/api/activity-recorder/ingest/heartbeat", "application/json", body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("heartbeat HTTP %d", status)
	}
	return nil
}

// Flush delivers queued spool items in FIFO order when the current route allows uploading.
// Returns the number of delivered items.
func (s *IngestSink) Flush(ctx context.Context) int {
	if s == nil || s.Spool == nil || s.Transport == nil {
		return 0
	}
	if !s.flushMu.TryLock() {
		return 0
	}
	defer s.flushMu.Unlock()

	delivered := 0
	for {
		if ctx.Err() != nil {
			return delivered
		}
		route := s.CurrentRoute()
		mode := s.CurrentMode()
		if route == RouteOffline || mode == ModePause {
			return delivered
		}
		items, err := s.Spool.Peek(20)
		if err != nil || len(items) == 0 {
			return delivered
		}
		for _, item := range items {
			if ctx.Err() != nil {
				return delivered
			}
			// Re-evaluate route/mode in case the tunnel switched mid-batch.
			route = s.CurrentRoute()
			mode = s.CurrentMode()
			if route == RouteOffline || mode == ModePause {
				return delivered
			}
			ok, retryable := s.deliverOne(ctx, item, mode)
			if ok {
				s.Spool.Ack(item)
				delivered++
				continue
			}
			if !retryable {
				s.logf("[activityrec] dropping non-retryable spool item %d (%s)", item.Seq, item.Kind)
				s.Spool.Ack(item)
				continue
			}
			// Transient error: stop this pass and retry on next tick.
			return delivered
		}
	}
}

func (s *IngestSink) deliverOne(ctx context.Context, item SpoolItem, mode UploadMode) (ok bool, retryable bool) {
	rctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	var path, ct string
	var body []byte
	var err error

	switch item.Kind {
	case SpoolSession:
		path = "/api/activity-recorder/ingest/session"
		ct = "application/json"
		body = item.Payload
	case SpoolEvents:
		path = "/api/activity-recorder/ingest/events"
		ct = "application/json"
		body = item.Payload
	case SpoolSnapshot:
		path = "/api/activity-recorder/ingest/snapshot"
		var imgBytes []byte
		if mode == ModeTextAndImages && item.ImageFile != "" {
			imgBytes, err = s.Spool.ReadImage(item)
			if err != nil {
				s.logf("[activityrec] read spooled image %s: %v", item.ImageFile, err)
			}
		}
		if len(imgBytes) > 0 {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("meta", string(item.Payload))
			fw, ferr := mw.CreateFormFile("image", "snapshot.jpg")
			if ferr != nil {
				return false, false
			}
			if _, werr := fw.Write(imgBytes); werr != nil {
				return false, false
			}
			_ = mw.Close()
			ct = mw.FormDataContentType()
			body = buf.Bytes()
		} else {
			ct = "application/json"
			body = item.Payload
		}
	default:
		return false, false
	}

	status, resp, err := s.Transport(rctx, http.MethodPost, path, ct, body)
	if err != nil {
		s.logf("[activityrec] ingest %s transport error: %v", item.Kind, err)
		return false, true
	}
	if status >= 200 && status < 300 {
		return true, false
	}
	if status == http.StatusTooManyRequests || status >= 500 || status == http.StatusRequestTimeout {
		s.logf("[activityrec] ingest %s HTTP %d (will retry): %s", item.Kind, status, string(resp))
		return false, true
	}
	// 404 on events/snapshot can happen if session was never created (e.g. old spool evicted);
	// drop it so it doesn't wedge the FIFO queue forever.
	s.logf("[activityrec] ingest %s HTTP %d (dropping): %s", item.Kind, status, string(resp))
	return false, false
}
