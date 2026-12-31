package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestBdExecutorDraft(t *testing.T) {
	f := bdForm{
		name: "  Ship docs  ", body: "  Include examples.  ", hold: true,
		agent: "codex", model: "a", effort: "high", place: "/tmp/work", autopilotOn: true,
	}
	agent := f.cardBody(true)
	if agent["agent"] != "codex" || agent["cwd"] != "/tmp/work" || agent["model"] != "a" ||
		!reflect.DeepEqual(agent["autopilot"], bdAutopilotPolicy{Enabled: true}) || agent["hold"] != nil || bdCardPath("/cards", agent) != "/cards" {
		t.Fatalf("agent body: %#v", agent)
	}
	for _, kind := range []string{"bot", "room", "squad"} {
		f.executor = bdExecutor{Kind: kind}
		if bdCanAdd(&f) {
			t.Fatalf("accepted %s without an id", kind)
		}
		f.executor.ID, f.executor.Name = "target", "Original"
		want := map[string]any{"title": "Ship docs", "body": "Include examples.", "executor": bdExecutor{Kind: kind, ID: "target"}, "hold": true}
		if got := f.cardBody(false); !bdCanAdd(&f) || !reflect.DeepEqual(got, want) || bdCardPath("/cards", got) != "/cards/dispatch" {
			t.Errorf("%s draft: %#v", kind, got)
		}
		delete(want, "hold")
		want["column"] = "doing"
		if got := f.cardBody(true); !reflect.DeepEqual(got, want) {
			t.Errorf("%s dispatch: %#v", kind, got)
		}
	}
	if bdCardPath("/card", map[string]any{"hold": false}) != "/card/dispatch" {
		t.Error("an explicit release needs a server that understands it")
	}
}

func TestBdExecutorCardEdits(t *testing.T) {
	a := New()
	defer a.cancel()
	st := a.bdSt()
	st.boardID = "b"
	st.boards = []bdBoard{{ID: "b", Autopilot: &bdAutopilotPolicy{Enabled: true, Tracks: []bdTrackSpec{{ID: "custom", Agent: "claude"}}, RotateAccounts: true}}}
	st.cards = []bdCard{{ID: "c", BoardID: "b", Column: "todo", Title: "Start here", Agent: "codex", Verify: &bdVerifySpec{Command: "go test ./...", TimeoutSec: 10}}}
	cd := &st.cards[0]
	a.bdOpenCard("c")
	if got := st.cardEdits(cd); len(got) > 0 || !st.detForm.autopilotOn {
		t.Errorf("opening a card changed its inherited policy: %#v", got)
	}
	st.detForm.autopilotOn = false
	if got := st.cardEdits(cd); !reflect.DeepEqual(got, map[string]any{"autopilot": &bdAutopilotPolicy{Enabled: false}}) {
		t.Errorf("cannot disable inherited policy: %#v", got)
	}
	f := &st.detForm
	f.executor = bdExecutor{Kind: "bot", ID: "bot", Name: "Ada"}
	f.body, f.hold, f.model, f.worktreeMode = "Explain", true, "draft model", "new"
	if got := st.cardEdits(cd); !reflect.DeepEqual(got, map[string]any{"executor": bdExecutor{Kind: "bot", ID: "bot"}, "hold": true, "body": "Explain"}) {
		t.Errorf("hidden agent config leaked: %#v", got)
	}
	cd.Agent, cd.Verify = "", nil
	cd.Executor = &bdExecutor{Kind: "room", ID: "r"}
	cd.Execution = &bdExecution{Status: "todo", TaskID: "waiting"}
	if got := st.cardEdits(cd); !reflect.DeepEqual(got, map[string]any{"body": "Explain"}) || cd.canLink() || cd.canRetry() {
		t.Errorf("reassigned an execution started while editing: %#v", got)
	}
	cd.Execution = nil
	a.bdOpenCard("c")
	st.detForm.executor = bdExecutor{Kind: "agent"}
	if got := st.cardEdits(cd); !reflect.DeepEqual(got, map[string]any{"executor": bdExecutor{Kind: "agent"}}) {
		t.Errorf("switching back to the agent: %#v", got)
	}
}

