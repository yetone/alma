package personal

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A dispatch from an ordinary conversation quotes that conversation only
// when followFromAnyThread is on and the conversation is still there; a
// dispatch from the main conversation quotes the main one either way.
func TestFollowDispatchReplyToQuotesSource(t *testing.T) {
	a, h, _ := newTurnAgent(t, `{"settings":{"threadId":"main","reportResults":true},"runs":[]}`)
	ctx := context.Background()
	h.mu.Lock()
	h.threads["proj1"] = true
	h.mu.Unlock()

	// Off: an ordinary conversation's dispatch quotes nothing.
	run, err := a.Dispatch(ctx, DispatchInput{Title: "R", Task: "Review it", SourceThreadID: "proj1"})
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	quotes := append([]string(nil), h.quotes...)
	h.mu.Unlock()
	if run.Val("replyTo") != nil || len(quotes) != 0 {
		t.Fatalf("off: replyTo %v, quotes %v", jsonx.MarshalString(run.Val("replyTo")), quotes)
	}

	// On: it quotes the conversation the work came from.
	s := &Service{Agent: a}
	if code, body := serve(t, s, "PUT", "/api/personal/settings", `{"followFromAnyThread":true}`); code != 200 {
		t.Fatal(code, body)
	}
	run2, err := a.Dispatch(ctx, DispatchInput{Title: "R", Task: "Review it again", SourceThreadID: "proj1"})
	if err != nil {
		t.Fatal(err)
	}
	rt, _ := jsonx.AsObject(run2.Val("replyTo"))
	h.mu.Lock()
	quotes = append([]string(nil), h.quotes...)
	h.mu.Unlock()
	if rt == nil || sv(rt, "threadId") != "proj1" || len(quotes) != 1 || quotes[0] != "proj1" {
		t.Fatalf("on: replyTo %s, quotes %v", jsonx.MarshalString(run2.Val("replyTo")), quotes)
	}

	// A conversation that is gone quotes nothing, whatever the setting says.
	h.mu.Lock()
	delete(h.threads, "proj1")
	h.quotes = nil
	h.mu.Unlock()
	run3, err := a.Dispatch(ctx, DispatchInput{Title: "R", Task: "Review a third time", SourceThreadID: "proj1"})
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	quotes = append([]string(nil), h.quotes...)
	h.mu.Unlock()
	if run3.Val("replyTo") != nil || len(quotes) != 0 {
		t.Fatalf("gone: replyTo %v, quotes %v", jsonx.MarshalString(run3.Val("replyTo")), quotes)
	}

	// From the main conversation it quotes the main one, setting or not.
	run4, err := a.Dispatch(ctx, DispatchInput{Task: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	rt4, _ := jsonx.AsObject(run4.Val("replyTo"))
	if rt4 == nil || sv(rt4, "threadId") != "main" {
		t.Fatalf("main: replyTo %s", jsonx.MarshalString(run4.Val("replyTo")))
	}
}
