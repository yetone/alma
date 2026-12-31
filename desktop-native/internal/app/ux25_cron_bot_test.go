package app

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Cron's chat-only fixtures have no owners beyond Alma. Roster endpoints
// return objects, while the jobs and MCP endpoints return arrays.
func cronEmptyRoster(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.URL.Path {
	case "/api/bots", "/api/rooms", "/api/bots/templates", "/api/groups/targets":
		w.Write([]byte(`{}`))
		return true
	}
	return false
}

// Scheduled tasks creates a bot routine through the normal cron endpoint.
// The destination follows the bot, never the prior selection.
func TestCronPickBot(t *testing.T) {
	posted := make(chan api.CronJob, 1)
	next := time.Now().Add(4 * time.Hour).UTC()
	sh := newSettingsHarnessWith(t, "cron", 720, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/api/bots":
			w.Write([]byte(`{"bots":[
				{"id":"alma","name":"Alma","isDefault":true,"enabled":true},
				{"id":"bot_1","name":"Mira","slug":"research","enabled":true,"channels":[{"platform":"discord","chatId":"43","name":"Findings"}]},
				{"id":"bot_2","name":"Ada","enabled":true},
				{"id":"off","name":"Inactive","enabled":false}]}`))
		case r.URL.Path == "/api/cron/jobs" && r.Method == "POST":
			var job api.CronJob
			if err := json.NewDecoder(r.Body).Decode(&job); err != nil {
				t.Error(err)
			}
			posted <- job
			w.Write([]byte(`{"id":"made"}`))
		case r.URL.Path == "/api/cron/jobs":
			w.Write([]byte(`[{"id":"j1","name":"Mail","scheduleType":"every","schedule":"4h","executionMode":"main","enabled":true,
				"nextRunAt":"` + next.Format(time.RFC3339) + `","payload":{"botId":"bot_1","agentTurn":"Read mail"}}]`))
		case r.URL.Path == "/api/cron/jobs/j1/runs":
			w.Write([]byte("[]"))
		default:
			return false
		}
		return true
	})
	sh.tt.SetRendering(os.Getenv("ALMA_SETTINGS_SHOTS") != "")
	sh.frames(30)
	click := func(label string) {
		t.Helper()
		sh.click(t, label)
		sh.frames(24)
	}
	click("New task")
	sh.tt.Type("Review updates")
	if !sh.tt.HasText("Run as") {
		t.Fatalf("no bot picker: %q", sh.tt.Texts())
	}
	click("Alma")
	if sh.tt.HasText("Inactive") {
		t.Fatal("a disabled bot was offered")
	}
	click("Mira  @research")
	if sh.tt.HasText("New chat for each run") || !sh.tt.HasText("1:1 DM with Mira") {
		t.Fatalf("bot destination: %q", sh.tt.Texts())
	}
	artThumbShot(t, sh.tt, "cron-bot")
	click("1:1 DM with Mira")
	click("[Discord] Findings")
	click("Mira  @research")
	click("Ada")
	if !sh.tt.HasText("1:1 DM with Ada") || sh.tt.HasText("[Discord] Findings") {
		t.Fatalf("a channel crossed bots: %q", sh.tt.Texts())
	}
	click("Ada")
	click("Alma")
	if !sh.tt.HasText("New chat for each run") {
		t.Fatalf("the task cannot run on its own again: %q", sh.tt.Texts())
	}
	click("Alma")
	click("Ada")
	click("Save")
	select {
	case j := <-posted:
		if j.ExecutionMode != "main" || j.Payload.BotID != "bot_2" || j.Payload.ThreadID != "" || j.Payload.DeliverTo != "" || j.Payload.AgentTurn != "Review updates" {
			t.Fatalf("wrong task: %+v", j)
		}
	default:
		t.Fatal("no POST")
	}
	sh.frames(35) // the saved dialog finishes closing
	click("Recent runs")
	all := strings.Join(sh.tt.Texts(), "|")
	if !strings.Contains(all, "Mira · Every 4 hours") || !strings.Contains(all, "Next run "+next.Local().Format("2006-01-02 15:04:05 MST")) {
		t.Fatalf("missing owner or next run: %q", all)
	}
	artThumbShot(t, sh.tt, "cron-bot-runs")
}