func TestBdSettledAgentStatus(t *testing.T) {
	fxWithLang(t, "en")
	for _, tc := range []struct{ column, status, label string }{
		{"doing", "idle", "Stopped"},
		{"review", "idle", "Review"},
		{"review", "done", "Review"},
		{"done", "done", "Done"},
		{"done", "idle", "Done"},
		{"review", "gone", "Chat closed"},
		{"review", "blocked", "Waits on you"},
		{"review", "working", "Working"},
	} {
		card := &bdCard{Column: tc.column, Chat: &bdChat{Status: tc.status}}
		if label, _, ok := bdStatus(card); !ok || label != tc.label {
			t.Errorf("%s/%s: got %q, want %q", tc.column, tc.status, label, tc.label)
		}
	}
}

func TestBdExecutorStatusAndNativeRefs(t *testing.T) {
	fxWithLang(t, "en")
	a := New()
	defer a.cancel()
	a.current = "chat"
	var card bdCard
	if err := json.Unmarshal([]byte(`{"title":"Check","column":"todo","executor":{"kind":"squad","id":"s","name":"Data"},"execution":{"kind":"squad","id":"s","status":"failed","operationId":"op","paneId":"w2:p3","error":"Bad build","result":"Report"}}`), &card); err != nil {
		t.Fatal(err)
	}
	if card.nativeRef() != "herdr:w2:p3" || card.failure() != "Bad build" || card.result() != "Report" || !card.canRetry() || card.canLink() || a.bdDockCanRun(&card) {
		t.Fatalf("failed squad: %+v", card)
	}
	card.Execution.OperationID, card.Execution.PaneID = "", ""
	if !card.canLink() {
		t.Error("a failed launch with no native record should be editable")
	}
	card.Executor = &bdExecutor{Kind: "bot", ID: "ada"}
	card.Execution = &bdExecution{ThreadID: "actual-run", RunID: "run"}
	if card.nativeRef() != "alma:actual-run" || a.bdDockCanRun(&card) {
		t.Error("bot work must stay in the linked thread")
	}
	for status, want := range map[string]string{"starting": "Starting…", "todo": "Pending", "waiting": "Waits on you", "running": "Working", "review": "Review", "failed": "Failed"} {
		card.Execution.Status = status
		if got, _, ok := bdStatus(&card); !ok || got != want {
			t.Errorf("%q status = %q, want %q", status, got, want)
		}
	}
	card.Executor, card.Execution = &bdExecutor{Kind: "room", ID: "room"}, nil
	if card.nativeRef() != "alma:room" || a.bdDockCanRun(&card) {
		t.Error("a room card must open its room")
	}
	card.Executor = nil
	if !a.bdDockCanRun(&card) {
		t.Error("legacy agent lost Run in this chat")
	}
	card.RunSummary = &bdRunSummary{RunID: "pilot"}
	if a.bdDockCanRun(&card) || card.canLink() {
		t.Error("Autopilot cannot be routed through a second chat")
	}
}

type bdUIRequest struct {
	path string
	body map[string]any
}

type bdUITest struct {
	t *testing.T
	a *App
	*bdState
	*ui.Tester
	posted   chan func()
	requests chan bdUIRequest
}

// Exercise the real controls on a board with its own remote API. Capturing
// the mutations also catches a hidden second launch or a stale target.
func newBdUITest(t *testing.T, width int, dark bool) *bdUITest {
	t.Helper()
	fxWithLang(t, "en")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	t.Cleanup(a.cancel)
	st := a.bdSt()
	h := &bdUITest{t: t, a: a, bdState: st, posted: make(chan func(), 64), requests: make(chan bdUIRequest, 8)}
	a.post = func(fn func()) { h.posted <- fn }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /remote/api/bots":
			fmt.Fprint(w, `{"bots":[{"id":"off","name":"Disabled"},{"id":"bot1","name":"Ada","slug":"ada","enabled":true}]}`)
		case "GET /remote/api/rooms":
			fmt.Fprint(w, `{"rooms":[{"threadId":"room1","title":"Editorial team","members":[{"name":"Ada","enabled":true}]},{"threadId":"room2","title":"Ops","paused":true},{"threadId":"team","title":"Release","members":[{"name":"Ada","enabled":true}],"goal":{"id":"active","title":"Publish","status":"executing"}}]}`)
		case "GET /remote/api/legion/squads":
			fmt.Fprint(w, `{"squads":[{"id":"squad1","name":"Web","formation":"relay","cwd":"/projects/web"}]}`)
		case "GET /remote/api/boards", "GET /remote/api/boards/b":
			w.WriteHeader(http.StatusServiceUnavailable) // keep the current fixture
			fmt.Fprint(w, `{}`)
		default:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
			}
			h.requests <- bdUIRequest{r.Method + " " + r.URL.Path, body}
			fmt.Fprint(w, `{"card":{"id":"c","boardId":"b","column":"doing","title":"Draft","executor":{"kind":"bot","id":"bot1","name":"Ada"}}}`)
		}
	}))
	t.Cleanup(srv.Close)
	st.be = &herdr.Backend{Base: srv.URL + "/remote", HTTP: srv.Client()}
	st.boardID, st.cardsFor = "b", "b"
	st.boards = []bdBoard{{ID: "b", Name: "Release checklist", Parallel: 2, Agent: "codex"}, {ID: "other", Name: "Other"}}
	p := theme.For(dark)
	h.Tester = ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(p.Background).Children(func() {
			a.bdHeader(c, p)
			w, _ := c.Size()
			a.bdColumns(c, p, w)
			a.bdCardDialog(c, p)
			a.bdLinkDialog(c, p, st)
		})
	}, width, 660)
	h.SetRendering(false)
	return h
}

