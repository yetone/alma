package herdr

import (
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseScreenUsageLimitCodex(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, loc)

	screen := "" +
		"› refactor the model picker\n" +
		"\n" +
		"■ You've hit your usage limit. Upgrade to Plus to continue using Codex\n" +
		"(https://chatgpt.com/explore/plus), or try again at 3:06 PM.\n" +
		"\n" +
		"› \n"

	ul := ParseScreenUsageLimit(screen, now)
	if ul == nil {
		t.Fatalf("expected Codex usage limit to be detected")
	}
	if ul.ResetText != "3:06 PM" {
		t.Errorf("ResetText = %q, want %q", ul.ResetText, "3:06 PM")
	}
	wantAt := time.Date(2026, 12, 15, 15, 6, 0, 0, loc).UnixMilli()
	if ul.ResetAt != wantAt {
		t.Errorf("ResetAt = %d (%v), want %d (%v)", ul.ResetAt, time.UnixMilli(ul.ResetAt).In(loc), wantAt, time.UnixMilli(wantAt).In(loc))
	}
}

func TestParseScreenUsageLimitIgnoresNormalProse(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	screen := "" +
		"› explain how usage limit detection works\n" +
		"\n" +
		"Alma checks for usage limit banners at the end of a turn and parses\n" +
		"the reset timestamp so the user can schedule a retry.\n" +
		"\n" +
		"› \n"
	if ul := ParseScreenUsageLimit(screen, now); ul != nil {
		t.Fatalf("ordinary prose must not trigger usage limit: got %+v", ul)
	}
}

func TestParseScreenDisconnectedCodexWindows(t *testing.T) {
	screen := "" +
		"Working on tests...\n" +
		"Disconnected from this task. Any running work continues.\n" +
		"To reconnect, run: codex resume 019a5e2c-1111-7222-8333-944455556666\n" +
		"PS C:\\Users\\tester\\repo> \n"

	disc := ParseScreenDisconnected(screen)
	if disc == nil {
		t.Fatalf("expected Codex disconnected state on Windows PowerShell prompt")
	}
	if disc.Agent != "codex" || disc.SessionID != "019a5e2c-1111-7222-8333-944455556666" {
		t.Errorf("got agent=%q session=%q", disc.Agent, disc.SessionID)
	}
	if disc.Command != "codex resume 019a5e2c-1111-7222-8333-944455556666" {
		t.Errorf("Command = %q", disc.Command)
	}
}

func TestParseScreenDisconnectedRequiresShellPrompt(t *testing.T) {
	// Still inside the TUI (no shell prompt at the bottom): must not trigger.
	screen := "" +
		"Mentioned earlier: To reconnect, run: codex resume 019a5e2c-1111\n" +
		"All tests passed.\n"
	if disc := ParseScreenDisconnected(screen); disc != nil {
		t.Fatalf("must not trigger disconnected without trailing shell prompt: %+v", disc)
	}
}

func TestTranscriptUsageLimitClaudeAndPi(t *testing.T) {
	now := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)

	claudeLines := []string{
		`{"type":"user","message":{"role":"user","content":"run tests"}}`,
		`{"type":"assistant","isApiErrorMessage":true,"apiError":"usage_limit_reached","error":"rate_limit","apiErrorStatus":429,"quotaLimits":{"status":"rejected","resetsAt":1797282000},"message":{"model":"<synthetic>","role":"assistant","content":[{"type":"text","text":"You've hit your weekly limit · resets 5am (Asia/Shanghai)"}]}}`,
	}
	ul := TranscriptUsageLimit("claude", claudeLines, now)
	if ul == nil {
		t.Fatalf("expected Claude synthetic usage limit")
	}
	if ul.ResetAt != 1797282000*1000 {
		t.Errorf("ResetAt = %d, want %d", ul.ResetAt, int64(1797282000)*1000)
	}

	// Once a subsequent user prompt arrives, the old usage limit clears.
	claudeAfter := append(append([]string(nil), claudeLines...), `{"type":"user","message":{"role":"user","content":"continue"}}`)
	if got := TranscriptUsageLimit("claude", claudeAfter, now); got != nil {
		t.Fatalf("expected limit to clear after new user message, got %+v", got)
	}

	// pi/omp error stopReason with 429 rate limit.
	piLines := []string{
		`{"type":"message","message":{"role":"user","content":"hello"}}`,
		`{"type":"message","message":{"role":"assistant","stopReason":"error","errorMessage":"429 Rate limit exceeded, try again in 15 minutes"}}`,
	}
	piUL := TranscriptUsageLimit("pi", piLines, now)
	if piUL == nil || piUL.ResetAt <= now.UnixMilli() {
		t.Fatalf("expected pi rate limit with future ResetAt, got %+v", piUL)
	}
}

