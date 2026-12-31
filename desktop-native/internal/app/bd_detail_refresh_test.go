package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Open the old card. Mutations and subsequent board reads return the
// same saved card, as when a start fails after the edits were accepted.
func bdDetailFixture(t *testing.T, before, saved bdCard) *bdUITest {
	t.Helper()
	h := newBdUITest(t, 1008, false)
	board := h.boards[0]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			switch r.URL.Path {
			case "/api/rooms":
				fmt.Fprint(w, `{"rooms":[{"threadId":"room","title":"News","members":[{"name":"Ada","enabled":true}]}]}`)
			case "/api/boards":
				json.NewEncoder(w).Encode(map[string]any{"boards": []bdBoard{board}})
			case "/api/boards/b":
				json.NewEncoder(w).Encode(map[string]any{"board": board, "cards": []bdCard{saved}})
			default:
				http.NotFound(w, r)
			}
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		h.requests <- bdUIRequest{r.Method + " " + r.URL.Path, body}
		if r.URL.Path == "/api/boards/cards/c/run/start" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"a project folder is required for autopilot verification"}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"card": saved, "error": saved.Error})
	}))
	t.Cleanup(srv.Close)
	h.be.Base, h.be.HTTP = srv.URL, srv.Client()
	h.cards = []bdCard{before}
	h.a.bdOpenCard(before.ID)
	h.settle()
	return h
}

func (h *bdUITest) closeUneditedDetail() {
	h.t.Helper()
	if h.detail != "c" {
		h.t.Fatal("the card closed before Escape")
	}
	h.Key(0, ui.KeyEscape)
	h.settle()
	h.waitFor(func() bool { return h.inflight == 0 })
	select {
	case req := <-h.requests:
		h.t.Fatalf("Escape wrote stale fields: %s %v", req.path, req.body)
	default:
	}
	if h.detail != "" {
		h.t.Fatal("Escape did not close the card")
	}
}

func TestBdAutopilotFailureKeepsEditedCardOnHold(t *testing.T) {
	before := bdCard{ID: "c", BoardID: "b", Column: "todo", Title: "Task"}
	saved := before
	saved.Title, saved.Hold = "Updated", true
	h := bdDetailFixture(t, before, saved)
	h.detForm.name = saved.Title
	h.click("Autopilot")
	h.waitFor(func() bool { return h.acting == "" && h.runActing == "" && h.appliedSeq == h.seq })
	h.check("PATCH /api/boards/cards/c/dispatch", map[string]any{"title": "Updated", "hold": true})
	h.check("POST /api/boards/cards/c/run/start", map[string]any{})
	if !h.detForm.hold {
		t.Fatal("the failed Autopilot attempt would fall back to auto-run")
	}
	h.closeUneditedDetail()
}

func TestBdStartFailureDoesNotRestoreHold(t *testing.T) {
	for _, kind := range []string{"agent", "room", "draft hold"} {
		t.Run(kind, func(t *testing.T) {
			before := bdCard{ID: "c", BoardID: "b", Column: "todo", Title: "Task", Hold: kind != "draft hold"}
			if kind == "room" {
				before.Executor = &bdExecutor{Kind: "room", ID: "room", Name: "News"}
			}
			saved := before
			saved.Hold, saved.Error = false, "herdr is not running"
			if kind == "room" {
				saved.Error = "Room unavailable"
				saved.Execution = &bdExecution{bdExecutor: *saved.Executor, Status: "failed", Error: saved.Error}
			}
			h := bdDetailFixture(t, before, saved)
			if kind == "room" {
				h.waitFor(func() bool { return h.detForm.targets != nil && !h.detForm.targets.loading })
			}
			if kind == "draft hold" {
				h.click("Keep in To do")
			}
			h.click("Start")
			h.waitFor(func() bool { return h.acting == "" && h.appliedSeq == h.seq })
			h.check("PATCH /api/boards/cards/c", map[string]any{"column": "doing"})
			if h.detForm.hold || !h.HasText("Retry") || !h.HasText(saved.Error) {
				t.Fatalf("failed launch: %q", h.Texts())
			}
			h.closeUneditedDetail()
		})
	}
}

func TestBdRefreshAgentSettingsWhileOpen(t *testing.T) {
	before := bdCard{ID: "c", BoardID: "b", Column: "todo", Title: "Task", Agent: "pi", Model: "old", Cwd: "/old"}
	saved := before
	saved.Agent, saved.Model, saved.ReasoningEffort = "codex", "new", "high"
	saved.Cwd, saved.Workspace, saved.SpaceDir = "", "Work", "/new"
	saved.WorktreeMode, saved.WorktreeBase = "new", "origin/main"
	saved.Verify = &bdVerifySpec{Command: "make test", TimeoutSec: 120, FrozenPaths: []string{"docs"}}
	saved.Autopilot = &bdAutopilotPolicy{Enabled: true, MaxAttempts: 7, RotateAccounts: true}
	h := bdDetailFixture(t, before, saved)
	h.a.bdFetchBoardOf(h.bdState)
	h.waitFor(func() bool { return h.appliedSeq == h.seq })
	if f := &h.detForm; f.agent != saved.Agent || f.verifyCmd != saved.Verify.Command || !f.autopilotOn || f.maxAttempts != "7" {
		t.Fatalf("stale agent settings: %+v", f)
	}
	h.closeUneditedDetail()
}

func TestBdRefreshPreservesLocalEdits(t *testing.T) {
	before := bdCard{ID: "c", BoardID: "b", Column: "todo", Title: "Task", Cwd: "/old", Agent: "pi", Model: "old"}
	saved := before
	saved.Cwd, saved.Agent, saved.Model, saved.Hold = "/new", "codex", "new", true
	h := bdDetailFixture(t, before, saved)
	h.detForm.body, h.detForm.model = "My note", "My model"
	h.a.bdFetchBoardOf(h.bdState)
	h.waitFor(func() bool { return h.appliedSeq == h.seq })
	h.Key(0, ui.KeyEscape)
	h.settle()
	h.check("PATCH /api/boards/cards/c", map[string]any{"body": "My note", "model": "My model"})
}
