package cron

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net/http"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

const maxWebhookBodyBytes = 16 * 1024

func newWebhookToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Service) routeEnableWebhook(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	id := router.Param(r, "id")
	var (
		started = true
		found   bool
		tok     string
		saveErr error
	)
	s.run(func(t *task) {
		if started = s.started; !started {
			return
		}
		job := s.getJob(id)
		o, ok := jsonx.AsObject(job)
		if !ok {
			return
		}
		found = true
		newTok, err := newWebhookToken()
		if err != nil {
			saveErr = err
			return
		}
		tok = newTok
		o.Set("webhookToken", tok)
		o.Set("updatedAt", s.nowISO())
		saveErr = s.saveJobs()
	})
	switch {
	case !started:
		notStarted(w, r)
	case !found:
		httpx.Error(w, r, http.StatusNotFound, "Job "+id+" not found")
	case saveErr != nil:
		httpx.Error(w, r, http.StatusInternalServerError, saveErr.Error())
	default:
		out := jsonx.NewObject()
		out.Set("jobId", id)
		out.Set("webhookToken", tok)
		out.Set("path", "/api/cron/webhook/"+id+"/"+tok)
		httpx.JSON(w, r, http.StatusOK, out)
	}
	return nil
}

func (s *Service) routeWebhookTrigger(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	id := router.Param(r, "id")
	token := router.Param(r, "token")
	rawBody, _ := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes))
	eventText := strings.TrimSpace(string(rawBody))

	var (
		started     = true
		found       bool
		authorized  bool
		enabled     bool
		triggeredAt string
	)
	s.run(func(t *task) {
		if started = s.started; !started {
			return
		}
		job := s.getJob(id)
		if job == nil {
			return
		}
		found = true
		want := toStr(get(job, "webhookToken"))
		if want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
			return
		}
		authorized = true
		if !truthy(get(job, "enabled")) {
			return
		}
		enabled = true
		triggeredAt = s.nowISO()
		cloned := spread(job)
		if eventText != "" {
			p := spread(get(job, "payload"))
			suffix := "\n\n[Webhook Event]\n" + eventText
			if cur := toStr(get(p, "agentTurn")); cur != "" {
				p.Set("agentTurn", cur+suffix)
			} else if cur := toStr(get(p, "systemEvent")); cur != "" {
				p.Set("systemEvent", cur+suffix)
			} else {
				p.Set("agentTurn", strings.TrimSpace(suffix))
			}
			cloned.Set("payload", p)
		}
		s.executeJob(t, cloned)
	})
	switch {
	case !started:
		notStarted(w, r)
	case !found:
		httpx.Error(w, r, http.StatusNotFound, "Job "+id+" not found")
	case !authorized:
		httpx.Error(w, r, http.StatusUnauthorized, "Invalid webhook token")
	case !enabled:
		httpx.Error(w, r, http.StatusConflict, "Job is paused")
	default:
		out := jsonx.NewObject()
		out.Set("ok", true)
		out.Set("jobId", id)
		out.Set("triggeredAt", triggeredAt)
		httpx.JSON(w, r, http.StatusOK, out)
	}
	return nil
}
