package activityrec

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeTestJPEG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestUploadPolicyModesByRoute(t *testing.T) {
	pol := DefaultUploadPolicy()
	if got := pol.ModeForRoute(RouteLocal); got != ModeTextAndImages {
		t.Fatalf("local: got %s, want text_and_images", got)
	}
	if got := pol.ModeForRoute(RouteLan); got != ModeTextAndImages {
		t.Fatalf("lan default: got %s, want text_and_images", got)
	}
	if got := pol.ModeForRoute(RouteTailnet); got != ModeTextOnly {
		t.Fatalf("tailnet default: got %s, want text_only", got)
	}
	if got := pol.ModeForRoute(RouteRelay); got != ModeTextOnly {
		t.Fatalf("relay default: got %s, want text_only", got)
	}
	if got := pol.ModeForRoute(RouteOffline); got != ModePause {
		t.Fatalf("offline: got %s, want pause", got)
	}

	cfg := ParseConfig(map[string]any{
		"enabled": true,
		"remoteUpload": map[string]any{
			"lan":     "text_only",
			"tailnet": "pause",
			"relay":   "text_and_images",
		},
	})
	if cfg.UploadPolicy.ModeForRoute(RouteLan) != ModeTextOnly {
		t.Fatalf("custom lan failed: %+v", cfg.UploadPolicy)
	}
	if cfg.UploadPolicy.ModeForRoute(RouteTailnet) != ModePause {
		t.Fatalf("custom tailnet failed: %+v", cfg.UploadPolicy)
	}
	if cfg.UploadPolicy.ModeForRoute(RouteRelay) != ModeTextAndImages {
		t.Fatalf("custom relay failed: %+v", cfg.UploadPolicy)
	}
}

func TestSpoolPauseThenFlushByRouteMode(t *testing.T) {
	spool, err := NewSpool(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("NewSpool: %v", err)
	}

	var mu sync.Mutex
	route := RouteRelay
	pol := UploadPolicy{
		Lan:     ModeTextAndImages,
		Tailnet: ModeTextOnly,
		Relay:   ModePause,
	}

	type reqRec struct {
		path string
		ct   string
		body []byte
	}
	var sent []reqRec

	sink := &IngestSink{
		DeviceID: "mac-test",
		Spool:    spool,
		Route:    func() RouteKind { mu.Lock(); defer mu.Unlock(); return route },
		Policy:   func() UploadPolicy { mu.Lock(); defer mu.Unlock(); return pol },
		Transport: func(_ context.Context, method, path, ct string, body []byte) (int, []byte, error) {
			mu.Lock()
			sent = append(sent, reqRec{path: path, ct: ct, body: append([]byte(nil), body...)})
			mu.Unlock()
			return http.StatusOK, []byte(`{"ok":true}`), nil
		},
	}

	jpg := makeTestJPEG(t, 20, 100, 200)
	_ = sink.SubmitSession(SessionPayload{ID: "sess_1", StartedAt: 1000})
	_ = sink.SubmitSnapshot(SnapshotPayload{
		ID:        "snap_1",
		SessionID: "sess_1",
		Timestamp: 1010,
		OCR:       &OCRPayload{ID: "ocr_1", Text: "hello from mac"},
	}, jpg)

	// On Relay with ModePause -> nothing flushed, 2 items stay spooled.
	if n := sink.Flush(context.Background()); n != 0 {
		t.Fatalf("expected 0 flushed while paused, got %d", n)
	}
	if spool.Count() != 2 {
		t.Fatalf("expected 2 items spooled, got %d", spool.Count())
	}

	// Switch to Tailnet (ModeTextOnly) -> flushes both, snapshot sent as JSON without JPEG!
	mu.Lock()
	route = RouteTailnet
	mu.Unlock()
	if n := sink.Flush(context.Background()); n != 2 {
		t.Fatalf("expected 2 flushed on tailnet, got %d", n)
	}
	if spool.Count() != 0 {
		t.Fatalf("expected empty spool, got %d", spool.Count())
	}
	if len(sent) != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", len(sent))
	}
	if sent[1].path != "/api/activity-recorder/ingest/snapshot" || sent[1].ct != "application/json" {
		t.Fatalf("expected text-only JSON snapshot on tailnet, got path=%s ct=%s", sent[1].path, sent[1].ct)
	}

	// Now enqueue another snapshot and flush on LAN (ModeTextAndImages) -> multipart with JPEG!
	_ = sink.SubmitSnapshot(SnapshotPayload{
		ID:        "snap_2",
		SessionID: "sess_1",
		Timestamp: 2000,
		OCR:       &OCRPayload{ID: "ocr_2", Text: "lan frame"},
	}, jpg)
	mu.Lock()
	route = RouteLan
	mu.Unlock()
	if n := sink.Flush(context.Background()); n != 1 {
		t.Fatalf("expected 1 flushed on lan, got %d", n)
	}
	if !strings.HasPrefix(sent[2].ct, "multipart/form-data;") {
		t.Fatalf("expected multipart upload on lan, got ct=%s", sent[2].ct)
	}
}

