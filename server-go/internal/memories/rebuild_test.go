package memories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type rbFake struct {
	mu       sync.Mutex
	provider *embeddings.Provider
	provErr  error
	state    nodebridge.MemoryStatus
	pushes   []string
	onPush   func(*jsonx.Object)
	f        fakeEmbed
}

func rbsetup(t *testing.T) (*sql.DB, *router.Registry, *rbFake) {
	db := routetest.DB(t, writeSchema+`CREATE TABLE memory_metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL);`)
	fk := &rbFake{provider: &embeddings.Provider{Type: "openai", APIKey: "k", Model: "m-4"}, state: nodebridge.MemoryStatus{Initialized: true}}
	reg := router.New("")
	(&Service{
		DB:    func() *sql.DB { return db },
		Ready: func(context.Context) (bool, error) { return true, nil },
		Rebuild: &Rebuild{
			State: func(context.Context) (*nodebridge.MemoryStatus, error) { s := fk.state; return &s, nil },
			Provider: func(context.Context) (*embeddings.Provider, error) {
				return fk.provider, fk.provErr
			},
			Embed: func(ctx context.Context, _ *embeddings.Provider, text string) (*nodebridge.MemoryEmbedding, error) {
				fk.mu.Lock()
				defer fk.mu.Unlock()
				return fk.f.embed(ctx, &text)
			},
			Progress: func(_ context.Context, p *jsonx.Object) error {
				fk.pushes = append(fk.pushes, jsonx.MarshalString(p))
				if fk.onPush != nil {
					fk.onPush(p)
				}
				return nil
			},
		},
	}).Register(reg)
	return db, reg, fk
}

func post(t *testing.T, reg *router.Registry, target string, status int) string {
	t.Helper()
	return jsonx.MarshalString(routetest.Want(t, reg, "POST", target, "", status))
}

func TestB70RebuildEmpty(t *testing.T) {
	db, reg, fk := rbsetup(t)
	if g := get(t, reg, "/api/memories/rebuild-progress"); g != `{"status":"idle","total":0,"current":0}` {
		t.Fatal(g)
	}
	if g := get(t, reg, "/api/memories/status"); g != `{"ready":true,"initialized":true,"error":null,"rebuilding":false}` {
		t.Fatal(g)
	}
	if g := post(t, reg, "/api/memories/rebuild", 200); g != `{"success":true,"message":"Embedding rebuild completed"}` {
		t.Fatal(g)
	}
	if len(fk.pushes) != 0 || count(t, db, `SELECT count(*) FROM memory_metadata WHERE key='embedding_model' AND value='m-4'`) != 1 {
		t.Fatal(fk.pushes)
	}
	fk.provider = nil
	if g := post(t, reg, "/api/memories/rebuild", 400); !strings.Contains(g, "No embedding provider available") {
		t.Fatal(g)
	}
}