func TestListWorkspacesReportsUsageLimitedAndDisconnected(t *testing.T) {
	raw, err := jsonx.Parse([]byte(`{
		"workspaces": [{"workspace_id": "w1", "label": "app", "worktree": {"repo_root": "/repo"}}],
		"tabs": [{"tab_id": "t1", "workspace_id": "w1", "label": "Codex 1"}, {"tab_id": "t2", "workspace_id": "w1", "label": "Codex 2"}],
		"panes": [
			{"pane_id": "hc:p1", "workspace_id": "w1", "tab_id": "t1", "agent": "codex", "agent_status": "blocked", "blocked_kind": "usage_limit", "usage_limit": {"message": "You've hit your usage limit.", "reset_text": "3:06 PM"}},
			{"pane_id": "hc:p2", "workspace_id": "w1", "tab_id": "t2", "agent": "codex", "agent_status": "blocked", "blocked_kind": "disconnected", "disconnected": {"agent": "codex", "session_id": "s123", "command": "codex resume s123"}}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	snap, ok := parseSnap(raw)
	if !ok {
		t.Fatal("parseSnap failed")
	}
	ws := listWorkspaces(snap)
	if len(ws) != 1 || len(ws[0].chats) != 2 {
		t.Fatalf("unexpected workspaces: %+v", ws)
	}
	if ws[0].chats[0].status != "usage_limited" {
		t.Errorf("pane 1 status = %q, want usage_limited", ws[0].chats[0].status)
	}
	if ws[0].chats[1].status != "disconnected" {
		t.Errorf("pane 2 status = %q, want disconnected", ws[0].chats[1].status)
	}
}

func TestResumeSchedulerArmsAndCancels(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	redecorated := 0
	rs := &ResumeScheduler{
		Redecorate: func() { redecorated++ },
		Now:        func() time.Time { return now },
	}
	defer rs.StopAll()

	info := rs.Schedule("hc:p1", now.Add(5*time.Minute).UnixMilli(), "Continue")
	if info.Text != "Continue" || rs.Get("hc:p1") == nil {
		t.Fatalf("expected scheduled resume, got %+v", info)
	}
	if !rs.Cancel("hc:p1") || rs.Get("hc:p1") != nil {
		t.Fatalf("expected scheduled resume to cancel")
	}
	if redecorated < 2 {
		t.Errorf("expected redecorate on schedule & cancel, got %d", redecorated)
	}
}

func TestPaneReadersHealthAndExtras(t *testing.T) {
	now := float64(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC).UnixMilli())
	screens := map[string]string{
		"hc:disc":  "Disconnected from this task. Any running work continues. To reconnect, run: codex resume 019d80e0-5c11-7d53-9bb5-c3c74d5a1234\nPS C:\\Users\\Administrator\\work>",
		"hc:sleep": "To continue this session, run codex resume 019d80e0-5c11-7d53-9bb5-c3c74d5a9999\nPS C:\\Users\\Administrator\\work>",
		"hc:lim":   "■ You've hit your usage limit. Upgrade to Pro, visit https://chatgpt.com/codex/settings/usage to purchase more credits or try again at 3:06 PM.\n› ",
	}
	redecorated := 0
	readers := &PaneReaders{
		EnableHealth: true,
		Now:          func() float64 { return now },
		Spawn:        func(f func()) { f() },
		Redecorate:   func() { redecorated++ },
		Call: func(method string, params any, _ time.Duration) (any, error) {
			if method != "pane.read" {
				t.Fatalf("unexpected call %s", method)
			}
			id, _ := objOf(params).Val("pane_id").(string)
			return obj("read", obj("text", screens[id])), nil
		},
	}
	extras := &PaneExtras{Asleep: NewHerdrSleep("", nil), PaneHealth: readers.PaneHealth}

	// 1. Disconnected Codex pane on Windows PowerShell.
	rawDisc := obj("pane_id", "hc:disc", "agent", "codex", "agent_status", "idle")
	_ = extras.Extras("hc:disc", rawDisc)
	outDisc := extras.Extras("hc:disc", rawDisc)
	if outDisc.Val("agent_status") != "blocked" || outDisc.Val("blocked_kind") != "disconnected" {
		t.Fatalf("expected disconnected blocked pane, got %v", outDisc)
	}
	discObj := objOf(outDisc.Val("disconnected"))
	if discObj == nil || discObj.Val("session_id") != "019d80e0-5c11-7d53-9bb5-c3c74d5a1234" {
		t.Fatalf("unexpected disconnected payload: %v", outDisc.Val("disconnected"))
	}

	// 2. Intentionally sleeping pane must NOT be misclassified as disconnected.
	rawSleep := obj("pane_id", "hc:sleep", "agent", "codex", "agent_status", "idle", "sleeping", true)
	if outSleep := extras.Extras("hc:sleep", rawSleep); outSleep != nil && outSleep.Val("blocked_kind") != nil {
		t.Fatalf("sleeping pane must not be marked disconnected, got %v", outSleep)
	}

	// 3. Usage-limited Codex pane reports blocked_kind=usage_limit.
	rawLim := obj("pane_id", "hc:lim", "agent", "codex", "agent_status", "idle")
	_ = extras.Extras("hc:lim", rawLim)
	outLim := extras.Extras("hc:lim", rawLim)
	if outLim.Val("agent_status") != "blocked" || outLim.Val("blocked_kind") != "usage_limit" {
		t.Fatalf("expected usage_limit blocked pane, got %v", outLim)
	}
	if redecorated < 2 {
		t.Errorf("expected redecorate for disconnected + usage_limit, got %d", redecorated)
	}
}

func TestRestartAgentFallbackResumesDisconnectedBareShell(t *testing.T) {
	f := newHub()
	gets := 0
	f.calls["pane.get"] = func(*jsonx.Object) (any, *jsonx.Object) {
		gets++
		if gets == 1 {
			// Disconnected pane: back at bare PowerShell, no running agent.
			return map[string]any{"pane": map[string]any{"agent": nil, "foreground_cwd": `C:\work`}}, nil
		}
		return map[string]any{"pane": map[string]any{"agent": "codex", "agent_session": map[string]any{"agent": "codex", "value": "019d-resumed"}}}, nil
	}
	var start, prompt string
	f.calls["agent.start"] = func(p *jsonx.Object) (any, *jsonx.Object) { start = js(p); return map[string]any{}, nil }
	f.calls["agent.prompt"] = func(p *jsonx.Object) (any, *jsonx.Object) { prompt = js(p); return map[string]any{}, nil }
	reg, _ := hubReg(f)
	got := routetest.Obj(t, reg, "POST", "/api/herdr/restart-agent",
		`{"pane_id":"hc:p1","agent":"codex","session_id":"019d-old","then_prompt":"continue task"}`, 200)
	wantJSON(t, got, `{"result":{"session_id":"019d-resumed"}}`)
	if start != `{"name":"codex-1a2b3c4d","kind":"codex","pane_id":"hc:p1","args":["resume","019d-old"],"timeout_ms":60000}` {
		t.Fatalf("start = %s", start)
	}
	if prompt != `{"target":"codex-1a2b3c4d","text":"continue task"}` {
		t.Fatalf("prompt = %s", prompt)
	}
}

func TestParseResetTimeFormatsAndBillingQuota(t *testing.T) {
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)

	// IANA timezone in parens (America/Los_Angeles is UTC-8 in December).
	if txt, at := ParseResetTime("You've hit your usage limit · resets 11:30am (America/Los_Angeles)", now); at == 0 {
		t.Errorf("expected IANA TZ reset time, got 0 (%q)", txt)
	} else {
		want := time.Date(2026, 12, 15, 19, 30, 0, 0, time.UTC).UnixMilli()
		if at != want {
			t.Errorf("IANA TZ ResetAt = %v, want %v", time.UnixMilli(at).UTC(), time.UnixMilli(want).UTC())
		}
	}

	// Relative "resets in 2h 15m".
	if _, at := ParseResetTime("Rate limit exceeded; resets in 2h 15m", now); at != now.Add(2*time.Hour+15*time.Minute).UnixMilli() {
		t.Errorf("relative reset = %v, want +2h15m", time.UnixMilli(at).UTC())
	}

	// Retry-After seconds and HTTP date.
	if _, at := ParseResetTime("429 Too Many Requests\nRetry-After: 120", now); at != now.Add(2*time.Minute).UnixMilli() {
		t.Errorf("Retry-After seconds = %v, want +2m", time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("Retry-After: Wed, 16 Dec 2026 02:00:00 GMT", now); at != time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("Retry-After HTTP date = %v", time.UnixMilli(at).UTC())
	}

	// ISO 8601 timestamp.
	if _, at := ParseResetTime("Quota resets at 2026-12-16T04:00:00Z", now); at != time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("ISO reset = %v", time.UnixMilli(at).UTC())
	}

	// Billing exhaustion with no reset time is non-recoverable.
	billing := &UsageLimitInfo{Message: "Insufficient quota: please check your billing and add credits"}
	if !IsBillingQuotaWithoutReset(billing) {
		t.Errorf("expected billing exhaustion without reset to be flagged")
	}
	billingWithReset := &UsageLimitInfo{Message: billing.Message, ResetAt: now.Add(time.Hour).UnixMilli()}
	if IsBillingQuotaWithoutReset(billingWithReset) {
		t.Errorf("billing message with explicit ResetAt should still allow auto-resume")
	}
}

func TestResumeSchedulerAutoSnoozeLifecycleAndPersistence(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "scheduled-resumes.json")
	var mu sync.Mutex
	var sent []string
	cleared := 0
	autoOn := true
	rs := &ResumeScheduler{
		File:        file,
		Now:         func() time.Time { return now },
		AutoEnabled: func() bool { return autoOn },
		Send: func(paneID, text string) error {
			mu.Lock()
			sent = append(sent, paneID+":"+text)
			mu.Unlock()
			return nil
		},
		ClearHealth: func(string) {
			mu.Lock()
			cleared++
			mu.Unlock()
		},
	}
	defer rs.StopAll()

	// 1. Auto-arms on usage limit with ResetAt + 30s margin.
	resetAt := now.Add(20 * time.Minute).UnixMilli()
	ul := &UsageLimitInfo{Message: "You've hit your usage limit", ResetAt: resetAt, ResetText: "1:20 PM"}
	sr := rs.ObserveUsageLimit("hc:p1", ul)
	if sr == nil || !sr.Auto || sr.Reason != ResumeReasonUsageLimit {
		t.Fatalf("expected auto usage_limit resume, got %+v", sr)
	}
	if want := resetAt + int64(ResumeLimitMargin/time.Millisecond); sr.SendAt != want {
		t.Errorf("SendAt = %d, want %d", sr.SendAt, want)
	}

	// 2. Cancelling remembers the dismissed incident so redecorating doesn't re-arm it.
	if !rs.Cancel("hc:p1") {
		t.Fatalf("expected Cancel to return true")
	}
	if sr2 := rs.ObserveUsageLimit("hc:p1", ul); sr2 != nil {
		t.Fatalf("cancelled incident must not re-arm, got %+v", sr2)
	}

	// 3. Working clears dismissed/fired/backoff state so a new incident auto-arms again.
	rs.CancelBecauseWorking("hc:p1")
	if sr3 := rs.ObserveUsageLimit("hc:p1", ul); sr3 == nil {
		t.Fatalf("expected auto-arm again after CancelBecauseWorking")
	}

	// 4. ResumeNow sends prompt, clears health, and removes scheduled entry.
	if had, err := rs.ResumeNow("hc:p1", "", true); !had || err != nil {
		t.Fatalf("ResumeNow: had=%v err=%v", had, err)
	}
	if rs.Get("hc:p1") != nil {
		t.Fatalf("expected entry cleared after ResumeNow")
	}
	mu.Lock()
	if len(sent) != 1 || sent[0] != "hc:p1:Continue" || cleared == 0 {
		mu.Unlock()
		t.Fatalf("unexpected ResumeNow side effects: sent=%v cleared=%d", sent, cleared)
	}
	mu.Unlock()

	// 5. Manual snooze ResumeNow with sendPrompt=false wakes without sending text.
	rs.ScheduleWithOptions("hc:manual", now.Add(time.Hour).UnixMilli(), "", ScheduleResumeOptions{Reason: ResumeReasonManual})
	if had, err := rs.ResumeNow("hc:manual", "", false); !had || err != nil {
		t.Fatalf("manual ResumeNow: had=%v err=%v", had, err)
	}
	mu.Lock()
	if len(sent) != 1 {
		mu.Unlock()
		t.Fatalf("manual wake must not send prompt, sent=%v", sent)
	}
	mu.Unlock()

	// 6. Billing exhaustion without reset is skipped.
	if srB := rs.ObserveUsageLimit("hc:bill", &UsageLimitInfo{Message: "Insufficient quota, check billing"}); srB != nil {
		t.Fatalf("billing exhaustion without reset must not auto-snooze: %+v", srB)
	}

	// 7. AutoEnabled=false skips auto-arming.
	autoOn = false
	if srOff := rs.ObserveUsageLimit("hc:off", ul); srOff != nil {
		t.Fatalf("auto-resume disabled must not auto-arm: %+v", srOff)
	}
	autoOn = true

	// 8. Backoff sequence when ResetAt == 0 (5m, 15m, 45m, then capped at 3).
	noReset := &UsageLimitInfo{Message: "Rate limit exceeded"}
	wantBackoff := []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute}
	for i, d := range wantBackoff {
		noReset.Message = "Rate limit exceeded #" + string(rune('1'+i))
		got := rs.ObserveUsageLimit("hc:bo", noReset)
		if got == nil || got.SendAt != now.Add(d).UnixMilli() {
			t.Fatalf("backoff[%d] = %+v, want +%v", i, got, d)
		}
		rs.mu.Lock()
		e := rs.items["hc:bo"]
		if e != nil && e.timer != nil {
			e.timer.Stop()
		}
		rs.mu.Unlock()
		// Firing increments autoRuns and marks this incident as fired.
		rs.fire("hc:bo", e)
		// Same incident key does not re-arm immediately after firing.
		if dup := rs.ObserveUsageLimit("hc:bo", noReset); dup != nil {
			t.Fatalf("fired incident #%d must not re-arm: %+v", i, dup)
		}
	}
	noReset.Message = "Rate limit exceeded #4"
	if got := rs.ObserveUsageLimit("hc:bo", noReset); got != nil {
		t.Fatalf("expected backoff cap after 3 auto runs, got %+v", got)
	}

	// 9. Persistence round-trip across restart.
	rs.ScheduleWithOptions("hc:persist", now.Add(30*time.Minute).UnixMilli(), "Continue", ScheduleResumeOptions{Auto: true, Reason: ResumeReasonUsageLimit})
	// Wait briefly for saveAsync goroutine to flush file.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rs2 := &ResumeScheduler{File: file, Now: func() time.Time { return now }}
		rs2.Load()
		if loaded := rs2.Get("hc:persist"); loaded != nil {
			rs2.StopAll()
			if loaded.SendAt != now.Add(30*time.Minute).UnixMilli() || !loaded.Auto {
				t.Fatalf("loaded = %+v", loaded)
			}
			return
		}
		rs2.StopAll()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("persisted scheduled resume was not restored from %s", file)
}

func TestHerdrScheduleCancelAndResumeNowRoutes(t *testing.T) {
	f := newHub()
	var sentPrompt string
	rs := &ResumeScheduler{
		Send: func(paneID, text string) error {
			sentPrompt = paneID + ":" + text
			return nil
		},
	}
	defer rs.StopAll()
	reg, svc := hubReg(f)
	svc.Runtime = &Runtime{Resume: rs}

	futureMs := time.Now().Add(20 * time.Minute).UnixMilli()
	got := routetest.Obj(t, reg, "POST", "/api/herdr/schedule-resume",
		`{"pane_id":"hc:p1","send_at":`+jsonx.FormatNumber(float64(futureMs))+`,"reason":"manual"}`, 200)
	sr := objOf(got.Val("result"))
	if sr == nil || sr.Val("reason") != "manual" || sr.Val("text") != "" {
		t.Fatalf("unexpected manual schedule response: %v", got)
	}

	cancel := routetest.Obj(t, reg, "POST", "/api/herdr/cancel-resume", `{"pane_id":"hc:p1"}`, 200)
	if cancel.Val("cancelled") != true || rs.Get("hc:p1") != nil {
		t.Fatalf("cancel-resume failed: %v", cancel)
	}

	rs.Schedule("hc:p2", futureMs, "Continue")
	res := routetest.Obj(t, reg, "POST", "/api/herdr/resume-now", `{"pane_id":"hc:p2"}`, 200)
	if res.Val("resumed") != true || sentPrompt != "hc:p2:Continue" || rs.Get("hc:p2") != nil {
		t.Fatalf("resume-now failed: res=%v sent=%q", res, sentPrompt)
	}
}

func TestAlertAndLiveActivitySuppressSnoozedPanes(t *testing.T) {
	// Live Activity excludes blocked panes with an active scheduled_resume.
	snap := mustParseObj(t, `{
		"workspaces": [{"workspace_id":"w1","label":"alma"}],
		"tabs": [{"tab_id":"t1","workspace_id":"w1","label":"A"},{"tab_id":"t2","workspace_id":"w1","label":"B"}],
		"panes": [
			{"pane_id":"p1","workspace_id":"w1","tab_id":"t1","agent":"codex","agent_status":"blocked","scheduled_resume":{"send_at":1800000000000,"text":"Continue"}},
			{"pane_id":"p2","workspace_id":"w1","tab_id":"t2","agent":"claude","agent_status":"working"}
		]
	}`)
	st := ActivityState(snap, nil)
	if st.Val("blocked") != float64(0) || st.Val("working") != float64(1) {
		t.Fatalf("expected snoozed pane excluded from Live Activity blocked count, got %v", st)
	}

	// Phone alert is suppressed when IsSnoozed returns true.
	alerts := 0
	gate := &PhoneAlertGate{}
	gate.SeenSnapshot(snap, 1000)
	as := NewAgentStatus(AgentStatusOptions{
		PhoneAlerts:     gate,
		PhoneSeen:       func() bool { return true },
		OnAgentNeedsYou: func(AgentAlert) { alerts++ },
		IsSnoozed:       func(id string) bool { return id == "p1" },
		Now:             func() float64 { return 2000 },
	})
	as.Changed(obj("pane_id", "p1", "workspace_id", "w1", "tab_id", "t1", "from", "working", "to", "blocked"))
	if alerts != 0 {
		t.Fatalf("expected snoozed pane to suppress phone alert, got %d", alerts)
	}

	// Alert() also suppresses if screen text matches an auto-snoozed usage limit.
	as2 := NewAgentStatus(AgentStatusOptions{
		ReadScreen:              func(string) (string, error) { return "You've hit your usage limit. Try again at 3:06 PM.", nil },
		ObserveUsageLimitScreen: func(string, string) bool { return true },
	})
	as2.Alert(obj("pane_id", "p2", "from", "working", "to", "blocked"), func(AgentAlert) { alerts++ })
	if alerts != 0 {
		t.Fatalf("expected usage limit screen to suppress alert, got %d", alerts)
	}
}

func TestUsageLimitJSONResetAndModelSwitchClears(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 40, 0, 0, time.UTC)
	// Exact Magpie 429 JSON error format (Discord: Taichi94).
	raw := `magpie API error (429): {"eligible_promo":null,"plan_type":"plus","resets_at":1797652881,"resets_in_seconds":351075,"type":"usage_limit_reached"}`
	ul := ParseUsageLimitText(raw, now, true)
	if ul == nil {
		t.Fatalf("expected usage limit parsed from Magpie 429 JSON")
	}
	if ul.ResetAt != 1797652881*1000 {
		t.Errorf("ResetAt = %d, want %d", ul.ResetAt, int64(1797652881)*1000)
	}
	if !strings.Contains(ul.ResetText, "Dec 19") {
		t.Errorf("expected multi-day reset label with date, got %q", ul.ResetText)
	}

	// resets_in_seconds and ISO resets_at string fallbacks.
	_, inAt := ParseResetTime(`{"resets_in_seconds":3600}`, now)
	if want := now.Add(time.Hour).UnixMilli(); inAt != want {
		t.Errorf("resets_in_seconds ResetAt = %d, want %d", inAt, want)
	}
	isoTxt, isoAt := ParseResetTime(`{"resets_at":"2026-12-19T12:01:21Z"}`, now)
	if want := time.Date(2026, 12, 19, 12, 1, 21, 0, time.UTC).UnixMilli(); isoAt != want {
		t.Errorf("ISO resets_at = %d, want %d (label=%q)", isoAt, want, isoTxt)
	}
	_, retrySec := ParseResetTime(`{"retry_after_seconds":900}`, now)
	if want := now.Add(900 * time.Second).UnixMilli(); retrySec != want {
		t.Errorf("retry_after_seconds = %d, want %d", retrySec, want)
	}

	// pi transcript usage limit clears after a model_change entry.
	piLines := []string{
		`{"type":"message","message":{"role":"user","content":"work"}}`,
		`{"type":"message","message":{"role":"assistant","stopReason":"error","errorMessage":"magpie API error (429): {\"resets_at\":1797652881,\"type\":\"usage_limit_reached\"}"}}`,
	}
	if got := TranscriptUsageLimit("pi", piLines, now); got == nil {
		t.Fatalf("expected pi usage limit before model_change")
	}
	piAfterSwitch := append(append([]string(nil), piLines...), `{"type":"model_change","provider":"magpie","modelId":"workbuddy-ai/deepseek-v4.1-flash"}`)
	if got := TranscriptUsageLimit("pi", piAfterSwitch, now); got != nil {
		t.Fatalf("expected pi usage limit to clear after model_change, got %+v", got)
	}

	// Screen usage limit clears once Model: ... appears below the error.
	screenAfterSwitch := strings.Join([]string{
		`Error: magpie API error (429): {"type":"usage_limit_reached","resets_at":1797652881}`,
		``,
		`Model: workbuddy-ai/deepseek-v4.1-flash`,
		`────────`,
		`> `,
	}, "\n")
	if got := ParseScreenUsageLimit(screenAfterSwitch, now); got != nil {
		t.Fatalf("expected screen usage limit to clear after Model: switch line, got %+v", got)
	}
}
func TestPaneHealthBareShellAndStaleBlocked(t *testing.T) {
	for _, screen := range []string{
		"user@host ~/work % ",
		"PS C:\\Users\\joe\\proj> ",
		"C:\\Users\\joe> ",
		"❯ ",
		"> ",
	} {
		if !IsBareShellScreen(screen) {
			t.Errorf("IsBareShellScreen(%q) = false, want true", screen)
		}
	}
	for _, screen := range []string{
		"",
		"</div>",
		"● Done.\n──────────\n❯ \n──────────\n  ? for shortcuts",
		"• Ready\n\n› \n\n  gpt-5.4 · 100% left · ~/app",
		"Do you want to proceed?\n ❯ 1. Yes\n   2. No\n Esc to cancel",
	} {
		if IsBareShellScreen(screen) {
			t.Errorf("IsBareShellScreen(%q) = true, want false", screen)
		}
	}

	readers := &PaneReaders{
		EnableHealth: true,
		Call: func(method string, params any, timeout time.Duration) (any, error) {
			return obj("read", obj("text", "PS C:\\Users\\joe\\proj> ")), nil
		},
		Spawn: func(f func()) { f() },
		Now:   func() float64 { return 1_000 },
	}
	pane := mustParseObj(t, `{"pane_id":"hc:t1","agent":"codex","agent_status":"blocked"}`)
	lim, disc := readers.PaneHealth("hc:t1", pane)
	if lim != nil || disc != nil {
		t.Fatalf("expected no limit/disc on bare shell, got %+v %+v", lim, disc)
	}
	if !readers.StaleBlocked("hc:t1", pane) {
		t.Fatalf("expected StaleBlocked=true for blocked pane on bare shell")
	}
	extras := (&PaneExtras{
		Asleep:       NewHerdrSleep(filepath.Join(t.TempDir(), "sleep.json"), nil),
		PaneHealth:   readers.PaneHealth,
		StaleBlocked: readers.StaleBlocked,
	}).Extras("hc:t1", pane)
	if extras == nil || extras.Val("agent_status") != "idle" || extras.Val("blocked_kind") != nil {
		t.Fatalf("expected stale blocked downgraded to idle with nil blocked_kind, got %v", extras)
	}
}

func TestPaneHealthCodexScreenShowsNewSession(t *testing.T) {
	freshBanner := strings.Join([]string{
		"OpenAI Codex (v0.172.0)",
		"model: gpt-5.4 · ~/work/app",
		"",
		"› Ask Codex to do anything",
		"",
		"  gpt-5.4 · 100% context left · ~/work/app",
	}, "\n")
	if !CodexScreenShowsNewSession(freshBanner) {
		t.Fatalf("expected CodexScreenShowsNewSession=true for fresh banner")
	}
	fullCtxOnly := strings.Join([]string{
		"› ",
		"",
		"  gpt-5.4 · 100% left · ~/work/app",
	}, "\n")
	if !CodexScreenShowsNewSession(fullCtxOnly) {
		t.Fatalf("expected CodexScreenShowsNewSession=true for 100%% left empty composer")
	}
	withTurn := strings.Join([]string{
		"OpenAI Codex (v0.172.0)",
		"› fix the bug",
		"• Done.",
		"",
		"› ",
		"",
		"  gpt-5.4 · 95% left · ~/work/app",
	}, "\n")
	if CodexScreenShowsNewSession(withTurn) {
		t.Fatalf("expected CodexScreenShowsNewSession=false when conversation turns exist")
	}
	// The tail of an answer whose first row scrolled away, in a session
	// short enough to read 100% left, is no new session (Discord: lingran).
	answerTail := strings.Join([]string{
		"  and the parser now keeps the old rows.",
		"  If this happens again, start a new session with the same folder.",
		"",
		"› ",
		"",
		"  gpt-5.5 · 100% left · C:\\Users\\me\\work",
	}, "\n")
	if CodexScreenShowsNewSession(answerTail) {
		t.Fatalf("expected CodexScreenShowsNewSession=false for an answer's tail")
	}
	boxed := strings.Join([]string{
		"╭──────────────────────────────╮",
		"│ >_ OpenAI Codex (v0.172.0)   │",
		"╰──────────────────────────────╯",
		"",
		"› ",
		"",
		"  gpt-5.5 · 100% left · ~/w",
	}, "\n")
	if !CodexScreenShowsNewSession(boxed) {
		t.Fatalf("expected CodexScreenShowsNewSession=true for the boxed banner")
	}
}

func TestTranscriptUsageLimitCodexCreditsAndCompletedTurns(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 2, 0, 0, time.UTC)
	const resetsAt int64 = 1797907322

	// 1. Weekly plan at 100% while Codex runs normally on credits (Discord: wawaa).
	onCredits := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Done."}]}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"window_minutes":10080,"resets_at":1797907322},"credits":{"has_credits":true,"unlimited":false,"balance":"62500.0000000000"},"rate_limit_reached_type":null,"spend_control_reached":null}}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null}}`,
	}
	if got := TranscriptUsageLimit("codex", onCredits, now); got != nil {
		t.Fatalf("expected nil on Codex credits turn, got %+v", got)
	}

	// 2. Aborted turn while credits remain available (or user Esc interrupt) must not trigger usage_limit.
	creditsAborted := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"secondary":{"used_percent":100,"resets_at":1797907322},"credits":{"has_credits":true,"unlimited":false,"balance":"12.50"},"rate_limit_reached_type":null}}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"error"}}`,
	}
	if got := TranscriptUsageLimit("codex", creditsAborted, now); got != nil {
		t.Fatalf("expected nil when credits have positive balance, got %+v", got)
	}

	userInterrupted := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1797907322}}}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`,
	}
	if got := TranscriptUsageLimit("codex", userInterrupted, now); got != nil {
		t.Fatalf("expected nil on user-interrupted turn, got %+v", got)
	}

	// 3. Normal completed turn with assistant response (even without credits field) must not snooze.
	completedNoCreditsField := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All set."}]}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1797907322}}}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null}}`,
	}
	if got := TranscriptUsageLimit("codex", completedNoCreditsField, now); got != nil {
		t.Fatalf("expected nil on completed turn with assistant message, got %+v", got)
	}

	// 4. Credits depleted (balance "0.00") + aborted turn triggers usage_limit.
	creditsDepleted := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1797907322},"credits":{"has_credits":true,"unlimited":false,"balance":"0.00"}}}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"error"}}`,
	}
	if got := TranscriptUsageLimit("codex", creditsDepleted, now); got == nil || got.ResetAt != resetsAt*1000 {
		t.Fatalf("expected usage limit when credits depleted, got %+v", got)
	}

	// 5. Explicit rate_limit_reached_type triggers even if credits object is present.
	explicitLimit := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1797907322},"credits":{"has_credits":true,"unlimited":false,"balance":"5.00"},"rate_limit_reached_type":"workspace_member_usage_limit_reached"}}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null}}`,
	}
	if got := TranscriptUsageLimit("codex", explicitLimit, now); got == nil || got.ResetAt != resetsAt*1000 {
		t.Fatalf("expected usage limit when rate_limit_reached_type is set, got %+v", got)
	}

	// 6. Real usage limit without credits and without assistant response triggers.
	realLimitNoAssistant := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"resets_at":1797907322}}}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null}}`,
	}
	if got := TranscriptUsageLimit("codex", realLimitNoAssistant, now); got == nil || got.ResetAt != resetsAt*1000 {
		t.Fatalf("expected usage limit when task_complete has no assistant reply, got %+v", got)
	}
}

func TestParseUsageLimitChumyinFormatsAndWindowKinds(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 45, 0, 0, time.UTC)

	// 1. Concrete chumyin 429 input with month-day "at", IANA TZ, and "not asked again before ... UTC-8".
	raw := "API Error: Request rejected (429) · mini-magpie: Claude Code: You've hit your weekly limit · resets Dec 19 at 3pm (America/Los_Angeles) (out of its allowance: not asked again before Dec 19 15:00 UTC-8) (HTTP 429, rate_limit_error)"
	ul := ParseUsageLimitText(raw, now, true)
	if ul == nil {
		t.Fatalf("expected chumyin 429 usage limit parsed")
	}
	wantAt := time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC).UnixMilli()
	if ul.ResetAt != wantAt {
		t.Errorf("ResetAt = %v, want %v", time.UnixMilli(ul.ResetAt).UTC(), time.UnixMilli(wantAt).UTC())
	}
	if ul.WindowKind != UsageLimitWindowWeekly {
		t.Errorf("WindowKind = %q, want %q", ul.WindowKind, UsageLimitWindowWeekly)
	}

	// 2. "out of its allowance" + "not asked again before" standalone.
	allowance := ParseUsageLimitText("(out of its allowance: not asked again before Dec 19 15:00 UTC-8)", now, false)
	if allowance == nil || allowance.ResetAt != wantAt {
		t.Fatalf("out of its allowance = %+v, want ResetAt=%d", allowance, wantAt)
	}

	// 3. Month-day + "at" variants & "available again".
	if _, at := ParseResetTime("resets Dec 19, at 3:30pm (UTC-8)", now); at != time.Date(2026, 12, 19, 23, 30, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("Dec 19, at 3:30pm = %v", time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("available again on Dec 19 at 15:00 UTC-8", now); at != wantAt {
		t.Errorf("available again on Dec 19 at 15:00 = %v", time.UnixMilli(at).UTC())
	}

	// 4. Relative days in "resets in" and "Retry-After", formatted with date + time.
	if txt, at := ParseResetTime("Rate limit reached, resets in 4d 3h 20m", now); at != now.Add(4*24*time.Hour+3*time.Hour+20*time.Minute).UnixMilli() {
		t.Errorf("resets in 4d 3h 20m = %v", time.UnixMilli(at).UTC())
	} else if !strings.Contains(txt, "Dec 21") {
		t.Errorf("expected multi-day ResetText with date, got %q", txt)
	}
	if _, at := ParseResetTime("resets in 2 days", now); at != now.Add(48*time.Hour).UnixMilli() {
		t.Errorf("resets in 2 days = %v", time.UnixMilli(at).UTC())
	}
	if txt, at := ParseResetTime("Retry-After: 2d", now); at != now.Add(48*time.Hour).UnixMilli() || !strings.Contains(txt, "Dec 19") {
		t.Errorf("Retry-After 2d = (%q, %v)", txt, time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("resets in 10 months", now); at != 0 {
		t.Errorf("resets in 10 months must not parse as 10m, got %v", time.UnixMilli(at).UTC())
	}

	// 5. Multiple reset timestamps in one message -> picks latest.
	multi := ParseUsageLimitText("You've hit your 5-hour limit (resets in 2h) and weekly limit · resets Dec 19 at 3pm (America/Los_Angeles)", now, true)
	if multi == nil || multi.ResetAt != wantAt || multi.WindowKind != UsageLimitWindowWeekly {
		t.Fatalf("multi-reset = %+v, want ResetAt=%d weekly", multi, wantAt)
	}

	// 6. Month-day without year keeps recently expired date expired (no +1y jump), rolls across Dec->Jan.
	if _, at := ParseResetTime("resets Dec 16 at 3pm UTC", now); at != time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("recently expired Dec 16 = %v, want 2026-12-16", time.UnixMilli(at).UTC())
	}
	dec28 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	if _, at := ParseResetTime("resets Jan 2 at 3pm UTC", dec28); at != time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("year-end rollover Jan 2 = %v, want 2027-01-02", time.UnixMilli(at).UTC())
	}
	jan2 := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	if _, at := ParseResetTime("resets Dec 30 at 3pm UTC", jan2); at != time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("new-year stale Dec 30 = %v, want 2026-12-30", time.UnixMilli(at).UTC())
	}

	// 7. Expired absolute JSON resets_at is preserved rather than discarded as 0.
	expiredSec := now.Add(-2 * time.Hour).Unix()
	if _, at := ParseResetTime(`{"resets_at":`+jsonx.FormatNumber(float64(expiredSec))+`}`, now); at != expiredSec*1000 {
		t.Errorf("expired JSON resets_at = %d, want %d", at, expiredSec*1000)
	}

	// 8. Window kind precedence and IncidentKey whitespace normalization.
	if got := ParseUsageLimitWindowKind("5-hour limit, daily limit, weekly limit, monthly limit"); got != UsageLimitWindowMonthly {
		t.Errorf("precedence = %q, want monthly", got)
	}
	if got := ParseUsageLimitWindowKind("Rate limit exceeded, resets in 4d 5h"); got != "" {
		t.Errorf("reset duration 5h must not match window_kind, got %q", got)
	}
	k1 := (&UsageLimitInfo{Message: "Rate   limit\n exceeded  "}).IncidentKey()
	k2 := (&UsageLimitInfo{Message: "rate limit exceeded"}).IncidentKey()
	if k1 != k2 || k1 != "msg:rate limit exceeded" {
		t.Errorf("IncidentKey normalization: %q vs %q", k1, k2)
	}
}

func TestTranscriptUsageLimitMultiWindowSelection(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	fiveHourReset := now.Add(3 * time.Hour).Unix()
	weeklyReset := now.Add(4 * 24 * time.Hour).Unix()

	// Codex: primary (5h) and secondary (weekly) both at 100% -> picks latest resets_at (weekly) + date label.
	codexLines := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{` +
			`"primary":{"used_percent":100,"window_minutes":300,"resets_at":` + jsonx.FormatNumber(float64(fiveHourReset)) + `},` +
			`"secondary":{"used_percent":100,"window_minutes":10080,"resets_at":` + jsonx.FormatNumber(float64(weeklyReset)) + `}}}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"error"}}`,
	}
	gotCodex := TranscriptUsageLimit("codex", codexLines, now)
	if gotCodex == nil {
		t.Fatalf("expected Codex multi-window limit")
	}
	if gotCodex.ResetAt != weeklyReset*1000 || gotCodex.WindowKind != UsageLimitWindowWeekly {
		t.Errorf("codex multi-window = %+v, want ResetAt=%d weekly", gotCodex, weeklyReset*1000)
	}
	if !strings.Contains(gotCodex.ResetText, "Dec 21") {
		t.Errorf("expected multi-day ResetText with date, got %q", gotCodex.ResetText)
	}

	// Codex tie-break on equal resets_at -> longer window_minutes wins.
	codexTie := []string{
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{` +
			`"primary":{"used_percent":100,"window_minutes":300,"resets_at":` + jsonx.FormatNumber(float64(fiveHourReset)) + `},` +
			`"secondary":{"used_percent":100,"window_minutes":43200,"resets_at":` + jsonx.FormatNumber(float64(fiveHourReset)) + `}}}}`,
		`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"error"}}`,
	}
	if tie := TranscriptUsageLimit("codex", codexTie, now); tie == nil || tie.WindowKind != UsageLimitWindowMonthly {
		t.Errorf("codex tie-break = %+v, want monthly", tie)
	}

	// Claude: nested quotaLimits with fiveHour and sevenDay both rejected -> picks latest resetsAt (weekly).
	claudeLines := []string{
		`{"type":"user","message":{"role":"user","content":"work"}}`,
		`{"type":"assistant","isApiErrorMessage":true,"apiError":"usage_limit_reached","apiErrorStatus":429,"quotaLimits":{` +
			`"fiveHour":{"status":"rejected","resetsAt":` + jsonx.FormatNumber(float64(fiveHourReset)) + `,"rateLimitType":"five_hour"},` +
			`"sevenDay":{"status":"rejected","resetsAt":` + jsonx.FormatNumber(float64(weeklyReset)) + `,"rateLimitType":"seven_day"}},` +
			`"message":{"model":"<synthetic>","role":"assistant","content":[{"type":"text","text":"You've hit your usage limit"}]}}`,
	}
	gotClaude := TranscriptUsageLimit("claude", claudeLines, now)
	if gotClaude == nil || gotClaude.ResetAt != weeklyReset*1000 || gotClaude.WindowKind != UsageLimitWindowWeekly {
		t.Fatalf("claude multi-window = %+v, want ResetAt=%d weekly", gotClaude, weeklyReset*1000)
	}
}

func TestResumeSchedulerExpiredGuardWindowBackoffPersistenceAndBounce(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clockNow := now
	readNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clockNow
	}
	setNow := func(v time.Time) {
		now = v
		clockMu.Lock()
		clockNow = v
		clockMu.Unlock()
	}
	file := filepath.Join(t.TempDir(), "scheduled-resumes.json")
	rs := &ResumeScheduler{
		File: file,
		Now:  readNow,
	}
	defer rs.StopAll()

	// 1. 30-day wait (within 35d max) is armed at resetAt + 30s.
	thirtyDays := now.Add(30 * 24 * time.Hour).UnixMilli()
	if sr := rs.ObserveUsageLimit("hc:30d", &UsageLimitInfo{Message: "Monthly limit", ResetAt: thirtyDays, WindowKind: UsageLimitWindowMonthly}); sr == nil || sr.SendAt != thirtyDays+30_000 || sr.WindowKind != UsageLimitWindowMonthly {
		t.Fatalf("30d resume = %+v", sr)
	}

	// 2. Expired resetAt (> 60s in the past) must NOT arm and must NOT fall back to backoff.
	expired := &UsageLimitInfo{Message: "Weekly limit", ResetAt: now.Add(-2 * time.Minute).UnixMilli(), WindowKind: UsageLimitWindowWeekly}
	if sr := rs.ObserveUsageLimit("hc:exp", expired); sr != nil {
		t.Fatalf("expired resetAt must not arm, got %+v", sr)
	}

	// 3. Clock-skew grace (within 60s past now) arms once at now + 30s; firing suppresses repeat.
	skew := &UsageLimitInfo{Message: "Limit", ResetAt: now.Add(-30 * time.Second).UnixMilli()}
	srSkew := rs.ObserveUsageLimit("hc:skew", skew)
	if srSkew == nil || srSkew.SendAt != now.Add(30*time.Second).UnixMilli() {
		t.Fatalf("skew grace = %+v, want +30s", srSkew)
	}
	rs.mu.Lock()
	skewEntry := rs.items["hc:skew"]
	if skewEntry != nil && skewEntry.timer != nil {
		skewEntry.timer.Stop()
	}
	rs.mu.Unlock()
	rs.fire("hc:skew", skewEntry)
	if dup := rs.ObserveUsageLimit("hc:skew", skew); dup != nil {
		t.Fatalf("skew incident must not re-arm after firing, got %+v", dup)
	}

	// 4. Rapid bounce within 60s of auto-fire retains fired/autoRuns; >= 60s clears them.
	setNow(now.Add(15 * time.Second))
	rs.CancelBecauseWorking("hc:skew")
	if dup := rs.ObserveUsageLimit("hc:skew", skew); dup != nil {
		t.Fatalf("rapid bounce within 60s must retain fired dedup, got %+v", dup)
	}
	setNow(now.Add(60 * time.Second)) // now 75s after fire
	rs.CancelBecauseWorking("hc:skew")
	// Re-check with fresh future resetAt to confirm autoRuns/fired were cleared.
	if srAfter := rs.ObserveUsageLimit("hc:skew", &UsageLimitInfo{Message: "New limit", ResetAt: now.Add(10 * time.Minute).UnixMilli()}); srAfter == nil {
		t.Fatalf("expected auto-arm after sustained work cleared fired state")
	}

	// 5. Window-aware fallback backoff when ResetAt == 0.
	cases := []struct {
		pane string
		kind string
		want []time.Duration
	}{
		{"hc:m", UsageLimitWindowMonthly, []time.Duration{6 * time.Hour, 12 * time.Hour, 24 * time.Hour}},
		{"hc:w", UsageLimitWindowWeekly, []time.Duration{2 * time.Hour, 6 * time.Hour, 12 * time.Hour}},
		{"hc:d", UsageLimitWindowDaily, []time.Duration{30 * time.Minute, 2 * time.Hour, 6 * time.Hour}},
	}
	for _, tc := range cases {
		for i, d := range tc.want {
			ul := &UsageLimitInfo{Message: tc.kind + " limit #" + string(rune('1'+i)), WindowKind: tc.kind}
			got := rs.ObserveUsageLimit(tc.pane, ul)
			if got == nil || got.SendAt != now.Add(d).UnixMilli() {
				t.Fatalf("%s backoff[%d] = %+v, want +%v", tc.kind, i, got, d)
			}
			rs.mu.Lock()
			e := rs.items[tc.pane]
			if e != nil && e.timer != nil {
				e.timer.Stop()
			}
			rs.mu.Unlock()
			rs.fire(tc.pane, e)
		}
	}

	// 6. Persist dismissed and fired across restart, and prune entries older than 35 days.
	disUL := &UsageLimitInfo{Message: "Dismissed incident", ResetAt: now.Add(2 * time.Hour).UnixMilli()}
	if sr := rs.ObserveUsageLimit("hc:dis", disUL); sr == nil {
		t.Fatalf("expected hc:dis armed")
	}
	rs.Cancel("hc:dis")
	rs.saveWg.Wait()

	rs2 := &ResumeScheduler{File: file, Now: readNow}
	defer rs2.StopAll()
	rs2.Load()
	if got := rs2.ObserveUsageLimit("hc:dis", disUL); got != nil {
		t.Fatalf("dismissed incident must persist across restart, got %+v", got)
	}
	if got := rs2.ObserveUsageLimit("hc:w", &UsageLimitInfo{Message: "weekly limit #4", WindowKind: UsageLimitWindowWeekly}); got != nil {
		t.Fatalf("persisted auto_runs cap must survive restart, got %+v", got)
	}

	// Advancing clock by 36 days prunes persisted dismissed/fired/autoRuns on Load.
	rs3 := &ResumeScheduler{File: file, Now: func() time.Time { return readNow().Add(36 * 24 * time.Hour) }}
	defer rs3.StopAll()
	rs3.Load()
	futureUL := &UsageLimitInfo{Message: "weekly limit #5", WindowKind: UsageLimitWindowWeekly}
	if got := rs3.ObserveUsageLimit("hc:w", futureUL); got == nil {
		t.Fatalf("expected 36d-old auto_runs pruned on load so weekly backoff re-arms")
	}
}

func mustParseObj(t *testing.T, s string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return objOf(v)
}