func (h *bdUITest) settle() {
	h.Frame()
	h.Advance(400 * time.Millisecond)
	h.Frame()
}

func (h *bdUITest) shot(name string) {
	if os.Getenv("HDS_SHOTS") == "" {
		return
	}
	h.SetRendering(true)
	h.Frame()
	bdShot(h.t, h.Tester, "board-"+name)
	h.SetRendering(false)
}

func (h *bdUITest) click(label string) {
	h.t.Helper()
	if err := h.Click(label); err != nil {
		h.t.Fatalf("click %q: %v, labels %v", label, err, h.Texts())
	}
	h.settle()
}

func (h *bdUITest) waitFor(done func() bool) {
	h.t.Helper()
	deadline := time.After(4 * time.Second)
	for !done() {
		select {
		case fn := <-h.posted:
			fn()
		case <-deadline:
			h.t.Fatalf("timeout, labels %v", h.Texts())
		}
	}
	h.settle()
}

func (h *bdUITest) check(path string, body map[string]any) {
	h.t.Helper()
	h.waitFor(func() bool { return h.inflight == 0 })
	select {
	case got := <-h.requests:
		if got.path != path || !reflect.DeepEqual(got.body, body) {
			h.t.Fatalf("got %+v, want %s %+v", got, path, body)
		}
	default:
		h.t.Fatalf("no request for %s, labels %v", path, h.Texts())
	}
}

func TestBdExecutorComposer(t *testing.T) {
	h := newBdUITest(t, 1008, false)
	h.settle()
	h.click("Add card")
	h.Type("Ship documentation")
	h.settle()
	h.shot("composer")
	for _, tc := range []struct{ from, to, pick, name, id string }{
		{"Coding agent", "Bot", "Choose a bot", "Ada", "bot1"},
		{"Bot", "Room", "Choose a room", "Editorial team", "room1"},
		{"Room", "Legion", "Choose a squad", "Web", "squad1"},
	} {
		h.click(tc.from)
		h.click(tc.to)
		h.waitFor(func() bool { return h.addForm.targets != nil && !h.addForm.targets.loading })
		if h.HasText("Advanced") || h.addForm.executor.ready() || bdCanAdd(&h.addForm) {
			t.Fatalf("%s kept the previous configuration: %v", tc.to, h.Texts())
		}
		h.click(tc.pick)
		h.shot("picker-" + tc.id)
		if h.HasText("Disabled") {
			t.Fatal("disabled bot in picker")
		}
		h.click(tc.name)
		if h.addForm.executor.ID != tc.id {
			t.Fatalf("%s target = %+v", tc.to, h.addForm.executor)
		}
	}
	h.shot("squad")
	h.click("Start")
	h.check("POST /remote/api/boards/b/cards/dispatch", map[string]any{"title": "Ship documentation", "column": "doing", "executor": map[string]any{"kind": "squad", "id": "squad1"}})
	if h.adding {
		t.Error("Start left a second draft for the busy squad")
	}
}

