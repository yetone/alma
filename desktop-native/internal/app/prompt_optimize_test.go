package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestPromptOptimizeChatFlowAndUndo(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	var gotReq api.PromptOptimizeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/prompt/optimize" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
			Prompt: "Please inspect @[Plan](alma://thread/t9) and list the key edge cases.",
			Model:  "openai:gpt-4o-mini",
		})
	}))
	defer srv.Close()

	a := New()
	a.client = api.NewClient(srv.URL)
	a.current = "th-1"
	a.defaultModel = "openai:gpt-5"
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }

	drain := func() {
		t.Helper()
		select {
		case fn := <-posts:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for async optimize callback")
		}
	}

	// Seed draft with an Alma inline reference chip.
	a.draft["th-1"] = "check @Plan"
	a.cmpRefS().toks["th-1"] = []cmpRefToken{{label: "Plan", uri: "alma://thread/t9", kind: "thread"}}

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		txt := a.draft["th-1"]
		ui.Row(c).Width(400).Height(40).Children(func() {
			a.poAction(c, p, "th-1", "openai:gpt-5", &txt, false)
		})
		a.draft["th-1"] = txt
	}, 420, 80)
	tt.Frame()

	// Click Optimize prompt.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("click optimize: %v", err)
	}
	tt.Frame()
	if !a.poEntry("chat:th-1").loading {
		t.Fatal("expected loading state after click")
	}

	drain()
	tt.Frame()

	if gotReq.Prompt != "check @[Plan](alma://thread/t9)" {
		t.Fatalf("expected materialized prompt sent, got %q", gotReq.Prompt)
	}
	if gotReq.Model != "openai:gpt-5" || gotReq.ThreadID != "th-1" || gotReq.Mode != "chat" {
		t.Fatalf("unexpected request metadata: %+v", gotReq)
	}
	if a.draft["th-1"] != "Please inspect @Plan and list the key edge cases." {
		t.Fatalf("expected unmaterialized optimized draft, got %q", a.draft["th-1"])
	}
	if mat := a.cmpRefMaterialize("th-1", a.draft["th-1"]); !strings.Contains(mat, "@[Plan](alma://thread/t9)") {
		t.Fatalf("reference token lost after optimize: %q", mat)
	}

	// Undo restores the exact original draft & tokens.
	if err := tt.Click("Undo optimization"); err != nil {
		t.Fatalf("click undo: %v", err)
	}
	tt.Frame()
	if a.draft["th-1"] != "check @Plan" {
		t.Fatalf("undo did not restore original draft: %q", a.draft["th-1"])
	}
	if a.poEntry("chat:th-1").undo != nil {
		t.Fatal("undo state should clear after revert")
	}
}

func TestPromptOptimizeRecentOptIn(t *testing.T) {
	a, ts, tt, run := addMenuSeed(t, 1024, 720)
	const draft = "Compare the second one."
	a.draft[ts.id] = draft
	ts.data.Messages = []api.Message{mustMsg("u", "user", "Give me two choices.", 0), mustMsg("a", "assistant", "A or B", 1)}
	requests := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/prompt/optimize" || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		requests <- body
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{Prompt: "Compare option B."})
	}))
	defer srv.Close()
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 128)
	a.post = func(fn func()) { posts <- fn }
	run(100 * time.Millisecond)
	optimize := func(contextual, switchBranch bool) {
		t.Helper()
		if contextual {
			permClick(t, tt, "Add files and more")
			run(300 * time.Millisecond)
			if !switchBranch {
				permShot(t, tt, "optimize-recent")
			}
			permClick(t, tt, "Optimize with recent chat")
		} else {
			permClick(t, tt, "Optimize prompt")
		}
		if switchBranch {
			ts.data.Messages[1] = mustMsg("b", "assistant", "C or D", 1)
		}
		deadline := time.After(3 * time.Second)
		for a.poEntry("chat:t1").loading {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatal("no optimization callback")
			}
		}
		select {
		case body := <-requests:
			var req api.PromptOptimizeRequest
			if json.Unmarshal(body, &req) != nil || req.Prompt != draft || req.ThreadID != ts.id || req.Mode != "chat" || req.Model != "c:m" {
				t.Fatalf("unexpected request: %s", body)
			}
			want := []api.PromptExcerpt{{Role: "user", Text: "Give me two choices."}, {Role: "assistant", Text: "A or B"}}
			if contextual && !slices.Equal(req.Recent, want) || !contextual && strings.Contains(string(body), "recent") {
				t.Fatalf("opt-in %v: %s", contextual, body)
			}
		case <-deadline:
			t.Fatal("no optimization request")
		}
		run(300 * time.Millisecond)
		if !switchBranch {
			if a.draft[ts.id] != "Compare option B." {
				t.Fatal("rewrite did not return to the composer")
			}
			permClick(t, tt, "Undo optimization")
		}
		if a.draft[ts.id] != draft || len(ts.data.Messages) != 2 {
			t.Fatal("draft or thread changed")
		}
	}
	optimize(true, false)
	optimize(false, false)
	optimize(true, true)
}

