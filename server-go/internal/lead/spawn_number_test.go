package lead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	spawnNumberParentID      = "number-parent"
	spawnNumberParentRef     = "alma:" + spawnNumberParentID
	spawnNumberParentTitle   = "Parent coordinator"
	spawnNumberParentProject = "parent-project"
	spawnNumberTitleA        = "Review A (#1)"
	spawnNumberTitleB        = "Review B (#2)"
	spawnNumberBriefA        = "Check example #1.\nKeep #2 as a comparison."
	spawnNumberBriefB        = "Check example #2.\nKeep #1 as a comparison."
	spawnNumberTimeout       = 5 * time.Second
)

type spawnNumberCreation struct {
	leadParentID                string
	preserveNoProject, isolated bool
}

type spawnNumberHost struct {
	*fake
	before  func(context.Context, string, string) error
	created map[string]spawnNumberCreation // by ref, guarded by fake.mu
	calls   atomic.Int32                   // Count SendAlma attempts even when the thread ID is invalid.
}

func (f *spawnNumberHost) CreateLeadThread(ctx context.Context, title, projectID, model, effort, leadParentID string, preserveNoProject, isolated bool) (string, error) {
	if err := f.before(ctx, "create", title); err != nil {
		return "", err
	}
	id, err := f.fake.CreateThread(ctx, title, projectID, model, effort)
	if err == nil {
		f.mu.Lock()
		f.created[AlmaRef(id)] = spawnNumberCreation{leadParentID, preserveNoProject, isolated}
		f.mu.Unlock()
	}
	return id, err
}

func (f *spawnNumberHost) SendAlma(ctx context.Context, id, text, from, model, effort string) (int, any) {
	f.calls.Add(1)
	thread := f.Thread(ctx, id)
	if thread == nil || f.before(ctx, "send", thread.Title) != nil {
		return 500, nil
	}
	return f.fake.SendAlma(ctx, id, text, from, model, effort)
}

func newSpawnNumberService(t *testing.T, before func(context.Context, string, string) error) (*Service, *spawnNumberHost, string) {
	t.Helper()
	f := &spawnNumberHost{fake: newFake(), before: before, created: make(map[string]spawnNumberCreation)}
	f.threads[spawnNumberParentID] = &fakeThread{title: spawnNumberParentTitle, projectID: spawnNumberParentProject, state: "idle"}
	file := filepath.Join(t.TempDir(), "leads.json")
	svc := New(Options{File: file, Host: f, NoHooks: true})
	// Persist an empty parent so the failed-create case can inspect the file immediately.
	start := jsonx.NewObject()
	start.Set("ref", spawnNumberParentRef)
	if _, err := svc.StartLead(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	return svc, f, file
}

func spawnNumberRequest(title, brief string, isolated bool) *jsonx.Object {
	b := jsonx.NewObject()
	b.Set("lead", spawnNumberParentRef)
	b.Set("agent", "alma")
	b.Set("title", title)
	b.Set("brief", brief)
	b.Set("isolated", isolated)
	return b
}

type spawnNumberChild struct {
	Ref      string `json:"ref"`
	N        int    `json:"n"`
	Title    string `json:"title"`
	Brief    string `json:"brief"`
	Isolated bool   `json:"isolated"`
}

func readSpawnNumberChildren(t *testing.T, file string) []spawnNumberChild {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var store struct {
		Leads map[string]struct {
			Children []spawnNumberChild `json:"children"`
		} `json:"leads"`
	}
	if err := json.Unmarshal(data, &store); err != nil {
		t.Fatal(err)
	}
	parent, ok := store.Leads[spawnNumberParentRef]
	if !ok || parent.Children == nil {
		t.Fatalf("missing children array for %s in %s", spawnNumberParentRef, data)
	}
	return parent.Children
}

type spawnNumberResult struct {
	view *jsonx.Object
	err  error
}

func startNumberSpawn(t *testing.T, ctx context.Context, svc *Service, req *jsonx.Object) <-chan spawnNumberResult {
	t.Helper()
	done := make(chan spawnNumberResult, 1)
	go func() {
		defer close(done)
		view, err := svc.Spawn(ctx, req)
		done <- spawnNumberResult{view, err}
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(spawnNumberTimeout):
			t.Error("spawn did not exit after cleanup")
		}
	})
	return done
}

