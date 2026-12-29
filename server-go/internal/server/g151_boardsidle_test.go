package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodechild"
)

// G151: GET /api/boards from boards.json, as a Node started now lists it.
func TestG151BoardsIdleList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "boards.json")
	list := func() (string, bool) {
		t.Helper()
		l, ok := boardsIdleList(file, nil)
		return jsonx.MarshalString(l), ok
	}
	if got, ok := list(); !ok || got != `[]` {
		t.Fatal("no file:", got, ok)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"boards":[`)
	if got, ok := list(); !ok || got != `[]` {
		t.Fatal("torn file:", got, ok)
	}
	write(`null`)
	if got, ok := list(); !ok || got != `[]` {
		t.Fatal("null:", got, ok)
	}
	boards := `{"boards":[
		{"id":"b1","name":"Alma","parallel":5,"follow":false,"createdAt":"2026-12-01T00:00:00.000Z","updatedAt":"2026-12-02T00:00:00.000Z"},
		{"id":"b2","name":"Side","parallel":0,"follow":true,"createdAt":"2026-12-01T00:00:00.000Z","updatedAt":"2026-12-01T00:00:00.000Z"},
		{"id":"","name":"no id"},
		"junk"],
	"cards":[
		{"id":"c1","boardId":"b1","column":"review","title":"Fix login","order":0},
		{"id":"c2","boardId":"b1","column":"done","title":"Ship","order":0},
		{"id":"c3","boardId":"b1","column":"todo","title":"Failed to start","error":"herdr down","order":0},
		{"id":"c4","boardId":"b2","column":"todo","title":"By hand","order":0},
		{"id":"c5","boardId":"gone","column":"doing"},
		{"id":"c6","boardId":"b2","column":"later"},
		{"boardId":"b2","column":"doing"}` + "%s" + `]}`
	write(strings.Replace(boards, "%s", "", 1))
	want := `[{"id":"b1","name":"Alma","parallel":5,"follow":false,"createdAt":"2026-12-01T00:00:00.000Z","updatedAt":"2026-12-02T00:00:00.000Z","counts":{"todo":1,"doing":0,"review":1,"done":1,"needsYou":0},"supportsPlanning":true},` +
		`{"id":"b2","name":"Side","parallel":0,"follow":true,"createdAt":"2026-12-01T00:00:00.000Z","updatedAt":"2026-12-01T00:00:00.000Z","counts":{"todo":1,"doing":0,"review":0,"done":0,"needsYou":0},"supportsPlanning":true}]`
	if got, ok := list(); !ok || got != want {
		t.Fatalf("got %v %s\nwant %s", ok, got, want)
	}
	// A board whose folder's remote is on GitHub says so.
	repo := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:acme/app.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd, _ := json.Marshal(repo)
	write(strings.Replace(strings.Replace(boards, "%s", "", 1), `"name":"Side",`, `"name":"Side","cwd":`+string(cwd)+`,`, 1))
	if got, ok := list(); !ok || !strings.HasSuffix(got, `"needsYou":0},"supportsPlanning":true,"issueRemote":{"provider":"github","host":"github.com","repo":"acme/app"}}]`) {
		t.Fatalf("issueRemote: %v %s", ok, got)
	}
	// Node's to answer: a card In progress, a card auto-run would start,
	// an id this port does not compare as Node does, a board that syncs
	// its issues or a project.
	for name, c := range map[string]string{
		"doing":        strings.Replace(boards, "%s", `,{"id":"c7","boardId":"b2","column":"doing"}`, 1),
		"auto-run":     strings.Replace(strings.Replace(boards, "%s", "", 1), `"parallel":0`, `"parallel":2`, 1),
		"undefined":    strings.Replace(strings.Replace(boards, "%s", "", 1), `"parallel":0,`, ``, 1),
		"numbered id":  strings.Replace(strings.Replace(boards, "%s", "", 1), `{"id":"","name":"no id"}`, `{"id":7,"name":"seven"}`, 1),
		"todo waiting": strings.Replace(boards, "%s", `,{"id":"c8","boardId":"b1","column":"todo"}`, 1),
		"issues":       strings.Replace(strings.Replace(boards, "%s", "", 1), `"name":"Side",`, `"name":"Side","issues":{"provider":"github","host":"github.com","repo":"acme/app"},`, 1),
		"project":      strings.Replace(strings.Replace(boards, "%s", "", 1), `"name":"Side",`, `"name":"Side","projectSync":{"provider":"github","host":"github.com","owner":"acme","number":5},`, 1),
	} {
		write(c)
		if got, ok := list(); ok {
			t.Errorf("%s: answered %s", name, got)
		}
	}
	manualBoards := strings.Replace(strings.Replace(strings.Replace(boards, "%s", "", 1), `"parallel":0`, `"parallel":2`, 1), `"title":"By hand","order":0`, `"title":"By hand","manual":true,"order":0`, 1)
	write(manualBoards)
	if got, ok := list(); !ok || !strings.Contains(got, `"supportsPlanning":true`) {
		t.Fatalf("manual card should remain idle-answerable: %v %s", ok, got)
	}
	for p, runs := range map[string]bool{`null`: false, `0`: false, `-1`: false, `false`: false, `""`: false, `"3"`: true, `true`: true, `{}`: true} {
		v, _ := jsonx.Parse([]byte(p))
		if boardAutoRuns(v) != runs {
			t.Errorf("parallel %s: %v", p, !runs)
		}
	}
}

func g151Swarm(t *testing.T, dir, id, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id, "swarm.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// G151: GET /api/herdr/swarms from the swarms' folders, with herdr's panes.
func TestG151SwarmsIdleList(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "swarms")
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	ms := float64(now.UnixMilli())
	iso := func(d time.Duration) string { return now.Add(d).UTC().Format(isoLayoutG151) }
	if l, ok := swarmsIdleList(dir, nil, ms); !ok || jsonx.MarshalString(l) != `[]` {
		t.Fatal("no folder:", l, ok)
	}
	g151Swarm(t, dir, "sw_a", `{"id":"sw_a","title":"Fix login","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z",
		"done":{"seq":3,"at":"2026-01-02T00:00:00.000Z","summary":"ok"},
		"members":{
			"coordinator":{"name":"coordinator","role":"coordinator","paneId":"w1:p1","agent":"claude","joinedAt":"2026-01-01T00:00:00.000Z"},
			"w1":{"name":"w1","role":"worker","paneId":"w1:p2","agent":"codex","done":true,"joinedAt":"2026-01-01T00:00:00.000Z"},
			"w2":{"name":"w2","role":"worker","paneId":"w1:p3","agent":"pi","killed":true,"joinedAt":"2026-01-01T00:00:00.000Z"},
			"w3":{"name":"w3","role":"worker","paneId":"w1:p4","agent":"claude","joinedAt":"2026-01-01T00:00:00.000Z"},
			"w4":{"name":"w4","role":"worker","paneId":"w1:p9","agent":"claude","joinedAt":"`+iso(-time.Minute)+`"}}}`)
	g151Swarm(t, dir, "sw_b", `{"id":"sw_b","createdAt":"2026-03-01T00:00:00.000Z","updatedAt":"2026-03-01T00:00:00.000Z","done":{"seq":0},"members":{}}`)
	g151Swarm(t, dir, "sw_c", `{"id":"sw_c","members":null}`)
	os.MkdirAll(filepath.Join(dir, "not_a_swarm"), 0o755)
	g151Swarm(t, dir, "sw_d", `{"torn`)

	snap, _ := jsonx.Parse([]byte(`{"panes":[
		{"pane_id":"w1:p1","agent":"claude","agent_status":"working"},
		{"pane_id":"w1:p2","agent":"codex","agent_status":"idle"},
		{"pane_id":"w1:p4","agent":null,"agent_status":"unknown"}]}`))
	b := `{"id":"sw_b","done":true,"updatedAt":"2026-03-01T00:00:00.000Z","panes":[],"coordinatorPane":"","counts":{"members":0,"working":0,"waiting":0,"blocked":0,"starting":0,"stopped":0,"done":0,"workers":0}}`
	a := `{"id":"sw_a","title":"Fix login","done":true,"updatedAt":"2026-01-02T00:00:00.000Z","panes":["w1:p1","w1:p2","w1:p4","w1:p9"],"coordinatorPane":"w1:p1","counts":`
	if l, ok := swarmsIdleList(dir, snap.(*jsonx.Object), ms); !ok || jsonx.MarshalString(l) != `[`+b+`,`+a+`{"members":4,"working":1,"waiting":1,"blocked":0,"starting":1,"stopped":1,"done":1,"workers":3}}]` {
		t.Fatal("online:", jsonx.MarshalString(l), ok)
	}
	if l, ok := swarmsIdleList(dir, nil, ms); !ok || jsonx.MarshalString(l) != `[`+b+`,`+a+`{"members":4,"working":0,"waiting":4,"blocked":0,"starting":0,"stopped":0,"done":1,"workers":3}}]` {
		t.Fatal("offline:", jsonx.MarshalString(l), ok)
	}
	// A swarm still at work is Node's to follow (and lazyBootNeed's).
	g151Swarm(t, dir, "sw_e", `{"id":"sw_e","title":"Now","updatedAt":"`+iso(-time.Hour)+`","members":{}}`)
	if l, ok := swarmsIdleList(dir, nil, ms); ok {
		t.Fatal("active swarm answered:", jsonx.MarshalString(l))
	}
	if !activeSwarm(dir, now) {
		t.Fatal("not active for lazyBootNeed")
	}
	g151Swarm(t, dir, "sw_e", `{"id":"sw_e","title":"Now","updatedAt":"yesterday","members":{}}`)
	if _, ok := swarmsIdleList(dir, nil, ms); ok {
		t.Fatal("answered an updatedAt it does not sort as Node")
	}
}