func TestPromptOptimizeRecentBoundaries(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a, ts := liveApp()
	other := mustMsg("foreign", "user", "other thread", 0)
	other.ThreadID = "t2"
	child := mustMsg("child", "assistant", "subagent", 1)
	child.ParentToolCallID = new("call")
	hidden := mustMsg("hidden", "user", "summary", 2)
	hidden.Message.Metadata = json.RawMessage(`{"isCompactionSummary":true}`)
	u := mustMsg("u", "user", "<quote>file</quote>Check @[Plan](alma://thread/t9)<appshot>secret</appshot><picked-element>element</picked-element>", 3)
	m := mustMsg("a", "assistant", "<think>private</think>B<system-reminder>system</system-reminder>", 4)
	m.Message.Parts = append(m.Message.Parts, api.Part{Type: "tool-Bash", Text: "tool"}, api.Part{Type: "reasoning", Text: "thinking"},
		api.Part{Type: "file", Text: "file"}, api.Part{Type: "text", Text: "private", Raw: json.RawMessage(`{"hidden":true}`)})
	ts.data.Messages = []api.Message{other, child, hidden, u, mustMsg("old", "assistant", "wrong branch", 4), m,
		mustMsg("s", "system", "system", 5), mustMsg("t", "tool", "output", 6), mustMsg("x", "user", "<appshot>unfinished", 7)}
	ts.data.Metadata = json.RawMessage(`{"activePath":["foreign","child","hidden","u","a","s","t","x"]}`)
	want := []api.PromptExcerpt{{Role: "user", Text: "Check @Plan"}, {Role: "assistant", Text: "B"}}
	if got := a.poRecent("t1"); !slices.Equal(got, want) {
		t.Fatalf("unexpected context: %+v", got)
	}
	ts.lastApplied = new(int64(1))
	ts.data.Messages = append(ts.data.Messages, mustMsg("live", "user", "Only offline", 8))
	ts.ledger.MarkLiveWrite("live")
	ts.ledger.AddTombstone("a")
	want[1] = api.PromptExcerpt{Role: "user", Text: "Only offline"}
	if got := a.poRecent("t1"); !slices.Equal(got, want) {
		t.Fatalf("lost a live correction or revived a deleted message: %+v", got)
	}
	ts.data.Metadata = nil
	ts.data.Messages = nil
	for i := range 8 {
		ts.data.Messages = append(ts.data.Messages, mustMsg(itoa(i), "user", strings.Repeat("😀", 600)+itoa(i), i))
	}
	got := a.poRecent("t1")
	if len(got) != 6 || got[0].Text != "…"+strings.Repeat("😀", 598)+"2" || !strings.HasSuffix(got[5].Text, "7") {
		t.Fatalf("incorrect window: %+v", got)
	}
	prev := ux34Sides
	defer func() { ux34Sides = prev }()
	ux34Sides = map[string]*ux34Side{"t1": {Parent: "main", Base: 7}}
	if got := a.poRecent("t1"); len(got) != 1 || !strings.HasSuffix(got[0].Text, "7") {
		t.Fatal("side chat included the parent's copied messages")
	}
	ts.raiseEntryFence()
	if len(a.poRecent("t1")) != 0 || len(a.poRecent("t2")) != 0 {
		t.Fatal("used stale or foreign history")
	}
}

