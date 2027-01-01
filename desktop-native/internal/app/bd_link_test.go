package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestBdLinkNativeRecords(t *testing.T) {
	fxWithLang(t, "en")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.RequestURI {
		case "GET /remote/api/personal/runs?limit=100":
			fmt.Fprint(w, `{"runs":[{"id":"run","botId":"b","title":"Ship it","status":"done"},
				{"id":"personal"},{"id":"room","botId":"b","roomThreadId":"room"},{"id":"goal","botId":"b","goalTaskId":"t"}]}`)
		case "GET /remote/api/bots":
			fmt.Fprint(w, `{"bots":[{"id":"b","enabled":true,"name":"Ada","dmThreadId":"dm","slug":"ada"}]}`)
		case "GET /remote/api/rooms":
			fmt.Fprint(w, `{"rooms":[{"threadId":"r","title":"Review","goal":{"id":"g","title":"Launch","status":"executing",
				"tasks":[{"id":"t","title":"Test","status":"done"}]}},{"threadId":"r2","title":"Team"},
				{"threadId":"r3","goal":{"id":"g3","title":"Finished","status":"done"}}]}`)
		case "GET /remote/api/legion/ops":
			fmt.Fprint(w, `{"ops":[{"id":"op","squadId":"s","task":"Write\nrelease notes","state":"active"}]}`)
		case "GET /remote/api/legion/squads":
			fmt.Fprint(w, `{"squads":[{"id":"s","name":"Core","cwd":"/tmp/alma"}]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.RequestURI)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := New()
	defer a.cancel()
	st := &bdState{be: &herdr.Backend{Base: srv.URL + "/remote"}}
	for kind, want := range map[string]string{
		"bot": "runId:run threadId:dm", "room": "goalId:g taskId:t roomId:r2 roomId:r3 goalId:g3", "squad": "operationId:op",
	} {
		rows, err := a.bdFetchLinks(st, kind)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range rows {
			got = append(got, item.field+":"+item.id)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("%s records = %+v", kind, rows)
		}
		if kind == "bot" && rows[0].detail != "Ada" || kind == "squad" && (!strings.Contains(rows[0].detail, "Core") || rows[0].title != "Write release notes") {
			t.Errorf("missing record details: %+v", rows)
		}
	}
}

func TestBdLinkSearchOmitsDuplicates(t *testing.T) {
	rows := bdLinkPanes(herdr.Snapshot{
		Tabs: []herdr.Tab{{ID: "t"}},
		Panes: []herdr.Pane{
			{ID: "p1", TabID: "t", Agent: "codex", LastActive: 1},
			{ID: "p2", TabID: "t", Agent: "claude", LastActive: 2},
			{ID: "shell", TabID: "t", LastActive: 3},
		},
	})
	if len(rows) != 2 || rows[0].id != "p2" || rows[1].id != "p1" {
		t.Fatalf("agent panes: %+v", rows)
	}
	st := &bdState{cards: []bdCard{
		{Chat: &bdChat{PaneID: "p1"}},
		{Execution: &bdExecution{PaneID: "p2", OperationID: "op"}},
		{Execution: &bdExecution{TaskID: "t", GoalID: "g"}},
		{Execution: &bdExecution{RunID: "r"}},
	}}
	st.link.items = append(rows, bdLinkItem{field: "operationId", id: "op"}, bdLinkItem{field: "taskId", id: "t"},
		bdLinkItem{field: "goalId", id: "g", detail: "Review"}, bdLinkItem{field: "goalId", id: "g"}, bdLinkItem{field: "runId", id: "r"})
	for _, search := range []string{"", "review", " G "} {
		st.link.query = search
		if got := st.bdLinkMatches(); len(got) != 1 || got[0].id != "g" {
			t.Errorf("results for %q: %+v", search, got)
		}
	}
}

func TestBdLinkDuplicateOpensOwnerAndKeepsDraft(t *testing.T) {
	fxWithLang(t, "zh")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	a := New()
	defer a.cancel()
	st := a.bdSt()
	st.boardID, st.cardsFor = "b", "b"
	st.cards = []bdCard{{ID: "c_1", BoardID: "b", Column: "doing", Title: "产品调研", Execution: &bdExecution{GoalID: "g"}}}
	st.adding, st.addForm.name = true, "下个任务"
	f := &st.link
	*f = bdLinkState{open: true, draft: true, boardID: "b", kind: "room", list: &ui.ListState{}, items: []bdLinkItem{{field: "goalId", id: "g"}}}
	p := theme.For(false)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).FillWidth().FillHeight().Background(p.Background).Children(func() { a.bdLinkDialog(c, p, st) })
	}, 390, 580)
	settle := func() { tt.Frame(); tt.Advance(400 * time.Millisecond); tt.Frame() }
	settle()
	if !tt.HasText("最近的任务都已关联到当前看板。") {
		t.Fatalf("already tracked: %v", tt.Texts())
	}
	f.manual, f.field, f.id = true, "roomId", "r"
	fail := func(status int, code, card string) {
		body := map[string]any{"error": map[string]any{"message": "raw server message", "code": code, "cardId": card}}
		f.linkFailed(bdErr(herdr.Response{Status: status, JSON: body}, nil))
		settle()
	}
	fail(409, "execution_conflict", "c_other")
	if !tt.HasText("此任务已关联到卡片 c_other。") {
		t.Fatalf("another board: %v", tt.Texts())
	}
	fail(404, "not_found", "")
	if !tt.HasText("找不到这项任务。请核对 ID 或刷新列表。") {
		t.Fatalf("missing id: %v", tt.Texts())
	}
	fail(409, "execution_conflict", "c_1")
	if err := tt.Click("已在当前看板 · 产品调研"); err != nil {
		t.Fatalf("open original: %v, %v", err, tt.Texts())
	}
	settle()
	if f.open || st.detail != "c_1" || !st.adding || st.addForm.name != "下个任务" || len(st.cards) != 1 {
		t.Fatalf("open=%v, detail=%q, draft=%q, cards=%v", f.open, st.detail, st.addForm.name, st.cards)
	}
}

func TestBdLinkDialog(t *testing.T) {
	fxWithLang(t, "en")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/boards/b/cards/dispatch":
			var body map[string]any
			want := map[string]any{"link": map[string]any{"paneId": "p6"}, "title": "Fix typo 6"}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(body, want) {
				t.Errorf("link body = %+v, %v", body, err)
			}
			fmt.Fprint(w, `{"card":{"id":"linked","boardId":"b","column":"doing","chat":{"paneId":"p6"}}}`)
		case "GET /api/boards", "GET /api/boards/b":
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := New()
	defer a.cancel()
	posted := make(chan func(), 16)
	a.post = func(fn func()) { posted <- fn }
	st := a.bdSt()
	st.boardID, st.cardsFor = "b", "b"
	st.be = &herdr.Backend{Base: srv.URL}
	a.bdOpenLink(st, "agent", "", false)
	for i := range 12 {
		st.link.items = append(st.link.items, bdLinkItem{"paneId", fmt.Sprintf("p%d", i), fmt.Sprintf("Fix typo %d", i), "Codex · ~/dev/alma", "Working"})
	}
	p := theme.For(true)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).FillWidth().FillHeight().Background(p.Background).Children(func() { a.bdLinkDialog(c, p, st) })
	}, 380, 560)
	settle := func() { tt.Frame(); tt.Advance(400 * time.Millisecond); tt.Frame() }
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; %v", label, err, tt.Texts())
		}
		settle()
	}
	settle()
	bdShot(t, tt, "bd-link")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	if st.link.selection().id != "p1" {
		t.Fatalf("keyboard selected %+v", st.link.selection())
	}
	click("Fix typo 0")
	if st.link.selection().id != "p0" {
		t.Fatalf("selected %+v", st.link.selection())
	}
	click("Search by title or ID")
	tt.Type("zz")
	settle()
	if st.link.selection().id != "" || !tt.HasText("No matches") {
		t.Fatalf("search retained hidden selection: %+v, %v", st.link.selection(), tt.Texts())
	}
	click("Enter ID")
	tt.Type(" p6 ")
	settle()
	bdShot(t, tt, "bd-link-id")
	if st.link.selection().id != "p6" {
		t.Fatalf("manual selection = %+v", st.link.selection())
	}
	click("Recent")
	st.link.query = "6"
	settle()
	click("Fix typo 6")
	bdShot(t, tt, "bd-link-selected")
	click("Link")
	if !st.link.busy {
		t.Fatal("link was never submitted")
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("link did not complete")
	}
	if st.link.open || st.card("linked") == nil {
		t.Fatalf("link did not land: %q, cards=%+v", st.link.err, st.cards)
	}
}
