package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/acphost"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/turns"
)

// stopResetFakeAgent is an in-process ACP agent whose first session on the
// target thread simulates an executor that stays stuck cancelling after
// session/cancel (rejecting any follow-up prompt on that session with
// "the running prompt is being cancelled"). Subsequent sessions answer cleanly.
type stopResetFakeAgent struct {
	mu               sync.Mutex
	spawns           int
	sessions         []string
	promptSessions   []string
	cancels          []string
	promptStarted    chan string
	blockFirstPrompt bool
	stuckSessionID   string
}

func (a *stopResetFakeAgent) spawn(_ string, _ []string, _ string, _ []string, _ io.Writer) (*acp.AgentProcess, error) {
	toR, toW := io.Pipe()
	fromR, fromW := io.Pipe()
	ready := make(chan struct{})

	a.mu.Lock()
	a.spawns++
	spawnNum := a.spawns
	sid := fmt.Sprintf("acp-sess-%d", spawnNum)
	a.mu.Unlock()

	var cancelled atomic.Bool
	unblock := make(chan struct{})
	var unblockOnce sync.Once
	release := func() { unblockOnce.Do(func() { close(unblock) }) }

	var conn *acp.Connection
	conn = acp.NewConnection(toR, fromW, func(ctx context.Context, method string, params any) (any, error) {
		<-ready
		switch method {
		case acp.MethodInitialize:
			return jsjson.Obj("protocolVersion", 1, "agentCapabilities", jsjson.NewObject(), "authMethods", []any{}), nil
		case acp.MethodSessionNew:
			a.mu.Lock()
			a.sessions = append(a.sessions, sid)
			a.mu.Unlock()
			return jsjson.Obj("sessionId", sid), nil
		case acp.MethodSessionPrompt:
			a.mu.Lock()
			a.promptSessions = append(a.promptSessions, sid)
			block := a.blockFirstPrompt && a.stuckSessionID == ""
			if block {
				a.stuckSessionID = sid
			}
			stuck := a.stuckSessionID == sid && cancelled.Load()
			a.mu.Unlock()
			if stuck {
				return nil, errors.New("Can't add this prompt to session " + sid + ": the running prompt is being cancelled; wait for it to finish, then send this prompt again")
			}
			if block {
				select {
				case a.promptStarted <- sid:
				default:
				}
				select {
				case <-unblock:
				case <-ctx.Done():
				}
				return jsjson.Obj("stopReason", "cancelled"), nil
			}
			_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
				"sessionId", sid,
				"update", jsjson.Obj(
					"sessionUpdate", "agent_message_chunk",
					"content", jsjson.Obj("type", "text", "text", "reply from "+sid),
				),
			))
			return jsjson.Obj("stopReason", "end_turn"), nil
		}
		return jsjson.NewObject(), nil
	}, func(_ context.Context, method string, _ any) error {
		if method == acp.MethodSessionCancel {
			cancelled.Store(true)
			a.mu.Lock()
			a.cancels = append(a.cancels, sid)
			a.mu.Unlock()
		}
		return nil
	})
	close(ready)

	var killOnce sync.Once
	return &acp.AgentProcess{
		Stdout: fromR,
		Stdin:  toW,
		Kill: func() error {
			killOnce.Do(func() {
				release()
				_ = toR.Close()
				_ = fromW.Close()
			})
			return nil
		},
	}, nil
}

type noopACPHooks struct{}

func (noopACPHooks) ACPHook(context.Context, string, any, any) error { return nil }