// PUT merges the payload. A new owner cannot retain the previous owner's
// delivery or thread, while editing just the prompt keeps both intact.
func TestCronReassignBot(t *testing.T) {
	now := time.Now()
	j := api.CronJob{ExecutionMode: "isolated", ScheduleType: "cron", Schedule: "0 9 * * *",
		Payload: api.CronJobPayload{BotID: "a", AgentTurn: "Summarize", ThreadID: "old", DeliverTo: "42", DeliveryPlatform: "discord", Timezone: "Asia/Tokyo"}}
	f := cronFormFor(j, now)
	if !f.bot || f.botID != "a" {
		t.Fatalf("owner not read: %+v", f)
	}
	f.prompt = "New question"
	b, _ := f.patch(now)
	p := b["payload"].(map[string]any)
	for _, k := range []string{"timezone", "threadId", "deliverTo", "deliveryPlatform", "botId"} {
		if _, sent := p[k]; sent || b["executionMode"] != nil {
			t.Fatalf("an unrelated edit changed the destination: %v", b)
		}
	}
	f.pickBot("b")
	b, _ = f.patch(now)
	p = b["payload"].(map[string]any)
	if tid, sent := p["threadId"]; !sent || tid != nil || p["deliverTo"] != "" || p["botId"] != "b" || b["executionMode"] != "main" {
		t.Fatalf("stale destination: %v", b)
	}
	f.pickBot("a")
	b, _ = f.patch(now)
	if f.deliver != f.delivered || b["executionMode"] != nil || b["payload"].(map[string]any)["botId"] != nil {
		t.Fatalf("returning to the original owner lost its settings: %v", b)
	}
	f.pickBot("")
	b, _ = f.patch(now)
	p = b["payload"].(map[string]any)
	if tid, sent := p["threadId"]; !sent || tid != nil || p["deliverTo"] != "" || p["botId"] != "" || b["executionMode"] != "isolated" {
		t.Fatalf("not isolated: %v", b)
	}
	f.chat = "my-chat"
	b, _ = f.patch(now)
	if b["executionMode"] != "main" || b["payload"].(map[string]any)["threadId"] != "my-chat" {
		t.Fatalf("the newly chosen chat was lost: %v", b)
	}
	j.Payload.BotID, j.ExecutionMode = "", "main"
	f = cronFormFor(j, now)
	f.picking = true
	f.pickBot("b")
	f.deliver = cronDeliverKey("feishu", "123")
	b, _ = f.patch(now)
	p = b["payload"].(map[string]any)
	if tid, sent := p["threadId"]; f.picking || !sent || tid != nil || p["botId"] != "b" || p["deliverTo"] != "123" || p["deliveryPlatform"] != "feishu" || b["executionMode"] != "isolated" {
		t.Fatalf("reassign to a bot and channel: %v", b)
	}
}

func TestCronOwnerRefresh(t *testing.T) {
	a := New()
	f := cronNewForm(time.Now())
	f.pickBot("b")
	a.bots.bots = []api.BotProfile{{ID: "b", Enabled: true}}
	if !a.cronOwnerAvailable(&f) {
		t.Fatal("enabled owner rejected")
	}
	a.bots.bots[0].Enabled = false
	if a.cronOwnerAvailable(&f) {
		t.Fatal("a newly disabled bot could be assigned")
	}
	a.bots.bots = nil
	if a.cronOwnerAvailable(&f) {
		t.Fatal("a deleted bot could be assigned")
	}
	f.pickBot("")
	if !a.cronOwnerAvailable(&f) {
		t.Fatal("the task cannot switch to a stand-alone chat")
	}
}

func TestCronManagedOwner(t *testing.T) {
	for _, payload := range []api.CronJobPayload{
		{BotCheckIn: true, BotID: "checker"},
		{PersonalCheckIn: true},
		{ViaAgent: true},
	} {
		f := cronFormFor(api.CronJob{Payload: payload}, time.Now())
		f.pickBot("other")
		if f.botID != payload.BotID {
			t.Fatalf("reassigned a managed task: %+v", f)
		}
	}
}

func TestCronOpenBotChat(t *testing.T) {
	a := New()
	dm := "dm"
	a.sb.pers.id = "main"
	a.bots.bots = []api.BotProfile{{ID: "b", Name: "Mira", DmThreadID: &dm}}
	a.threads = []api.Thread{{ID: "old"}, {ID: "chosen"}}
	j := api.CronJob{ExecutionMode: "main", Payload: api.CronJobPayload{BotID: "b", SourceThreadID: "old"}}
	for _, mode := range []string{"main", "isolated"} {
		j.ExecutionMode = mode
		if got := a.cronOpenThread(j); got != dm {
			t.Fatalf("%s: got %q, want the bot's DM", mode, got)
		}
	}
	j.ExecutionMode, j.Payload.ThreadID = "main", "chosen"
	if got := a.cronOpenThread(j); got != "chosen" {
		t.Fatalf("a specific chat should take precedence: %q", got)
	}
	j.Payload.BotID, j.Payload.ThreadID = "unknown", ""
	if got := a.cronOpenThread(j); got != "" {
		t.Fatalf("a missing bot opened %q", got)
	}
}
