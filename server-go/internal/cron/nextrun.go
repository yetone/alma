package cron

import (
	"math"

	"github.com/yetone/alma/server-go/internal/cron/croner"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// livePhase is liveIntervalPhases' entry: when an interval ticks next, as
// this process's timer last armed it.
type livePhase struct {
	schedule   string
	intervalMs float64
	nextTickAt float64
}

// scheduleString is cronNextRun.ts scheduleString.
func scheduleString(scheduleType, sch any) string {
	if v, ok := sch.(string); ok {
		return v
	}
	kind := toStr(scheduleType)
	// Older jobs could store a single cron pattern in an array.
	if a, ok := sch.([]any); ok && kind == "cron" && len(a) == 1 {
		pattern, _ := a[0].(string)
		return pattern
	}
	v := get(sch, kind)
	if kind == "at" && nullish(v) {
		v = get(sch, "every")
		if nullish(v) {
			v = get(sch, "cron")
		}
	}
	str, _ := v.(string)
	return str
}

// nextRunAt is cronNextRunAt: when a job runs next, as an ISO time, or nil
// (JSON null) when it won't — paused, a one-shot already due, an interval
// whose live phase isn't known, a bad pattern. Read-only.
func (s *Service) nextRunAt(job *jsonx.Object, now float64) any {
	if !truthy(job.Val("enabled")) {
		return nil
	}
	schedule := scheduleString(job.Val("scheduleType"), job.Val("schedule"))
	at := func(ms float64) any {
		if v, err := isoString(ms); err == nil {
			return v
		}
		return nil
	}
	switch job.Val("scheduleType") {
	case "at":
		if t := s.dateParse(schedule); !math.IsNaN(t) && t > now {
			return at(t)
		}
	case "cron":
		tz, _ := get(job.Val("payload"), "timezone").(string)
		c, err := croner.Parse(schedule, tz)
		if err != nil {
			return nil
		}
		if next, ok := c.Next(s.now()); ok {
			return at(float64(next.UnixMilli()))
		}
	case "every":
		p, ok := s.live[mapKey(job.Val("id"))]
		if !ok || p.schedule != schedule || !(p.intervalMs > 0) {
			return nil
		}
		t := p.nextTickAt
		if t < now {
			t += math.Ceil((now-t)/p.intervalMs) * p.intervalMs
		}
		return at(t)
	}
	return nil
}
