package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/capturehost"
	"github.com/yetone/alma/server-go/internal/computeruse"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/screenlive"
)

func TestG201e2ScreenDisplays(t *testing.T) {
	v, err := jsonx.Parse([]byte(`[
		{"id":1,"label":"Built-in Retina Display","bounds":{"x":0,"y":0,"width":1512,"height":982},"workArea":{"x":0,"y":25,"width":1512,"height":957},"scaleFactor":2,"rotation":0,"internal":true,"primary":true},
		{"id":7,"bounds":{"x":1512,"y":0,"width":2560,"height":1440},"scaleFactor":0},
		{"id":9,"label":5,"bounds":{"x":0,"y":0,"width":800,"height":600},"internal":"yes","primary":1}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	got := screenDisplays(v.([]any))
	want := []screenlive.Display{
		{ID: 1, HasID: true, Label: "Built-in Retina Display", Internal: true, Primary: true, Width: 1512, Height: 982, Scale: 2},
		{ID: 7, HasID: true, Width: 2560, Height: 1440, Scale: 1},
		{ID: 9, HasID: true, Width: 800, Height: 600, Scale: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if d := screenDisplays(nil); len(d) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestG201e2Sources(t *testing.T) {
	list := []capturehost.Source{{ID: "screen:5:0", DisplayID: "5"}, {ID: "screen:1:0", DisplayID: "1"}}
	if s := displaySourceIn(list, 1); s != "screen:1:0" {
		t.Fatal(s)
	}
	if s := displaySourceIn(list, 3); s != "screen:5:0" {
		t.Fatal(s)
	}
	if s := displaySourceIn(nil, 3); s != "" {
		t.Fatal(s)
	}
	wins := []capturehost.Source{{ID: "window:120:0"}, {ID: "window:12:0"}}
	if s := windowSourceIn(wins, 12); s != "window:12:0" {
		t.Fatal(s)
	}
	if s := windowSourceIn(wins, 1); s != "" {
		t.Fatal(s)
	}
}

func TestG201e2Relock(t *testing.T) {
	for in, want := range map[string]bool{
		`{}`: true, `{"screen":null}`: true, `{"screen":{}}`: true,
		`{"screen":{"relockWhenPhoneLeaves":0}}`:     true,
		`{"screen":{"relockWhenPhoneLeaves":true}}`:  true,
		`{"screen":{"relockWhenPhoneLeaves":false}}`: false,
	} {
		v, err := jsonx.Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		if got := relockIn(o); got != want {
			t.Fatalf("%s: %v", in, got)
		}
	}
	if !relockIn(nil) {
		t.Fatal("nil")
	}
	if v, err := (&Server{}).relockWhenPhoneLeaves(); !v || err != nil {
		t.Fatal(v, err)
	}
}

func TestG201e2LockWhenPhoneLeaves(t *testing.T) {
	for in, want := range map[string]bool{
		`{}`: false, `{"screen":null}`: false, `{"screen":{}}`: false,
		`{"screen":{"lockWhenPhoneLeaves":1}}`:     false,
		`{"screen":{"lockWhenPhoneLeaves":true}}`:  true,
		`{"screen":{"lockWhenPhoneLeaves":false}}`: false,
	} {
		v, err := jsonx.Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		if got := lockWhenPhoneLeavesIn(o); got != want {
			t.Fatalf("%s: %v", in, got)
		}
	}
	if lockWhenPhoneLeavesIn(nil) {
		t.Fatal("nil")
	}
	if v, err := (&Server{}).lockWhenPhoneLeaves(); v || err != nil {
		t.Fatal(v, err)
	}
}

type pingHelper struct {
	reply any
	err   error
	wait  bool
}

func (p pingHelper) Call(ctx context.Context, lane, cmd string, _ any, _ time.Duration) (any, error) {
	if lane != "" || cmd != "ping" {
		return nil, errors.New("not a ping")
	}
	if p.wait {
		<-ctx.Done()
		return nil, &screenlive.HelperError{Code: "aborted", Message: "computer-use ping was cancelled"}
	}
	return p.reply, p.err
}

func TestG201e2DiagReport(t *testing.T) {
	pong, _ := jsonx.Parse([]byte(`{"version":"1.4.0","uptime_s":42}`))
	o := pingReport(context.Background(), pingHelper{reply: pong}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":true,"ms":0,"version":"1.4.0","uptimeS":42}` {
		t.Fatal(got)
	}
	o = pingReport(context.Background(), pingHelper{reply: jsonx.NewObject()}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":true,"ms":0}` {
		t.Fatal(got)
	}
	o = pingReport(context.Background(), pingHelper{err: &screenlive.HelperError{Code: "helper_disconnected", Message: "computer-use daemon disconnected."}}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":false,"ms":0,"error":"computer-use daemon disconnected."}` {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o = pingReport(ctx, pingHelper{wait: true}, time.Now)
	if o.Val("error") != "no answer in 3s" {
		t.Fatal(jsonx.MarshalString(o))
	}

	d := jsonx.NewObject()
	d.Set("at", "2026-12-10T08:00:00.000Z")
	d.Set("sessions", []any{})
	d.Set("events", []any{})
	h := jsonx.NewObject()
	h.Set("available", false)
	if got := jsonx.MarshalString(screenDiagReport(d, h, 123)); got != `{"at":"2026-12-10T08:00:00.000Z","sessions":[],"helper":{"available":false},"mainThread":{"stalls":0,"worstMs":0,"recent":[]},"rss":123,"events":[]}` {
		t.Fatal(got)
	}
}

func TestG201e2HelperErrors(t *testing.T) {
	h := screenHelper{&computeruse.Lanes{GOOS: "linux"}}
	_, err := h.Call(context.Background(), "input", "ping", nil, time.Second)
	var he *screenlive.HelperError
	if !errors.As(err, &he) || he.Code != "unsupported_platform" || he.Retryable {
		t.Fatalf("%#v", err)
	}
	l := &computeruse.Lanes{GOOS: "darwin", Ensure: func(context.Context, bool) (string, error) {
		return "", &computeruse.Error{Code: "timeout", Message: "slow"}
	}}
	_, err = screenHelper{l}.Call(context.Background(), "", "ping", nil, time.Second)
	if !errors.As(err, &he) || he.Code != "timeout" || !he.Retryable || he.Message != "slow" {
		t.Fatalf("%#v", err)
	}
	if ce := screenlive.CaptureErrorFor(err); ce.Code != "timeout" || ce.Message != "Screen capture timed out" {
		t.Fatalf("%+v", ce)
	}
}

func TestG201e2DiagDefersWithoutGo(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/screen-live/diag", nil)
	if err := s.screenLiveDiag(rec, req, nil, false); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	if s.screenLiveSocket(rec, httptest.NewRequest(http.MethodGet, "/ws/screen", nil)) {
		t.Fatal("served without Go's screen")
	}
}