// The routes: answered while Node is idle, Node's otherwise.
func TestG151BoardsIdleRoutes(t *testing.T) {
	data := t.TempDir()
	t.Setenv("ALMA_DATA_DIR", data)
	t.Setenv("ALMA_NODE_GEN_LAZY_BOARDS", "")
	os.WriteFile(filepath.Join(data, "boards.json"), []byte(`{"boards":[{"id":"b1","name":"Alma","parallel":5}],"cards":[]}`), 0o644)
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true})}
	get := func(h func(http.ResponseWriter, *http.Request, []byte, bool) error, p string) (string, error) {
		w := httptest.NewRecorder()
		err := h(w, httptest.NewRequest(http.MethodGet, p, nil), nil, false)
		return strings.TrimSpace(w.Body.String()), err
	}
	if body, err := get(s.boardsIdle, "/api/boards"); err != nil || body != `{"boards":[{"id":"b1","name":"Alma","parallel":5,"counts":{"todo":0,"doing":0,"review":0,"done":0,"needsYou":0},"supportsPlanning":true}]}` {
		t.Fatal(body, err)
	}
	// herdr on Node: its hub's state is not Go's to read.
	if _, err := get(s.swarmsIdle, "/api/herdr/swarms"); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	if r := s.Child.WakeReason(); r != "" {
		t.Fatal("Node woken:", r)
	}
	t.Setenv("ALMA_NODE_GEN_LAZY_BOARDS", "1")
	if _, err := get(s.boardsIdle, "/api/boards"); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal("kill switch:", err)
	}
}