func TestBdFormSwitchThumb(t *testing.T) {
	for _, start := range []bool{false, true} {
		t.Run(fmt.Sprintf("on=%t", start), func(t *testing.T) {
			const label = "Keep in To do"
			on, changes := start, 0
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(300).Padding(12).Gap(10).Children(func() {
					if bdFormSwitch(c, theme.Light(), "hold", label, on) {
						on = !on
						changes++
					}
					ui.Button(c, "Next")
				})
			}, 300, 100)
			tt.SetRendering(false)
			settle := func() {
				tt.Frame()
				tt.Advance(400 * time.Millisecond)
				tt.Frame()
			}
			settle()
			row, ok := tt.Find(label)
			if !ok {
				t.Fatal("missing switch")
			}
			// The track is flush right. Its thumb rests half a track
			// height from the left or right edge, depending on the value.
			thumb := row.X + row.W - mgSwitchW + mgSwitchH/2.0
			if start {
				thumb = row.X + row.W - mgSwitchH/2.0
			}
			// The second click hits the track where the thumb used to be.
			want := start
			for i, x := range []float32{thumb, thumb, row.X + 8, row.X + row.W/2} {
				tt.ClickAt(x, row.Y+row.H/2)
				settle()
				want = !want
				if changes != i+1 || on != want {
					t.Fatalf("click %d at x=%.1f, row=%+v: %d changes, on=%t", i+1, x, row, changes, on)
				}
			}
			tt.Key(0, ui.KeySpace)
			settle()
			if changes != 5 || on == start {
				t.Fatal("Space did not toggle the focused row once")
			}
			tt.Key(0, ui.KeyTab)
			if !tt.Focused("Next") {
				t.Fatal("the switch has more than one Tab stop")
			}
		})
	}
}

func TestBdExecutorEditAndHold(t *testing.T) {
	h := newBdUITest(t, 380, true)
	h.cards = []bdCard{{ID: "c", BoardID: "b", Title: "Review outline", Column: "todo", Agent: "codex"}}
	h.settle()
	h.click("Review outline")
	h.click("Coding agent")
	h.click("Bot")
	h.waitFor(func() bool { return h.detForm.targets != nil && !h.detForm.targets.loading })
	h.click("Choose a bot")
	h.click("Ada")
	if h.HasText("Advanced") || h.HasText("Autopilot") {
		t.Fatalf("agent controls on a bot: %v", h.Texts())
	}
	h.click("Keep in To do")
	h.shot("edit")
	h.click("Save")
	h.check("PATCH /remote/api/boards/cards/c/dispatch", map[string]any{"executor": map[string]any{"kind": "bot", "id": "bot1"}, "hold": true})
}

func TestBdExecutorReviewAndRetry(t *testing.T) {
	h := newBdUITest(t, 560, false)
	card := bdCard{ID: "c", BoardID: "b", Title: "Check report", Body: "Verify the scope", Column: "review", Executor: &bdExecutor{Kind: "room", ID: "team", Name: "Editorial team"},
		Execution: &bdExecution{Status: "review", GoalID: "goal", ThreadID: "team", Result: "**Checked** the scope."}}
	h.cards = []bdCard{card}
	h.a.bdOpenCard("c")
	h.settle()
	h.shot("review")
	if h.HasText("Autopilot") || h.HasText("Advanced") || !strings.Contains(strings.Join(h.Texts(), " "), "Checked") {
		t.Fatal(h.Texts())
	}
	h.click("Send back with a note")
	h.Type("Please include dates")
	h.settle()
	h.click("Send back")
	h.check("POST /remote/api/boards/cards/c/send", map[string]any{"text": "Please include dates"})
	h.cards = []bdCard{card}
	h.a.bdOpenCard("c")
	h.settle()
	h.click("Accept")
	h.check("PATCH /remote/api/boards/cards/c", map[string]any{"column": "done"})
	card.Column, card.Execution.Status, card.Execution.Error = "todo", "failed", "Missing member"
	h.cards = []bdCard{card}
	h.a.bdOpenCard("c")
	h.settle()
	h.shot("retry")
	if !h.HasText("Missing member") || h.HasText("Start") || h.HasText("Assign to") {
		t.Fatal(h.Texts())
	}
	h.click("Retry")
	h.check("POST /remote/api/boards/cards/c/run", map[string]any{})
}

