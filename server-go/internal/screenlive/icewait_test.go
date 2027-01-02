package screenlive

import (
	"context"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A relay that doesn't answer holds the video back for a moment, not for its
// 8 s; one started relay-only has nothing to start without it and waits.
func TestVideoDoesNotWaitForAMuteRelay(t *testing.T) {
	old := rtcIceWait
	rtcIceWait = 30 * time.Millisecond
	t.Cleanup(func() { rtcIceWait = old })
	turn := []any{obj("urls", []any{"turn:turn.example.invalid:3478"}, "username", "u", "credential", "c")}
	gate := make(chan struct{})
	_, b, s := videoRig(t, Options{IceServers: func(ctx context.Context) ([]any, error) {
		select {
		case <-gate:
			return turn, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}})
	s.Message([]byte(`{"type":"rtc_start"}`))
	settle(t, "video without the relay", func() bool { return b.n() == 1 })
	if got := jsonx.MarshalString(b.last().opts.IceServers); got != `[{"urls":"stun:stun.cloudflare.com:3478"}]` {
		t.Fatalf("servers %s", got)
	}
	s.Message([]byte(`{"type":"rtc_start","relayOnly":true}`))
	time.Sleep(4 * rtcIceWait)
	if b.n() != 1 {
		t.Fatal("a relay-only video started without the relay")
	}
	close(gate)
	settle(t, "relay-only video", func() bool { return b.n() == 2 })
	if got := jsonx.MarshalString(b.last().opts.IceServers); got != jsonx.MarshalString(turn) {
		t.Fatalf("servers %s", got)
	}
}
