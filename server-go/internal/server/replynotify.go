package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/mobilepush"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/wshub"
)

const (
	// replyNotifyWait bounds a Node-less turn's wait for Node to handle its
	// reply notification.
	replyNotifyWait = 2 * time.Minute

	// replyNotifyMaxAttempts caps upstream send attempts when the frame was
	// not sent (wshub.ErrUpstreamDown): 1 initial try + 2 bounded retries.
	replyNotifyMaxAttempts = 3

	// replyNotifyDedupeCap bounds the in-memory set of message IDs whose
	// reply_notify frame has already been queued on the Node bridge.
	replyNotifyDedupeCap = 1024
)

var (
	// replyNotifyUpstreamWait bounds each wait for /ws/threads upstream
	// readiness after waking Node. Overridden in unit tests.
	replyNotifyUpstreamWait = 30 * time.Second

	// replyNotifyRetryBackoff delays retries after a pre-send transient
	// ErrUpstreamDown once the first cold-start wake has already run.
	replyNotifyRetryBackoff = []time.Duration{150 * time.Millisecond, 500 * time.Millisecond}
)

// replyNotifyWakeFn matches Server.needWait (overridden in unit tests).
type replyNotifyWakeFn func(reason string) func(context.Context) error

// replyNotifyTracker prevents duplicate reply_notify frames for the same
// message ID across concurrent or repeated invocations.
type replyNotifyTracker struct {
	mu       sync.Mutex
	inFlight map[string]struct{}
	sent     map[string]struct{}
	order    []string
}

func (t *replyNotifyTracker) begin(messageID string) (skip bool) {
	if messageID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.sent[messageID]; ok {
		return true
	}
	if _, ok := t.inFlight[messageID]; ok {
		return true
	}
	if t.inFlight == nil {
		t.inFlight = map[string]struct{}{}
	}
	t.inFlight[messageID] = struct{}{}
	return false
}

func (t *replyNotifyTracker) finish(messageID string, queued bool) {
	if messageID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.inFlight, messageID)
	if !queued {
		return
	}
	if t.sent == nil {
		t.sent = map[string]struct{}{}
	}
	if _, ok := t.sent[messageID]; ok {
		return
	}
	t.sent[messageID] = struct{}{}
	t.order = append(t.order, messageID)
	if len(t.order) > replyNotifyDedupeCap {
		oldest := t.order[0]
		t.order = t.order[1:]
		delete(t.sent, oldest)
	}
}

func retryBackoff(idx int) time.Duration {
	if len(replyNotifyRetryBackoff) == 0 {
		return 0
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(replyNotifyRetryBackoff) {
		idx = len(replyNotifyRetryBackoff) - 1
	}
	return replyNotifyRetryBackoff[idx]
}

// pushReplyNotifyReliable forwards a reply_notify frame to Node's /ws/threads
// upstream. When the upstream is already connected, it sends immediately with
// no wake or wait. When the upstream is down (wshub.ErrUpstreamDown, so no
// bytes were written), it wakes Node on demand, waits for the upstream socket
// to connect, and retries up to replyNotifyMaxAttempts times.
//
// Non-ErrUpstreamDown write errors are never retried because the frame may
// already have been transmitted; callers log the failure independently.
// Returning nil means the reply_notify frame was handed off to Node's bridge
// (enqueued for fireBackgroundReplyNotification), not confirmed APNs delivery.
func pushReplyNotifyReliable(
	ctx context.Context,
	wake func(context.Context) error,
	waitUpstream func(context.Context) error,
	send func(context.Context) error,
) error {
	err := send(ctx)
	if err == nil {
		return nil
	}
	if !errors.Is(err, wshub.ErrUpstreamDown) {
		return fmt.Errorf("reply notify write failed on attempt 1 (not retried): %w", err)
	}

	lastErr := err
	for attempt := 1; attempt < replyNotifyMaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return fmt.Errorf("reply notify not sent after %d attempt(s): %w", attempt, ctx.Err())
		}
		if attempt > 1 {
			if d := retryBackoff(attempt - 2); d > 0 {
				timer := time.NewTimer(d)
				select {
				case <-ctx.Done():
					timer.Stop()
					return fmt.Errorf("reply notify not sent after %d attempt(s): %w", attempt, ctx.Err())
				case <-timer.C:
				}
			}
		}
		if wake != nil {
			if werr := wake(ctx); werr != nil {
				lastErr = fmt.Errorf("wake Node: %w", werr)
				if ctx.Err() != nil || errors.Is(werr, nodechild.ErrStopped) {
					return fmt.Errorf("reply notify not sent after %d attempt(s): %w", attempt, lastErr)
				}
				continue
			}
		}
		if waitUpstream != nil {
			wctx, cancel := context.WithTimeout(ctx, replyNotifyUpstreamWait)
			uerr := waitUpstream(wctx)
			cancel()
			if uerr != nil {
				lastErr = fmt.Errorf("wait for threads upstream: %w", uerr)
				if ctx.Err() != nil {
					return fmt.Errorf("reply notify not sent after %d attempt(s): %w", attempt, lastErr)
				}
				continue
			}
		}
		err = send(ctx)
		if err == nil {
			return nil
		}
		if !errors.Is(err, wshub.ErrUpstreamDown) {
			return fmt.Errorf("reply notify write failed on attempt %d (not retried): %w", attempt+1, err)
		}
		lastErr = err
	}
	return fmt.Errorf("reply notify not sent after %d attempts: %w", replyNotifyMaxAttempts, lastErr)
}

