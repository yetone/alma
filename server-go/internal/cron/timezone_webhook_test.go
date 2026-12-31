package cron

import (
	"context"
	"net/http"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestCronDefaultTimezoneAndWebhook(t *testing.T) {
	dir := t.TempDir()
	s := &Service{
		Settings: func(context.Context) (*jsonx.Object, error) {
			v, err := jsonx.Parse([]byte(`{"ui":{"routineTimezone":"Asia/Tokyo"}}`))
			if err != nil {
				return nil, err
			}
			o, _ := jsonx.AsObject(v)
			return o, nil
		},
		Node: func(_ context.Context, _ any, _ bool) (any, error) {
			o := jsonx.NewObject()
			o.Set("found", true)
			o.Set("model", "magpie:test")
			return o, nil
		},
	}
	s.Start(dir, "UTC")
	defer s.Stop()

	if got := s.effectiveDefaultTimezone(); got != "Asia/Tokyo" {
		t.Fatalf("expected Asia/Tokyo from settings.ui.routineTimezone, got %q", got)
	}
	pl := s.applyDefaultTimezone("cron", jsonx.NewObject())
	if got := toStr(get(pl, "timezone")); got != "Asia/Tokyo" {
		t.Fatalf("expected payload.timezone Asia/Tokyo, got %q", got)
	}

	job := jsonx.NewObject()
	job.Set("id", "job-wh-1")
	job.Set("name", "Webhook Test")
	job.Set("enabled", true)
	job.Set("scheduleType", "every")
	job.Set("schedule", "1h")
	job.Set("executionMode", "isolated")
	jp := jsonx.NewObject()
	jp.Set("agentTurn", "handle event")
	job.Set("payload", jp)
	s.run(func(*task) {
		s.jobs = append(s.jobs, job)
		_ = s.saveJobs()
	})

	reg := router.New("")
	Register(reg, s)

	rec, err := routetest.Do(t, reg, http.MethodPost, "/api/cron/webhook/job-wh-1/bad", `{"x":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before webhook enabled, got %d (%s)", rec.Code, rec.Body.String())
	}

	rec, err = routetest.Do(t, reg, http.MethodPost, "/api/cron/jobs/job-wh-1/webhook", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 enabling webhook, got %d (%s)", rec.Code, rec.Body.String())
	}
	v, _ := jsonx.Parse(rec.Body.Bytes())
	o, _ := jsonx.AsObject(v)
	tok := toStr(o.Val("webhookToken"))
	if len(tok) < 32 {
		t.Fatalf("expected secure hex token, got %q", tok)
	}

	rec, err = routetest.Do(t, reg, http.MethodPost, "/api/cron/webhook/job-wh-1/wrong", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", rec.Code)
	}

	s.run(func(*task) {
		if j, ok := jsonx.AsObject(s.getJob("job-wh-1")); ok {
			j.Set("enabled", false)
		}
	})
	rec, err = routetest.Do(t, reg, http.MethodPost, "/api/cron/webhook/job-wh-1/"+tok, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on paused job, got %d", rec.Code)
	}
}
