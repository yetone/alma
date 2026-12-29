package herdr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestChatBackendCommandsOnAndMentionsOn(t *testing.T) {
	var mu sync.Mutex
	var gotQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/herdr/commands" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		gotQueries = append(gotQueries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"commands": []map[string]any{
				{"name": "skill:deploy", "description": "Deploy on remote", "source": "skill"},
			},
		})
	}))
	defer srv.Close()

	b := NewChatBackend("local", srv.URL)
	ctx := context.Background()

	cmds := b.CommandsOn(ctx, "", "/home/dev/app", "ubuntu", "omp")
	if len(cmds) != 1 || cmds[0].Name != "skill:deploy" || cmds[0].Source != "skill" {
		t.Fatalf("CommandsOn returned %+v", cmds)
	}
	_ = b.CommandsOn(ctx, "hc:ubuntu/t1", "", "ubuntu", "omp")
	_ = b.CommandsAt(ctx, "hc:t1", "/local/app", "omp")
	_ = b.MentionsOn(ctx, "", "/home/dev/app", "ubuntu", "codex")
	_ = b.MentionsAt(ctx, "hc:t1", "", "codex")

	mu.Lock()
	queries := append([]string(nil), gotQueries...)
	mu.Unlock()

	want := []string{
		"pane=&agent=omp&cwd=%2Fhome%2Fdev%2Fapp&machine=ubuntu",
		"pane=hc%3Aubuntu%2Ft1&agent=omp&machine=ubuntu",
		"pane=hc%3At1&agent=omp&cwd=%2Flocal%2Fapp",
		"kind=mentions&pane=&agent=codex&cwd=%2Fhome%2Fdev%2Fapp&machine=ubuntu",
		"kind=mentions&pane=hc%3At1&agent=codex",
	}
	if len(queries) != len(want) {
		t.Fatalf("got %d queries %v, want %d", len(queries), queries, len(want))
	}
	for i := range want {
		if queries[i] != want[i] {
			t.Errorf("query[%d] = %q, want %q", i, queries[i], want[i])
		}
	}
}
