package cron

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

// The response to a private prompt must not follow a later edit into a
// bot's channel. The same edit is valid as soon as the run has settled.
func TestRunKeepsItsDestination(t *testing.T) {
	h := newHarness(t)
	withBots(h)
	job := h.mustAdd(`{"name":"digest","scheduleType":"every","schedule":"1h","executionMode":"main","payload":{"threadId":"private","agentTurn":"private question"}}`)
	h.runNow(job)
	h.eventually("active", func() bool { return h.active(job) != nil })
	id := job.Val("id")
	const patch = `{"executionMode":"isolated","payload":{"botId":"bot_d","threadId":null,"deliverTo":"new-channel","deliveryPlatform":"discord","agentTurn":"public question"}}`
	reg := router.New("")
	Register(reg, h.s)
	put := func(body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, "/api/cron/jobs/"+toStr(id), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		w := httptest.NewRecorder()
		if err := reg.Lookup(r).Handler(w, r, []byte(body), false); err != nil {
			t.Fatal(err)
		}
		if w.Code != want {
			t.Fatalf("PUT %s: got %d %s, want %d", body, w.Code, w.Body.String(), want)
		}
	}
	put(patch, http.StatusConflict)
	if p := h.job(job).Val("payload"); get(p, "agentTurn") != "private question" || get(p, "threadId") != "private" {
		t.Fatalf("part of a rejected edit was applied: %s", jsonx.MarshalString(p))
	}
	for _, edit := range []string{
		`{"botId":"bot_d"}`, `{"botId":false}`, `{"threadId":null}`, `{"deliverTo":"elsewhere"}`, `{"viaAgent":true}`,
	} {
		put(`{"payload":`+edit+`}`, http.StatusConflict)
	}
	put(`{"executionMode":"main","schedule":"4h","payload":{"agentTurn":"next question","botId":"alma","threadId":"private","deliverTo":""}}`, http.StatusOK)
	h.handle("response", h.reply("private reply"))
	h.complete(job)
	h.eventually("first receipt", func() bool { return h.active(job) == nil })
	if p := h.opsOf("post"); len(p) != 1 || p[0].Val("threadId") != "private" || p[0].Val("text") != "private reply" || len(h.opsOf("deliver")) != 0 {
		t.Fatalf("private reply routed elsewhere: %d posts, %d deliveries", len(p), len(h.opsOf("deliver")))
	}
	put(patch, http.StatusOK)
	h.runNow(job)
	h.eventually("next run", func() bool { return h.active(job) != nil })
	put(`{"payload":{"deliveryPlatform":"telegram"}}`, http.StatusConflict)
	h.handle("response", h.reply("public reply"))
	h.complete(job)
	h.eventually("next receipt", func() bool { return h.active(job) == nil })
	if d := h.opsOf("deliver"); len(d) != 1 || d[0].Val("target") != "new-channel" || d[0].Val("platform") != "discord" || d[0].Val("text") != "public reply" {
		t.Fatalf("wrong channel or reply: %s", jsonx.MarshalString(d))
	}
	// Move back to the bot's own DM, clearing the previous channel.
	put(`{"executionMode":"main","payload":{"threadId":null,"deliverTo":""}}`, http.StatusOK)
	h.runNow(job)
	h.eventually("DM run", func() bool { return h.active(job) != nil })
	h.handle("response", h.reply("DM reply"))
	h.complete(job)
	h.eventually("DM receipt", func() bool { return h.active(job) == nil })
	if p := h.opsOf("post"); len(p) != 2 || p[1].Val("threadId") != "dm-designer" || p[1].Val("text") != "DM reply" || len(h.opsOf("deliver")) != 1 {
		t.Fatalf("DM reply sent to the previous channel: %d posts, %d deliveries", len(p), len(h.opsOf("deliver")))
	}
}

func TestDestinationWhileConnecting(t *testing.T) {
	for _, mode := range []string{"main", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			job := h.reminder(mode, "2026-09-12T16:07:27Z")
			h.ws.mu.Lock()
			h.ws.open = false
			h.ws.mu.Unlock()
			h.runNow(job)
			const patch = `{"payload":{"deliverTo":"public"}}`
			if _, err := h.update(job.Val("id"), patch); !errors.Is(err, errRunDestination) {
				t.Fatal("changed the target while waiting for the backend", err)
			}
			h.ws.mu.Lock()
			h.ws.open = true
			h.ws.mu.Unlock()
			h.eventually("dispatch", func() bool { return h.active(job) != nil })
			h.complete(job)
			h.eventually("receipt", func() bool { return h.active(job) == nil })
			if len(h.opsOf("deliver")) != 0 {
				t.Fatal("sent to a new channel")
			}
			if _, err := h.update(job.Val("id"), patch); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDestinationAfterDispatchError(t *testing.T) {
	h := newHarness(t)
	h.handle("thread", func(*jsonx.Object) (any, error) { return nil, errors.New("could not create a thread") })
	job := h.reminder("main", "2026-09-12T16:07:27Z")
	h.runNow(job)
	if _, err := h.update(job.Val("id"), `{"payload":{"threadId":"next"}}`); err != nil {
		t.Fatalf("dispatch error left the destination locked: %v", err)
	}
}