// TestACPBotDMManualStopAndResetStopStartFreshSession exercises the Go
// /ws/threads -> threads.Service -> turns.Runner -> acphost.Host ->
// acpsession.Manager stack using an in-process ACP pipe agent and a SQLite
// botDm thread row (without a Node child process).
//
// It covers:
//  1. Active ACP turn running on a Bot DM thread -> /ws/threads stop_generation
//     (local-stop path) -> cancelled session is disposed (not reused) -> next
//     prompt starts a fresh ACP session and succeeds.
//  2. Idle/reset /ws/threads stop_generation (reason="reset") on a thread that
//     still has a live ACP session -> OnResetStop disposes the session before
//     broadcasting the reset -> next prompt starts a fresh ACP session.
//  3. A healthy ACP session on another thread is preserved and reused across
//     normal turns (no collateral disposal).
func TestACPBotDMManualStopAndResetStopStartFreshSession(t *testing.T) {
	t.Setenv("ALMA_GO_TURN_BEGIN", "1")
	db := routetest.DB(t, `
CREATE TABLE chat_threads (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	is_generating INTEGER DEFAULT 0,
	metadata TEXT DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE chat_messages (
	id TEXT PRIMARY KEY,
	thread_id TEXT NOT NULL,
	parent_id TEXT,
	slot_id TEXT,
	depth INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL,
	timestamp TEXT NOT NULL,
	metadata TEXT DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	parent_tool_call_id TEXT
);`)
	botThread := "botdm-stop-1"
	healthyThread := "healthy-chat-1"
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, is_generating, metadata, created_at, updated_at) VALUES
		(?, 'Bot DM', 0, '{"botDm":{"botId":"bot_test","slug":"testbot"},"activePath":[]}', '2026-12-27T14:00:00.000Z', '2026-12-27T14:00:00.000Z'),
		(?, 'Healthy Chat', 0, '{"activePath":[]}', '2026-12-27T14:00:00.000Z', '2026-12-27T14:00:00.000Z')`,
		botThread, healthyThread); err != nil {
		t.Fatal(err)
	}

	agent := &stopResetFakeAgent{
		promptStarted:    make(chan string, 4),
		blockFirstPrompt: true,
	}
	host := acphost.New(acphost.Deps{
		Hooks:   noopACPHooks{},
		DB:      func() *sql.DB { return db },
		APIPort: "23001",
		Spawn:   agent.spawn,
		Stderr:  io.Discard,
		Log:     func(string, ...any) {},
		Manager: acpsession.ManagerDeps{
			DisableAutoReaper: true,
			TurnDir:           t.TempDir(),
			CancelGrace:       5 * time.Second,
			Dispose: func(s *acpsession.Session, _ bool) {
				s.Agent.Close()
			},
		},
	})
	t.Cleanup(host.CleanupAll)

	th := threads.New(func() string { return "" }, "", nil, nil, nil)
	th.LocalHub = func() bool { return true }
	th.Channel.Idle = th.LocalOpen

	runner := turns.New(nil, func() *sql.DB { return db }, th)
	runner.ACP = func() turns.ACPHost { return host }
	runner.TurnRows = &threadshttp.Service{
		DB:      func() *sql.DB { return db },
		Reindex: func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
	}
	runner.RowReindex = func(context.Context, *sql.DB, string) (bool, error) { return true, nil }
	gen := &genreg.Registry{}
	runner.GenEntry = func(threadID string) (string, string, bool) {
		e, ok := gen.Get(threadID)
		return e.Owner, e.TurnID, ok
	}
	runner.EndGen = th.EndGeneration

	ended := make(chan string, 8)
	runner.OnEnd = func(_, turnID string) { ended <- turnID }

	th.EnableControls(&threads.Controls{
		Gen:    gen,
		Runner: runner,
		DB:     func() *sql.DB { return db },
		OnResetStop: func(tid string) {
			host.ResetThread(tid)
		},
	})

	srv := httptest.NewServer(th.Channel)
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close(websocket.StatusNormalClosure, "") })

	readWS := func() string {
		t.Helper()
		_, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		return string(data)
	}
	// Initial generating_snapshot.
	if snap := readWS(); !strings.Contains(snap, `"generating_snapshot"`) {
		t.Fatalf("unexpected initial frame: %s", snap)
	}

	sharedCwd := t.TempDir()
	startTurn := func(threadID, turnID, msgID, uiID, prompt string) {
		t.Helper()
		gen.NodeSet(threadID)
		if !gen.GoOwn(threadID, turnID) {
			t.Fatalf("GoOwn(%s, %s) failed", threadID, turnID)
		}
		msgs, _ := json.Marshal([]any{map[string]any{"role": "user", "content": prompt}})
		runner.RunPrepared(&nodebridge.TurnPrepareResponse{
			Kind:             "go",
			NodeLess:         true,
			TurnID:           turnID,
			ThreadID:         threadID,
			MessageStorageID: msgID,
			UIMessageID:      uiID,
			ProviderID:       "acp-1",
			ModelID:          "default",
			SystemPrompt:     "sys",
			ModelMessages:    msgs,
			InsertOptions:    json.RawMessage(`{"appendToActivePath":true}`),
			StreamTimeoutMs:  5000,
			ToolTimeoutMs:    5000,
			ACP: &nodebridge.TurnACP{
				Config: nodebridge.TurnACPConfig{
					Command: "fake-acp",
					Cwd:     sharedCwd,
				},
				Source: "app",
			},
		})
	}

	waitEnd := func(wantTurnID string) {
		t.Helper()
		for {
			select {
			case got := <-ended:
				if got == wantTurnID {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("timed out waiting for turn %s to end", wantTurnID)
			}
		}
	}

	// 1. Healthy session on another thread stays warm and is reused across normal turns.
	agent.mu.Lock()
	agent.blockFirstPrompt = false
	agent.mu.Unlock()

	startTurn(healthyThread, "healthy-t1", healthyThread+"--a1", "a1", "ping 1")
	waitEnd("healthy-t1")
	healthySess1 := host.Manager().Get(healthyThread, "acp-1")
	if healthySess1 == nil {
		t.Fatal("healthy thread session missing after normal turn")
	}
	startTurn(healthyThread, "healthy-t2", healthyThread+"--a2", "a2", "ping 2")
	waitEnd("healthy-t2")
	if host.Manager().Get(healthyThread, "acp-1") != healthySess1 {
		t.Fatal("healthy session was unexpectedly replaced across normal turns")
	}

	// 2. Bot DM ACP turn running -> manual /ws/threads stop_generation -> session disposed -> next prompt uses fresh session.
	agent.mu.Lock()
	agent.blockFirstPrompt = true
	agent.mu.Unlock()

	startTurn(botThread, "bot-t1", botThread+"--b1", "b1", "long task")
	var firstBotSessionID string
	select {
	case firstBotSessionID = <-agent.promptStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("Bot DM ACP prompt did not start")
	}
	botSess1 := host.Manager().Get(botThread, "acp-1")
	if botSess1 == nil {
		t.Fatal("Bot DM session missing while prompt in flight")
	}

	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"`+botThread+`"}}`)); err != nil {
		t.Fatal(err)
	}
	waitEnd("bot-t1")

	// Drain until generation_stopped for botThread.
	for {
		frame := readWS()
		if strings.Contains(frame, `"generation_stopped"`) && strings.Contains(frame, botThread) {
			break
		}
	}

	if host.Manager().Get(botThread, "acp-1") != nil {
		t.Fatal("stopped Bot DM ACP session remained registered after stop_generation")
	}
	if host.Manager().Get(healthyThread, "acp-1") != healthySess1 {
		t.Fatal("stopping Bot DM unexpectedly disposed another thread's healthy session")
	}

	// Next prompt on Bot DM must start a fresh session (not reuse firstBotSessionID).
	startTurn(botThread, "bot-t2", botThread+"--b2", "b2", "follow-up after stop")
	waitEnd("bot-t2")
	botSess2 := host.Manager().Get(botThread, "acp-1")
	if botSess2 == nil || botSess2 == botSess1 {
		t.Fatalf("follow-up turn reused stopped ACP session (old=%p new=%p)", botSess1, botSess2)
	}
	agent.mu.Lock()
	lastPromptSess := agent.promptSessions[len(agent.promptSessions)-1]
	agent.mu.Unlock()
	if lastPromptSess == firstBotSessionID {
		t.Fatalf("follow-up prompt hit cancelled ACP session %q instead of a fresh one", firstBotSessionID)
	}

	// Verify no empty step-start assistant row was persisted for the stopped turn,
	// while the follow-up turn persisted its reply.
	var stoppedCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_messages WHERE id = ?`, botThread+"--b1").Scan(&stoppedCount); err != nil {
		t.Fatal(err)
	}
	if stoppedCount != 0 {
		t.Fatalf("stopped step-start-only Bot DM turn persisted %d row(s), want 0", stoppedCount)
	}
	var followupMsg string
	if err := db.QueryRow(`SELECT message FROM chat_messages WHERE id = ?`, botThread+"--b2").Scan(&followupMsg); err != nil {
		t.Fatalf("follow-up Bot DM row missing: %v", err)
	}
	if !strings.Contains(followupMsg, "reply from "+lastPromptSess) {
		t.Fatalf("follow-up Bot DM row = %s, want reply from %s", followupMsg, lastPromptSess)
	}

	// 3. Idle /ws/threads stop_generation (reason="reset") disposes the thread's
	// remaining ACP session so a subsequent prompt also starts a fresh session.
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"type":"stop_generation","data":{"threadId":"`+botThread+`"}}`)); err != nil {
		t.Fatal(err)
	}
	for {
		frame := readWS()
		if strings.Contains(frame, `"thread_generating"`) && strings.Contains(frame, `"reason":"reset"`) && strings.Contains(frame, botThread) {
			break
		}
	}
	if host.Manager().Get(botThread, "acp-1") != nil {
		t.Fatal("idle reset stop_generation left Bot DM ACP session alive")
	}
	if host.Manager().Get(healthyThread, "acp-1") != healthySess1 {
		t.Fatal("idle reset stop on Bot DM disturbed another thread's healthy session")
	}

	startTurn(botThread, "bot-t3", botThread+"--b3", "b3", "follow-up after reset stop")
	waitEnd("bot-t3")
	botSess3 := host.Manager().Get(botThread, "acp-1")
	if botSess3 == nil || botSess3 == botSess2 {
		t.Fatalf("turn after reset stop reused prior ACP session (old=%p new=%p)", botSess2, botSess3)
	}
}
