package cron

import (
	"log"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// jobAccountID is the account a job belongs to ("" for legacy/single-tenant).
func jobAccountID(job any) string {
	if id := strings.TrimSpace(toStr(get(job, "accountId"))); id != "" {
		return id
	}
	return strings.TrimSpace(toStr(get(get(job, "payload"), "accountId")))
}

// JobAccountID returns the owning account ID of jobID and whether it exists.
func (s *Service) JobAccountID(jobID string) (owner string, found bool) {
	s.run(func(t *task) {
		if !s.started {
			return
		}
		if j := s.getJob(jobID); j != nil {
			owner = jobAccountID(j)
			found = true
		}
	})
	return owner, found
}

// BackfillAccountID stamps accountId on any legacy job lacking one and persists jobs.json.
func (s *Service) BackfillAccountID(accountID string) {
	acct := strings.TrimSpace(accountID)
	if acct == "" {
		return
	}
	s.run(func(t *task) {
		if !s.started {
			s.reloadJobs()
		}
		changed := false
		for _, j := range s.jobs {
			o, ok := j.(*jsonx.Object)
			if !ok || o == nil {
				continue
			}
			if jobAccountID(o) == "" {
				o.Set("accountId", acct)
				changed = true
			}
		}
		if changed {
			if err := s.saveJobs(); err != nil {
				log.Printf("[cron] backfill accountId save failed: %v", err)
			}
		}
	})
}

// BotRoutinesForAccount returns routines owned by accountID for botID ("" = default bot).
func (s *Service) BotRoutinesForAccount(accountID, botID string) []any {
	if botID == "alma" {
		botID = ""
	}
	out := []any{}
	s.run(func(t *task) {
		if !s.started {
			return
		}
		now := float64(s.nowMS())
		for _, j := range s.listJobs() {
			if accountID != "" && jobAccountID(j) != accountID {
				continue
			}
			if jobBotID(j) != botID {
				continue
			}
			if o, ok := j.(*jsonx.Object); ok {
				c := o.Clone()
				c.Set("nextRunAt", s.nextRunAt(o, now))
				out = append(out, c)
			}
		}
	})
	return out
}

// jobBotID is the bot a job belongs to: payload.botId, "" for the default
// Alma agent's.
func jobBotID(job any) string {
	id := strings.TrimSpace(toStr(get(get(job, "payload"), "botId")))
	switch id {
	case "", "alma", "undefined", "null":
		return ""
	}
	return id
}

// BotRoutines is one bot's routines, as GET /api/cron/jobs lists them
// (nextRunAt included); botID "" is the default Alma agent. Empty while
// the scheduler is not started.
func (s *Service) BotRoutines(botID string) []any {
	if botID == "alma" {
		botID = ""
	}
	out := []any{}
	s.run(func(t *task) {
		if !s.started {
			return
		}
		now := float64(s.nowMS())
		for _, j := range s.listJobs() {
			if jobBotID(j) != botID {
				continue
			}
			if o, ok := j.(*jsonx.Object); ok {
				c := o.Clone()
				c.Set("nextRunAt", s.nextRunAt(o, now))
				out = append(out, c)
			}
		}
	})
	return out
}

// RemoveBotRoutines deletes a deleted bot's routines, so none wakes a bot
// that is gone (or, worse, runs as the default agent). It returns how
// many it removed.
func (s *Service) RemoveBotRoutines(botID string) int {
	if botID == "" || botID == "alma" {
		return 0
	}
	n := 0
	s.run(func(t *task) {
		if !s.started {
			return
		}
		var ids []any
		for _, j := range s.listJobs() {
			if jobBotID(j) == botID {
				ids = append(ids, get(j, "id"))
			}
		}
		for _, id := range ids {
			if ok, err := s.removeJob(t, id); err == nil && ok {
				n++
			}
		}
	})
	return n
}

// isBotCheckIn: the job is a bot's proactive check-in (payload.botCheckIn).
func isBotCheckIn(job any) bool {
	return jobBotID(job) != "" && truthy(get(get(job, "payload"), "botCheckIn"))
}

// checkInBotOf is the bot whose check-in routine id is ("" when it is not
// one).
func (s *Service) checkInBotOf(id any) string {
	for _, j := range s.listJobs() {
		if strictEq(get(j, "id"), id) && isBotCheckIn(j) {
			return jobBotID(j)
		}
	}
	return ""
}

func (s *Service) checkInRemoved(botID string) {
	if botID != "" && s.BotCheckInRemoved != nil {
		go s.BotCheckInRemoved(botID)
	}
}

// SyncBotCheckIn keeps one proactive check-in routine for a bot: with a
// prompt, the bot has exactly one (made on the given schedule, its prompt
// kept current); with prompt "", it has none. It runs in the bot's DM as
// a main-session routine. It reports whether it changed anything.
func (s *Service) SyncBotCheckIn(botID, schedule, prompt string) bool {
	if botID == "" || botID == "alma" {
		return false
	}
	changed := false
	s.run(func(t *task) {
		if !s.started {
			return
		}
		var ours []any
		for _, j := range s.listJobs() {
			if isBotCheckIn(j) && jobBotID(j) == botID {
				ours = append(ours, j)
			}
		}
		if prompt == "" {
			for _, j := range ours {
				if ok, err := s.removeJob(t, get(j, "id")); err == nil && ok {
					changed = true
				}
			}
			return
		}
		if len(ours) == 0 {
			payload := jsonx.NewObject()
			payload.Set("botId", botID)
			payload.Set("systemEvent", prompt)
			payload.Set("botCheckIn", true)
			opts := jsonx.NewObject()
			opts.Set("name", "Check in")
			opts.Set("scheduleType", "cron")
			opts.Set("schedule", schedule)
			opts.Set("executionMode", "main")
			opts.Set("payload", payload)
			opts.Set("enabled", true)
			if _, err := s.addJob(t, opts); err == nil {
				changed = true
			}
			return
		}
		for _, j := range ours[1:] {
			if ok, err := s.removeJob(t, get(j, "id")); err == nil && ok {
				changed = true
			}
		}
		if toStr(get(get(ours[0], "payload"), "systemEvent")) != prompt {
			patch := jsonx.NewObject()
			p := jsonx.NewObject()
			p.Set("systemEvent", prompt)
			patch.Set("payload", p)
			if _, err := s.updateJob(t, get(ours[0], "id"), patch); err == nil {
				changed = true
			}
		}
	})
	return changed
}
