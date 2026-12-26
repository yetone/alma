package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/activityrec"
)

func TestGUIActivityEndToEndIngestHTTP(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	var sawMultipart bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/activity-recorder/ingest/snapshot" &&
			strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
			sawMultipart = true
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	spool, err := activityrec.NewSpool(t.TempDir(), 5<<20)
	if err != nil {
		t.Fatalf("NewSpool: %v", err)
	}

	mgr := &guiActivityManager{
		base:    srv.URL,
		httpCli: srv.Client(),
	}
	sink := &activityrec.IngestSink{
		DeviceID: "mac-e2e",
		Spool:    spool,
		Route:    func() activityrec.RouteKind { return activityrec.RouteLocal },
		Policy:   activityrec.DefaultUploadPolicy,
		Transport: func(ctx context.Context, method, path, ct string, body []byte) (int, []byte, error) {
			return mgr.doIngestHTTP(ctx, method, path, ct, body)
		},
	}

	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}

	cfg := activityrec.DefaultConfig()
	cfg.Enabled = true
	col := activityrec.NewCollector(activityrec.CollectorOptions{
		DeviceID: "mac-e2e",
		DataDir:  t.TempDir(),
		Sink:     sink,
		Now:      func() time.Time { return time.UnixMilli(1700000000000) },
		HostShot: func(context.Context, int, float64) ([]byte, error) { return jpg.Bytes(), nil },
		RunOCR:   func(context.Context, []byte, []string) (string, error) { return "Alma GUI collector e2e", nil },
	}, cfg)

	if err := col.CaptureOnce(context.Background(), "visual"); err != nil {
		t.Fatalf("CaptureOnce: %v", err)
	}
	if n := sink.Flush(context.Background()); n != 2 {
		t.Fatalf("expected 2 flushed items (session + snapshot), got %d", n)
	}
	if err := sink.SendHeartbeat(context.Background(), activityrec.HeartbeatPayload{Recording: true, IdleMs: 1200}); err != nil {
		t.Fatalf("SendHeartbeat: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !sawMultipart {
		t.Fatalf("expected multipart image upload in local mode, hits=%v", hits)
	}
	if len(hits) != 3 {
		t.Fatalf("expected 3 HTTP hits (session, snapshot, heartbeat), got %v", hits)
	}
}
