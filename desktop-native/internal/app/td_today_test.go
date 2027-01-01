package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// tdAt is today at h:m, local, as the server writes it.
func tdAt(h, m int) string {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), h, m, 0, 0, time.Local).UTC().Format("2006-01-02T15:04:05.000Z")
}

func tdFixture(state string) *api.PersonalTodayResult {
	res := &api.PersonalTodayResult{ThreadID: "main"}
	if state == "empty" {
		return res
	}
	res.Items = []api.TodayRow{
		{ID: "clips", Kind: "dispatch", Title: "herdr · hunch", Status: "done", At: tdAt(11, 30), MessageID: "m2", ThreadID: "main",
			Summary:     "Re-recorded the four demo clips at 60 fps and pushed them to the launch folder",
			HerdrPaneID: "p1", Files: []api.TodayFile{
				{Path: "/Users/me/launch/01-intro.mp4"}, {Path: "/Users/me/launch/02-composer.mp4"},
				{Path: "/Users/me/launch/03-agents.mp4"}, {Path: "/Users/me/launch/04-outro.mp4"}}},
		{ID: "mail", Kind: "inbound", Title: "Mail: Stripe", Status: "done", At: tdAt(10, 41),
			Summary: "Receipt for the October invoice ($40.00) filed under Finance"},
		{ID: "notes", Kind: "dispatch", Title: "Summarize the design review", Status: "done", At: tdAt(9, 15), MessageID: "m1",
			Summary: "The team agreed on the floating sidebar, the composer keeps its toolbar, and the settings page folds its rarely used options under Advanced so it reads light at a glance",
			Files:   []api.TodayFile{{Path: "/Users/me/notes/design-review.md", Title: "design-review.md"}}},
		{ID: "brief", Kind: "routine", Title: "Morning brief", Status: "done", At: tdAt(8, 2), MessageID: "m0", ThreadID: "main",
			Summary: "Three PRs wait for your review; the release build is green"},
	}
	res.Quiet = []api.TodayRow{
		{ID: "hb3", Kind: "routine", Title: "Heartbeat", Status: "done", At: tdAt(11, 0), Summary: "HEARTBEAT_OK"},
		{ID: "hb2", Kind: "routine", Title: "Heartbeat", Status: "done", At: tdAt(10, 0), Summary: "HEARTBEAT_OK"},
		{ID: "inbox", Kind: "routine", Title: "Inbox sweep", Status: "done", At: tdAt(9, 30), Summary: "Nothing to report"},
		{ID: "hb1", Kind: "routine", Title: "Heartbeat", Status: "done", At: tdAt(9, 0), Summary: "HEARTBEAT_OK"},
	}
	if state == "attention" {
		res.Attention = []api.TodayRow{
			{ID: "approval:a1", Kind: "approval", Title: "Pay invoice", Status: "pending", At: tdAt(11, 42), ApprovalID: "a1",
				MessageID: "m9", Summary: "Pay $40.00 to Acme Hosting for the October bill"},
			{ID: "herdr:p7", Kind: "herdr", Title: "herdr · alma", Status: "blocked", At: tdAt(11, 20), HerdrPaneID: "p7",
				Summary: "Which branch should the release fix go onto, main or release/0.4?"},
			{ID: "deploy", Kind: "dispatch", Title: "Deploy alma.now", Status: "failed", At: tdAt(10, 20),
				Summary: "wrangler: 401 Unauthorized — the API token has expired", Failure: "auth", RunThreadID: "t-deploy"},
		}
	}
	return res
}