func TestB70Rebuild(t *testing.T) {
	db, reg, fk := rbsetup(t)
	ids := []string{}
	for i := range 23 {
		id := string(rune('a'+i%26)) + strings.Repeat("x", i)
		content := strings.Repeat("c", i+1)
		if i == 5 {
			content = "boom"
		}
		ids = append(ids, id)
		exec(t, db, `INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES (?, ?, '{}', 'c', 'u')`, id, content)
	}
	fk.provider.Model = ""
	if g := post(t, reg, "/api/memories/rebuild", 500); g != `{"success":false,"error":"Embedding rebuild incomplete: 1 of 23 memories failed"}` {
		t.Fatal(g)
	}
	// Every row was processed, but one embedding is missing.
	want := `{"status":"error","total":23,"current":23,"error":"Embedding rebuild incomplete: 1 of 23 memories failed"}`
	if len(fk.pushes) != 25 || fk.pushes[0] != `{"status":"rebuilding","total":23,"current":0}` || fk.pushes[24] != want {
		t.Fatal(fk.pushes)
	}
	if g := get(t, reg, "/api/memories/rebuild-progress"); g != want {
		t.Fatal(g)
	}
	if n := count(t, db, `SELECT count(*) FROM memory_embeddings`); n != 22 {
		t.Fatal(n)
	}
	if v := vecOf(t, db, ids[2]); v != "[3.000000,0.500000,0.250000,1.000000]" {
		t.Fatal(v)
	}
	if vecOf(t, db, ids[5]) != "<none>" {
		t.Fatal("failed item stored")
	}
	if count(t, db, `SELECT count(*) FROM memory_metadata WHERE value='text-embedding-3-small'`) != 1 {
		t.Fatal("model")
	}
	// A later successful run replaces the error and fills the missing vector.
	exec(t, db, `UPDATE memories SET content='ok' WHERE content='boom'`)
	if g := post(t, reg, "/api/memories/rebuild", 200); g != `{"success":true,"message":"Embedding rebuild completed"}` {
		t.Fatal(g)
	}
	if n := count(t, db, `SELECT count(*) FROM memory_embeddings`); n != 23 {
		t.Fatal(n)
	}
	if g := get(t, reg, "/api/memories/rebuild-progress"); g != `{"status":"completed","total":23,"current":23}` {
		t.Fatal(g)
	}
}

func TestB70RebuildFirstFailsAndCancel(t *testing.T) {
	db, reg, fk := rbsetup(t)
	exec(t, db, `INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES ('a', 'boom', '{}', 'c', 'u')`)
	if g := post(t, reg, "/api/memories/rebuild", 500); g != `{"success":false,"error":"kaboom"}` {
		t.Fatal(g)
	}
	if g := get(t, reg, "/api/memories/rebuild-progress"); g != `{"status":"error","total":1,"current":0,"error":"kaboom"}` {
		t.Fatal(g)
	}
	// The old table survives a failing first embedding.
	if count(t, db, `SELECT count(*) FROM sqlite_master WHERE sql LIKE '%FLOAT[1536]%'`) != 1 {
		t.Fatal("table dropped")
	}
	exec(t, db, `UPDATE memories SET content='ok'`)
	for i := range 15 {
		exec(t, db, `INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES (?, 'x', '{}', 'c', 'u')`, "m"+string(rune('a'+i)))
	}
	fk.onPush = func(p *jsonx.Object) {
		if p.Val("current") == float64(1) {
			fk.onPush = nil
			if g := post(t, reg, "/api/memories/cancel-rebuild", 200); g != `{"success":true,"message":"Rebuild cancelled"}` {
				t.Error(g)
			}
			if g := get(t, reg, "/api/memories/status"); !strings.Contains(g, `"ready":false`) || !strings.Contains(g, `"rebuilding":true`) {
				t.Error(g)
			}
			if g := post(t, reg, "/api/memories/rebuild", 500); g != `{"success":false,"error":"Rebuild already in progress"}` {
				t.Error(g)
			}
		}
	}
	if g := post(t, reg, "/api/memories/rebuild", 500); g != `{"success":false,"error":"Rebuild cancelled"}` {
		t.Fatal(g)
	}
	if n := count(t, db, `SELECT count(*) FROM memory_embeddings`); n != 1 {
		t.Fatal(n)
	}
}

func TestB70NodeOwned(t *testing.T) {
	_, reg, fk := rbsetup(t)
	fk.state.Initialized = false
	if _, err := routetest.Do(t, reg, "POST", "/api/memories/rebuild", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/memories/status", "/api/memories/rebuild-progress"} {
		wantDefer(t, reg, p)
	}
	if _, err := routetest.Do(t, reg, "POST", "/api/memories/cancel-rebuild", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	_, reg2, fk2 := rbsetup(t)
	fk2.provErr = embeddings.ErrNode
	if _, err := routetest.Do(t, reg2, "POST", "/api/memories/rebuild", ""); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	wantDefer(t, reg2, "/api/memories/rebuild-progress")
}
