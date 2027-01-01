package dingtalk

// emotion_test.go is the robot emoji reactions: the emotion reply/recall
// request bodies, and the turn lifecycle — 🤔Thinking on the user's
// message as its turn starts, 🥳Done swapped in when the answer is out
// (once per message), 🤔Thinking taken back off a stopped turn, and a
// failing emotion API holding no reply back.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The emotion calls of one kind: /v1.0/robot/emotion/<action> whose
// emotionName is name.
func emotionCalls(f *i960Ding, action, name string) []*jsonx.Object {
	var out []*jsonx.Object
	for _, e := range f.allEmotions() {
		if e.Val("path") == "/v1.0/robot/emotion/"+action && str(e.Val("emotionName")) == name {
			out = append(out, e)
		}
	}
	return out
}

// AddEmotion and RecallEmotion post the same body to their own endpoints,
// with the robot's access token.
func TestEmotionRequests(t *testing.T) {
	var mu sync.Mutex
	var calls []*jsonx.Object
	var paths []string
	var tokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			io.WriteString(w, `{"accessToken":"at-1","expireIn":7200}`)
		case "/v1.0/robot/emotion/reply", "/v1.0/robot/emotion/recall":
			raw, _ := io.ReadAll(r.Body)
			o := i960Parse(t, raw)
			o.Set("path", r.URL.Path)
			mu.Lock()
			calls = append(calls, o)
			paths = append(paths, r.URL.Path)
			tokens = append(tokens, r.Header.Get("x-acs-dingtalk-access-token"))
			mu.Unlock()
			io.WriteString(w, `{"result":true}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	api := &API{ClientID: "ding-id", ClientSecret: "sec", HTTP: srv.Client(), APIBase: srv.URL}
	ctx := context.Background()
	if err := api.AddEmotion(ctx, "msg1", "conv1", thinkEmotion); err != nil {
		t.Fatalf("AddEmotion: %v", err)
	}
	if err := api.RecallEmotion(ctx, "msg2", "conv1", doneEmotion); err != nil {
		t.Fatalf("RecallEmotion: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("%d emotion calls", len(calls))
	}
	for i, o := range calls {
		if paths[i] != "/v1.0/robot/emotion/"+[]string{"reply", "recall"}[i] {
			t.Errorf("call %d on %s", i, paths[i])
		}
		if tokens[i] != "at-1" {
			t.Errorf("call %d token %q", i, tokens[i])
		}
		msgID, action := "msg1", "reply"
		if i == 1 {
			msgID, action = "msg2", "recall"
		}
		if str(o.Val("robotCode")) != "ding-id" || str(o.Val("openMsgId")) != msgID || str(o.Val("openConversationId")) != "conv1" {
			t.Errorf("%s ids %s", action, jsonx.Marshal(o))
		}
		if o.Val("emotionType") != float64(emotionType) || str(o.Val("emotionName")) == "" {
			t.Errorf("%s emotion %s", action, jsonx.Marshal(o))
		}
		name := str(o.Val("emotionName"))
		te := sub(o, "textEmotion")
		if te == nil || str(te.Val("emotionId")) != emotionID || str(te.Val("emotionName")) != name || str(te.Val("text")) != name || str(te.Val("backgroundId")) != emotionBG {
			t.Errorf("%s textEmotion %s", action, jsonx.Marshal(te))
		}
	}
}

// 🤔Thinking lands on the user's message as its turn starts, and the
// completed answer swaps it for 🥳Done — once per message, however often
// the completion comes in; a stopped turn only takes 🤔Thinking back off.
func TestEmotionTurnLifecycle(t *testing.T) {
	r := newI960Rig(t, i960Settings(""))
	r.ws.on = func(typ string, d *jsonx.Object) {
		if typ != "generate_response" {
			return
		}
		tid := str(d.Val("threadId"))
		r.addAnswer(t, tid, "a1", "hi **Ann**")
		r.ws.emit(t, "generation_completed", obj("threadId", tid, "assistantMessageId", "a1"))
		// The same completion again: no second swap.
		r.ws.emit(t, "generation_completed", obj("threadId", tid, "assistantMessageId", "a1"))
	}
	r.s.Boot()
	i960Wait(t, "stream", r.ding.connected)
	r.ding.push(t, "f1", r.msg("m1", "conv1", "1", "hello"))
	i960Wait(t, "answer", func() bool { return len(r.ding.hookTexts()) == 1 })
	i960Wait(t, "thinking then done", func() bool {
		return len(emotionCalls(r.ding, "reply", thinkEmotion)) == 1 &&
			len(emotionCalls(r.ding, "recall", thinkEmotion)) == 1 &&
			len(emotionCalls(r.ding, "reply", doneEmotion)) == 1
	})
	// All three went on the user's message.
	for _, e := range r.ding.allEmotions() {
		if str(e.Val("openMsgId")) != "m1" || str(e.Val("openConversationId")) != "conv1" {
			t.Errorf("emotion on %s/%s", e.Val("openMsgId"), e.Val("openConversationId"))
		}
	}
	// Settled: the replayed completion fired nothing more.
	time.Sleep(150 * time.Millisecond)
	if n := len(r.ding.allEmotions()); n != 3 {
		t.Fatalf("%d emotion calls, want 3", n)
	}
	// A direct second fireDone is still once.
	r.s.mu.Lock()
	b := r.s.b
	r.s.mu.Unlock()
	if b == nil {
		t.Fatal("no bridge")
	}
	b.fireDone("staff1")
	time.Sleep(150 * time.Millisecond)
	if n := len(r.ding.allEmotions()); n != 3 {
		t.Fatalf("%d emotion calls after a second fireDone, want 3", n)
	}
	// A second message whose turn is stopped: 🤔Thinking comes off it, and
	// no 🥳Done goes on.
	r.ws.on = func(string, *jsonx.Object) {}
	r.ding.push(t, "f2", r.msg("m2", "conv1", "1", "again"))
	i960Wait(t, "turn 2", func() bool { return len(r.ws.sent("generate_response")) == 2 })
	i960Wait(t, "thinking on m2", func() bool {
		calls := emotionCalls(r.ding, "reply", thinkEmotion)
		return len(calls) == 2 && str(calls[1].Val("openMsgId")) == "m2"
	})
	tid := str(r.ws.sent("generate_response")[1].Val("threadId"))
	r.ws.emit(t, "generation_stopped", obj("threadId", tid))
	i960Wait(t, "thinking recalled on m2", func() bool {
		calls := emotionCalls(r.ding, "recall", thinkEmotion)
		return len(calls) == 2 && str(calls[1].Val("openMsgId")) == "m2"
	})
	time.Sleep(150 * time.Millisecond)
	if n := len(emotionCalls(r.ding, "reply", doneEmotion)); n != 1 {
		t.Errorf("%d done emotions, want 1 (m1's)", n)
	}
}

// The emotion API failing holds no reply back: 🤔Thinking and the 🥳Done
// swap both 500, and the answer still goes out as usual.
func TestEmotionFailOpen(t *testing.T) {
	r := newI960Rig(t, i960Settings(""))
	r.ding.failEmotions = true
	r.ws.on = func(typ string, d *jsonx.Object) {
		if typ != "generate_response" {
			return
		}
		tid := str(d.Val("threadId"))
		r.addAnswer(t, tid, "a1", "hi **Ann**")
		r.ws.emit(t, "generation_completed", obj("threadId", tid, "assistantMessageId", "a1"))
	}
	r.s.Boot()
	i960Wait(t, "stream", r.ding.connected)
	r.ding.push(t, "f1", r.msg("m1", "conv1", "1", "hello"))
	i960Wait(t, "answer", func() bool { return len(r.ding.hookTexts()) == 1 })
	if got := r.ding.hookTexts(); got[0] != "hi **Ann**" {
		t.Errorf("reply %q", got)
	}
	if n := len(r.ws.sent("generate_response")); n != 1 {
		t.Errorf("%d turns", n)
	}
}
