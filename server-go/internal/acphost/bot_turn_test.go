package acphost

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestACPStreamPublishesOnlyItsLiveBotIdentity(t *testing.T) {
	dir := t.TempDir()
	var issued, released atomic.Int32
	seen := make(chan acpsession.TurnState, 2)
	var h *Host
	a := &fakeAgent{promptFn: func(context.Context, *acp.Connection) (any, error) {
		b, err := os.ReadFile(h.mgr.Get("lane", "prov").TurnFile)
		if err != nil {
			return nil, err
		}
		var st acpsession.TurnState
		if err := json.Unmarshal(b, &st); err != nil {
			return nil, err
		}
		seen <- st
		return jsjson.Obj("stopReason", "end_turn"), nil
	}}
	h = New(Deps{
		Hooks: &fakeHooks{}, DB: func() *sql.DB { return nil }, Spawn: a.spawn, Stderr: io.Discard, Log: func(string, ...any) {},
		BotTurnEnv: func(_ context.Context, threadID string) (map[string]string, func()) {
			if threadID != "lane" {
				t.Errorf("identity requested for %q", threadID)
			}
			n := issued.Add(1)
			return map[string]string{"ALMA_BOT_ID": "review-host", "ALMA_ROOM_ID": "room", "ALMA_TURN_TOKEN": fmt.Sprintf("test-token-%d", n)}, func() { released.Add(1) }
		},
		Manager: acpsession.ManagerDeps{
			Dispose:             func(s *acpsession.Session, _ bool) { s.Agent.Close() },
			ClaudeExecutableEnv: func(string, []string, map[string]*string) map[string]string { return nil },
			ListProcesses:       func() []acpsession.ProcessInfo { return nil },
			KillTurnCommands:    func(acpsession.TurnCommandPlan) int { return 0 },
			TurnDir:             filepath.Join(dir, "turns"),
			DisableAutoReaper:   true,
		},
	})
	t.Cleanup(h.CleanupAll)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := &nodebridge.TurnPrepareResponse{ThreadID: "lane", ProviderID: "prov", ModelID: "default",
		ACP: &nodebridge.TurnACP{Config: cfg, AcpCommand: "codex-acp"}}
	for n := 1; n <= 2; n++ {
		turn := acpsession.WithTurn(ctx, "lane", fmt.Sprintf("message-%d", n))
		m, err := h.Model(turn, p, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := m.DoStream(turn, provider.CallOptions{
			Prompt: provider.Prompt{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "reply"}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for part := range res.Stream {
			if part.Type == provider.StreamError {
				t.Fatal(part.Error)
			}
		}
		select {
		case st := <-seen:
			if st.ThreadID != "lane" || st.MessageID != fmt.Sprintf("message-%d", n) || st.BotID != "review-host" || st.RoomThreadID != "room" || st.TurnToken != fmt.Sprintf("test-token-%d", n) {
				t.Fatal("ACP prompt did not receive the matching turn identity")
			}
		default:
			t.Fatal("ACP agent received no prompt")
		}
		if issued.Load() != int32(n) || released.Load() != int32(n) {
			t.Fatal("stream did not issue and revoke exactly one token")
		}
		b, err := os.ReadFile(h.mgr.Get("lane", "prov").TurnFile)
		if err != nil || string(b) != `{"threadId":"lane"}` {
			t.Fatal("completed stream left bot authority in its turn file")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.spawns != 1 {
		t.Fatalf("expected one reused agent, got %d", a.spawns)
	}
}
