package board

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "score.txt"), []byte("100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "initial")
	return dir
}

func TestBoardAgentsUnlockedAndProjectRoundtrip(t *testing.T) {
	dir := initTestGitRepo(t)
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	svc := New(Options{File: dataFile})
	defer svc.Stop()

	// All Herdr coding agents + alma + acp:* should be accepted.
	for _, ag := range []string{"claude", "codex", "pi", "omp", "amp", "opencode", "devin", "hermes", "agy", "grok", "codebuddy", "alma", "acp:custom-runner"} {
		in := jsonx.NewObject()
		in.Set("name", "B-"+ag)
		in.Set("cwd", dir)
		in.Set("agent", ag)
		in.Set("parallel", float64(0))
		b, err := svc.CreateBoard(in)
		if err != nil {
			t.Fatalf("agent %q rejected: %v", ag, err)
		}
		if b.Val("agent") != ag {
			t.Fatalf("got agent %v, want %s", b.Val("agent"), ag)
		}
	}

	// Unknown agent still rejected.
	badIn := jsonx.NewObject()
	badIn.Set("name", "Bad")
	badIn.Set("agent", "unknown-agent")
	if _, err := svc.CreateBoard(badIn); err == nil {
		t.Fatal("expected unknown agent to fail")
	}

	// Declarative verify + autopilot + worktreeBase round-trip cleanly through .alma/boards.json.
	bIn := jsonx.NewObject()
	bIn.Set("name", "AutopilotProj")
	bIn.Set("cwd", dir)
	bIn.Set("project", true)
	bIn.Set("parallel", float64(0))
	bIn.Set("worktreeBase", "origin/main")
	verifyObj := jsonx.NewObject()
	verifyObj.Set("command", "cat score.txt")
	bIn.Set("verify", verifyObj)
	polObj := jsonx.NewObject()
	polObj.Set("enabled", true)
	polObj.Set("maxAttempts", 12)
	bIn.Set("autopilot", polObj)
	if _, err := svc.CreateBoard(bIn); err != nil {
		t.Fatalf("CreateBoard project: %v", err)
	}

	raw, err := os.ReadFile(ProjectFile(dir))
	if err != nil {
		t.Fatalf("read .alma/boards.json: %v", err)
	}
	if !strings.Contains(string(raw), `"worktreeBase": "origin/main"`) || !strings.Contains(string(raw), `"maxAttempts": 12`) {
		t.Fatalf("missing autopilot/worktreeBase in project file:\n%s", string(raw))
	}
}