func tdApp(state, theme string) (*App, *ui.Tester) {
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append([]api.Thread{{ID: "main", Title: "Alma", UpdatedAt: now}}, a.threads...)
	for _, title := range []string{"Fix the login redirect", "Weekly report draft", "Trip to Kyoto"} {
		a.threads = append(a.threads, api.Thread{ID: title, Title: title, UpdatedAt: now})
	}
	a.current = "main"
	ts := a.state("main")
	ts.data = &api.ThreadWithMessages{Thread: a.threads[0]}
	for i, id := range []string{"m0", "m1", "m2"} {
		ts.data.Messages = append(ts.data.Messages, mustMsg(id, "assistant", "Report "+id, i))
	}
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.settingsTree = map[string]any{"general": map[string]any{"theme": theme}}
	a.themeSetting = theme
	a.td.on = true
	a.td.res[tdToday] = tdFixture(state)
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	tt.SetDark(theme == "dark")
	return a, tt
}

func tdSettle(tt *ui.Tester) {
	for i := 0; i < 40; i++ {
		tt.Advance(8 * time.Millisecond)
		tt.Frame()
	}
}

// Alma's conversation has Chat | Today in its title strip; Today lists
// what needs the user first, the runs' output, the quiet runs folded; a
// row opens its message in the conversation.
func TestTodayPage(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, tt := tdApp("attention", "light")
	a.td.on = false
	tdSettle(tt)
	tab, ok := tt.Find("Today")
	if !ok {
		t.Fatal("no Today switch in Alma's conversation")
	}
	tt.ClickAt(tab.X+tab.W/2, tab.Y+tab.H/2)
	tdSettle(tt)
	if !a.td.on {
		t.Fatal("the switch did not open Today")
	}
	for _, want := range []string{"Needs you", "Pay invoice", "Needs your OK", "Failed", "Key rejected or expired", "Needs input", "Morning brief", "4 more with nothing to report"} {
		if !tt.HasText(want) {
			t.Errorf("Today lacks %q", want)
		}
	}
	if tt.HasText("Heartbeat") {
		t.Error("the quiet runs are not folded")
	}
	fold, _ := tt.Find("4 more with nothing to report")
	tt.ClickAt(fold.X+fold.W/2, fold.Y+fold.H/2)
	tdSettle(tt)
	if !tt.HasText("Heartbeat") {
		t.Error("the fold did not open")
	}
	brief, _ := tt.Find("Morning brief")
	tt.ClickAt(brief.X+brief.W/2, brief.Y+brief.H/2)
	tt.Frame()
	if a.td.on {
		t.Fatal("a row did not go back to the conversation")
	}
	tdSettle(tt)
	if a.td.jump != nil {
		t.Fatal("the jump to the row's message is still pending")
	}
	if f := a.n3aS().flash; f == nil || f.id != "m0" {
		t.Fatalf("no flash on the row's message: %+v", f)
	}
	// Another conversation has no switch.
	a.navigate("t1")
	tdSettle(tt)
	if tt.HasText("Today") {
		t.Error("Today shows outside Alma's conversation")
	}
}

// Alma's conversation has the dock's tools and the meta in its title
// strip, as every conversation does, right of Chat | Today; in a narrow
// window the meta goes first and the tools fold into "…" before they
// reach the switch (Discord: ian).
func TestTodayStripTools(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, tt := tdApp("attention", "light")
	a.td.on = false
	tdSettle(tt)
	sw := a.td.switchR
	if sw.W == 0 {
		t.Fatal("no Chat | Today switch")
	}
	if len(tbStripRects) < 2 {
		t.Fatalf("Alma's conversation has no tools in its title strip: %v", tbStripRects)
	}
	if !tt.HasText("3 messages") {
		t.Error("no meta in Alma's conversation's title strip")
	}
	for _, r := range tbStripRects {
		if r.X < sw.X+sw.W {
			t.Errorf("a tool at %v runs into the switch at %v", r, sw)
		}
	}
	tt.SetSize(640, 720)
	tdSettle(tt)
	sw = a.td.switchR
	if len(tbStripRects) == 0 {
		t.Fatal("no \u2026 in a narrow window")
	}
	for _, r := range tbStripRects {
		if r.X < sw.X+sw.W {
			t.Errorf("narrow: a tool at %v runs into the switch at %v", r, sw)
		}
	}
	if f, ok := tt.Find("3 messages"); ok && f.X < sw.X+sw.W {
		t.Errorf("narrow: the meta at %v runs into the switch at %v", f, sw)
	}
}

