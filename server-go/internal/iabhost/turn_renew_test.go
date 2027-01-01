package iabhost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Credentials past 80% of their life still work: the video starts with them
// at once while new ones are asked for. Past their life they are waited for.
func TestTurnServersRenewBehindTheVideo(t *testing.T) {
	var asked atomic.Int32
	gate := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := asked.Add(1)
		<-gate
		fmt.Fprintf(w, `{"iceServers":[{"urls":["turn:%d"]}],"ttl":1000}`, n)
	}))
	defer srv.Close()
	st, _ := jsonx.Parse([]byte(`{"mobileRelay":{"serverUrl":"` + srv.URL + `"}}`))
	so, _ := jsonx.AsObject(st)
	h := New(Config{Settings: func(context.Context) (*jsonx.Object, error) { return so, nil }})
	has := func(got []any, want string) {
		t.Helper()
		if s := jsonx.MarshalString(got); s != `[{"urls":["turn:`+want+`"]}]` {
			t.Fatalf("servers %s, want %s", s, want)
		}
	}
	gate <- struct{}{}
	has(h.iceServers(), "1")

	set := func(expires, valid float64) {
		h.turn.mu.Lock()
		h.turn.expiresAt, h.turn.validTo = nowMS()+expires, nowMS()+valid
		h.turn.mu.Unlock()
	}
	set(-1000, 60_000)
	has(h.iceServers(), "1") // the relay hasn't answered: nobody waited
	has(h.iceServers(), "1")
	gate <- struct{}{}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, ok := h.cachedIceServers(); ok {
			break
		}
		if time.Now().After(end) {
			t.Fatal("never renewed")
		}
	}
	has(h.iceServers(), "2")
	if n := asked.Load(); n != 2 {
		t.Errorf("the relay was asked %d times, want 2", n)
	}

	set(-2000, -1000)
	gate <- struct{}{}
	has(h.iceServers(), "3")
}
