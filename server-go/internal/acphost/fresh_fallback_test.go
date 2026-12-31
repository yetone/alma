package acphost

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// TestACPSessionFreshAndParkedFallback verifies ACPSessionFresh across the real
// acphost.Model() -> DoStream() -> ReapIdle() -> Model() lifecycle with a fake
// in-process ACP agent:
//   - cold start stays fresh even after Model() opened the session, then flips
//     to non-fresh after the first prompt;
//   - reused live session is non-fresh;
//   - parked session accepted by session/load is non-fresh (no replay);
//   - parked session rejected by session/load falls back to session/new and
//     reports fresh=true so the fallback turn sends thin handoff, then flips
//     non-fresh after its prompt.
func TestACPSessionFreshAndParkedFallback(t *testing.T) {
	var (
		mu         sync.Mutex
		rejectLoad bool
		newCount   int
		loadCalls  int
	)
	spawn := func(command string, args []string, cwd string, env []string, stderr io.Writer) (*acp.AgentProcess, error) {
		toR, toW := io.Pipe()
		fromR, fromW := io.Pipe()
		ready := make(chan struct{})
		conn := acp.NewConnection(toR, fromW, func(ctx context.Context, method string, params any) (any, error) {
			<-ready
			switch method {
			case acp.MethodInitialize:
				return jsjson.Obj(
					"protocolVersion", 1,
					"agentCapabilities", jsjson.Obj("loadSession", true),
					"authMethods", []any{},
				), nil
			case acp.MethodSessionNew:
				mu.Lock()
				newCount++
				id := fmt.Sprintf("dsh-sess-%d", newCount)
				mu.Unlock()
				return jsjson.Obj("sessionId", id), nil
			case acp.MethodSessionLoad:
				mu.Lock()
				loadCalls++
				rej := rejectLoad
				mu.Unlock()
				if rej {
					return nil, &acp.RequestError{Code: -32002, Message: "session not found"}
				}
				return jsjson.NewObject(), nil
			case acp.MethodSessionPrompt:
				return jsjson.Obj("stopReason", "end_turn"), nil
			}
			return jsjson.NewObject(), nil
		}, func(context.Context, string, any) error { return nil })
		_ = conn
		close(ready)
		var once sync.Once
		return &acp.AgentProcess{
			Stdout: fromR,
			Stdin:  toW,
			Kill: func() error {
				once.Do(func() { toR.Close(); fromW.Close() })
				return nil
			},
		}, nil
	}

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	h := New(Deps{
		Hooks:   &fakeHooks{},
		DB:      func() *sql.DB { return nil },
		APIPort: "23001",
		Spawn:   spawn,
		Stderr:  io.Discard,
		Log:     func(string, ...any) {},
		Manager: acpsession.ManagerDeps{
			Now:                 getNow,
			Dispose:             func(*acpsession.Session, bool) {},
			ClaudeExecutableEnv: func(string, []string, map[string]*string) map[string]string { return nil },
			ListProcesses:       func() []acpsession.ProcessInfo { return nil },
			KillTurnCommands:    func(acpsession.TurnCommandPlan) int { return 0 },
			WriteTurnState:      func(string, acpsession.TurnState) {},
			RemoveTurnFile:      func(string) {},
			TurnDir:             filepath.Join(t.TempDir(), "turns"),
			CancelGrace:         10 * time.Millisecond,
			DisableAutoReaper:   true,
		},
	})
	t.Cleanup(h.CleanupAll)

	prep := &nodebridge.TurnPrepareResponse{
		ThreadID:   "th-dsh",
		ProviderID: "prov-dsh",
		ModelID:    "example-1m/test-model",
		ACP: &nodebridge.TurnACP{
			AcpCommand: "dsh",
			Config:     nodebridge.TurnACPConfig{Command: "dsh", Args: []string{"--profile", "acp"}, Cwd: t.TempDir()},
		},
	}

	runPrompt := func(m provider.LanguageModel) {
		t.Helper()
		res, err := m.DoStream(context.Background(), provider.CallOptions{
			Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hello"}}}},
		})
		if err != nil {
			t.Fatalf("DoStream: %v", err)
		}
		for range res.Stream {
		}
	}

	// 1) Cold start: fresh before AND after Model() (before first prompt).
	if !h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh before first Model()")
	}
	m1, err := h.Model(context.Background(), prep, nil)
	if err != nil {
		t.Fatalf("cold Model(): %v", err)
	}
	if !h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=true after cold Model() so runner sends thin handoff")
	}
	runPrompt(m1)
	if h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=false after first prompt")
	}

	// 2) Reused session: stays non-fresh.
	if _, err := h.Model(context.Background(), prep, nil); err != nil {
		t.Fatalf("reuse Model(): %v", err)
	}
	if h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=false for reused session")
	}

	// 3) Reap parks dsh-sess-1; next Model() resumes via session/load -> non-fresh.
	advance(acpsession.AcpDshIdleTTL + time.Minute)
	if reaped := h.Manager().ReapIdle(getNow()); len(reaped) != 1 {
		t.Fatalf("expected 1 reaped session, got %v", reaped)
	}
	m2, err := h.Model(context.Background(), prep, nil)
	if err != nil {
		t.Fatalf("resume Model(): %v", err)
	}
	if h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=false when parked session/load succeeded")
	}
	runPrompt(m2)

	// 4) Reap parks dsh-sess-1 again; session/load is REJECTED -> falls back to
	//    session/new (dsh-sess-2) -> ACPSessionFresh MUST report true!
	advance(acpsession.AcpDshIdleTTL + time.Minute)
	if reaped := h.Manager().ReapIdle(getNow()); len(reaped) != 1 {
		t.Fatalf("expected 1 reaped session on second reap, got %v", reaped)
	}
	mu.Lock()
	rejectLoad = true
	mu.Unlock()

	m3, err := h.Model(context.Background(), prep, nil)
	if err != nil {
		t.Fatalf("fallback Model(): %v", err)
	}
	if !h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=true after parked session/load rejected and fell back to session/new")
	}
	runPrompt(m3)
	if h.ACPSessionFresh(prep.ThreadID, prep.ProviderID) {
		t.Fatal("expected fresh=false after fallback prompt ran")
	}

	mu.Lock()
	gotLoad, gotNew := loadCalls, newCount
	mu.Unlock()
	if gotLoad != 2 || gotNew != 2 {
		t.Fatalf("expected 2 session/load calls and 2 session/new calls, got load=%d new=%d", gotLoad, gotNew)
	}
}
