package herdr

import (
	"context"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// TestStatusReadsAnswerAStalledNode (alma-releases#794, reported by
// @0xcb198609 on X): with Node's herdr service not answering, GET
// /api/herdr/info and /api/herdr/setup hung past the client's 12 s with
// zero bytes, and deferring to Node would hang the same way. Past their
// deadline they answer 503 herdr_unverified, never "offline".
func TestStatusReadsAnswerAStalledNode(t *testing.T) {
	old := statusReadDeadline
	statusReadDeadline = 50 * time.Millisecond
	defer func() { statusReadDeadline = old }()
	f := newHub()
	reg, s := hubReg(f)
	stalled := func(ctx context.Context, op string, args *jsonx.Object) (*jsonx.Object, bool, error) {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	const unverified = `{"error":{"code":"herdr_unverified","message":"Alma couldn't check on herdr in time"}}`
	for _, path := range []string{"/api/herdr/info", "/api/herdr/setup"} {
		s.Hub = stalled
		start := time.Now()
		wantJSON(t, routetest.Obj(t, reg, "GET", path, "", 503), unverified)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%s took %v", path, d)
		}
	}
	// The ping stalls after a state that answered: the same.
	s.Hub = func(ctx context.Context, op string, args *jsonx.Object) (*jsonx.Object, bool, error) {
		if op == "call" {
			return stalled(ctx, op, args)
		}
		return f.hub(ctx, op, args)
	}
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/info", "", 503), unverified)
	// A Node that answers in time is unchanged.
	s.Hub = f.hub
	f.host = "mac"
	f.calls["ping"] = func(*jsonx.Object) (any, *jsonx.Object) { return map[string]any{"version": "1.2"}, nil }
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/info", "", 200), `{"online":true,"host":"mac","herdr":{"version":"1.2"},"moves_tabs":true}`)
}
