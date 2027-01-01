package threads

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/wshub"
)

type blockingTurnStart struct {
	TurnRunner
	started chan struct{}
	stopped chan error
}

func (b blockingTurnStart) CompactTurnStart(string, json.RawMessage) (func(context.Context) any, bool) {
	return func(ctx context.Context) any {
		close(b.started)
		<-ctx.Done()
		b.stopped <- ctx.Err()
		return nil
	}, true
}

func TestCancelDelegatedTurnStartCompaction(t *testing.T) {
	compactor := blockingTurnStart{started: make(chan struct{}), stopped: make(chan error, 1)}
	s := &Service{Channel: &wshub.Channel{}, Turns: compactor}
	s.onCompactTurnStart([]byte(`{"reqId":"c1","threadId":"thread"}`))
	select {
	case <-compactor.started:
	case <-time.After(2 * time.Second):
		t.Fatal("compaction did not start")
	}
	s.onCompactTurnStartCancel([]byte(`{"reqId":"c1"}`))
	select {
	case err := <-compactor.stopped:
		if err != context.Canceled {
			t.Fatalf("compaction stopped with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not reach compaction")
	}
}
