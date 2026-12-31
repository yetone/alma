package acphost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/acptelemetry"
	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/store"
)

type wirePromptRecord struct {
	SessionID string
	PromptRaw string
}

type wave21WireAgent struct {
	mu         sync.Mutex
	spawns     int
	news       int
	loads      int
	prompts    []wirePromptRecord
	rejectLoad bool
	rejectNew  bool
	onPrompt   func(ctx context.Context, conn *acp.Connection, sessionID string, promptRaw string) (any, error)
}

func (a *wave21WireAgent) spawn(command string, args []string, cwd string, env []string, stderr io.Writer) (*acp.AgentProcess, error) {
	toR, toW := io.Pipe()
	fromR, fromW := io.Pipe()
	ready := make(chan struct{})
	a.mu.Lock()
	a.spawns++
	a.mu.Unlock()
	var conn *acp.Connection
	conn = acp.NewConnection(toR, fromW, func(ctx context.Context, method string, params any) (any, error) {
		<-ready
		switch method {
		case acp.MethodInitialize:
			return jsjson.Obj(
				"protocolVersion", 1,
				"agentCapabilities", jsjson.Obj("loadSession", true),
				"authMethods", []any{},
			), nil
		case acp.MethodSessionLoad:
			a.mu.Lock()
			a.loads++
			rej := a.rejectLoad
			a.mu.Unlock()
			if rej {
				return nil, errors.New("session/load rejected: Authorization: Bearer sk-sentinel-xyz-000")
			}
			b, _ := json.Marshal(params)
			var req struct{ SessionID string }
			_ = json.Unmarshal(b, &req)
			return jsjson.Obj("sessionId", req.SessionID), nil
		case acp.MethodSessionNew:
			a.mu.Lock()
			a.news++
			idx := a.news
			rej := a.rejectNew
			a.mu.Unlock()
			if rej {
				return nil, errors.New("session/new rejected: PRIVATE_PROMPT_SENTINEL_DO_NOT_LOG")
			}
			return jsjson.Obj("sessionId", fmt.Sprintf("wire-sess-%d", idx)), nil
		case acp.MethodSessionPrompt:
			b, _ := json.Marshal(params)
			var req struct {
				SessionID string          `json:"sessionId"`
				Prompt    json.RawMessage `json:"prompt"`
			}
			_ = json.Unmarshal(b, &req)
			a.mu.Lock()
			a.prompts = append(a.prompts, wirePromptRecord{SessionID: req.SessionID, PromptRaw: string(req.Prompt)})
			fn := a.onPrompt
			a.mu.Unlock()
			if fn != nil {
				return fn(ctx, conn, req.SessionID, string(req.Prompt))
			}
			_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
				"sessionId", req.SessionID,
				"update", jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", "ack")),
			))
			return jsjson.Obj("stopReason", "end_turn"), nil
		}
		return jsjson.NewObject(), nil
	}, func(context.Context, string, any) error { return nil })
	close(ready)
	var once sync.Once
	return &acp.AgentProcess{
		Stdin:  toW,
		Stdout: fromR,
		Kill: func() error {
			once.Do(func() {
				_ = toR.Close()
				_ = fromW.Close()
			})
			return nil
		},
	}, nil
}

func loadSharedVectorsGo(t *testing.T) map[string]any {
	t.Helper()
	p := filepath.Join("..", "..", "..", "shared", "testdata", "dsh-acp-wave21-vectors.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read shared vectors: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("parse shared vectors: %v", err)
	}
	return m
}

type approvalFakeHooks struct {
	delay time.Duration
}

func (f *approvalFakeHooks) ACPHook(_ context.Context, op string, body any, out any) error {
	if op == "approval" {
		if f.delay > 0 {
			time.Sleep(f.delay)
		}
		if ap, ok := out.(*acpsession.Approval); ok {
			*ap = acpsession.Approval{Approved: true, Action: "allow_once"}
		}
	}
	return nil
}