func TestPromptOptimizeCancelAndErrorHandling(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	started := make(chan struct{}, 1)
	shutdown := make(chan struct{})
	var canceled atomic.Bool
	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if failMode.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "No model configured."})
			return
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			canceled.Store(true)
		case <-shutdown:
		}
	}))
	defer func() {
		close(shutdown)
		srv.Close()
	}()

	a := New()
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }
	a.draft["th-2"] = "original draft"

	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		txt := a.draft["th-2"]
		ui.Row(c).Width(400).Height(40).Children(func() {
			a.poAction(c, p, "th-2", "", &txt, false)
		})
		a.draft["th-2"] = txt
	}, 420, 80)
	tt.Frame()

	// Start in-flight request.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("first click: %v", err)
	}
	tt.Frame()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("server never received optimize request")
	}

	// Second click while running cancels cleanly.
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("cancel click: %v", err)
	}
	tt.Frame()
	if a.poEntry("chat:th-2").loading {
		t.Fatal("expected loading=false immediately after cancel click")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !canceled.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatal("HTTP request context was not cancelled on second click")
	}
	if a.draft["th-2"] != "original draft" {
		t.Fatalf("draft corrupted on cancel: %q", a.draft["th-2"])
	}

	// Drain any stale callback if posted.
	for len(posts) > 0 {
		(<-posts)()
	}

	// Error response shows error toast and keeps draft intact.
	failMode.Store(true)
	tt.Frame()
	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("error click: %v", err)
	}
	tt.Frame()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error callback")
	}
	if a.draft["th-2"] != "original draft" {
		t.Fatalf("draft modified on error: %q", a.draft["th-2"])
	}
	if len(a.toasts) == 0 || !strings.Contains(a.toasts[0].title, "No model configured.") {
		t.Fatalf("expected error toast, got %+v", a.toasts)
	}
}

func TestPromptOptimizeHerdrComposerFlow(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	var gotMode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.PromptOptimizeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotMode = req.Mode
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.PromptOptimizeResponse{
			Prompt: "Fix the failing unit test in server-go/internal/promptopt and verify with go test.",
		})
	}))
	defer srv.Close()

	a := New()
	a.client = api.NewClient(srv.URL)
	posts := make(chan func(), 8)
	a.post = func(fn func()) { posts <- fn }

	p := theme.Light()
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{key: "h:p1", sel: &hdcSel{Pane: herdr.ChatPane{ID: "p1"}}}
	d := s.draft(ps.key)
	d.text = "fix test in promptopt"

	tt := ui.NewTester(func(c *ui.Context) {
		a.hdcComposer(c, p, s, ps, herdr.ChatState{})
	}, 600, 300)
	tt.Frame()

	if err := tt.Click("Optimize prompt"); err != nil {
		t.Fatalf("click herdr optimize: %v", err)
	}
	tt.Frame()

	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for herdr optimize callback")
	}
	tt.Frame()

	if gotMode != "herdr" {
		t.Fatalf("expected mode=herdr, got %q", gotMode)
	}
	if !strings.Contains(d.text, "server-go/internal/promptopt") {
		t.Fatalf("herdr draft not updated: %q", d.text)
	}

	if err := tt.Click("Undo optimization"); err != nil {
		t.Fatalf("click herdr undo: %v", err)
	}
	tt.Frame()
	if d.text != "fix test in promptopt" {
		t.Fatalf("herdr undo did not restore draft: %q", d.text)
	}
}