func (s *Server) pushReplyNotifyWithWake(ctx context.Context, reason, threadID, messageID, overview string) error {
	if s.Threads == nil || s.Threads.Channel == nil {
		return wshub.ErrUpstreamDown
	}
	if s.notifyTrack.begin(messageID) {
		return nil
	}
	queued := false
	defer func() { s.notifyTrack.finish(messageID, queued) }()

	var wake func(context.Context) error
	if s.notifyWake != nil {
		wake = s.notifyWake(reason)
	} else if s.Child != nil {
		wake = s.needWait(reason)
	}
	err := pushReplyNotifyReliable(
		ctx,
		wake,
		s.Threads.Channel.WaitUpstream,
		func(ctx context.Context) error {
			return s.Threads.PushReplyNotifyOverview(ctx, threadID, messageID, overview)
		},
	)
	if err == nil {
		queued = true
	}
	return err
}

// cronReplyNotify hands a CronPost reply to Node's fireBackgroundReplyNotification
// over /ws/threads. On cold start (Go up, lazy Node still idle), it wakes Node
// on demand and waits for the /ws/threads upstream instead of failing immediately
// with wshub: upstream is not connected, while preserving silent replies, idle
// checks (userIsAtDesk in Node), and per-device push preferences.
func (s *Server) cronReplyNotify(ctx context.Context, threadID, messageID string) error {
	if s.Threads == nil || s.Threads.Channel == nil {
		return wshub.ErrUpstreamDown
	}
	if s.nodeIdle() {
		if db := s.DB(); db != nil {
			if has, err := mobilepush.HasDevices(ctx, db); err == nil && !has {
				return nil
			}
			if silent, err := silentReply(ctx, db, messageID); err == nil && silent {
				return nil
			}
		}
	}
	return s.pushReplyNotifyWithWake(ctx, "cron reply notify", threadID, messageID, "")
}

// replyNotify is a Node-less turn's fireBackgroundReplyNotification (G7 (d)
// step 4): what the headless server delivers of it is the phone push, so
// with no phone paired there is nothing to send and Node stays down;
// otherwise Go sends it while Node is idle (G37b), or Node is woken for it.
func (s *Server) replyNotify(threadID, messageID, overview string) {
	if s.Threads == nil {
		return
	}
	if s.isRoomLane(context.Background(), threadID) {
		// A room member's draft: the reply that passes the room's gate is
		// notified from the room (NotifyRoomReply).
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), replyNotifyWait)
		defer cancel()
		db := s.DB()
		if db == nil {
			return
		}
		phones, err := mobilepush.PairedPhones(ctx, db)
		if err != nil {
			log.Printf("[notifications] thread %s: paired phones: %v", threadID, err)
			return
		}
		if len(phones) == 0 {
			return
		}
		// G37b: built and sent here while Node is idle (push.go).
		if s.goPushes() {
			err := s.replyNotifyGo(ctx, db, threadID, messageID, overview)
			if !errors.Is(err, errReplyNotifyNode) {
				if err != nil {
					log.Printf("[notifications] thread %s: reply notification: %v", threadID, err)
				}
				return
			}
		}
		if err := s.pushReplyNotifyWithWake(ctx, "reply notify", threadID, messageID, overview); err != nil {
			log.Printf("[notifications] thread %s: reply notification of %s failed: %v", threadID, messageID, err)
		}
	}()
}