func newWireHost(t *testing.T, ag *wave21WireAgent, approvalDelay time.Duration) *Host {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "alma.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	hooks := &approvalFakeHooks{delay: approvalDelay}
	h := New(Deps{
		Hooks:   hooks,
		DB:      func() *sql.DB { return db },
		APIPort: "23001",
		Spawn:   ag.spawn,
		Stderr:  io.Discard,
		Log:     func(string, ...any) {},
		Manager: acpsession.ManagerDeps{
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
	return h
}

func dshPrepareResp(threadID, cwd string) *nodebridge.TurnPrepareResponse {
	return &nodebridge.TurnPrepareResponse{
		ThreadID:   threadID,
		ProviderID: "dsh",
		ModelID:    "example-1m/test-model",
		ACP: &nodebridge.TurnACP{
			AcpCommand: "dsh",
			Config: nodebridge.TurnACPConfig{
				Command: "dsh",
				Args:    []string{"--profile", "acp"},
				Cwd:     cwd,
			},
		},
	}
}

func decodeWirePrompt(t *testing.T, raw string) (allText string, hasImage bool) {
	t.Helper()
	var parts []map[string]any
	if err := json.Unmarshal([]byte(raw), &parts); err != nil {
		t.Fatalf("unmarshal wire prompt: %v\nraw=%s", err, raw)
	}
	var b strings.Builder
	for _, p := range parts {
		if typ, _ := p["type"].(string); typ == "image" {
			hasImage = true
		}
		if txt, _ := p["text"].(string); txt != "" {
			b.WriteString(txt)
			b.WriteString("\n")
		}
	}
	return b.String(), hasImage
}

func runStreamMsgs(t *testing.T, lm provider.LanguageModel, system string, msgs []ai.ModelMessage) {
	t.Helper()
	var sys *ai.Instructions
	if system != "" {
		sys = ai.InstructionsText(system)
	}
	res := ai.StreamText(context.Background(), ai.StreamTextOptions{
		Model:         lm,
		PromptOptions: ai.PromptOptions{System: sys, Messages: msgs},
	})
	for part := range res.FullStream() {
		if part.Type == "error" {
			t.Fatalf("StreamText error part: %v", part.Error)
		}
	}
	if _, err := res.Text(); err != nil {
		t.Fatalf("StreamText error: %v", err)
	}
}

func TestWave21WireOutbound_V02_V03_V04_V05_V06_V08_V09_V18(t *testing.T) {
	vecs := loadSharedVectorsGo(t)
	sentinels := vecs["sentinels"].(map[string]any)
	cwd := t.TempDir()

	t.Run("V02_V03_V11_V12_resumed_1000_turns_and_reused_consecutive_users_zero_history_replay", func(t *testing.T) {
		ag := &wave21WireAgent{}
		h := newWireHost(t, ag, 0)
		p := dshPrepareResp("th-w1", cwd)
		env := agentprofile.BuildThinEnvelope(agentprofile.ThinEnvelopeInput{
			Profile:         agentprofile.Dsh,
			ThreadTitle:     "Wave21 Wire Thread",
			ProjectGoal:     "What this project is: Synthetic Go wire check",
			ProjectBoundary: "PROJECT BOUNDARY (enforced): read-only tools only.",
		})

		// Turn 1: fresh session -> thin handoff <= 2400 runes + current user + attachment + zero tool JSON
		m1, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("Model turn 1: %v", err)
		}
		if !h.ACPSessionFresh("th-w1", "dsh") {
			t.Fatalf("expected ACPSessionFresh=true on cold start")
		}
		toolHistory := []ai.ModelMessage{
			ai.UserMessage("Old task mentioning internal/acphost/acphost.go"),
			{
				Role: "assistant",
				Parts: []ai.ModelPart{
					ai.TextPart("Inspected files."),
					{Type: "tool-call", ToolCallID: "tc-1", ToolName: "Bash", Input: json.RawMessage(`{"cmd":"` + sentinels["toolArgSecret"].(string) + `"}`)},
				},
			},
			{
				Role: "tool",
				Parts: []ai.ModelPart{
					{Type: "tool-result", ToolCallID: "tc-1", ToolName: "Bash", Output: &provider.ToolResultOutput{Type: "text", Value: sentinels["toolResultSecret"].(string)}},
				},
			},
			{
				Role: "user",
				Parts: []ai.ModelPart{
					ai.TextPart("Fresh turn user text"),
					{Type: "image", MediaType: "image/png", Data: []byte("pngbytes")},
				},
			},
		}
		freshMsgs := acpsession.ThinHandoffMessages(toolHistory, "Wave21 Wire Thread")
		runStreamMsgs(t, m1, env.SystemPrompt, freshMsgs)

		ag.mu.Lock()
		p1 := ag.prompts[0]
		ag.mu.Unlock()
		p1Text, p1Img := decodeWirePrompt(t, p1.PromptRaw)
		if !strings.Contains(p1Text, "<handoff>") {
			t.Fatalf("fresh wire prompt missing <handoff>: %s", p1Text)
		}
		if !strings.Contains(p1Text, "Fresh turn user text") {
			t.Fatalf("fresh wire prompt missing current user text")
		}
		if !p1Img {
			t.Fatalf("fresh wire prompt dropped image attachment: %s", p1.PromptRaw)
		}
		if strings.Contains(p1Text, sentinels["toolArgSecret"].(string)) || strings.Contains(p1Text, sentinels["toolResultSecret"].(string)) {
			t.Fatalf("fresh wire prompt leaked historical tool JSON sentinel!")
		}
		if !strings.Contains(p1Text, "PROJECT BOUNDARY (enforced): read-only tools only.") {
			t.Fatalf("fresh wire prompt missing thin system boundary")
		}

		// Turn 2 (V03): reused session with consecutive historical user messages -> wire receives ONLY latest user message
		m2, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("Model turn 2: %v", err)
		}
		if h.ACPSessionFresh("th-w1", "dsh") {
			t.Fatalf("expected ACPSessionFresh=false on reused session (P0-44)")
		}
		consecUsers := []ai.ModelMessage{
			ai.UserMessage("Synthetic historical user message 1"),
			ai.UserMessage("Synthetic historical user message 2"),
			ai.UserMessage("Synthetic V03 latest user message only."),
		}
		// Even when all consecutive users are handed to ai/acp Model directly (SingleUserTurnWhenNotFresh=true),
		// wire prompt MUST contain ONLY the single latest user message!
		runStreamMsgs(t, m2, env.SystemPrompt, consecUsers)
		ag.mu.Lock()
		p2 := ag.prompts[1]
		ag.mu.Unlock()
		if !strings.Contains(p2.PromptRaw, "Synthetic V03 latest user message only.") {
			t.Fatalf("V03 wire missing latest user: %s", p2.PromptRaw)
		}
		if strings.Contains(p2.PromptRaw, "Synthetic historical user message 1") || strings.Contains(p2.PromptRaw, "Synthetic historical user message 2") {
			t.Fatalf("V03 wire replayed consecutive historical user messages: %s", p2.PromptRaw)
		}

		// Turn 3 (V02): park session via idle reap -> resume via session/load -> 1000 historical messages -> wire has 0 historical replay
		h.mgr.ReapIdle(time.Now().Add(acpsession.AcpDshIdleTTL + time.Minute))
		m3, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("Model turn 3 resumed: %v", err)
		}
		if h.ACPSessionFresh("th-w1", "dsh") {
			t.Fatalf("expected ACPSessionFresh=false on resumed session (P0-44)")
		}
		hist1000 := make([]ai.ModelMessage, 0, 1001)
		for i := 0; i < 500; i++ {
			hist1000 = append(hist1000,
				ai.UserMessage(fmt.Sprintf("V02 hist user #%d", i)),
				ai.AssistantMessage(fmt.Sprintf("V02 hist asst #%d", i)),
			)
		}
		hist1000 = append(hist1000, ai.UserMessage("Synthetic V02 current turn request"))
		runStreamMsgs(t, m3, env.SystemPrompt, acpsession.CurrentUserTurnMessages(hist1000))
		ag.mu.Lock()
		p3 := ag.prompts[2]
		ag.mu.Unlock()
		if !strings.Contains(p3.PromptRaw, "Synthetic V02 current turn request") {
			t.Fatalf("V02 wire missing current user text")
		}
		if strings.Contains(p3.PromptRaw, "V02 hist user #0") || strings.Contains(p3.PromptRaw, "V02 hist asst #499") || strings.Contains(p3.PromptRaw, "<handoff>") {
			t.Fatalf("V02 wire replayed history or handoff on resumed turn: %s", p3.PromptRaw)
		}
	})

	t.Run("V04_V05_P0_41_42_43_44_load_rejection_fallback_and_double_failure", func(t *testing.T) {
		ag := &wave21WireAgent{}
		h := newWireHost(t, ag, 0)
		p := dshPrepareResp("th-fb", cwd)

		m0, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("initial Model: %v", err)
		}
		runStreamMsgs(t, m0, "", []ai.ModelMessage{ai.UserMessage("init")})
		h.mgr.ReapIdle(time.Now().Add(acpsession.AcpDshIdleTTL + time.Minute))

		// V04: reject session/load -> falls back to session/new ONCE -> ACPSessionFresh=true -> resumeFallback=true
		ag.mu.Lock()
		ag.rejectLoad = true
		ag.loads = 0
		ag.news = 0
		ag.mu.Unlock()
		m1, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("V04 fallback Model failed: %v", err)
		}
		ag.mu.Lock()
		loads, news := ag.loads, ag.news
		ag.mu.Unlock()
		if loads != 1 || news != 1 {
			t.Fatalf("V04 expected 1 load + 1 fresh retry, got loads=%d news=%d", loads, news)
		}
		if !h.ACPSessionFresh("th-fb", "dsh") {
			t.Fatalf("P0-44: ACPSessionFresh must be true after load->new fallback")
		}
		_, outcome, fallback, ok := h.LastSessionPrep("th-fb", "dsh")
		if !ok || outcome != "fresh" || !fallback {
			t.Fatalf("LastSessionPrep mismatch: ok=%v outcome=%q fallback=%v", ok, outcome, fallback)
		}
		runStreamMsgs(t, m1, "", acpsession.ThinHandoffMessages([]ai.ModelMessage{
			ai.UserMessage("prev turn"),
			ai.AssistantMessage("prev answer"),
			ai.UserMessage("fallback turn request"),
		}, "Fallback Thread"))
		ag.mu.Lock()
		fbWire := ag.prompts[len(ag.prompts)-1].PromptRaw
		ag.mu.Unlock()
		fbText, _ := decodeWirePrompt(t, fbWire)
		if !strings.Contains(fbText, "<handoff>") || !strings.Contains(fbText, "fallback turn request") {
			t.Fatalf("V04 wire missing thin handoff after fallback: %s", fbText)
		}

		// V05: double failure (both load & new fail) -> fails terminally, no retry loop
		h.mgr.ReapIdle(time.Now().Add(acpsession.AcpDshIdleTTL + time.Minute))
		ag.mu.Lock()
		ag.rejectLoad = true
		ag.rejectNew = true
		ag.loads = 0
		ag.news = 0
		ag.mu.Unlock()
		m2, err := h.Model(context.Background(), p, nil)
		if err == nil {
			res := ai.StreamText(context.Background(), ai.StreamTextOptions{
				Model:         m2,
				PromptOptions: ai.PromptOptions{Messages: []ai.ModelMessage{ai.UserMessage("retry")}},
			})
			for part := range res.FullStream() {
				if part.Type == "error" && part.Error != nil {
					err = fmt.Errorf("%v", part.Error)
				}
			}
			if err == nil {
				_, err = res.Text()
			}
		}
		if err == nil {
			t.Fatalf("V05 expected error on double failure")
		}
		ag.mu.Lock()
		loads2, news2 := ag.loads, ag.news
		ag.mu.Unlock()
		if loads2 > 2 || news2 > 2 {
			t.Fatalf("V05 retry loop detected: loads=%d news=%d", loads2, news2)
		}
	})

	t.Run("V06_V08_V09_P0_09_wire_telemetry_updates_subagent_filter_and_permission_wait", func(t *testing.T) {
		ag := &wave21WireAgent{
			onPrompt: func(ctx context.Context, conn *acp.Connection, sessionID string, _ string) (any, error) {
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", sessionID,
					"update", jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", "tc-wire-1", "title", "Bash", "status", "in_progress"),
				))
				time.Sleep(15 * time.Millisecond)
				// Subagent text update (MUST be ignored!)
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", sessionID,
					"update", jsjson.Obj(
						"sessionUpdate", "agent_message_chunk",
						"content", jsjson.Obj("type", "text", "text", "subagent-ignored"),
						"_meta", jsjson.Obj("claudeCode", jsjson.Obj("parentToolUseId", "parent-tc")),
					),
				))
				// Stale session update (MUST be ignored!)
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", "stale-sess-999",
					"update", jsjson.Obj(
						"sessionUpdate", "agent_message_chunk",
						"content", jsjson.Obj("type", "text", "text", "stale-ignored"),
					),
				))
				// Permission request (waits ~25ms via approvalFakeHooks)
				_, _ = conn.SendRequest(ctx, acp.MethodSessionRequestPermission, jsjson.Obj(
					"sessionId", sessionID,
					"toolCall", jsjson.Obj("toolCallId", "tc-wire-1", "title", "Bash"),
					"options", []any{jsjson.Obj("optionId", "allow_once", "kind", "allow_once")},
				))
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", sessionID,
					"update", jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", "tc-wire-1", "status", "completed"),
				))
				time.Sleep(10 * time.Millisecond)
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", sessionID,
					"update", jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", "real main reply")),
				))
				_ = conn.SendNotification(acp.MethodSessionUpdate, jsjson.Obj(
					"sessionId", sessionID,
					"update", jsjson.Obj("sessionUpdate", "usage_update", "used", 120000, "size", 1000000),
				))
				return jsjson.Obj("stopReason", "end_turn"), nil
			},
		}
		h := newWireHost(t, ag, 25*time.Millisecond)
		p := dshPrepareResp("th-tel", cwd)
		m, err := h.Model(context.Background(), p, nil)
		if err != nil {
			t.Fatalf("Model: %v", err)
		}
		tel := acptelemetry.NewTurnTelemetry(acptelemetry.Meta{
			TurnID: "turn-wire-tel", Attempt: 1, Runtime: "go", Profile: "dsh", Source: "chat", ThreadID: "th-tel",
			Log: func(string) {},
		}, nil)
		tel.Mark(acptelemetry.StageExecStart)
		h.BindStageTelemetry("th-tel", "dsh", tel)
		runStreamMsgs(t, m, "", []ai.ModelMessage{ai.UserMessage("run tool")})
		h.UnbindStageTelemetry("th-tel", "dsh", tel)
		tel.NoteUsage(false, h.TurnContextUsed("th-tel", "dsh"), 1000000, acptelemetry.Scope{ThreadID: "th-tel"})
		rec := tel.Finish("end_turn")

		if rec.FirstEventMs == nil || rec.FirstTextMs == nil {
			t.Fatalf("expected non-nil firstEventMs/firstTextMs: %+v", rec)
		}
		if *rec.FirstTextMs <= *rec.FirstEventMs {
			t.Fatalf("expected firstTextMs (%d) > firstEventMs (%d) when tool runs first", *rec.FirstTextMs, *rec.FirstEventMs)
		}
		if rec.ToolCount != 1 || rec.ToolExecMs == nil || *rec.ToolExecMs < 15 {
			t.Fatalf("expected toolCount=1 toolExecMs>=15, got %+v", rec)
		}
		if rec.PermissionWaitMs == nil || *rec.PermissionWaitMs < 20 {
			t.Fatalf("expected permissionWaitMs>=20, got %+v", rec)
		}
		if rec.UsageSource != "context_only" || rec.ContextTokens == nil || *rec.ContextTokens != 120000 {
			t.Fatalf("expected context_only 120000, got %+v", rec)
		}
	})

	t.Run("V18_P0_25_non_dsh_codex_acp_preserves_legacy_multi_user_wire", func(t *testing.T) {
		ag := &wave21WireAgent{}
		h := newWireHost(t, ag, 0)
		codex := &nodebridge.TurnPrepareResponse{
			ThreadID:   "th-codex",
			ProviderID: "codex",
			ACP: &nodebridge.TurnACP{
				AcpCommand: "codex-acp",
				Config:     nodebridge.TurnACPConfig{Command: "codex-acp", Cwd: cwd},
			},
		}
		m1, err := h.Model(context.Background(), codex, nil)
		if err != nil {
			t.Fatalf("codex Model 1: %v", err)
		}
		runStreamMsgs(t, m1, "", []ai.ModelMessage{ai.UserMessage("first")})

		m2, err := h.Model(context.Background(), codex, nil)
		if err != nil {
			t.Fatalf("codex Model 2: %v", err)
		}
		runStreamMsgs(t, m2, "", []ai.ModelMessage{
			ai.UserMessage("legacy user A"),
			ai.UserMessage("legacy user B"),
		})
		ag.mu.Lock()
		p2 := ag.prompts[1].PromptRaw
		ag.mu.Unlock()
		if !strings.Contains(p2, "legacy user A") || !strings.Contains(p2, "legacy user B") {
			t.Fatalf("V18 legacy codex-acp behavior mutated: %s", p2)
		}
	})
}