func TestBoardAutopilotHTTPRoutesEndToEnd(t *testing.T) {
	dir := initTestGitRepo(t)
	h := newFake()
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	runEvents := 0
	svc := New(Options{
		File: dataFile,
		Host: func() Host { return h },
		RunChanged: func(_, _, _, _ string) {
			runEvents++
		},
	})
	defer svc.Stop()

	reg := router.New("")
	svc.Register(reg, "board")

	// 1. Auto-detect verify presets from repo folder.
	w, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/detect-verify?dir="+dir, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"go-test"`) {
		t.Fatalf("detect-verify failed (%d): %s", w.Code, w.Body.String())
	}

	// 2. Create board + import program.md.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards", `{"name":"Perf","cwd":"`+dir+`","parallel":0}`)
	if w.Code != 200 {
		t.Fatalf("create board (%d): %s", w.Code, w.Body.String())
	}
	bv, _ := jsonx.Parse(w.Body.Bytes())
	bo, _ := jsonx.AsObject(bv)
	boardObj, _ := jsonx.AsObject(bo.Val("board"))
	bid, _ := boardObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/import-program",
		`{"content":"# Speedup\nRun `+"`uv run train.py`"+` and minimize val_bpb with simplicity criterion. Only edit train.py, never prepare.py."}`)
	if w.Code != 200 {
		t.Fatalf("import-program (%d): %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"val_bpb"`) || !strings.Contains(w.Body.String(), `"prepare.py"`) {
		t.Fatalf("import-program unexpected body: %s", w.Body.String())
	}

	// 3. Create card with real local verify command & start autopilot via HTTP.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards",
		`{"title":"Optimize score","verify":{"command":"cat score.txt","metric":{"name":"score","parser":"regex","pattern":"([0-9.]+)","direction":"lower","target":50}},"autopilot":{"enabled":true,"maxAttempts":5}}`)
	if w.Code != 200 {
		t.Fatalf("add card (%d): %s", w.Code, w.Body.String())
	}
	cv, _ := jsonx.Parse(w.Body.Bytes())
	co, _ := jsonx.AsObject(cv)
	cardObj, _ := jsonx.AsObject(co.Val("card"))
	cid, _ := cardObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/start", `{}`)
	if w.Code != 200 {
		t.Fatalf("start run (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()

	// Verify run detail & overview & board runs routes.
	w, _ = routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid+"/run", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"baselineMetric":100`) {
		t.Fatalf("get run (%d): %s", w.Code, w.Body.String())
	}

	// Queue an idea.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/queue", `{"text":"Try halving loop count","tag":"perf"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Try halving loop count") {
		t.Fatalf("queue idea (%d): %s", w.Code, w.Body.String())
	}

	// Simulate edit in track worktree -> checkpoint verify -> target reached (40 <= 50)!
	rw, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid+"/run", "")
	runV, _ := jsonx.Parse(rw.Body.Bytes())
	runRoot, _ := jsonx.AsObject(runV)
	runState, _ := jsonx.AsObject(runRoot.Val("run"))
	tracks, _ := runState.Val("tracks").([]any)
	if len(tracks) == 0 {
		t.Fatalf("expected >= 1 track")
	}
	tr0, _ := jsonx.AsObject(tracks[0])
	wtPath, _ := tr0.Val("worktreePath").(string)
	if wtPath == "" {
		t.Fatalf("expected track worktreePath")
	}
	if err := os.WriteFile(filepath.Join(wtPath, "score.txt"), []byte("40\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/check", `{"hypothesis":"Drop score to 40","tag":"perf"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"kept"`) {
		t.Fatalf("check run (%d): %s", w.Code, w.Body.String())
	}

	// Inspect attempt diff.
	attV, _ := jsonx.Parse(w.Body.Bytes())
	attRoot, _ := jsonx.AsObject(attV)
	attObj, _ := jsonx.AsObject(attRoot.Val("attempt"))
	attID, _ := attObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid+"/run/attempts/"+attID, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "-100") || !strings.Contains(w.Body.String(), "+40") {
		t.Fatalf("attempt detail diff (%d): %s", w.Code, w.Body.String())
	}

	// Overview & board runs endpoints.
	w, _ = routetest.Do(t, reg, http.MethodGet, "/api/boards/overview", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Optimize score"`) {
		t.Fatalf("overview (%d): %s", w.Code, w.Body.String())
	}
	w, _ = routetest.Do(t, reg, http.MethodGet, "/api/boards/"+bid+"/runs", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"totalKept":1`) {
		t.Fatalf("board runs (%d): %s", w.Code, w.Body.String())
	}

	// Land winning branch back onto main and verify score.txt on main == 40.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/land", `{"strategy":"merge","markDone":true}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("land run (%d): %s", w.Code, w.Body.String())
	}
	gotMain, _ := os.ReadFile(filepath.Join(dir, "score.txt"))
	if strings.TrimSpace(string(gotMain)) != "40" {
		t.Fatalf("main score.txt after land = %q, want 40", string(gotMain))
	}
	if runEvents == 0 {
		t.Fatalf("expected RunChanged callbacks to fire")
	}
}

