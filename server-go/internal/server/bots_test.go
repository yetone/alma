package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

func openBotsServerTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), dbPath); err != nil {
		t.Fatalf("schema.Migrate: %v", err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dir
}

func TestServerBotPromptOverridesBashEnvAndExternalGroups(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	s := &Server{
		cfg:  Config{DataDir: dir},
		db:   db,
		Bots: orch,
	}

	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	model := "openai:gpt-5"
	avatar := "🎨"
	des, err := reg.CreateBot(ctx, bots.CreateBotInput{
		Name:        "Designer",
		Slug:        "designer",
		Avatar:      &avatar,
		Description: "UI craft specialist",
		Model:       &model,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Custom bot DM turn gets custom SoulPath + identity prompt; no room perspective tagging.
	bp := s.botPromptOverrides(ctx, "th_dm", turnprep.EnteredSend{
		BotID: des.ID,
	})
	soul, idPrompt, persp, tagUser := bp.SoulPath, bp.IdentityPrompt, bp.PerspectiveBotID, bp.TagUser
	if soul != des.SoulPath {
		t.Fatalf("expected soulPath %q, got %q", des.SoulPath, soul)
	}
	if want := filepath.Dir(des.SoulPath); bp.MemoryDir != want {
		t.Fatalf("expected the bot's own memory folder %q, got %q", want, bp.MemoryDir)
	}
	if !strings.Contains(idPrompt, "Designer (@designer") || !strings.Contains(idPrompt, bp.MemoryDir+"/: MEMORY.md") ||
		!strings.Contains(idPrompt, "--bot designer") || strings.Contains(idPrompt, "bot:"+des.ID) {
		t.Fatalf("unexpected identityPrompt: %q", idPrompt)
	}
	if persp != "" || tagUser {
		t.Fatalf("expected non-room turn to skip perspective projection, got persp=%q tagUser=%v", persp, tagUser)
	}

	// Bot author metadata stamped for custom bot.
	ba := s.botAuthorForThread(ctx, "th_dm")
	if ba == nil || ba.Val("botId") != des.ID || ba.Val("slug") != "designer" {
		t.Fatalf("unexpected botAuthorForThread: %v", ba)
	}
	genMap := s.botAuthorMapForGenerating(ctx, "th_dm")
	if genMap == nil || genMap["botId"] != des.ID || genMap["avatar"] != "🎨" {
		t.Fatalf("unexpected botAuthorMapForGenerating: %v", genMap)
	}

	// Bash env gets ALMA_BOT_ID + valid ALMA_TURN_TOKEN.
	bashBlock := &nodebridge.TurnNativeBash{Env: map[string]string{}}
	s.injectBotBashEnv(ctx, "th_dm", bashBlock)
	if bashBlock.Env["ALMA_BOT_ID"] != des.ID {
		t.Fatalf("expected ALMA_BOT_ID=%q, got %q", des.ID, bashBlock.Env["ALMA_BOT_ID"])
	}
	tok := bashBlock.Env["ALMA_TURN_TOKEN"]
	ident, okTok := orch.Tokens.Verify(tok)
	if !okTok || ident.BotID != des.ID || ident.ThreadID != "th_dm" {
		t.Fatalf("expected valid TurnToken for designer on th_dm, got ok=%v %+v", okTok, ident)
	}

	// Room turn enables perspective projection + ALMA_ROOM_ID env.
	rbp := s.botPromptOverrides(ctx, "th_room", turnprep.EnteredSend{
		BotID:        des.ID,
		RoomThreadID: "th_room",
		Facts:        nodebridge.TurnEnteredFacts{Source: "bot-room", HasSource: true},
	})
	rPersp, owner, rTag := rbp.PerspectiveBotID, rbp.OwnerName, rbp.TagUser
	if rPersp != des.ID || !rTag || owner == "" {
		t.Fatalf("expected room perspective projection for %s, got persp=%q tag=%v owner=%q", des.ID, rPersp, rTag, owner)
	}
	roomBash := &nodebridge.TurnNativeBash{Env: map[string]string{}}
	s.injectBotBashEnv(ctx, "th_room", roomBash)
	if roomBash.Env["ALMA_ROOM_ID"] != "th_room" {
		t.Fatalf("expected ALMA_ROOM_ID=th_room, got %q", roomBash.Env["ALMA_ROOM_ID"])
	}

	// External group bot resolution + badge formatting.
	tName := "Design Guild"
	if _, err := reg.JoinGroup(ctx, des.ID, bots.JoinGroupInput{
		TargetKind: "external_group",
		Platform:   "telegram",
		TargetID:   "-100999",
		TargetName: &tName,
		Mode:       "on_mention",
	}); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	gotID, gotModel, gotBadge, ok := s.resolveExternalGroupBot(ctx, "telegram", "-100999", "Hey @designer check the colors")
	if !ok || gotID != des.ID || gotModel != model || gotBadge != "[🎨 Designer]" {
		t.Fatalf("resolveExternalGroupBot = (%q,%q,%q,%v)", gotID, gotModel, gotBadge, ok)
	}
	if _, _, _, ok2 := s.resolveExternalGroupBot(ctx, "telegram", "-100999", "unrelated human chatter"); ok2 {
		t.Fatalf("expected unrelated message not to match on_mention bot")
	}

	// Default bot non-room turn produces nil botAuthor and empty soul override.
	s.turnBots.clear("th_plain")
	dbp := s.botPromptOverrides(ctx, "th_plain", turnprep.EnteredSend{})
	soulDef, idDef := dbp.SoulPath, dbp.IdentityPrompt
	if soulDef != "" || idDef != "" || dbp.MemoryDir != "" {
		t.Fatalf("expected empty overrides for default non-room turn, got soul=%q id=%q", soulDef, idDef)
	}
	if s.botAuthorForThread(ctx, "th_plain") != nil {
		t.Fatalf("expected nil botAuthor for plain default turn")
	}

	// Verify enteredSends parses botId and roomThreadId from generate_response frames.
	var es enteredSends
	frame, _ := json.Marshal(map[string]any{
		"type": "generate_response",
		"data": map[string]any{
			"threadId":     "th_room",
			"model":        model,
			"source":       "bot-room",
			"botId":        des.ID,
			"roomThreadId": "th_room",
		},
	})
	es.note("th_room", frame, true)
	got, took := es.take("th_room")
	if !took || got.BotID != des.ID || got.RoomThreadID != "th_room" || got.Source() != "bot-room" {
		t.Fatalf("enteredSends lost bot fields: took=%v got=%+v", took, got)
	}
	_ = jsonx.NewObject()
}

func TestThreadSendAndRunStatusForBotRooms(t *testing.T) {
	ctx := context.Background()
	db, dir := openBotsServerTestDB(t)
	reg := bots.NewRegistry(func() *sql.DB { return db }, dir)
	orch := bots.NewOrchestrator(reg)
	host := &serverBotHost{s: nil}
	svc := threads.New(func() string { return "" }, "", nil, nil, nil)
	gen := &genreg.Registry{}
	svc.EnableControls(&threads.Controls{Gen: gen})
	ths := &threadshttp.Service{
		DB:            func() *sql.DB { return db },
		PersistImages: func(stored []byte) ([]byte, bool) { return stored, true },
		Reindex:       func(context.Context, *sql.DB, string) (bool, error) { return true, nil },
	}
	svc.UserSave = ths.SaveTurnUser

	s, _ := watchServer(t, dir)
	s.db = db
	s.Threads = svc
	s.Bots = orch
	host.s = s
	orch.Attach(host)

	// Mark Node as awake (non-idle) to verify Bot Rooms still execute in Go rather than deferring.
	s.Child.Demand("test-node-awake")

	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	model := "openai:gpt-5"
	dev, err := reg.CreateBot(ctx, bots.CreateBotInput{Name: "Dev", Slug: "dev", Model: &model})
	if err != nil {
		t.Fatal(err)
	}
	room, err := orch.CreateRoom(ctx, bots.CreateRoomInput{
		Title:        "Feature Room",
		MemberBotIDs: []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pause room first to verify thread send unpauses and wakes it.
	if _, err := orch.PauseRoom(ctx, room.ThreadID, "manual"); err != nil {
		t.Fatal(err)
	}

	emptyRoom, err := orch.CreateRoom(ctx, bots.CreateRoomInput{Title: "Empty Room"})
	if err != nil {
		t.Fatal(err)
	}

	r := router.New("")
	r.Handle(http.MethodPost, "/api/threads/:threadId/send", "", true, s.threadSendIdle)
	r.Handle(http.MethodGet, "/api/threads/:threadId/run-status", "", false, s.runStatusIdle)

	postSend := func(tid, body, turnTok string, headers ...[2]string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+tid+"/send", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if turnTok != "" {
			req.Header.Set("X-Alma-Turn-Token", turnTok)
			req.Header.Set("X-Alma-Tool-Call-Id", "tc-1")
		}
		for _, h := range headers {
			req.Header.Set(h[0], h[1])
		}
		rt := r.Lookup(req)
		w := httptest.NewRecorder()
		if err := rt.Handler(w, req, []byte(body), false); err != nil {
			t.Fatalf("send %s unexpected err (deferred?): %v", tid, err)
		}
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	getStatus := func(tid string) (int, *jsonx.Object) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/threads/"+tid+"/run-status?reply=1", nil)
		rt := r.Lookup(req)
		w := httptest.NewRecorder()
		if err := rt.Handler(w, req, nil, false); err != nil {
			t.Fatalf("run-status %s unexpected err (deferred?): %v", tid, err)
		}
		v, err := jsonx.Parse(w.Body.Bytes())
		if err != nil {
			t.Fatalf("parse run-status: %v (%s)", err, w.Body.String())
		}
		o, _ := jsonx.AsObject(v)
		return w.Code, o
	}

	// Empty room returns 400 without saving an unanswerable message.
	if code, body := postSend(emptyRoom.ThreadID, `{"text":"hello"}`, ""); code != http.StatusBadRequest {
		t.Fatalf("empty room send: got %d %s, want 400", code, body)
	}

	// Specialist bot or default Alma inside a room lane cannot spoof owner send into a room via /send.
	botTok := orch.Tokens.Issue(bots.TurnTokenIdentity{BotID: dev.ID, ThreadID: "lane1", RoomThreadID: room.ThreadID})
	if code, body := postSend(room.ThreadID, `{"text":"spoof"}`, botTok); code != http.StatusForbidden {
		t.Fatalf("specialist bot send to room: got %d %s, want 403", code, body)
	}
	roomAlmaTok := orch.Tokens.Issue(bots.TurnTokenIdentity{BotID: bots.DefaultBotID, ThreadID: "lane_alma", RoomThreadID: room.ThreadID})
	if code, body := postSend(room.ThreadID, `{"text":"spoof-alma-lane"}`, roomAlmaTok, [2]string{"X-Alma-Thread-Id", "lane_alma"}); code != http.StatusForbidden {
		t.Fatalf("default bot room-lane send to room: got %d %s, want 403", code, body)
	}

	// Forged/expired/whitespace/mismatched-thread turn token or unauthenticated tool call must be rejected with 401.
	mainAlmaTok := orch.Tokens.Issue(bots.TurnTokenIdentity{BotID: bots.DefaultBotID, ThreadID: "th_main"})
	if code, body := postSend(room.ThreadID, `{"text":"mismatch-hdr"}`, mainAlmaTok, [2]string{"X-Alma-Thread-Id", "th_other"}); code != http.StatusUnauthorized {
		t.Fatalf("mismatched X-Alma-Thread-Id send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"mismatch-from","fromThreadId":"th_other"}`, mainAlmaTok, [2]string{"X-Alma-Thread-Id", "th_main"}); code != http.StatusUnauthorized {
		t.Fatalf("mismatched fromThreadId send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"forged"}`, "invalid-token"); code != http.StatusUnauthorized {
		t.Fatalf("invalid turn token send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"ws-tok"}`, "   ", [2]string{"X-Alma-Thread-Id", "th_main"}); code != http.StatusUnauthorized {
		t.Fatalf("whitespace turn token send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"body-tok","turnToken":"bad-body-tok"}`, "", [2]string{"X-Alma-Tool-Call-Id", "tc-body"}, [2]string{"X-Alma-Thread-Id", "th_main"}); code != http.StatusUnauthorized {
		t.Fatalf("invalid body turnToken send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"spoof-tool"}`, "", [2]string{"X-Alma-Tool-Call-Id", "tc-2"}); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated tool call send to room: got %d %s, want 401", code, body)
	}
	if code, body := postSend(room.ThreadID, `{"text":"room-tool"}`, "", [2]string{"X-Alma-Tool-Call-Id", "tc-3"}, [2]string{"X-Alma-Thread-Id", room.ThreadID}); code != http.StatusUnauthorized {
		t.Fatalf("room tool call without token: got %d %s, want 401", code, body)
	}

	// Default Alma in its own workspace chat (matching thread token) can send to a paused room:
	// returns 202 and immediately shows busy=true at t=0ms.
	code, body := postSend(room.ThreadID, `{"text":"Ship the PR","fromThreadId":"th_main"}`, mainAlmaTok, [2]string{"X-Alma-Thread-Id", "th_main"})
	if code != http.StatusAccepted || !strings.Contains(body, `"started":true`) {
		t.Fatalf("room send: got %d %s, want 202 started", code, body)
	}
	sc, stObj := getStatus(room.ThreadID)
	if sc != http.StatusOK || stObj.Val("busy") != true || stObj.Val("state") != "running" {
		t.Fatalf("immediate run-status at t=0ms: %d %s", sc, jsonx.MarshalString(stObj))
	}

	// Sending while room is already active returns 200 steered:true.
	code2, body2 := postSend(room.ThreadID, `{"text":"Also run tests"}`, "")
	if code2 != http.StatusOK || !strings.Contains(body2, `"steered":true`) {
		t.Fatalf("active room send: got %d %s, want 200 steered", code2, body2)
	}

	// Stop room lanes and verify run-status reflects Room Goal executing vs awaiting_plan_ok.
	orch.StopRoom(room.ThreadID)
	t.Cleanup(func() { orch.StopRoom(room.ThreadID) })
	deadline := time.Now().Add(2 * time.Second)
	for orch.IsRoomActive(room.ThreadID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if orch.IsRoomActive(room.ThreadID) {
		t.Fatal("room stayed active after StopRoom")
	}
	if _, err := orch.Goals.UpsertGoal(ctx, room.ThreadID, bots.UpsertGoalInput{
		Title:           "Goal 1",
		LeadBotID:       dev.ID,
		RequireApproval: true,
	}); err != nil {
		t.Fatal(err)
	}
	t1, err := orch.Goals.AddTask(ctx, room.ThreadID, bots.AddGoalTaskInput{Title: "Task 1", OwnerBotID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, "awaiting_plan_ok"); err != nil {
		t.Fatal(err)
	}
	_, stAwait := getStatus(room.ThreadID)
	if stAwait.Val("busy") != false {
		t.Fatalf("awaiting_plan_ok must not report busy=true: %s", jsonx.MarshalString(stAwait))
	}
	if _, err := orch.Goals.SetGoalStatus(ctx, room.ThreadID, "executing"); err != nil {
		t.Fatal(err)
	}
	running := "running"
	if _, err := orch.Goals.UpdateTask(ctx, t1.ID, bots.UpdateGoalTaskInput{Status: &running}); err != nil {
		t.Fatal(err)
	}
	_, stExec := getStatus(room.ThreadID)
	if stExec.Val("busy") != true {
		t.Fatalf("executing room goal with running task must report busy=true: %s", jsonx.MarshalString(stExec))
	}
	failed := "failed"
	if _, err := orch.Goals.UpdateTask(ctx, t1.ID, bots.UpdateGoalTaskInput{Status: &failed}); err != nil {
		t.Fatal(err)
	}
	_, stBlocked := getStatus(room.ThreadID)
	if stBlocked.Val("busy") != false {
		t.Fatalf("executing room goal with 0 running/ready tasks must report busy=false: %s", jsonx.MarshalString(stBlocked))
	}
}