func TestBdExecutorLinkPreservesDraft(t *testing.T) {
	h := newBdUITest(t, 440, true)
	h.adding = true
	h.addForm = bdForm{name: "One copy", body: "Task", hold: true, executor: bdExecutor{Kind: "room", ID: "room"}, model: "hidden", agent: "codex", autopilotOn: true}
	link := map[string]any{"operationId": "op"}
	done := func(err error) {
		if err != nil {
			t.Error(err)
		}
	}
	h.a.bdSubmitLink(h.bdState, "", true, link, "Original title", done)
	h.check("POST /remote/api/boards/b/cards/dispatch", map[string]any{"link": link, "title": "One copy", "body": "Task"})
	h.cards = []bdCard{{ID: "c", BoardID: "b", Title: "Old title", Column: "todo"}}
	h.a.bdOpenCard("c")
	h.detForm.name, h.detForm.body, h.detForm.hold = "Renamed", "More context", true
	h.a.bdSubmitLink(h.bdState, "c", false, link, "", done)
	h.check("POST /remote/api/boards/cards/c/link", map[string]any{"operationId": "op", "title": "Renamed", "body": "More context"})
	if len(link) != 1 {
		t.Fatalf("mutated selector: %v", link)
	}
}

func TestBdExecutorTilesAndSchedule(t *testing.T) {
	h := newBdUITest(t, 1100, true)
	h.cards = []bdCard{
		{ID: "agent", BoardID: "b", Title: "Add weekly reminder", Column: "todo", Agent: "codex", Hold: true},
		{ID: "failed", BoardID: "b", Title: "Restore QA environment", Column: "todo", Executor: &bdExecutor{Kind: "squad", ID: "ops", Name: "Platform"}, Execution: &bdExecution{Status: "failed", OperationID: "o", Error: "Workspace is unavailable"}},
		{ID: "bot", BoardID: "b", Title: "Triage customer questions", Column: "doing", Executor: &bdExecutor{Kind: "bot", ID: "b2", Name: "Support engineer"}, Execution: &bdExecution{Status: "running", ThreadID: "thread", RunID: "a"}},
		{ID: "room", BoardID: "b", Title: "Approve launch date", Column: "doing", Executor: &bdExecutor{Kind: "room", ID: "team", Name: "Editorial team"}, Execution: &bdExecution{Status: "waiting", GoalID: "g", ThreadID: "team"}, NeedsYou: true},
		{ID: "squad", BoardID: "b", Title: "Verify search results", Column: "review", Executor: &bdExecutor{Kind: "squad", ID: "search", Name: "Search & recommendations"}, Execution: &bdExecution{Status: "review", Result: "**24 tests passed.** See report for latency and quality metrics.", OperationID: "op", ThreadID: "commander"}},
		{ID: "done", BoardID: "b", Title: "Publish changelog", Column: "done", Executor: &bdExecutor{Kind: "bot", ID: "bot1", Name: "Ada"}, Execution: &bdExecution{Status: "review", Result: "Changelog published.", RunID: "r", ThreadID: "thread"}},
	}
	h.settle()
	h.shot("tiles")
	for _, s := range []string{"Needs you", "Workspace is unavailable", "Working", "On hold", "Bot · Support engineer", "Room · Editorial team", "Changelog published."} {
		if !h.HasText(s) {
			t.Errorf("missing %q: %v", s, h.Texts())
		}
	}
	h.a.settingsTree = map[string]any{}
	h.click("Scheduled tasks")
	if !h.a.settingsOpen || h.a.sw.tab != "cron" {
		t.Error("schedule action did not open the existing Cron manager")
	}
	h.SetSize(375, 620)
	h.settle()
	h.shot("compact")
	for _, label := range []string{"Board", "Runs", "All", "Scheduled tasks", "Board settings"} {
		if r, ok := h.Find(label); !ok || r.X < 0 || r.X+r.W > 375 {
			t.Errorf("%s not reachable: %+v", label, r)
		}
	}
	h.SetSize(1100, 680)
	fxWithLang(t, "zh")
	h.settle()
	h.shot("tiles-zh")
}

func TestBdExecutorPausedTarget(t *testing.T) {
	h := newBdUITest(t, 410, false)
	h.settle()
	h.click("Add card")
	h.Type("Research")
	h.click("Coding agent")
	h.click("Room")
	h.waitFor(func() bool { return h.addForm.targets != nil && !h.addForm.targets.loading })
	h.click("Choose a room")
	h.click("Ops")
	if !h.addForm.blocked() || h.addForm.cardBody(false)["hold"] != true {
		t.Fatal("selecting a paused room would launch it")
	}
	h.shot("paused")
	h.click("Save")
	h.check("POST /remote/api/boards/b/cards/dispatch", map[string]any{"title": "Research", "hold": true, "executor": map[string]any{"kind": "room", "id": "room2"}})
}

