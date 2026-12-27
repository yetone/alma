package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// cvMediaFile must not block concurrent downloads behind a global mutex and
// must time out cleanly on a stalled server instead of hanging forever.
func TestCvMediaFileConcurrentAndTimeout(t *testing.T) {
	origClient := cvMediaHTTPClient
	origCacheDir := cvMediaCacheDir
	tmpDir := t.TempDir()
	cvMediaCacheDir = func() (string, error) { return tmpDir, nil }
	cvMediaHTTPClient = &http.Client{Timeout: 150 * time.Millisecond}
	t.Cleanup(func() {
		cvMediaHTTPClient = origClient
		cvMediaCacheDir = origCacheDir
	})

	stallStarted := make(chan struct{}, 1)
	releaseStall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.mp4" {
			select {
			case stallStarted <- struct{}{}:
			default:
			}
			select {
			case <-releaseStall:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte("audio-bytes"))
	}))
	t.Cleanup(func() {
		close(releaseStall)
		srv.Close()
	})

	slowErrCh := make(chan error, 1)
	go func() {
		_, err := cvMediaFile(srv.URL + "/slow.mp4")
		slowErrCh <- err
	}()

	select {
	case <-stallStarted:
	case <-time.After(time.Second):
		t.Fatal("slow request did not start")
	}

	// While /slow.mp4 is stalled, /fast.mp3 must finish immediately without waiting.
	fastStart := time.Now()
	fastPath, err := cvMediaFile(srv.URL + "/fast.mp3")
	if err != nil {
		t.Fatalf("fast download failed: %v", err)
	}
	if time.Since(fastStart) > 100*time.Millisecond {
		t.Errorf("fast download waited on stalled download: %v", time.Since(fastStart))
	}
	got, err := os.ReadFile(fastPath)
	if err != nil || string(got) != "audio-bytes" {
		t.Fatalf("cached fast file = %q, err = %v", string(got), err)
	}

	// The stalled download must time out promptly via cvMediaHTTPClient.
	select {
	case err := <-slowErrCh:
		if err == nil {
			t.Fatal("expected stalled download to fail with timeout")
		}
	case <-time.After(time.Second):
		t.Fatal("stalled download hung past timeout")
	}
}

// teamFetchGravatar must time out promptly when Gravatar is unreachable so it
// marks the avatar missing instead of leaking a hanging goroutine.
func TestTeamFetchGravatarTimeout(t *testing.T) {
	origClient := teamGravatarClient
	origBase := teamGravatarBaseURL
	teamGravatarClient = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() {
		teamGravatarClient = origClient
		teamGravatarBaseURL = origBase
	})

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	teamGravatarBaseURL = srv.URL + "/"

	done := make(chan struct{})
	a := &App{
		post: func(fn func()) {
			fn()
			close(done)
		},
	}
	st := &teamState{}
	a.teamFetchGravatar(st, "0123456789abcdef", 64)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("teamFetchGravatar hung past timeout")
	}
	if !st.gvMissing["0123456789abcdef"] {
		t.Errorf("expected timed-out gravatar to be marked missing")
	}
}
