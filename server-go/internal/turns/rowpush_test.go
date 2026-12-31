package turns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

type spyRowBridge struct {
	fakeBridge
	mu       sync.Mutex
	turnRows func(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error)
	calls    []nodebridge.TurnRowRequest
	ctxs     []context.Context
}

func (b *spyRowBridge) TurnRow(ctx context.Context, req nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
	b.mu.Lock()
	b.calls = append(b.calls, req)
	b.ctxs = append(b.ctxs, ctx)
	fn := b.turnRows
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"http"}]`)}, nil
}

func TestTurnRowPushFallbackAndBounds(t *testing.T) {
	req := nodebridge.TurnRowRequest{
		TurnID:  "tu1",
		Op:      nodebridge.RowFirst,
		Message: json.RawMessage(`{"id":"a","role":"assistant","parts":[{"type":"text","text":"hi"}]}`),
	}

	t.Run("happy_path_zero_http_and_preserves_full_caller_deadline", func(t *testing.T) {
		b := &spyRowBridge{}
		var pushDL time.Time
		var hasDL bool
		r := &Runner{
			Bridge: b,
			PushCall: func(ctx context.Context, call string, body, out any) error {
				if call != "row" {
					t.Errorf("call = %q, want row", call)
				}
				pushDL, hasDL = ctx.Deadline()
				raw, _ := json.Marshal(nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"ws"}]`)})
				return json.Unmarshal(raw, out)
			},
		}
		tr := &turn{
			r: r,
			p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
		}
		callerCtx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
		defer cancel()
		callerDL, _ := callerCtx.Deadline()
		resp, err := tr.turnRow(callerCtx, req)
		if err != nil {
			t.Fatalf("turnRow: %v", err)
		}
		if string(resp.Parts) != `[{"type":"text","text":"ws"}]` {
			t.Fatalf("parts = %s, want ws", resp.Parts)
		}
		if len(b.calls) != 0 {
			t.Fatalf("expected 0 HTTP calls on happy path, got %d", len(b.calls))
		}
		if !hasDL || !pushDL.Equal(callerDL) {
			t.Fatalf("PushCall deadline = %v (hasDL=%v), want caller's full deadline %v (must not shrink to broadcastTimeout)", pushDL, hasDL, callerDL)
		}
	})

	t.Run("slow_node_reply_past_broadcast_timeout_succeeds_without_http", func(t *testing.T) {
		oldBroadcast, oldBridge := broadcastTimeout, bridgeCallTimeout
		broadcastTimeout = 40 * time.Millisecond
		bridgeCallTimeout = 500 * time.Millisecond
		defer func() {
			broadcastTimeout = oldBroadcast
			bridgeCallTimeout = oldBridge
		}()

		b := &spyRowBridge{}
		r := &Runner{
			Bridge: b,
			PushCall: func(ctx context.Context, _ string, _, out any) error {
				select {
				case <-time.After(100 * time.Millisecond):
					raw, _ := json.Marshal(nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"ws-slow"}]`)})
					return json.Unmarshal(raw, out)
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}
		tr := &turn{
			r: r,
			p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
		}
		callerCtx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
		defer cancel()
		resp, err := tr.turnRow(callerCtx, req)
		if err != nil {
			t.Fatalf("slow PushCall within bridgeCallTimeout failed: %v", err)
		}
		if string(resp.Parts) != `[{"type":"text","text":"ws-slow"}]` {
			t.Fatalf("parts = %s, want ws-slow", resp.Parts)
		}
		if len(b.calls) != 0 {
			t.Fatalf("expected 0 HTTP calls on slow successful push, got %d", len(b.calls))
		}
	})

	t.Run("err_not_pushed_falls_back_to_http", func(t *testing.T) {
		b := &spyRowBridge{}
		b.turnRows = func(ctx context.Context, r nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			if ctx.Err() != nil {
				t.Errorf("HTTP fallback got canceled/expired ctx: %v", ctx.Err())
			}
			if string(r.Presend) != `{"k":1}` {
				t.Errorf("HTTP fallback presend = %s, want {\"k\":1}", r.Presend)
			}
			return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"http-ok"}]`)}, nil
		}
		r := &Runner{
			Bridge: b,
			PushCall: func(context.Context, string, any, any) error {
				return nodebridge.ErrNotPushed
			},
		}
		tr := &turn{
			r:            r,
			p:            &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
			presendState: json.RawMessage(`{"k":1}`),
		}
		ctx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
		defer cancel()
		resp, err := tr.turnRow(ctx, req)
		if err != nil {
			t.Fatalf("turnRow ErrNotPushed fallback failed: %v", err)
		}
		if len(b.calls) != 1 || string(resp.Parts) != `[{"type":"text","text":"http-ok"}]` {
			t.Fatalf("calls=%d parts=%s", len(b.calls), resp.Parts)
		}
		if tr.takePresendState() != nil {
			t.Fatal("presend should remain consumed after successful HTTP fallback")
		}
	})

	t.Run("err_not_pushed_wrapped_deadline_exceeded_refreshes_expired_caller_ctx", func(t *testing.T) {
		b := &spyRowBridge{}
		var httpErr error
		var httpDL time.Time
		var hasHTTPDL bool
		b.turnRows = func(ctx context.Context, _ nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			httpErr = ctx.Err()
			httpDL, hasHTTPDL = ctx.Deadline()
			return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"http-refreshed"}]`)}, nil
		}
		r := &Runner{
			Bridge: b,
			PushCall: func(ctx context.Context, _ string, _, _ any) error {
				<-ctx.Done()
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, ctx.Err())
			},
		}
		tr := &turn{
			r: r,
			p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
		}
		shortCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		resp, err := tr.turnRow(shortCtx, req)
		if err != nil {
			t.Fatalf("turnRow expired-ctx ErrNotPushed fallback failed: %v", err)
		}
		if len(b.calls) != 1 || string(resp.Parts) != `[{"type":"text","text":"http-refreshed"}]` {
			t.Fatalf("calls=%d parts=%s", len(b.calls), resp.Parts)
		}
		if httpErr != nil {
			t.Fatalf("HTTP fallback received expired ctx: %v", httpErr)
		}
		if !hasHTTPDL || time.Until(httpDL) < bridgeCallTimeout/2 {
			t.Fatalf("HTTP fallback ctx deadline not refreshed to bridgeCallTimeout: hasDL=%v rem=%v", hasHTTPDL, time.Until(httpDL))
		}
	})

	t.Run("err_not_pushed_near_expired_caller_ctx_refreshes_to_full_bridge_timeout", func(t *testing.T) {
		b := &spyRowBridge{}
		var httpErr error
		var httpDL time.Time
		var hasHTTPDL bool
		b.turnRows = func(ctx context.Context, _ nodebridge.TurnRowRequest) (*nodebridge.TurnRowResponse, error) {
			httpErr = ctx.Err()
			httpDL, hasHTTPDL = ctx.Deadline()
			return &nodebridge.TurnRowResponse{Parts: json.RawMessage(`[{"type":"text","text":"http-near-refreshed"}]`)}, nil
		}
		r := &Runner{
			Bridge: b,
			PushCall: func(context.Context, string, any, any) error {
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, context.DeadlineExceeded)
			},
		}
		tr := &turn{
			r: r,
			p: &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
		}
		nearExpiredCtx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout/4)
		defer cancel()
		resp, err := tr.turnRow(nearExpiredCtx, req)
		if err != nil {
			t.Fatalf("turnRow near-expired ErrNotPushed fallback failed: %v", err)
		}
		if len(b.calls) != 1 || string(resp.Parts) != `[{"type":"text","text":"http-near-refreshed"}]` {
			t.Fatalf("calls=%d parts=%s", len(b.calls), resp.Parts)
		}
		if httpErr != nil {
			t.Fatalf("HTTP fallback received dead ctx: %v", httpErr)
		}
		if !hasHTTPDL || time.Until(httpDL) < bridgeCallTimeout/2 {
			t.Fatalf("HTTP fallback ctx deadline not refreshed to bridgeCallTimeout: hasDL=%v rem=%v", hasHTTPDL, time.Until(httpDL))
		}
	})

	t.Run("caller_canceled_does_not_retry_http", func(t *testing.T) {
		b := &spyRowBridge{}
		r := &Runner{
			Bridge: b,
			PushCall: func(ctx context.Context, _ string, _, _ any) error {
				return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, ctx.Err())
			},
		}
		tr := &turn{
			r:            r,
			p:            &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
			presendState: json.RawMessage(`{"k":2}`),
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := tr.turnRow(ctx, req); err == nil {
			t.Fatal("expected error on canceled ctx")
		}
		if len(b.calls) != 0 {
			t.Fatalf("expected 0 HTTP calls on explicit cancel, got %d", len(b.calls))
		}
		if string(tr.takePresendState()) != `{"k":2}` {
			t.Fatal("presend not restored after canceled push")
		}
	})

	t.Run("non_err_not_pushed_does_not_retry_http", func(t *testing.T) {
		b := &spyRowBridge{}
		wantErr := errors.New("bridge closed after frame sent")
		r := &Runner{
			Bridge: b,
			PushCall: func(context.Context, string, any, any) error {
				return wantErr
			},
		}
		tr := &turn{
			r:            r,
			p:            &nodebridge.TurnPrepareResponse{TurnID: "tu1", ThreadID: "th1", RowPush: true},
			presendState: json.RawMessage(`{"k":3}`),
		}
		ctx, cancel := context.WithTimeout(context.Background(), bridgeCallTimeout)
		defer cancel()
		_, err := tr.turnRow(ctx, req)
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if len(b.calls) != 0 {
			t.Fatalf("expected 0 HTTP calls when PushCall fails after send, got %d", len(b.calls))
		}
		if string(tr.takePresendState()) != `{"k":3}` {
			t.Fatal("presend not restored after failed push")
		}
	})
}
