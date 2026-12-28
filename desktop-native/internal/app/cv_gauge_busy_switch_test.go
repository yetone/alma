package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// "Compact now" on thread A left B's gauge pulsing with its button disabled
// after switching to B (#398).
func TestCVGaugeCompactNowBusyIsPerThread(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/compact"):
			close(started)
			<-release
			_, _ = w.Write([]byte(`{"success":false,"code":"nothing_to_compact"}`))
		case strings.HasSuffix(r.URL.Path, "/context-usage"):
			_, _ = w.Write([]byte(`{"threadId":"t1","usagePercent":10,"totalTokens":1000,"contextWindow":10000}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := New()
	a.client = api.NewClient(srv.URL)
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	a.current = "t1"
	a.cvGaugeSync()
	a.cvCompactNow()
	<-started
	if !a.cv.gaugeBusy {
		t.Fatal("t1 does not show its own compaction")
	}
	a.current = "t2"
	a.cvGaugeSync()
	if a.cv.gaugeBusy {
		t.Fatal("t2 shows t1's Compact now")
	}
	a.current = "t1"
	a.cvGaugeSync()
	if !a.cv.gaugeBusy {
		t.Fatal("back on t1 mid-compaction, but its button is enabled")
	}
	a.current = "t2"
	a.cvGaugeSync()
	close(release)
	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("the compaction answer never arrived")
	}
	if a.cv.gaugeBusy {
		t.Fatal("t2 is busy after t1's compaction ended")
	}
	if a.cv.gaugeErr != "" {
		t.Fatalf("t2 got t1's answer: %q", a.cv.gaugeErr)
	}
	a.current = "t1"
	a.cvGaugeSync()
	if a.cv.gaugeBusy {
		t.Fatal("t1 is still busy after its compaction ended")
	}
}
