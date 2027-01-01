package threads

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// A canceled context usage refresh in th2 must leave th1's turn and
// the shared bridge intact. The mock Node never answers turn_call.
func TestCanceledGaugeKeepsOtherTurn(t *testing.T) {
	h := newCtlHarness(t)
	h.own(t)
	body := jsonx.NewObject()
	body.Set("op", "context-gauge")
	body.Set("threadId", "th2")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// With both the write lock and ctx.Done ready, either can win.
	for range 32 {
		_, err := h.svc.PushThreadsRT(ctx, body)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, nodebridge.ErrNotPushed) {
			t.Fatalf("canceled call should fail before sending: %v", err)
		}
	}
	live, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	if err := h.svc.Fence(live); err != nil {
		t.Fatal(err)
	}
	if !h.gen.GoOwned("th1") {
		t.Fatal("unrelated generation stopped")
	}
	for len(h.node.envs) > 0 {
		if (<-h.node.envs).Op == "turn_call" {
			t.Fatal("canceled request reached Node")
		}
	}
}
