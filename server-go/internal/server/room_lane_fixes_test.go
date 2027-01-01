package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mcpclient"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

// Regression test for alma-releases#1108 (Bug 1): StartBotTurn must populate
// data.tools (and enabledMCPServerIds) on generate_response frames so room-lane
// bots receive Read and other enabled tools matching DM tool selection.
func TestStartBotTurnPopulatesTools(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO providers (id, name, type, api_key, models, available_models, enabled, created_at, updated_at) VALUES
		('openai', 'OpenAI', 'openai', 'sk-test', '["gpt-5"]', '[]', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, tools, created_at, updated_at) VALUES
		('room_default', 'Room Default', '{}', NULL, 1, 1),
		('room_picked', 'Room Picked', '{}', '["Read","Bash"]', 1, 1),
		('lane_1', 'Lane 1', '{}', NULL, 1, 1),
		('lane_2', 'Lane 2', '{}', NULL, 1, 1),
		('lane_3', 'Lane 3', '{}', NULL, 1, 1),
		('lane_4', 'Lane 4', '{}', NULL, 1, 1),
		('lane_5', 'Lane 5', '{}', NULL, 1, 1)`); err != nil {
		t.Fatal(err)
	}

	frameCh := make(chan []byte, 5)
	ths := threads.New(func() string { return "ws://127.0.0.1:0/ws/threads" }, "", nil, nil, nil)
	ths.EnableControls(&threads.Controls{
		Gen:        &genreg.Registry{},
		DB:         func() *sql.DB { return db },
		PluginGate: func(context.Context, string) bool { return false },
	})
	ths.LocalHub = func() bool { return true }
	ths.UserSave = func(_ context.Context, _ *jsonx.Object, _ func(context.Context, string, any) error, _ func(string, string, string)) *jsonx.Object {
		res := jsonx.NewObject()
		res.Set("ok", true)
		res.Set("id", "u1")
		res.Set("broadcast", true)
		return res
	}
	ths.IdleBuild = func(_ context.Context, _ threads.IdleSend) (string, func(), func(), string) {
		return "turn-cap", func() {}, func() {}, ""
	}
	seen := map[string]bool{}
	ths.OnEntry = func(tid string, frame []byte, _ bool) {
		if seen[tid] {
			return
		}
		seen[tid] = true
		frameCh <- append([]byte(nil), frame...)
	}

	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Threads:  ths,
		MCP:      &mcpclient.Manager{},
		Settings: &settings.Service{DB: func() *sql.DB { return db }},
	}
	h := &serverBotHost{s: s}

	laneSeq := 0
	startAndParse := func(roomID string) *jsonx.Object {
		t.Helper()
		laneSeq++
		laneID := "lane_" + string(rune('0'+laneSeq))
		err := h.StartBotTurn(ctx, bots.StartBotTurnOpts{
			ThreadID:     laneID,
			BotID:        "bot_1",
			RoomThreadID: roomID,
			Model:        "openai:gpt-5",
			UserText:     "please read the file",
			Source:       "bot-room",
		})
		if err != nil {
			t.Fatalf("StartBotTurn(%s): %v", roomID, err)
		}
		frame := <-frameCh
		v, err := jsonx.Parse(frame)
		if err != nil {
			t.Fatalf("parse frame: %v", err)
		}
		obj, _ := jsonx.AsObject(v)
		data, _ := jsonx.AsObject(obj.Val("data"))
		return data
	}

	// 1. Default settings (unset -> "auto"): sends ["__auto__"] instead of omitting tools.
	data := startAndParse("room_default")
	if got := jsonx.MarshalString(data.Val("tools")); got != `["__auto__"]` {
		t.Fatalf("default auto tools = %s, want [\"__auto__\"]", got)
	}

	// 2. Room thread with explicit saved tool picker selection inherits those tools.
	data = startAndParse("room_picked")
	if got := jsonx.MarshalString(data.Val("tools")); got != `["Read","Bash"]` {
		t.Fatalf("room picked tools = %s, want [\"Read\",\"Bash\"]", got)
	}

	// 3. Settings defaultToolSelection = "all": includes Read and all built-in tools.
	if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', '{"chat":{"defaultToolSelection":"all"}}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	data = startAndParse("room_default")
	rawTools, _ := data.Val("tools").([]any)
	var toolNames []string
	for _, item := range rawTools {
		if str, ok := item.(string); ok {
			toolNames = append(toolNames, str)
		}
	}
	if !slices.Contains(toolNames, "Read") || !slices.Contains(toolNames, "Edit") || !slices.Contains(toolNames, "Task") {
		t.Fatalf("defaultToolSelection=all missing core tools (Read/Edit/Task): %v", toolNames)
	}
	if len(toolNames) < len(turnprep.AllBuiltInToolKeys) {
		t.Fatalf("defaultToolSelection=all returned %d tools, want >= %d", len(toolNames), len(turnprep.AllBuiltInToolKeys))
	}

	// 4. Even when s.MCP == nil (Node owns MCP), default rooms still get ["__auto__"]
	// and rooms with an explicit tool selection preserve their picked tools.
	s.MCP = nil
	data = startAndParse("room_default")
	if got := jsonx.MarshalString(data.Val("tools")); got != `["__auto__"]` {
		t.Fatalf("MCP=nil fallback tools = %s, want [\"__auto__\"]", got)
	}
	data = startAndParse("room_picked")
	if got := jsonx.MarshalString(data.Val("tools")); got != `["Read","Bash"]` {
		t.Fatalf("MCP=nil room_picked tools = %s, want [\"Read\",\"Bash\"]", got)
	}
}

// Regression test for alma-releases#1108 (Bug 3): cross-bot consult and
// serverBotHost.SmallText qualify bare model IDs, fall back to defaultModel
// when no toolModel is configured, and fall back to Node personal-host
// smallText for Node-only providers (e.g. plugin:* / claude-subscription).
func TestConsultBotAndSmallTextFallbacks(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	if _, err := db.Exec(`INSERT INTO providers (id, name, type, api_key, models, available_models, enabled, created_at, updated_at) VALUES
		('claude-subscription', 'Claude Sub', 'claude-subscription', '', '["claude-sonnet-4-6"]', '[]', 1, 1, 1),
		('plugin:codex:openai', 'Codex', 'plugin', '', '["gpt-5.4"]', '[]', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', '{"defaultModel":"claude-subscription:claude-sonnet-4-6"}', 1, 1)`); err != nil {
		t.Fatal(err)
	}

	var calls []map[string]any
	var nodeReply func(model string) string
	nodeHost := &personal.NodeHost{
		Call: func(_ context.Context, body any, _ bool) (any, error) {
			raw, _ := json.Marshal(body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			calls = append(calls, m)
			model, _ := m["model"].(string)
			if nodeReply != nil {
				return nodeReply(model), nil
			}
			return "reply from " + model, nil
		},
	}

	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	gen := &toolgen.Service{DB: func() *sql.DB { return db }}
	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Bots:     orch,
		Settings: &settings.Service{DB: func() *sql.DB { return db }},
		Personal: &personal.Service{Node: nodeHost},
	}

	// 1. Bare model ID belonging to a Node-only provider is qualified and routed to Node smallText.
	bareModel := "gpt-5.4"
	target := &bots.BotProfile{
		ID:          "bot-designer",
		Name:        "Designer",
		Slug:        "designer",
		Description: "UI designer",
		Model:       &bareModel,
	}
	calls = nil
	reply, err := s.consultBot(ctx, gen, target, "Check spacing", "Alma (@alma)")
	if err != nil {
		t.Fatalf("consultBot bare Node-only model failed: %v", err)
	}
	if reply != "reply from plugin:codex:openai:gpt-5.4" {
		t.Fatalf("reply = %q, want reply from plugin:codex:openai:gpt-5.4", reply)
	}
	if len(calls) != 1 || calls[0]["op"] != "smallText" || calls[0]["model"] != "plugin:codex:openai:gpt-5.4" {
		t.Fatalf("unexpected Node calls: %+v", calls)
	}

	// 2. Empty target.Model with no toolModel falls back to settings.defaultModel.
	targetNoModel := &bots.BotProfile{ID: "bot-pm", Name: "PM", Slug: "pm"}
	calls = nil
	reply, err = s.consultBot(ctx, gen, targetNoModel, "Scope?", "Alma (@alma)")
	if err != nil {
		t.Fatalf("consultBot empty model fallback failed: %v", err)
	}
	if reply != "reply from claude-subscription:claude-sonnet-4-6" {
		t.Fatalf("reply = %q, want reply from claude-subscription:claude-sonnet-4-6", reply)
	}
	if len(calls) != 1 || calls[0]["model"] != "claude-subscription:claude-sonnet-4-6" {
		t.Fatalf("unexpected Node calls for defaultModel fallback: %+v", calls)
	}

	// 3. When target.Model yields empty (e.g. unavailable/broken model), consultBot retries with default model.
	brokenModel := "plugin:codex:openai:gpt-5.4"
	targetBroken := &bots.BotProfile{ID: "bot-broken", Name: "Broken", Slug: "broken", Model: &brokenModel}
	calls = nil
	nodeReply = func(model string) string {
		if model == "plugin:codex:openai:gpt-5.4" {
			return ""
		}
		return "fallback worked via " + model
	}
	reply, err = s.consultBot(ctx, gen, targetBroken, "Status?", "Alma (@alma)")
	if err != nil {
		t.Fatalf("consultBot retry fallback failed: %v", err)
	}
	if !strings.Contains(reply, "fallback worked via claude-subscription:claude-sonnet-4-6") {
		t.Fatalf("reply = %q", reply)
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 Node calls (target then fallback), got %d: %+v", len(calls), calls)
	}

	// 4. serverBotHost.SmallText also routes Node-only models to Node smallText.
	calls = nil
	nodeReply = nil
	host := &serverBotHost{s: s, gen: gen}
	if got := host.SmallText(ctx, "sys", "hi", "gpt-5.4"); got != "reply from plugin:codex:openai:gpt-5.4" {
		t.Fatalf("serverBotHost.SmallText = %q, want reply from plugin:codex:openai:gpt-5.4", got)
	}

	// 5. When a configured toolModel fails/returns empty, botSmallText falls back to defaultModel.
	if _, err := db.Exec(`INSERT OR REPLACE INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', '{"toolModel":{"model":"plugin:codex:openai:gpt-5.4"},"defaultModel":"claude-subscription:claude-sonnet-4-6"}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	calls = nil
	nodeReply = func(model string) string {
		if model == "plugin:codex:openai:gpt-5.4" {
			return ""
		}
		return "default fallback via " + model
	}
	reply, err = s.consultBot(ctx, gen, targetNoModel, "Fallback?", "Alma (@alma)")
	if err != nil {
		t.Fatalf("consultBot toolModel->defaultModel fallback failed: %v", err)
	}
	if reply != "default fallback via claude-subscription:claude-sonnet-4-6" {
		t.Fatalf("reply = %q, want default fallback via claude-subscription:claude-sonnet-4-6", reply)
	}
	if len(calls) != 2 || calls[0]["model"] != "plugin:codex:openai:gpt-5.4" || calls[1]["model"] != "claude-subscription:claude-sonnet-4-6" {
		t.Fatalf("unexpected Node calls for toolModel->defaultModel fallback: %+v", calls)
	}
}
