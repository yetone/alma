package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/trash"
)

// Creating, updating, or deleting a bot via HTTP must broadcast
// bot_state_changed on /ws/threads even after wireBotCheckIns attaches its
// own Registry listener (GitHub: yetone/alma#27).
func TestBotHTTPMutationsBroadcastAfterWireBotCheckIns(t *testing.T) {
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	home := t.TempDir() // the deleted bot's folder goes to this home's trash
	t.Setenv("XDG_DATA_HOME", home)
	defer func(old func() (string, error)) { trash.Home = old }(trash.Home)
	trash.Home = func() (string, error) { return home, nil }

	s := &Server{
		cfg:      Config{DataDir: dir},
		db:       db,
		Registry: router.New(""),
		Cron:     &cron.Service{},
	}
	s.Threads = threads.New(func() string { return "" }, "", nil, nil, nil)
	s.Threads.EnableControls(&threads.Controls{Gen: &genreg.Registry{}, DB: s.DB})
	s.Threads.LocalHub = func() bool { return true }

	var mu sync.Mutex
	var types []string
	s.Threads.OnBroadcast = func(frame []byte) {
		var env struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(frame, &env) == nil && env.Type != "" {
			mu.Lock()
			types = append(types, env.Type)
			mu.Unlock()
		}
	}

	s.initBots(&threadshttp.Service{DB: s.DB}, nil)
	s.wireBotCheckIns()

	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt := s.Registry.Lookup(req)
		if rt == nil {
			t.Fatalf("route not found: %s %s", method, path)
		}
		if err := rt.Handler(rec, req, raw, false); err != nil {
			t.Fatalf("handler error on %s %s: %v", method, path, err)
		}
		return rec
	}

	countBotEvents := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, typ := range types {
			if typ == "bot_state_changed" {
				n++
			}
		}
		return n
	}

	rec := do("POST", "/api/bots", map[string]any{"name": "Mobile Bot"})
	if rec.Code != 200 {
		t.Fatalf("POST /api/bots: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID         string `json:"id"`
		DmThreadID string `json:"dmThreadId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("unexpected POST /api/bots body: %s (%v)", rec.Body.String(), err)
	}
	afterCreate := countBotEvents()
	if afterCreate == 0 {
		t.Fatalf("POST /api/bots did not broadcast bot_state_changed (saw %v)", types)
	}

	if rec := do("PUT", "/api/bots/"+created.ID, map[string]any{"name": "Renamed Bot"}); rec.Code != 200 {
		t.Fatalf("PUT /api/bots/:id: %d %s", rec.Code, rec.Body.String())
	}
	afterUpdate := countBotEvents()
	if afterUpdate <= afterCreate {
		t.Fatalf("PUT /api/bots/:id did not broadcast bot_state_changed (before=%d after=%d)", afterCreate, afterUpdate)
	}

	if rec := do("DELETE", "/api/bots/"+created.ID, nil); rec.Code != 200 {
		t.Fatalf("DELETE /api/bots/:id: %d %s", rec.Code, rec.Body.String())
	}
	if afterDelete := countBotEvents(); afterDelete <= afterUpdate {
		t.Fatalf("DELETE /api/bots/:id did not broadcast bot_state_changed (before=%d after=%d)", afterUpdate, afterDelete)
	}
}

// A conversation chosen as Alma's main one is her bot's chat at once, and
// the clients are told: they offer /new by the bot's chat they have in hand
// (GitHub: yetone/alma#1768).
func TestChoosingTheMainChatMovesAlmasBot(t *testing.T) {
	ctx := context.Background()
	s, db, _ := botChatServer(t)
	for _, id := range []string{"main", "next"} {
		if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES (?, ?, '{}', 'x', 'x')`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"settings":{"threadId":"main"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &personal.NodeHost{DB: func() *sql.DB { return db }, Call: func(context.Context, any, bool) (any, error) { return nil, nil }}
	s.Personal = &personal.Service{Node: h}
	s.Personal.Agent = personal.New(dir, h)
	s.Registry = router.New("")
	s.Cron = &cron.Service{}
	s.initBots(s.botThreads, nil)
	s.Personal.Register(s.Registry)
	if _, err := s.Bots.Registry.EnsureDefaultBot(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	told := 0
	s.Bots.Registry.AddOnChange(func() { told++ }) // bot_state_changed goes out with it

	put := func(id string) *httptest.ResponseRecorder {
		t.Helper()
		raw := []byte(`{"threadId":"` + id + `"}`)
		req := httptest.NewRequest("PUT", "/api/personal/main", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt := s.Registry.Lookup(req)
		if rt == nil {
			t.Fatal("no route for the main conversation")
		}
		if err := rt.Handler(rec, req, raw, false); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	dm := func() string {
		t.Helper()
		b, err := s.Bots.Registry.GetBot(ctx, bots.DefaultBotID)
		if err != nil || b == nil || b.DmThreadID == nil {
			t.Fatal(b, err)
		}
		return *b.DmThreadID
	}

	if rec := put("gone"); rec.Code != 404 || told != 0 || dm() != "main" {
		t.Fatalf("a chat that isn't there: %d, told %d times, the bot has %q", rec.Code, told, dm())
	}
	if rec := put("next"); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if got := s.Personal.MainThreadID(ctx); got != "next" {
		t.Fatalf("her main conversation is %q", got)
	}
	if dm() != "next" || told == 0 {
		t.Fatalf("the bot has %q and the clients were told %d times", dm(), told)
	}
}
