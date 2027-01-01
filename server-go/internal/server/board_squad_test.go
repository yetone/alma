package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/legion"
)

func boardSquad(t *testing.T, host legion.Host) (boardExecutors, board.ExecutionRequest) {
	t.Helper()
	dir := t.TempDir()
	s := legion.New(legion.Options{
		File: filepath.Join(dir, "legion.json"), Host: host, Tick: time.Hour,
		Git: func(context.Context, string, ...string) (string, error) { return "", nil },
	})
	t.Cleanup(s.Stop)
	in := leadAskObj(t, `{"name":"Design","formation":"cover"}`)
	in.Set("cwd", dir)
	obj, err := s.CreateSquad(in)
	if err != nil {
		t.Fatal(err)
	}
	e := boardExecutors{&Server{legion: s}}
	target, err := e.Resolve(t.Context(), board.Executor{Kind: "squad", ID: "design"})
	if err != nil || target.ID != obj.(*legion.SquadView).ID {
		t.Fatalf("squad %+v %v", target, err)
	}
	return e, board.ExecutionRequest{Target: target, ThreadID: "caller", Task: "Prototype the onboarding flow"}
}

func TestBoardSquad(t *testing.T) {
	ctx := t.Context()
	var calls int
	var brief, commander string
	e, req := boardSquad(t, legion.Host{
		CreateThread: func(context.Context, string, string, string, string) (string, error) {
			calls++
			return fmt.Sprintf("commander-%d", calls), nil
		},
		SendAlma: func(_ context.Context, id, text, _, _ string) (int, any) {
			commander, brief = id, text
			return 200, nil
		},
		Tell: func(context.Context, string, string) (bool, error) { return true, nil },
	})
	s := e.s.legion
	first, err := e.Start(ctx, req)
	if err != nil || first.Status != "running" || first.OperationID == "" || first.ThreadID != "commander-1" ||
		commander != first.ThreadID || !strings.Contains(brief, req.Task) {
		t.Fatalf("did not deploy --new %+v %v", first, err)
	}
	if _, err := e.Start(ctx, req); err == nil || calls != 1 {
		t.Fatal("a second operation was opened in the same squad")
	}
	linked, err := e.Inspect(ctx, board.Execution{Kind: "squad", OperationID: first.OperationID})
	if err != nil || linked != first || calls != 1 {
		t.Fatalf("link %+v %v", linked, err)
	}
	in := leadAskObj(t, `{"text":"Which palette?"}`)
	in.Set("op", first.OperationID)
	ask, err := s.Ask(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Inspect(ctx, first); err != nil || got.Status != "waiting" || got.Result != "Which palette?" {
		t.Fatalf("ask %+v %v", got, err)
	}
	in.Set("ask", ask.(map[string]any)["ask"])
	in.Set("answer", "Use the existing colors")
	if _, err := s.Answer(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Inspect(ctx, first); err != nil || got.Status != "running" {
		t.Fatalf("answered %+v %v", got, err)
	}
	in.Set("paused", true)
	if _, err := s.Pause(in); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Inspect(ctx, first); err != nil || got.Status != "waiting" {
		t.Fatalf("paused %+v %v", got, err)
	}
	in.Set("end", "No approved palette")
	in.Set("lost", true)
	if _, err := s.Debrief(ctx, in); err != nil {
		t.Fatal(err)
	}
	lost, err := e.Inspect(ctx, first)
	if err != nil || lost.Status != "failed" || lost.Error != "No approved palette" {
		t.Fatalf("loss %+v %v", lost, err)
	}
	member := leadAskObj(t, `{"agent":"alma","callsign":"critic"}`)
	member.Set("squad", req.Target.ID)
	if _, err := s.Recruit(member); err != nil {
		t.Fatal(err)
	}
	req.Previous, req.Note = &lost, "Use only the accent color"
	retry, err := e.Start(ctx, req)
	if err != nil || retry.OperationID == first.OperationID || calls != 2 || !strings.Contains(brief, req.Note) {
		t.Fatalf("retry %+v %v", retry, err)
	}
	member.Set("op", retry.OperationID)
	member.Set("text", "Prototype in docs/login.html")
	if _, err := s.Report(member); err != nil {
		t.Fatal(err)
	}
	in = leadAskObj(t, `{"signoff":true}`)
	in.Set("op", retry.OperationID)
	if _, err := s.Debrief(ctx, in); err != nil {
		t.Fatal(err)
	}
	won, err := e.Inspect(ctx, retry)
	if err != nil || won.Status != "review" || !strings.Contains(won.Result, "docs/login.html") || !strings.Contains(won.Result, retry.OperationID) {
		t.Fatalf("debrief %+v %v", won, err)
	}
	if err := e.Approve(ctx, won); err != nil {
		t.Fatal(err)
	}
	if stale, err := e.Inspect(ctx, first); err != nil || stale != lost {
		t.Fatalf("old operation changed %+v %v", stale, err)
	}
}

func TestBoardSquadCommanderPane(t *testing.T) {
	e, req := boardSquad(t, legion.Host{
		StartHerdr: func(_ context.Context, in legion.HerdrStart) (string, error) {
			if in.Agent != "codex" || !strings.Contains(in.Text, "onboarding") {
				t.Fatalf("wrong commander %+v", in)
			}
			return "home/w1:p9", nil
		},
	})
	commander := leadAskObj(t, `{"agent":"codex","callsign":"lead","role":"cmd"}`)
	commander.Set("squad", req.Target.ID)
	if _, err := e.s.legion.Recruit(commander); err != nil {
		t.Fatal(err)
	}
	run, err := e.Start(t.Context(), req)
	if err != nil || run.PaneID != "home/w1:p9" || run.ThreadID != "" || run.OperationID == "" {
		t.Fatalf("commander pane %+v %v", run, err)
	}
}

type boardCommanderHost struct {
	lead.Host
	view *boardCommanderView
}

type boardCommanderView struct {
	lead.Herdr
	pane lead.Pane
}

func (h *boardCommanderHost) Herdr() lead.Herdr  { return h.view }
func (*boardCommanderView) Online() bool         { return true }
func (h *boardCommanderView) Panes() []lead.Pane { return []lead.Pane{h.pane} }

func TestBoardSquadCommanderApproval(t *testing.T) {
	ctx := t.Context()
	view := &boardCommanderView{pane: lead.Pane{ID: "w1:p9", Agent: "codex", AgentStatus: "working"}}
	leads := lead.New(lead.Options{Host: &boardCommanderHost{view: view}, NoHooks: true, File: filepath.Join(t.TempDir(), "leads.json")})
	t.Cleanup(leads.Stop)
	e, req := boardSquad(t, legion.Host{
		StartHerdr: func(context.Context, legion.HerdrStart) (string, error) { return view.pane.ID, nil },
		LeadState:  leads.StateOf,
	})
	e.s.leads = leads
	in := leadAskObj(t, `{"agent":"codex","callsign":"chief","role":"cmd"}`)
	in.Set("squad", req.Target.ID)
	if _, err := e.s.legion.Recruit(in); err != nil {
		t.Fatal(err)
	}
	run, err := e.Start(ctx, req)
	if err != nil || run.Status != "running" || run.PaneID != view.pane.ID {
		t.Fatalf("deploy %+v %v", run, err)
	}
	for _, step := range []struct{ state, kind, want string }{
		{"blocked", "permission", "waiting"},
		{"working", "", "running"},
		{"blocked", "disconnected", "running"},
	} {
		view.pane.AgentStatus, view.pane.BlockedKind = step.state, step.kind
		got, err := e.Inspect(ctx, run)
		if err != nil || got.Status != step.want || got.PaneID != run.PaneID {
			t.Fatalf("%+v: %+v %v", step, got, err)
		}
	}
}

func TestBoardSquadReservesDuringDeploy(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	entered := make(chan struct{})
	resume := make(chan struct{})
	e, req := boardSquad(t, legion.Host{
		CreateThread: func(context.Context, string, string, string, string) (string, error) {
			if calls.Add(1) == 1 {
				close(entered)
				<-resume
			}
			return "lead", nil
		},
		SendAlma: func(context.Context, string, string, string, string) (int, any) { return 503, nil },
	})
	var run board.Execution
	var firstErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		run, firstErr = e.Start(ctx, req)
	}()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("could not begin dispatch: %v", firstErr)
	case <-time.After(2 * time.Second):
		close(resume)
		t.Fatal("no commander")
	}
	in := leadAskObj(t, `{"task":"competing deployment","lead":"alma:other"}`)
	in.Set("squad", req.Target.ID)
	_, err := e.s.legion.Deploy(ctx, in)
	close(resume)
	<-done
	if err == nil || !strings.Contains(err.Error(), "already deploying") {
		t.Fatalf("native deployment bypassed reservation: %v", err)
	}
	// The first turn failed after the operation was persisted. Keep the
	// commander and the stall question, do not attempt another deployment.
	if firstErr != nil || run.Status != "waiting" || run.OperationID == "" || run.ThreadID != "lead" || !strings.Contains(run.Result, "503") {
		t.Fatalf("orphaned commander %+v %v", run, firstErr)
	}
	if got, err := e.Inspect(ctx, run); err != nil || got != run || calls.Load() != 1 {
		t.Fatalf("inspection retried dispatch %+v %v", got, err)
	}
}

func TestBoardSquadExactTarget(t *testing.T) {
	e, req := boardSquad(t, legion.Host{})
	in := leadAskObj(t, `{"name":"DESIGN"}`)
	in.Set("cwd", t.TempDir())
	if _, err := e.s.legion.CreateSquad(in); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Resolve(t.Context(), board.Executor{Kind: "squad", ID: "Design"}); err == nil {
		t.Fatal("ambiguous squad")
	}
	if got, err := e.Resolve(t.Context(), req.Target); err != nil || got != req.Target {
		t.Fatalf("exact target %+v %v", got, err)
	}
	if _, err := e.Inspect(t.Context(), board.Execution{Kind: "squad", OperationID: "gone"}); err == nil {
		t.Fatal("linked missing operation")
	}
	if got, err := e.Inspect(t.Context(), board.Execution{Kind: "squad", OperationID: "gone", Status: "running"}); err != nil || got.Status != "failed" || got.Error == "" {
		t.Fatalf("missing operation monitored forever: %+v %v", got, err)
	}
}
