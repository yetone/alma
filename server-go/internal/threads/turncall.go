package threads

// Lifecycle endgame F4 (PLAN.md "Lifecycle endgame"): a Go turn's finish
// and end state go to Node as pushes on the bridge socket, in order with
// everything else Go sends, instead of /__alma_go/turn/finish and
// /__alma_go/turn/end-state:
//
//	Go → Node  {"type":"__alma_go","op":"turn_call","reqId":"…","call":"finish"|"end-state","body":{…}}
//	Node → Go  {"type":"__alma_go","op":"turn_reply","reqId":"…","status":200,"body":{…}}
//
// The body and the answer are the HTTP call's; Node runs the same handler
// (GoTurnBridge.pushedCall). The turns runner decides per turn
// (turns/finishpush.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/wshub"
)

// turnCallSendTimeout bounds how long PushTurnCall waits to acquire the
// upstream websocket write lock and send the request frame; waiting for
// Node's turn_reply still uses the caller's full ctx. Var so tests can
// shorten it deterministically.
var turnCallSendTimeout = 10 * time.Second

// turnCallSend writes a turn_call frame to the upstream channel; swapped in
// tests to simulate a stalled SendUpstream write deterministically.
var turnCallSend = func(ch *wshub.Channel, ctx context.Context, frame []byte) error {
	return ch.SendUpstream(ctx, frame)
}

type turnCallFrame struct {
	Type  string `json:"type"`
	Op    string `json:"op"`
	ReqID string `json:"reqId"`
	Call  string `json:"call"`
	Body  any    `json:"body"`
}

type turnReply struct {
	ReqID  string          `json:"reqId"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

// PushTurnCall sends a Go turn's call (finish, end-state) to Node on the
// bridge socket and decodes Node's answer into out. A status other than
// 200 is a *nodebridge.TurnHTTPError, as over HTTP.
func (s *Service) PushTurnCall(ctx context.Context, call string, body, out any) error {
	id := "c" + strconv.FormatUint(s.abortID.Add(1), 10)
	ch := make(chan turnReply, 1)
	s.abortMu.Lock()
	if s.calls == nil {
		s.calls = map[string]chan turnReply{}
	}
	s.calls[id] = ch
	s.abortMu.Unlock()
	defer func() {
		s.abortMu.Lock()
		delete(s.calls, id)
		s.abortMu.Unlock()
	}()
	frame := jsonx.Marshal(turnCallFrame{Type: "__alma_go", Op: "turn_call", ReqID: id, Call: call, Body: pushBody(body)})
	sendCtx, sendCancel := context.WithTimeout(ctx, turnCallSendTimeout)
	err := turnCallSend(s.Channel, sendCtx, frame)
	sendCancel()
	if err != nil {
		// Not sent: the caller may take HTTP instead (PushThreadsRT, turnRow).
		return fmt.Errorf("%w: %w", nodebridge.ErrNotPushed, err)
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return errBridgeDown
		}
		if r.Status != 200 {
			b := string(r.Body)
			if len(b) > 4096 {
				b = b[:4096]
			}
			return &nodebridge.TurnHTTPError{Path: "turn_call " + call, Status: r.Status, Body: b}
		}
		return json.Unmarshal(r.Body, out)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// onTurnReply is Node's answer to a pushed call.
func (s *Service) onTurnReply(msg []byte) {
	var r turnReply
	if err := json.Unmarshal(msg, &r); err != nil || r.ReqID == "" {
		return
	}
	s.abortMu.Lock()
	ch := s.calls[r.ReqID]
	delete(s.calls, r.ReqID)
	s.abortMu.Unlock()
	if ch != nil {
		ch <- r
		close(ch)
	}
}

// pushBody encodes a turn_call body with jsonx: the frame struct goes
// through encoding/json, which writes a *jsonx.Object (a threads-rt body)
// as {}.
func pushBody(body any) json.RawMessage {
	return json.RawMessage(jsonx.Marshal(body))
}

// failCalls: the bridge went down; no answer will come.
func (s *Service) failCalls() {
	s.abortMu.Lock()
	pending := s.calls
	s.calls = nil
	s.abortMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

// PushThreadsRT (lifecycle endgame F7) is a threads-rt call
// (nodebridge.Client.ThreadsRT's body and answer) pushed as turn_call
// "threads-rt": in order with Go's other frames, no HTTP request. A frame
// that could not be sent is nodebridge.ErrNotPushed (the client then takes
// HTTP).
func (s *Service) PushThreadsRT(ctx context.Context, body *jsonx.Object) (*jsonx.Object, error) {
	var out json.RawMessage
	if err := s.PushTurnCall(ctx, "threads-rt", body, &out); err != nil {
		return nil, err
	}
	v, err := jsonx.Parse(out)
	if err != nil {
		return nil, err
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return nil, fmt.Errorf("threads: pushed threads-rt: not an object")
	}
	return o, nil
}
