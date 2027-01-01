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
	toggleRuns := func() {
		t.Helper()
		click("Recent runs")
		sh.tt.Advance(foldWatch)
		sh.tt.Frame()
	}
	toggleRuns()
	when := "Next run " + next.Local().Format("2006-01-02 15:04:05 MST")
	all := strings.Join(sh.tt.Texts(), "|")
	if !strings.Contains(all, "Mira · Every 4 hours") || !strings.Contains(all, when) || !sh.tt.HasText("Open 1:1 DM") {
		t.Fatalf("missing owner, next run or bot chat: %q", all)
	}
	artThumbShot(t, sh.tt, "cron-bot-runs")
	toggleRuns()
	if sh.tt.HasText(when) || sh.tt.HasText("Open 1:1 DM") {
		t.Fatal("collapsed task still shows its next run or bot chat", sh.tt.Texts())
	}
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

// Moving an externally delivered bot routine to its DM switches off the
// channel even when the job already reads the DM for its context.
func TestCronMoveBotBackToDM(t *testing.T) {
	for _, mode := range []string{"isolated", "main"} {
		t.Run(mode, func(t *testing.T) {
			put := make(chan map[string]any, 2)
			sh := newSettingsHarnessWith(t, "cron", 800, func(w http.ResponseWriter, r *http.Request) bool {
				switch r.URL.Path {
				case "/api/bots":
					w.Write([]byte(`{"bots":[{"id":"b","name":"Mira","enabled":true,"dmThreadId":"dm"}]}`))
				case "/api/cron/jobs":
					w.Write([]byte(`[{"id":"j","name":"News","enabled":true,"scheduleType":"every","schedule":"1h","executionMode":"` + mode + `","payload":{"botId":"b","agentTurn":"Digest","deliverTo":"channel","deliveryPlatform":"discord"}}]`))
				case "/api/cron/jobs/j/runs":
					w.Write([]byte("[]"))
				case "/api/cron/jobs/j":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					put <- body
					w.WriteHeader(http.StatusConflict)
					w.Write([]byte(`{"error":"busy"}`))
				default:
					return false
				}
				return true
			})
			sh.tt.SetRendering(false)
			sh.frames(30)
			for _, label := range []string{"Recent runs", "Move to another chat", "1:1 DM with Mira"} {
				sh.click(t, label)
				sh.frames(30)
			}
			select {
			case body := <-put:
				p, _ := body["payload"].(map[string]any)
				if id, sent := p["threadId"]; !sent || id != nil || p["deliverTo"] != "" || body["executionMode"] != "main" {
					t.Fatalf("the old channel would receive the DM: %v", body)
				}
			default:
				t.Fatal("did not request the move")
			}
			if !sh.tt.HasText("Wait for this run to finish before changing the bot or destination.") {
				t.Fatalf("no explanation for the refused move: %q", sh.tt.Texts())
			}
			st := pageState[cronState](&sh.a.sw, "cron")
			if st.jobs[0].Payload.DeliverTo != "channel" || st.jobs[0].ExecutionMode != mode {
				t.Fatal("rejected destination shown as saved")
			}
		})
	}
}

func TestCronBusyEditKeepsDraft(t *testing.T) {
	sh := newSettingsHarnessWith(t, "cron", 720, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/bots":
			w.Write([]byte(`{"bots":[{"id":"b","name":"Mira","enabled":true}]}`))
		case "/api/cron/jobs":
			w.Write([]byte(`[{"id":"j","name":"Digest","enabled":true,"scheduleType":"every","schedule":"1h","executionMode":"main","payload":{"threadId":"private","agentTurn":"Original"}}]`))
		case "/api/cron/jobs/j":
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"busy"}`))
		default:
			return false
		}
		return true
	})
	sh.tt.SetRendering(false)
	sh.frames(30)
	sh.click(t, "Edit")
	sh.frames(30)
	st := pageState[cronState](&sh.a.sw, "cron")
	st.form.prompt = "Updated question"
	for _, label := range []string{"Alma", "Mira", "Save"} {
		sh.click(t, label)
		sh.frames(30)
	}
	if !st.edit.open || st.saving || st.form.prompt != "Updated question" || st.form.botID != "b" || !sh.tt.HasText("Wait for this run to finish before changing the bot or destination.") {
		t.Fatalf("no draft or inline error: %q", sh.tt.Texts())
	}
	sh.click(t, "Cancel")
	sh.frames(60) // let the modal's exit animation finish
	if st.edit.open || sh.tt.HasText("Edit scheduled task") {
		t.Fatalf("edit dialog did not close: %q", sh.tt.Texts())
	}
	sh.click(t, "Edit")
	sh.frames(30)
	if !st.edit.open || st.saveErr != "" || st.form.prompt != "Original" || st.form.botID != "" {
		t.Fatalf("draft leaked into a new edit: %+v", st.form)
	}
}
