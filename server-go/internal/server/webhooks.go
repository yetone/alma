package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/webhooks"
)

// webhookDeliver starts the work a webhook delivery asks for (Discord:
// Taichi94): a background run of the personal agent, a message in its inbox
// (triaged like mail), or a turn or notice in a thread the trigger names.
func (s *Server) webhookDeliver(host *personal.NodeHost) webhooks.Deliverer {
	return func(ctx context.Context, w webhooks.Work) (string, error) {
		t := w.Trigger
		if t.Target == webhooks.TargetNotify {
			return t.ThreadID, s.webhookNotice(ctx, t.ThreadID, w.Text)
		}
		if t.Target == webhooks.TargetThread {
			if !host.ThreadExists(ctx, t.ThreadID) {
				return "", errors.New("thread " + t.ThreadID + " not found")
			}
			model := t.Model
			if model == "" {
				model = host.ThreadModel(ctx, t.ThreadID)
			}
			if model == "" {
				model = host.DefaultModel(ctx)
			}
			if model == "" {
				return "", errors.New("no model configured")
			}
			meta := jsonx.NewObject()
			meta.Set("webhook", t.Name)
			if w.Delivery != "" {
				meta.Set("webhookDelivery", w.Delivery)
			}
			// StartTurn returns when the turn ends; the delivery is done once
			// it has started, so it runs on past this call's deadline.
			go func() {
				if err := host.StartTurn(context.Background(), t.ThreadID, model, w.Text, "webhook", meta, ""); err != nil {
					log.Printf("[Webhooks] %s: turn in %s: %v", t.Name, t.ThreadID, err)
				}
			}()
			return t.ThreadID, nil
		}
		if err := s.lazyRoute(ctx, personal.Group); err != nil {
			return "", err
		}
		a := s.Personal.Current()
		if a == nil {
			return "", errors.New("the personal agent is not running")
		}
		var run *jsonx.Object
		var err error
		if t.Target == webhooks.TargetInbox {
			run, _, err = a.Inbound(ctx, personal.InboundMessage{Source: "webhook", From: t.Name, Subject: w.Title, Text: w.Text, ThreadKey: t.Name})
		} else {
			run, err = a.Dispatch(ctx, personal.DispatchInput{Title: w.Title, Task: w.Text, Model: t.Model, Busy: true,
				Origin: "webhook", Note: "Started by webhook " + strconv.Quote(t.Name) + ", not by the user."})
		}
		if err != nil {
			return "", err
		}
		if run == nil {
			return "", nil
		}
		return jsonx.ToString(run.Val("threadId")), nil
	}
}

// webhookNotice follows "alma thread notify --no-context". Only a busy
// thread (409) guarantees we can retry without posting the notice twice.
// Receive already bounds this background delivery to two minutes.
func (s *Server) webhookNotice(ctx context.Context, threadID, text string) error {
	text = threadshttp.ClipNoticeText(text)
	if text == "" {
		return errors.New("webhook template produced an empty notice")
	}
	path := threadPath(threadID, "/notify")
	body := jsonx.NewObject()
	body.Set("text", text)
	body.Set("noContext", true)
	for delay := time.Second; ; delay = min(delay*2, 5*time.Second) {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, v := s.selfCall(ctx, http.MethodPost, path, body)
		switch status {
		case http.StatusOK:
			out, ok := jsonx.AsObject(v)
			if ok && out.Val("ok") == true {
				return nil
			}
			return fmt.Errorf("thread %s did not confirm the notice", threadID)
		case http.StatusNotFound:
			return fmt.Errorf("thread %s not found", threadID)
		case http.StatusConflict:
			// The running turn owns the end of the thread until it finishes.
		default:
			return fmt.Errorf("notice to thread %s failed (HTTP %d)", threadID, status)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("thread %s is still busy: %w", threadID, ctx.Err())
		case <-time.After(delay):
		}
	}
}