func TestBdExecutorOpensNativeConversation(t *testing.T) {
	h := newBdUITest(t, 1024, false)
	for _, tc := range []struct{ kind, route string }{
		{"bot", "exact-run"}, {"room", "exact-room"}, {"squad", "commander"},
	} {
		card := bdCard{ID: "c", BoardID: "b", Column: "doing", Title: "Prepare release",
			Executor:  &bdExecutor{Kind: tc.kind, ID: "target", Name: "Release"},
			Execution: &bdExecution{Status: "running", ThreadID: tc.route}}
		h.cards = []bdCard{card}
		h.settle()
		h.click(bdExecutorLabel(h.bdState, &card))
		if got := h.a.cvRoute(); got != tc.route || h.detail != "" {
			t.Errorf("%s opened %q with details %q, want only %q", tc.kind, got, h.detail, tc.route)
		}
	}
}

func TestBdExecutorMissingTarget(t *testing.T) {
	f := bdForm{name: "Repair", executor: bdExecutor{Kind: "bot", ID: "removed"}, targets: &bdTargetList{}}
	if bdCanAdd(&f) || !f.targetUnavailable() {
		t.Fatal("the refreshed list no longer has this target")
	}
	cd := bdCard{Column: "todo", Executor: &bdExecutor{}, Hold: true}
	if !cd.canLink() || cd.executor().ready() || cd.executor().kind() == "agent" {
		t.Fatal("an invalid local executor must be repaired explicitly")
	}
}

func TestBdExecutorNewestAssignmentWins(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.cancel()
	post := make(chan func(), 8)
	a.post = func(fn func()) { post <- fn }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/old/") {
			fmt.Fprint(w, `{"board":{"id":"b"},"cards":[{"id":"c","boardId":"b","title":"Original","column":"todo","agent":"codex"}]}`)
			return
		}
		fmt.Fprint(w, `{"board":{"id":"b"},"cards":[{"id":"c","boardId":"b","title":"Reassigned","column":"todo","hold":true,"executor":{"kind":"room","id":"team","name":"Release"}}]}`)
	}))
	defer srv.Close()
	st := a.bdSt()
	st.boardID, st.cardsFor = "b", "b"
	st.cards = []bdCard{{ID: "c", BoardID: "b", Title: "Original", Column: "todo", Agent: "codex"}}
	a.bdOpenCard("c")
	st.detForm.body = "Keep my notes"
	fetch := func(prefix string) func() {
		t.Helper()
		st.be = &herdr.Backend{Base: srv.URL + prefix}
		a.bdFetchBoardOf(st)
		select {
		case fn := <-post:
			return fn
		case <-time.After(4 * time.Second):
			t.Fatal("no refresh")
		}
		return nil
	}
	older := fetch("/old")
	newer := fetch("/new")
	newer()
	older()
	cd := st.card("c")
	if cd == nil || cd.executor().ID != "team" || st.detForm.executor.ID != "team" || !st.detForm.hold || st.detForm.name != "Reassigned" {
		t.Fatal("a late snapshot replaced the current room")
	}
	if got := st.cardEdits(cd); !reflect.DeepEqual(got, map[string]any{"body": "Keep my notes"}) {
		t.Fatalf("closing the card would undo the remote assignment: %#v", got)
	}
	st.detForm.executor = bdExecutor{Kind: "bot", ID: "explicit"}
	st.refreshCardForm(cd, cd)
	if st.detForm.executor.ID != "explicit" {
		t.Fatal("an ordinary refresh lost an explicit choice")
	}
	launched := *cd
	launched.Hold, launched.Column, launched.Execution = false, "doing", &bdExecution{Status: "running", ThreadID: "team", GoalID: "g"}
	st.refreshCardForm(cd, &launched)
	if st.detForm.executor.ID != "team" || st.detForm.body != "Keep my notes" {
		t.Fatal("the editor ignored the live execution")
	}
}