func TestTodayEmpty(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	_, tt := tdApp("empty", "light")
	tdSettle(tt)
	if !tt.HasText("Nothing yet today") {
		t.Fatal("no empty state")
	}
}

// After starting a new main conversation, clicking a Today row whose report
// lives in the previous main conversation navigates to that old thread and
// flashes the report message; if a report message is missing, it falls back
// to the run's own thread instead of silently stopping (GitHub: #1245).
func TestTodayOpensPastMainAndFallsBackToRunThread(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, tt := tdApp("output", "light")
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads,
		api.Thread{ID: "old-main", Title: "Previous Alma", UpdatedAt: now},
		api.Thread{ID: "run-worker", Title: "Worker run", UpdatedAt: now},
	)
	oldTS := a.state("old-main")
	oldTS.data = &api.ThreadWithMessages{
		Thread:   api.Thread{ID: "old-main", Title: "Previous Alma", UpdatedAt: now},
		Messages: []api.Message{mustMsg("m-old", "assistant", "Old report", 0)},
	}
	runTS := a.state("run-worker")
	runTS.data = &api.ThreadWithMessages{
		Thread:   api.Thread{ID: "run-worker", Title: "Worker run", UpdatedAt: now},
		Messages: []api.Message{mustMsg("m-work", "assistant", "Worker output", 0)},
	}
	a.td.res[tdToday] = &api.PersonalTodayResult{
		ThreadID: "main",
		Items: []api.TodayRow{
			{ID: "past", Kind: "dispatch", Title: "Old main dispatch", Status: "done", At: tdAt(9, 0),
				MessageID: "m-old", ThreadID: "old-main", RunThreadID: "run-worker", Summary: "Old report"},
			{ID: "deleted", Kind: "dispatch", Title: "Deleted report dispatch", Status: "done", At: tdAt(8, 30),
				MessageID: "m-gone", RunThreadID: "run-worker", Summary: "Report message gone"},
		},
	}
	tdSettle(tt)

	pastRow, ok := tt.Find("Old main dispatch")
	if !ok {
		t.Fatal("missing old main dispatch row")
	}
	tt.ClickAt(pastRow.X+pastRow.W/2, pastRow.Y+pastRow.H/2)
	tdSettle(tt)
	if a.current != "old-main" {
		t.Fatalf("current thread = %q, want old-main", a.current)
	}
	if f := a.n3aS().flash; f == nil || f.id != "m-old" {
		t.Fatalf("expected flash on m-old in old-main, got %+v", f)
	}

	// Return to main's Today view and click a row whose report message was deleted.
	a.navigate("main")
	a.td.on = true
	tdSettle(tt)
	delRow, ok := tt.Find("Deleted report dispatch")
	if !ok {
		t.Fatal("missing deleted report dispatch row")
	}
	tt.ClickAt(delRow.X+delRow.W/2, delRow.Y+delRow.H/2)
	tdSettle(tt)
	if a.current != "run-worker" {
		t.Fatalf("fallback current thread = %q, want run-worker", a.current)
	}
}

// TestTodayShots writes Today's three states, light and dark, English
// and Chinese, into $ALMA_TODAY_SHOTS (design review).
func TestTodayShots(t *testing.T) {
	dir := os.Getenv("ALMA_TODAY_SHOTS")
	if dir == "" {
		t.Skip("ALMA_TODAY_SHOTS unset")
	}
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	for _, lang := range []string{"en", "zh"} {
		i18n.SetLanguage(lang)
		for _, theme := range []string{"light", "dark"} {
			for _, state := range []string{"output", "empty", "attention"} {
				_, tt := tdApp(state, theme)
				tt.SetScale(2)
				tdSettle(tt)
				var buf bytes.Buffer
				if err := png.Encode(&buf, tt.Image()); err != nil {
					t.Fatal(err)
				}
				name := "today-" + state + "-" + theme + "-" + lang + ".png"
				if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