func awaitNumberSpawn(t *testing.T, ctx context.Context, done <-chan spawnNumberResult, wantErr error) *jsonx.Object {
	t.Helper()
	select {
	case r := <-done:
		if !errors.Is(r.err, wantErr) || (r.view == nil) != (wantErr != nil) {
			t.Fatalf("spawn returned view=%v, err=%v, want err=%v", r.view, r.err, wantErr)
		}
		return r.view
	case <-ctx.Done():
		t.Fatalf("waiting for spawn: %v", ctx.Err())
		return nil
	}
}

func TestSpawnBriefNumber(t *testing.T) {
	for _, mode := range []struct {
		name, block string
		isolated    bool
	}{
		{"ordinary", "create", false},
		{"isolated", "create", true},
		{"ordinary-send", "send", false},
		{"isolated-send", "send", true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			aEntered := make(chan struct{})
			aRelease := make(chan struct{})
			releaseA := sync.OnceFunc(func() { close(aRelease) })
			defer releaseA()
			ctx, cancel := context.WithTimeout(t.Context(), spawnNumberTimeout)
			defer cancel()
			svc, f, file := newSpawnNumberService(t, func(ctx context.Context, stage, title string) error {
				if stage == mode.block && title == spawnNumberTitleA {
					close(aEntered)
					select {
					case <-aRelease:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			})

			spawn := func(title, brief string) <-chan spawnNumberResult {
				return startNumberSpawn(t, ctx, svc, spawnNumberRequest(title, brief, mode.isolated))
			}
			aDone := spawn(spawnNumberTitleA, spawnNumberBriefA)
			select {
			case <-aEntered:
			case r := <-aDone:
				t.Fatalf("A returned before blocking in %s: view=%v, err=%v", mode.block, r.view, r.err)
			case <-ctx.Done():
				t.Fatalf("waiting for A to enter %s: %v", mode.block, ctx.Err())
			}
			b := awaitNumberSpawn(t, ctx, spawn(spawnNumberTitleB, spawnNumberBriefB), nil)
			releaseA()
			a := awaitNumberSpawn(t, ctx, aDone, nil)

			checks := []struct {
				view         *jsonx.Object
				title, brief string
				n            int
			}{
				{b, spawnNumberTitleB, spawnNumberBriefB, 1},
				{a, spawnNumberTitleA, spawnNumberBriefA, 2},
			}
			if mode.block == "send" {
				// A already has its number when it enters SendAlma.
				checks[0].n, checks[1].n = 2, 1
			}
			children := readSpawnNumberChildren(t, file)
			if len(children) != len(checks) || len(f.sent) != len(checks) {
				t.Fatalf("got %d persisted children and %d sends, want %d each", len(children), len(f.sent), len(checks))
			}
			seen := make(map[string]bool)
			for _, c := range checks {
				ref, _ := c.view.Val("ref").(string)
				p := ParseRef(ref)
				if p == nil || p.Kind != "alma" || seen[ref] {
					t.Fatalf("spawn %q returned invalid or duplicate ref %q", c.title, ref)
				}
				seen[ref] = true
				if c.view.Val("n") != c.n || c.view.Val("title") != c.title || (c.view.Val("isolated") == true) != mode.isolated {
					t.Errorf("spawn %s view = %s, want #%d %q, isolated=%t", ref, js(c.view), c.n, c.title, mode.isolated)
				}
				want := spawnNumberChild{Ref: ref, N: c.n, Title: c.title, Brief: c.brief, Isolated: mode.isolated}
				assertSpawnNumberOnDisk(t, children, want)
				assertSpawnNumberSend(t, ctx, f, p.ThreadID, want)
			}
		})
	}
}

func assertSpawnNumberOnDisk(t *testing.T, children []spawnNumberChild, want spawnNumberChild) {
	t.Helper()
	var count int
	for _, child := range children {
		if child.Ref == want.Ref {
			count++
			if child != want {
				t.Errorf("persisted %s = %+v, want %+v", want.Ref, child, want)
			}
		}
	}
	if count != 1 {
		t.Errorf("persisted records for %s = %d, want 1", want.Ref, count)
	}
}

func assertSpawnNumberSend(t *testing.T, ctx context.Context, f *spawnNumberHost, id string, child spawnNumberChild) {
	t.Helper()
	wantCreation := spawnNumberCreation{spawnNumberParentID, child.Isolated, child.Isolated}
	if got, ok := f.created[child.Ref]; !ok || got != wantCreation {
		t.Errorf("CreateLeadThread for %s = %+v (found=%t), want %+v", child.Ref, got, ok, wantCreation)
	}
	const decision = "If you need a decision only the user can make, end with the question, its options and what each one leads to, and stop."
	const ordinary = "Do this piece as scoped, and check it before you call it done. End with a short report — the lead reads your last reply: what you changed (files, branch, commits, pull request); what you checked, as each command or step you ran and what it showed; what you did not check, and why; anything left open. The lead sends back a report that does not say what was checked. "
	const blind = "Work strictly from the prompt and materials provided in this conversation. " +
		"Do NOT look up past conversations, memories, user background, or external project context. " +
		"When finished, end with a concise report of your findings, your reasoning, what each finding rests on (the passage, the figure, the calculation), and any caveats — the coordinator reads your last reply. "
	header := fmt.Sprintf("You are thread #%d (%q) of the lead %q (%s). ", child.N, child.Title, spawnNumberParentTitle, spawnNumberParentRef)
	instructions, from, project := ordinary, spawnNumberParentID, spawnNumberParentProject
	if child.Isolated {
		header = fmt.Sprintf("You are an isolated blind-review thread (#%d: %q). ", child.N, child.Title)
		instructions, from, project = blind, "", ""
	}
	want := sentAlma{threadID: id, text: child.Brief + "\n\n---\n" + header + instructions + decision, from: from}
	var count int
	for _, send := range f.sent {
		if send.threadID == id {
			count++
			if send != want {
				t.Errorf("SendAlma for %s (want #%d) got from=%q text=%q\nwant from=%q text=%q", child.Ref, child.N, send.from, send.text, want.from, want.text)
			}
		}
	}
	if count != 1 {
		t.Errorf("SendAlma calls for %s = %d, want 1", child.Ref, count)
	}
	if thread := f.Thread(ctx, id); thread == nil || thread.ProjectID != project {
		t.Errorf("created thread for %s = %+v, want project %q", child.Ref, thread, project)
	}
}

func TestSpawnBriefNumberCreateFailure(t *testing.T) {
	createErr := errors.New("injected thread creation failure")
	svc, f, file := newSpawnNumberService(t, func(_ context.Context, stage, title string) error {
		if stage == "create" && title == spawnNumberTitleA {
			return createErr
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), spawnNumberTimeout)
	defer cancel()
	spawn := func(title, brief string, wantErr error) *jsonx.Object {
		done := startNumberSpawn(t, ctx, svc, spawnNumberRequest(title, brief, false))
		return awaitNumberSpawn(t, ctx, done, wantErr)
	}
	spawn(spawnNumberTitleA, spawnNumberBriefA, createErr)
	if got := f.calls.Load(); got != 0 {
		t.Fatalf("SendAlma calls after failed create = %d, want 0", got)
	}
	if children := readSpawnNumberChildren(t, file); len(children) != 0 || len(f.sent) != 0 {
		t.Fatalf("after failed create got %d persisted children and %d sends, want zero each", len(children), len(f.sent))
	}

	view := spawn(spawnNumberTitleB, spawnNumberBriefB, nil)
	ref, _ := view.Val("ref").(string)
	p := ParseRef(ref)
	if p == nil || p.Kind != "alma" || view.Val("n") != 1 || view.Val("title") != spawnNumberTitleB {
		t.Fatalf("spawn after failed create = %s, want Alma ref for #1 %q", js(view), spawnNumberTitleB)
	}
	children := readSpawnNumberChildren(t, file)
	if len(children) != 1 || len(f.sent) != 1 {
		t.Fatalf("after successful create got %d persisted children and %d sends, want one each", len(children), len(f.sent))
	}
	want := spawnNumberChild{Ref: ref, N: 1, Title: spawnNumberTitleB, Brief: spawnNumberBriefB}
	assertSpawnNumberOnDisk(t, children, want)
	assertSpawnNumberSend(t, ctx, f, p.ThreadID, want)
}