func TestBdExecutorBusyTargetShowsExistingCard(t *testing.T) {
	h := newBdUITest(t, 1008, false)
	h.cards = []bdCard{{ID: "already", BoardID: "b", Column: "doing", Title: "Existing task",
		Executor:  &bdExecutor{Kind: "room", ID: "team", Name: "Release"},
		Execution: &bdExecution{Status: "running", ThreadID: "team", GoalID: "active"}}}
	h.settle()
	h.click("Add card")
	h.Type("Next task")
	h.click("Coding agent")
	h.click("Room")
	h.waitFor(func() bool { return h.addForm.targets != nil && !h.addForm.targets.loading })
	h.click("Choose a room")
	h.click("Release")
	h.shot("already-on-board")
	h.click("On this board · Existing task")
	if h.detail != "already" {
		t.Fatal("the current execution did not open its existing card")
	}
	h.click("Close")
	if h.addForm.name != "Next task" || !bdCanAdd(&h.addForm) || h.addForm.cardBody(false)["hold"] != true {
		t.Fatal("opening the existing card lost the new draft")
	}
	h.click("Link")
	h.waitFor(func() bool { return h.link.open && !h.link.loading })
	if h.link.query != "" || h.link.selection().id != "" || !h.HasText("Editorial team") {
		t.Fatalf("a duplicate was suggested or unlinked work hidden: %q, %v", h.link.query, h.Texts())
	}
	h.Key(0, ui.KeyEscape)
	h.settle()
	if !h.adding || h.link.open {
		t.Fatal("Escape should close only the frontmost dialog")
	}
	h.cards = nil
	h.click("Link")
	h.waitFor(func() bool { return h.link.open && !h.link.loading })
	h.shot("suggest-active")
	if h.link.query != "" || h.link.selection().id != "active" || !h.HasText("Editorial team") {
		t.Fatalf("the available active goal should be suggested without filtering the list: %+v", h.link.selection())
	}
	if len(h.requests) != 0 {
		t.Fatal("opening and previewing a link must not dispatch")
	}
}

func TestBdExecutorDockComposer(t *testing.T) {
	h := newBdUITest(t, 300, true)
	p := theme.For(true)
	other := &bdState{host: "remote"}
	h.a.bd.cur = other
	h.Tester = ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(p.Background).Children(func() {
			h.a.bdDockCards(c, p, h.bdState)
		})
	}, 300, 550)
	h.SetRendering(false)
	h.settle()
	h.click("Add card")
	h.Type("Draft from chat")
	h.click("Assign to")
	if h.addForm.name != "Draft from chat" || len(h.requests) > 0 {
		t.Fatal("expansion must preserve text without submitting")
	}
	h.click("Coding agent")
	h.click("Bot")
	h.waitFor(func() bool { return h.addForm.targets != nil && !h.addForm.targets.loading })
	h.click("Choose a bot")
	h.click("Ada")
	h.shot("dock")
	h.click("Start")
	h.check("POST /remote/api/boards/b/cards/dispatch", map[string]any{"title": "Draft from chat", "column": "doing", "executor": map[string]any{"kind": "bot", "id": "bot1"}})
	if h.a.bd.cur != other || other.adding || h.adding {
		t.Fatal("dock changed the board selected on a different computer")
	}
}

func TestBdExecutorFailureDedup(t *testing.T) {
	h := newBdUITest(t, 700, false)
	const reason = "Missing reset instructions"
	h.cards = []bdCard{{ID: "lost", BoardID: "b", Title: "Check login wording", Column: "todo", Error: reason, LastReply: reason,
		Executor:  &bdExecutor{Kind: "squad", ID: "qa", Name: "Quality"},
		Execution: &bdExecution{Status: "failed", OperationID: "o", Error: reason, Result: reason + "\n"}}}
	h.settle()
	if strings.Count(strings.Join(h.Texts(), "|"), reason) != 1 {
		t.Fatalf("duplicate tile: %v", h.Texts())
	}
	h.shot("failure")
	h.click("Check login wording")
	h.shot("failure-detail")
	if h.HasText("Result") || !h.HasText(reason) {
		t.Fatalf("duplicate detail: %v", h.Texts())
	}
	h.cards[0].Execution.Result = "Three other screens passed."
	h.settle()
	if !h.HasText("Result") || !h.HasText(reason) || !strings.Contains(strings.Join(h.Texts(), "|"), "Three other screens passed.") {
		t.Fatalf("a distinct result was lost: %v", h.Texts())
	}
	h.cards[0].Execution.Result = ""
	if h.cards[0].result() != "" {
		t.Error("duplicate lastReply was shown")
	}
}