// board.ts, swarm.ts and core.ts as ported.
func TestG151BoardsIdleNodeSource(t *testing.T) {
	for file, wants := range map[string][]string{
		"board/board.ts": {
			"this.boards = Array.isArray(raw.boards) ? raw.boards.filter(b => b?.id && b.name) : [];",
			"this.cards = Array.isArray(raw.cards) ? raw.cards.filter(c => c?.id && ids.has(c.boardId) && (COLUMNS as readonly string[]).includes(c.column)) : [];",
			"export const COLUMNS = ['todo', 'doing', 'review', 'done'] as const;",
			"    list(): BoardView[] {\n        this.syncProjects();\n        const panes = this.panes();\n        return this.boards.filter(b => !this.absent.has(b.id)).map(b => this.boardView(b, panes));",
			"needsYou: status === 'blocked' && c.column === 'doing',",
			"const counts = { todo: 0, doing: 0, review: 0, done: 0, needsYou: 0 };",
			"return { ...b, counts, supportsPlanning: true };",
			"const remote = b.issues ? { provider: b.issues.provider, host: b.issues.host, repo: b.issues.repo } : this.remoteOf(b);",
			"if (remote) return { ...b, counts, supportsPlanning: true, issueRemote: remote };",
			"if (!board || board.parallel <= 0 || this.absent.has(boardId) || this.autoRunning.has(boardId)) return;",
			"const next = this.cardsOf(boardId, 'todo').find(c => !c.manual && !c.error && !this.starting.has(c.id));",
			"if (c.column !== 'doing' || !c.chat || this.starting.has(c.id)) continue;",
		},
		"board/routes.ts": {"route('get', '/api/boards', () => ({ boards: boards.list() }));"},
		"swarm/routes.ts": {"route('get', '/api/herdr/swarms', () => swarms.list());"},
		"swarm/swarm.ts": {
			"ids = fs.readdirSync(this.options.dir).filter(n => n.startsWith('sw_'));",
			"if (!s?.id || !s.members) continue;",
			".sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))\n                .slice(0, 50)",
			"done: !!s.done,",
			".filter(m => !m.killed && m.paneId)",
			"coordinatorPane: s.members[COORDINATOR]?.paneId ?? '',",
			"const c = { members: 0, working: 0, waiting: 0, blocked: 0, starting: 0, stopped: 0, done: 0, workers: 0 };",
			"if (m.role === 'worker' && m.done) c.done++;",
			"const started = l.startedAt.get(m.name) ?? Date.parse(m.joinedAt);",
			"const recent = this.now() - started < START_GRACE_MS || !m.paneId;",
			"const START_GRACE_MS = 90_000;",
			"if (!snap?.panes) return null;",
		},
		"swarm/core.ts": {
			"    if (m.killed) return 'killed';\n    if (!herdrOnline) return 'waiting';\n    if (!pane) return startedRecently ? 'starting' : 'stopped';\n    if (!pane.agent) return startedRecently ? 'starting' : 'stopped';",
			"        case 'idle':\n        case 'done':\n            return 'waiting';\n        default:\n            return startedRecently ? 'starting' : 'waiting';",
			"export const COORDINATOR = 'coordinator';",
		},
	} {
		src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", file))
		if err != nil {
			t.Skip(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(src), want) {
				t.Errorf("%s lost %q", file, want)
			}
		}
	}
}
