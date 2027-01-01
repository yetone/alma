package wshub

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/coder/websocket"
)

func TestUpstreamWriteCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch := &Channel{upWriter: make(chan upstreamWrite, 1)}
		started, resume := make(chan struct{}), make(chan struct{})
		ch.upWriter <- func(ctx context.Context, _ websocket.MessageType, _ []byte) error {
			close(started)
			<-resume
			if _, ok := ctx.Deadline(); !ok {
				t.Error("shared write has no timeout")
			}
			return ctx.Err()
		}
		first, cancelFirst := context.WithCancel(t.Context())
		defer cancelFirst()
		written := make(chan error, 1)
		go func() { written <- ch.SendUpstream(first, []byte("first")) }()
		<-started
		cancelFirst()

		// A queued caller can still leave immediately, even while the first
		// frame is blocked in Write.
		next, cancelNext := context.WithCancel(t.Context())
		defer cancelNext()
		queued := make(chan error, 1)
		go func() { queued <- ch.SendUpstream(next, []byte("next")) }()
		synctest.Wait()
		cancelNext()
		if err := <-queued; err != context.Canceled {
			t.Errorf("queued write: %v", err)
		}
		close(resume)
		if err := <-written; err != nil {
			t.Errorf("in-flight write: %v", err)
		}
	})
}