func TestCollectorCaptureOCRRedactAndClose(t *testing.T) {
	spool, err := NewSpool(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("NewSpool: %v", err)
	}

	var mu sync.Mutex
	var paths []string
	var lastSnapBody []byte

	sink := &IngestSink{
		DeviceID: "win-test",
		Spool:    spool,
		Route:    func() RouteKind { return RouteTailnet },
		Policy:   DefaultUploadPolicy, // tailnet -> text_only
		Transport: func(_ context.Context, method, path, ct string, body []byte) (int, []byte, error) {
			mu.Lock()
			paths = append(paths, path)
			if path == "/api/activity-recorder/ingest/snapshot" {
				lastSnapBody = append([]byte(nil), body...)
			}
			mu.Unlock()
			return http.StatusOK, []byte(`{"ok":true}`), nil
		},
	}

	frameA := makeTestJPEG(t, 10, 20, 30)
	frameB := makeTestJPEG(t, 240, 200, 10)
	shotIdx := 0

	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.OCRRedactRules = []string{`SECRET-\d+`}

	col := NewCollector(CollectorOptions{
		DeviceID: "win-test",
		DataDir:  t.TempDir(),
		Sink:     sink,
		Now:      func() time.Time { return time.UnixMilli(1700000000000) },
		HostShot: func(_ context.Context, _ int, _ float64) ([]byte, error) {
			shotIdx++
			if shotIdx <= 2 {
				return frameA, nil // 2nd call is duplicate of 1st
			}
			return frameB, nil
		},
		RunOCR: func(_ context.Context, _ []byte, _ []string) (string, error) {
			return "Working on Alma token SECRET-9999", nil
		},
	}, cfg)

	// 1st capture -> opens session + enqueues snapshot with redacted OCR
	if err := col.CaptureOnce(context.Background(), "visual"); err != nil {
		t.Fatalf("capture 1: %v", err)
	}
	// 2nd capture (identical image) -> deduplicated, no extra snapshot
	if err := col.CaptureOnce(context.Background(), "visual"); err != nil {
		t.Fatalf("capture 2: %v", err)
	}
	st := col.Status()
	if st.SessionCount != 1 || st.SnapshotCount != 1 {
		t.Fatalf("expected 1 session and 1 snapshot after dedup, got %+v", st)
	}

	// Lock screen closes the active session
	col.NotifyPowerEvent("lock-screen")
	sink.Flush(context.Background())

	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 3 {
		t.Fatalf("expected 3 ingest calls (open, snap, close), got %v", paths)
	}
	var snap SnapshotPayload
	if err := json.Unmarshal(lastSnapBody, &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap.OCR == nil || !strings.Contains(snap.OCR.Text, "[REDACTED:CUSTOM]") || strings.Contains(snap.OCR.Text, "SECRET-9999") {
		t.Fatalf("expected redacted OCR text, got %+v", snap.OCR)
	}
}