func TestBoardAutopilotZeroManualVerifyCommandWithLLM(t *testing.T) {
	dir := initTestGitRepo(t)
	h := newFake()
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	llmCalls := 0
	svc := New(Options{
		File: dataFile,
		Host: func() Host { return h },
		Review: func(_ context.Context, _, _ string, _ string) (string, error) {
			llmCalls++
			return `{"command":"cat score.txt","metric":{"name":"score","parser":"regex","pattern":"([0-9.]+)","direction":"lower"},"summary":"Auto-detected score check"}`, nil
		},
	})
	defer svc.Stop()

	reg := router.New("")
	svc.Register(reg, "board")

	// 1. POST /api/boards/detect-verify previews & dry-runs via LLM.
	w, _ := routetest.Do(t, reg, http.MethodPost, "/api/boards/detect-verify",
		`{"dir":"`+dir+`","title":"Lower score","dryRun":true}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"source":"llm"`) || !strings.Contains(w.Body.String(), `"cat score.txt"`) {
		t.Fatalf("POST detect-verify failed (%d): %s", w.Code, w.Body.String())
	}

	// 2. Create a board and card with ZERO manual verify command, and start Autopilot directly!
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards", `{"name":"AutoZero","cwd":"`+dir+`","parallel":0,"autopilot":{"enabled":true}}`)
	if w.Code != 200 {
		t.Fatalf("create board (%d): %s", w.Code, w.Body.String())
	}
	bv, _ := jsonx.Parse(w.Body.Bytes())
	bo, _ := jsonx.AsObject(bv)
	boardObj, _ := jsonx.AsObject(bo.Val("board"))
	bid, _ := boardObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards", `{"title":"Speed up score"}`)
	if w.Code != 200 {
		t.Fatalf("add card (%d): %s", w.Code, w.Body.String())
	}
	cv, _ := jsonx.Parse(w.Body.Bytes())
	co, _ := jsonx.AsObject(cv)
	cardObj, _ := jsonx.AsObject(co.Val("card"))
	cid, _ := cardObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/start", `{}`)
	if w.Code != 200 {
		t.Fatalf("start run without manual verify failed (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()

	w, _ = routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid+"/run", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"autoGenerated":true`) || !strings.Contains(w.Body.String(), `"baselineMetric":100`) {
		t.Fatalf("expected auto-resolved verify & baseline 100 (%d): %s", w.Code, w.Body.String())
	}
	if llmCalls < 2 {
		t.Fatalf("expected LLM resolver to run for preview and start, got %d calls", llmCalls)
	}
}

func TestBoardAutopilotWorktreeIsolationMultiCardAndMultiTrack(t *testing.T) {
	dir := initTestGitRepo(t)
	h := newFake()
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	svc := New(Options{
		File: dataFile,
		Host: func() Host { return h },
	})
	defer svc.Stop()

	reg := router.New("")
	svc.Register(reg, "board")

	w, _ := routetest.Do(t, reg, http.MethodPost, "/api/boards", `{"name":"IsoBoard","cwd":"`+dir+`","parallel":0}`)
	if w.Code != 200 {
		t.Fatalf("create board (%d): %s", w.Code, w.Body.String())
	}
	bv, _ := jsonx.Parse(w.Body.Bytes())
	bo, _ := jsonx.AsObject(bv)
	boardObj, _ := jsonx.AsObject(bo.Val("board"))
	bid, _ := boardObj.Val("id").(string)

	// Create Card 1 (2 tracks) and Card 2 (1 track) on the SAME board.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards",
		`{"title":"Card One","verify":{"command":"cat score.txt"},"autopilot":{"enabled":true,"tracks":[{"id":"t1"},{"id":"t2"}]}}`)
	if w.Code != 200 {
		t.Fatalf("add card 1 (%d): %s", w.Code, w.Body.String())
	}
	c1v, _ := jsonx.Parse(w.Body.Bytes())
	c1o, _ := jsonx.AsObject(c1v)
	c1Obj, _ := jsonx.AsObject(c1o.Val("card"))
	cid1, _ := c1Obj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards",
		`{"title":"Card Two","verify":{"command":"cat score.txt"},"autopilot":{"enabled":true}}`)
	if w.Code != 200 {
		t.Fatalf("add card 2 (%d): %s", w.Code, w.Body.String())
	}
	c2v, _ := jsonx.Parse(w.Body.Bytes())
	c2o, _ := jsonx.AsObject(c2v)
	c2Obj, _ := jsonx.AsObject(c2o.Val("card"))
	cid2, _ := c2Obj.Val("id").(string)

	// Start Card 1 (2 tracks).
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid1+"/run/start", `{}`)
	if w.Code != 200 {
		t.Fatalf("start card 1 (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()

	getTracks := func(cid string) []*jsonx.Object {
		t.Helper()
		rw, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid+"/run", "")
		if rw.Code != 200 {
			t.Fatalf("get run %s (%d): %s", cid, rw.Code, rw.Body.String())
		}
		v, _ := jsonx.Parse(rw.Body.Bytes())
		root, _ := jsonx.AsObject(v)
		runObj, _ := jsonx.AsObject(root.Val("run"))
		arr, _ := runObj.Val("tracks").([]any)
		out := make([]*jsonx.Object, len(arr))
		for i, item := range arr {
			out[i], _ = jsonx.AsObject(item)
		}
		return out
	}

	c1Tracks := getTracks(cid1)
	if len(c1Tracks) != 2 {
		t.Fatalf("expected 2 tracks on card 1, got %d", len(c1Tracks))
	}
	wt1a, _ := c1Tracks[0].Val("worktreePath").(string)
	wt1b, _ := c1Tracks[1].Val("worktreePath").(string)
	pane1a, _ := c1Tracks[0].Val("paneId").(string)
	pane1b, _ := c1Tracks[1].Val("paneId").(string)

	if wt1a == "" || wt1b == "" || wt1a == wt1b {
		t.Fatalf("card 1 tracks collided: t1=%q t2=%q", wt1a, wt1b)
	}
	wtParent := filepath.Join(svc.filesDir, bid, "worktrees")
	if filepath.Dir(wt1a) != wtParent || filepath.Dir(wt1b) != wtParent {
		t.Fatalf("expected track worktrees under %q, got %q and %q", wtParent, wt1a, wt1b)
	}

	// Write distinct files in Card 1's tracks before starting Card 2.
	if err := os.WriteFile(filepath.Join(wt1a, "edit.txt"), []byte("c1-t1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt1b, "edit.txt"), []byte("c1-t2"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Start Card 2 on the SAME board -> MUST NOT clobber Card 1's worktrees!
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid2+"/run/start", `{}`)
	if w.Code != 200 {
		t.Fatalf("start card 2 (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()

	c2Tracks := getTracks(cid2)
	if len(c2Tracks) != 1 {
		t.Fatalf("expected 1 track on card 2, got %d", len(c2Tracks))
	}
	wt2a, _ := c2Tracks[0].Val("worktreePath").(string)
	if wt2a == "" || wt2a == wt1a || wt2a == wt1b || filepath.Dir(wt2a) != wtParent {
		t.Fatalf("card 2 worktree path invalid or collided: wt2a=%q wt1a=%q wt1b=%q", wt2a, wt1a, wt1b)
	}
	if err := os.WriteFile(filepath.Join(wt2a, "edit.txt"), []byte("c2-t1"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Confirm Card 1's worktrees and edits are completely untouched after starting Card 2.
	if got, err := os.ReadFile(filepath.Join(wt1a, "edit.txt")); err != nil || string(got) != "c1-t1" {
		t.Fatalf("card 1 t1 clobbered: got=%q err=%v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(wt1b, "edit.txt")); err != nil || string(got) != "c1-t2" {
		t.Fatalf("card 1 t2 clobbered: got=%q err=%v", string(got), err)
	}

	// Both track panes of Card 1 resolve via ByPane, and Gather does not re-gather t2.
	for _, pid := range []string{pane1a, pane1b} {
		bw, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/by-pane/"+pid, "")
		if bw.Code != 200 || !strings.Contains(bw.Body.String(), cid1) {
			t.Fatalf("by-pane %s (%d): %s", pid, bw.Code, bw.Body.String())
		}
	}
	gw, _ := routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/gather", `{}`)
	if gw.Code != 200 || !strings.Contains(gw.Body.String(), `"added":0`) {
		t.Fatalf("gather should skip active autopilot track panes (%d): %s", gw.Code, gw.Body.String())
	}

	// Stop Card 1 with cleanWorktrees=true -> removes ONLY Card 1's worktrees; Card 2 & parent survive!
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid1+"/run/stop", `{"cleanWorktrees":true}`)
	if w.Code != 200 {
		t.Fatalf("stop card 1 (%d): %s", w.Code, w.Body.String())
	}
	for _, gone := range []string{wt1a, wt1b} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected stopped card 1 worktree %q removed, err=%v", gone, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(wt2a, "edit.txt")); err != nil || string(got) != "c2-t1" {
		t.Fatalf("card 2 worktree damaged by card 1 cleanup: got=%q err=%v", string(got), err)
	}
	if info, err := os.Stat(wtParent); err != nil || !info.IsDir() {
		t.Fatalf("expected worktrees parent dir %q intact: err=%v", wtParent, err)
	}
}

func TestBoardAutopilotStartCardRunGuardsTrackedAndLiveChat(t *testing.T) {
	dir := initTestGitRepo(t)
	h := newFake()
	h.spaces = []Workspace{{ID: "w1", Label: "alma", Folder: dir}}
	h.panes = []*Pane{{PaneID: "w1:ext1", WorkspaceID: "w1", Workspace: "alma", Agent: "pi", AgentStatus: "working", TurnTitle: "External Pi session"}}
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	svc := New(Options{
		File: dataFile,
		Host: func() Host { return h },
	})
	defer svc.Stop()

	reg := router.New("")
	svc.Register(reg, "board")

	w, _ := routetest.Do(t, reg, http.MethodPost, "/api/boards", `{"name":"GuardBoard","cwd":"`+dir+`","parallel":0}`)
	if w.Code != 200 {
		t.Fatalf("create board (%d): %s", w.Code, w.Body.String())
	}
	bv, _ := jsonx.Parse(w.Body.Bytes())
	bo, _ := jsonx.AsObject(bv)
	boardObj, _ := jsonx.AsObject(bo.Val("board"))
	bid, _ := boardObj.Val("id").(string)

	// 1. Gather creates a tracked: true card bound to w1:ext1.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/gather", `{}`)
	if w.Code != 200 {
		t.Fatalf("gather (%d): %s", w.Code, w.Body.String())
	}
	gv, _ := jsonx.Parse(w.Body.Bytes())
	goObj, _ := jsonx.AsObject(gv)
	gatheredIDs, _ := goObj.Val("cards").([]any)
	if len(gatheredIDs) != 1 {
		t.Fatalf("expected 1 gathered card, got %v", gatheredIDs)
	}
	trackedCardID, _ := gatheredIDs[0].(string)

	startedBefore := len(h.started)
	// Starting Autopilot on tracked card WITHOUT force -> rejected with 409 tracked_card, no pane spawned.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+trackedCardID+"/run/start", `{"verify":{"command":"cat score.txt"}}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"tracked_card"`) {
		t.Fatalf("expected 409 tracked_card, got (%d): %s", w.Code, w.Body.String())
	}
	if len(h.started) != startedBefore {
		t.Fatalf("tracked card guard leaked pane start: before=%d after=%d", startedBefore, len(h.started))
	}
	// Non-boolean force rejected with 400.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+trackedCardID+"/run/start", `{"force":"yes"}`)
	if w.Code != 400 {
		t.Fatalf("expected 400 on non-bool force, got (%d): %s", w.Code, w.Body.String())
	}

	// Explicit force: true succeeds, clears tracked, and rebinds c.Chat to the new autopilot pane (no stranded old c.Chat).
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+trackedCardID+"/run/start", `{"force":true,"verify":{"command":"cat score.txt"}}`)
	if w.Code != 200 {
		t.Fatalf("force start on tracked card failed (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()

	cw, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+trackedCardID, "")
	cv, _ := jsonx.Parse(cw.Body.Bytes())
	co, _ := jsonx.AsObject(cv)
	cardObj, _ := jsonx.AsObject(co.Val("card"))
	chatObj, _ := jsonx.AsObject(cardObj.Val("chat"))
	newPane, _ := chatObj.Val("paneId").(string)
	if newPane == "" || newPane == "w1:ext1" {
		t.Fatalf("expected c.Chat rebound to new autopilot pane after force, got %q", newPane)
	}
	if cardObj.Val("tracked") == true {
		t.Fatalf("expected tracked flag cleared after force autopilot takeover")
	}

	// 2. Non-tracked card with a live c.Chat (from RunCard) rejected without force.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards", `{"title":"Regular Live Card"}`)
	if w.Code != 200 {
		t.Fatalf("add regular card (%d): %s", w.Code, w.Body.String())
	}
	rcV, _ := jsonx.Parse(w.Body.Bytes())
	rcO, _ := jsonx.AsObject(rcV)
	rcCard, _ := jsonx.AsObject(rcO.Val("card"))
	liveCardID, _ := rcCard.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+liveCardID+"/run", `{}`)
	if w.Code != 200 {
		t.Fatalf("RunCard (%d): %s", w.Code, w.Body.String())
	}
	rcAfterV, _ := jsonx.Parse(w.Body.Bytes())
	rcAfterO, _ := jsonx.AsObject(rcAfterV)
	rcAfterCard, _ := jsonx.AsObject(rcAfterO.Val("card"))
	rcAfterChat, _ := jsonx.AsObject(rcAfterCard.Val("chat"))
	origLivePane, _ := rcAfterChat.Val("paneId").(string)
	if origLivePane == "" {
		t.Fatalf("expected live chat pane after RunCard")
	}

	startedBefore = len(h.started)
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+liveCardID+"/run/start", `{"verify":{"command":"cat score.txt"}}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"chat_active"`) {
		t.Fatalf("expected 409 chat_active for live c.Chat, got (%d): %s", w.Code, w.Body.String())
	}
	if len(h.started) != startedBefore {
		t.Fatalf("live-chat guard leaked duplicate pane start")
	}

	// With force: true, succeeds and rebinds c.Chat to the new autopilot pane.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+liveCardID+"/run/start", `{"force":true,"verify":{"command":"cat score.txt"}}`)
	if w.Code != 200 {
		t.Fatalf("force start on live-chat card failed (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()
	cw2, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+liveCardID, "")
	cv2, _ := jsonx.Parse(cw2.Body.Bytes())
	co2, _ := jsonx.AsObject(cv2)
	cardObj2, _ := jsonx.AsObject(co2.Val("card"))
	chatObj2, _ := jsonx.AsObject(cardObj2.Val("chat"))
	forcedPane, _ := chatObj2.Val("paneId").(string)
	if forcedPane == "" || forcedPane == origLivePane {
		t.Fatalf("expected c.Chat rebound from %q to new pane, got %q", origLivePane, forcedPane)
	}

	// 3. After stopping and closing the pane (c.Chat is stale/gone), StartCardRun succeeds WITHOUT force and rebinds c.Chat.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+liveCardID+"/run/stop", `{}`)
	if w.Code != 200 {
		t.Fatalf("stop run (%d): %s", w.Code, w.Body.String())
	}
	h.remove(forcedPane)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+liveCardID+"/run/start", `{"verify":{"command":"cat score.txt"}}`)
	if w.Code != 200 {
		t.Fatalf("restart after gone chat failed (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()
	cw3, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+liveCardID, "")
	cv3, _ := jsonx.Parse(cw3.Body.Bytes())
	co3, _ := jsonx.AsObject(cv3)
	cardObj3, _ := jsonx.AsObject(co3.Val("card"))
	chatObj3, _ := jsonx.AsObject(cardObj3.Val("chat"))
	reboundPane, _ := chatObj3.Val("paneId").(string)
	if reboundPane == "" || reboundPane == forcedPane {
		t.Fatalf("expected stale c.Chat %q rebound to new pane, got %q", forcedPane, reboundPane)
	}
}

func TestBoardAutopilotVerifyPreflightFailsFastBeforeSpawningTracks(t *testing.T) {
	dir := initTestGitRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "check.sh"), []byte("#!/bin/sh\ncat score.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := newFake()
	dataFile := filepath.Join(t.TempDir(), "boards.json")
	svc := New(Options{
		File: dataFile,
		Host: func() Host { return h },
	})
	defer svc.Stop()

	reg := router.New("")
	svc.Register(reg, "board")

	w, _ := routetest.Do(t, reg, http.MethodPost, "/api/boards", `{"name":"PreflightBoard","cwd":"`+dir+`","parallel":0}`)
	if w.Code != 200 {
		t.Fatalf("create board (%d): %s", w.Code, w.Body.String())
	}
	bv, _ := jsonx.Parse(w.Body.Bytes())
	bo, _ := jsonx.AsObject(bv)
	boardObj, _ := jsonx.AsObject(bo.Val("board"))
	bid, _ := boardObj.Val("id").(string)

	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/"+bid+"/cards", `{"title":"Preflight Card"}`)
	if w.Code != 200 {
		t.Fatalf("add card (%d): %s", w.Code, w.Body.String())
	}
	cv, _ := jsonx.Parse(w.Body.Bytes())
	co, _ := jsonx.AsObject(cv)
	cardObj, _ := jsonx.AsObject(co.Val("card"))
	cid, _ := cardObj.Val("id").(string)

	// Unrunnable explicit verify.command -> fails fast with 400 BEFORE spawning any pane!
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/start",
		`{"verify":{"command":"FOO=1 definitely-missing-verify-bin-xyz --check"}}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "definitely-missing-verify-bin-xyz") {
		t.Fatalf("expected 400 preflight error, got (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()
	if len(h.started) != 0 {
		t.Fatalf("expected 0 panes started after preflight failure, got %d", len(h.started))
	}
	// Rejected verify command must not pollute the card.
	cw, _ := routetest.Do(t, reg, http.MethodGet, "/api/boards/cards/"+cid, "")
	if strings.Contains(cw.Body.String(), "definitely-missing-verify-bin-xyz") {
		t.Fatalf("rejected verify command should not be persisted on card: %s", cw.Body.String())
	}

	// Valid env-prefixed relative script passes preflight and starts cleanly.
	w, _ = routetest.Do(t, reg, http.MethodPost, "/api/boards/cards/"+cid+"/run/start",
		`{"verify":{"command":"FOO=1 ./scripts/check.sh"}}`)
	if w.Code != 200 {
		t.Fatalf("valid relative script verify failed (%d): %s", w.Code, w.Body.String())
	}
	svc.Wait()
	if len(h.started) != 1 {
		t.Fatalf("expected 1 pane started for valid verify command, got %d", len(h.started))
	}
}
