package threads

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/wshub"
)

func TestPushTurnCallSendTimeoutAndReplyBudget(t *testing.T) {
	t.Run("send_upstream_bounded_by_turnCallSendTimeout", func(t *testing.T) {
		oldTimeout := turnCallSendTimeout
		oldSend := turnCallSend
		turnCallSendTimeout = 50 * time.Millisecond
		var sendDL time.Time
		var hasSendDL bool
		turnCallSend = func(_ *wshub.Channel, ctx context.Context, _ []byte) error {
			sendDL, hasSendDL = ctx.Deadline()
			<-ctx.Done()
			return ctx.Err()
		}
		defer func() {
			turnCallSendTimeout = oldTimeout
			turnCallSend = oldSend
		}()

		svc := &Service{}
		outerCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		before := time.Now()
		var out map[string]any
		err := svc.PushTurnCall(outerCtx, "row", map[string]any{"op": "first"}, &out)
		elapsed := time.Since(before)

		if !errors.Is(err, nodebridge.ErrNotPushed) {
			t.Fatalf("err = %v, want wrapped nodebridge.ErrNotPushed", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want wrapped context.DeadlineExceeded", err)
		}
		if outerCtx.Err() != nil {
			t.Fatalf("outer ctx should still be live, got %v", outerCtx.Err())
		}
		if !hasSendDL || sendDL.After(before.Add(turnCallSendTimeout+200*time.Millisecond)) {
			t.Fatalf("sendCtx deadline = %v (hasDL=%v), want bounded by turnCallSendTimeout (%v)",
				sendDL.Sub(before), hasSendDL, turnCallSendTimeout)
		}
		if elapsed > time.Second {
			t.Fatalf("PushTurnCall blocked %v, want bounded by turnCallSendTimeout (%v)", elapsed, turnCallSendTimeout)
		}
		svc.abortMu.Lock()
		pending := len(svc.calls)
		svc.abortMu.Unlock()
		if pending != 0 {
			t.Fatalf("pending calls = %d, want 0 after SendUpstream timeout", pending)
		}
	})

	startNodeWS := func(t *testing.T, onCall func(c *websocket.Conn, reqID string)) *Service {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			for {
				_, data, err := c.Read(r.Context())
				if err != nil {
					return
				}
				var f struct {
					Op    string `json:"op"`
					ReqID string `json:"reqId"`
				}
				if json.Unmarshal(data, &f) == nil && f.Op == "turn_call" {
					go onCall(c, f.ReqID)
				}
			}
		}))
		t.Cleanup(srv.Close)

		svc := New(func() string { return "ws" + strings.TrimPrefix(srv.URL, "http") }, "sec", nil, nil, nil)
		upCtx, upCancel := context.WithCancel(context.Background())
		t.Cleanup(upCancel)
		go svc.Channel.RunUpstream(upCtx)
		wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer wcancel()
		if err := svc.Channel.WaitUpstream(wctx); err != nil {
			t.Fatalf("WaitUpstream: %v", err)
		}
		return svc
	}

	t.Run("slow_turn_reply_past_send_timeout_succeeds_within_outer_ctx", func(t *testing.T) {
		oldTimeout := turnCallSendTimeout
		turnCallSendTimeout = 50 * time.Millisecond
		defer func() { turnCallSendTimeout = oldTimeout }()

		replyDelay := 150 * time.Millisecond
		svc := startNodeWS(t, func(c *websocket.Conn, reqID string) {
			time.Sleep(replyDelay)
			reply, _ := json.Marshal(struct {
				Type   string         `json:"type"`
				Op     string         `json:"op"`
				ReqID  string         `json:"reqId"`
				Status int            `json:"status"`
				Body   map[string]any `json:"body"`
			}{
				Type:   "__alma_go",
				Op:     "turn_reply",
				ReqID:  reqID,
				Status: 200,
				Body:   map[string]any{"ok": true, "source": "slow-node"},
			})
			_ = c.Write(context.Background(), websocket.MessageText, reply)
		})

		outerCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var out struct {
			OK     bool   `json:"ok"`
			Source string `json:"source"`
		}
		before := time.Now()
		if err := svc.PushTurnCall(outerCtx, "row", map[string]any{"op": "first"}, &out); err != nil {
			t.Fatalf("PushTurnCall failed on slow reply within outer ctx: %v", err)
		}
		if elapsed := time.Since(before); elapsed < replyDelay-20*time.Millisecond {
			t.Fatalf("elapsed = %v, expected at least ~%v", elapsed, replyDelay)
		}
		if !out.OK || out.Source != "slow-node" {
			t.Fatalf("out = %+v, want {OK:true Source:slow-node}", out)
		}
	})

	t.Run("outer_ctx_timeout_waiting_for_reply_is_not_err_not_pushed", func(t *testing.T) {
		oldTimeout := turnCallSendTimeout
		turnCallSendTimeout = 50 * time.Millisecond
		defer func() { turnCallSendTimeout = oldTimeout }()

		svc := startNodeWS(t, func(*websocket.Conn, string) {
			// Intentionally never reply after accepting the frame.
		})

		outerCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		var out map[string]any
		err := svc.PushTurnCall(outerCtx, "row", map[string]any{"op": "first"}, &out)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if errors.Is(err, nodebridge.ErrNotPushed) {
			t.Fatalf("err = %v must NOT wrap ErrNotPushed once frame was sent", err)
		}
	})
}
