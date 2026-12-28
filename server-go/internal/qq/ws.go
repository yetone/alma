package qq

import (
	"context"
	"errors"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

var errWSClosed = errors.New("qq: /ws/threads socket not open")

func (b *bridge) wsIsOpen() bool {
	b.wsMu.Lock()
	defer b.wsMu.Unlock()
	return b.wsOpen
}

func (b *bridge) waitForSocket() {
	deadline := time.Now().Add(10 * time.Second)
	for !b.wsIsOpen() && time.Now().Before(deadline) && b.ctx.Err() == nil {
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (b *bridge) wsSend(typ string, data *jsonx.Object) error {
	raw := jsonx.Marshal(obj("type", typ, "data", data))
	b.wsMu.Lock()
	defer b.wsMu.Unlock()
	if !b.wsOpen {
		return errWSClosed
	}
	select {
	case b.wsOut <- raw:
		return nil
	default:
		return errors.New("qq: /ws/threads send queue full")
	}
}

// wsLoop maintains the local WebSocket connection to Alma's /ws/threads
// with 1s -> 30s exponential backoff reconnect.
func (b *bridge) wsLoop() {
	attempts := 0
	for b.ctx.Err() == nil {
		if b.wsConnectOnce() {
			attempts = 0
		}
		if b.ctx.Err() != nil {
			return
		}
		delay := min(time.Second<<min(attempts, 5), 30*time.Second)
		attempts++
		t := time.NewTimer(delay)
		select {
		case <-b.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (b *bridge) wsConnectOnce() bool {
	if b.s.cfg.WSURL == nil {
		return false
	}
	wsURL := b.s.cfg.WSURL()
	if wsURL == "" {
		return false
	}
	dctx, dcancel := context.WithTimeout(b.ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL, nil)
	dcancel()
	if err != nil {
		return false
	}
	conn.SetReadLimit(16 << 20)
	defer conn.CloseNow()

	b.wsMu.Lock()
	b.wsOpen = true
	b.wsMu.Unlock()
	defer func() {
		b.wsMu.Lock()
		b.wsOpen = false
		b.wsMu.Unlock()
	}()

	wctx, wcancel := context.WithCancel(b.ctx)
	defer wcancel()
	go func() {
		for {
			select {
			case <-wctx.Done():
				return
			case raw := <-b.wsOut:
				sctx, scancel := context.WithTimeout(wctx, 10*time.Second)
				err := conn.Write(sctx, websocket.MessageText, raw)
				scancel()
				if err != nil {
					wcancel()
					return
				}
			}
		}
	}()

	for {
		_, raw, err := conn.Read(wctx)
		if err != nil {
			return true
		}
		parsed, err := jsonx.Parse(raw)
		if err != nil {
			continue
		}
		frame, ok := jsonx.AsObject(parsed)
		if !ok || frame == nil {
			continue
		}
		b.onWSFrame(frame)
	}
}

func (b *bridge) onWSFrame(frame *jsonx.Object) {
	typ := str(frame.Val("type"))
	data, _ := jsonx.AsObject(frame.Val("data"))
	if data == nil {
		return
	}
	threadID := str(data.Val("threadId"))
	if threadID == "" {
		if ctxObj, ok := jsonx.AsObject(data.Val("context")); ok && ctxObj != nil {
			threadID = str(ctxObj.Val("threadId"))
		}
	}
	if threadID == "" {
		return
	}

	switch typ {
	case "message_added":
		b.mu.Lock()
		pt := b.pending[threadID]
		if pt != nil {
			row, _ := jsonx.AsObject(data.Val("message"))
			if row == nil {
				row = data
			}
			if pt.acc.addFrame(row) != "" {
				b.maybePushStreamLocked(pt)
			}
		}
		b.mu.Unlock()

	case "message_delta":
		b.mu.Lock()
		pt := b.pending[threadID]
		if pt != nil && !jsonx.Truthy(data.Val("parentToolCallId")) {
			delta, _ := jsonx.AsObject(data.Val("delta"))
			msgID := str(data.Val("messageId"))
			if pt.acc.addDelta(msgID, delta) != "" {
				b.maybePushStreamLocked(pt)
			}
		}
		b.mu.Unlock()

	case "generation_completed":
		asstID := str(data.Val("assistantMessageId"))
		if asstID == "" {
			asstID = str(data.Val("messageId"))
		}
		b.mu.Lock()
		pt := b.pending[threadID]
		delete(b.pending, threadID)
		b.mu.Unlock()
		if pt != nil {
			go b.finishTurn(pt, asstID)
		}

	case "generation_error":
		errMsg := summarizeError(str(data.Val("error")), 300)
		b.mu.Lock()
		pt := b.pending[threadID]
		delete(b.pending, threadID)
		b.mu.Unlock()
		if pt != nil {
			if pt.stream != nil {
				pt.stream.Cancel()
			}
			go b.replyText(b.ctx, pt.target, "⚠️ "+errMsg)
		}
	}
}

func (b *bridge) maybePushStreamLocked(pt *pendingTurn) {
	if pt.stream == nil || pt.passiveOver {
		return
	}
	if b.s.cfg.Now().Sub(pt.inboundAt) > passiveWindow {
		pt.passiveOver = true
		pt.stream.Cancel()
		return
	}
	if pt.acc.text != "" {
		pt.stream.Update(pt.acc.text)
	}
}
