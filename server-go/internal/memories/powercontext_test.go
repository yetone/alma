package memories

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func powerContextFixture(t *testing.T) *retrieveEnv {
	t.Helper()
	e := rsetup(t)
	_, err := e.db.Exec(`
        ALTER TABLE chat_threads ADD COLUMN workspace_id TEXT;
        ALTER TABLE chat_threads ADD COLUMN metadata TEXT;
        CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, metadata TEXT, parent_tool_call_id TEXT);
        CREATE TABLE workspaces (id TEXT PRIMARY KEY, is_temporary INTEGER DEFAULT 0, is_session INTEGER DEFAULT 0, is_worktree INTEGER DEFAULT 0, parent_workspace_id TEXT);
        INSERT INTO workspaces (id) VALUES ('project'),('other');
        INSERT INTO workspaces (id, is_worktree, parent_workspace_id) VALUES ('tree',1,'project');
        INSERT INTO chat_threads (id,workspace_id,metadata) VALUES ('work','tree','{}'),('unbound','other','{}'),('blind','project','{"isolated":true}');
        INSERT INTO chat_messages (id,thread_id,message,metadata)
            SELECT id || '--u1',id,'{"role":"user","parts":[{"type":"text","text":"ALMATULIP721"},{"type":"file","url":"private"}]}','{"source":"app"}' FROM chat_threads;
    `)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func powerContextTurn(t *testing.T, e *retrieveEnv, thread string) []g343Event {
	t.Helper()
	return g343Events(t, e.run(t, fmt.Sprintf(`{"message":"host-only notes","threadId":%q,"userMessageId":"u1"}`, thread)))
}

func TestPowerContextTurn(t *testing.T) {
	e := powerContextFixture(t)
	var mu sync.Mutex
	var calls []string
	var sourceID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.URL.Path)
		if body["scope_id"] != "bound" {
			t.Errorf("scope: %v", body)
		}
		switch r.URL.Path {
		case "/v1/context/prepare":
			if body["query"] != "ALMATULIP721" {
				t.Errorf("query: %v", body)
			}
			fmt.Fprint(w, `{"schema":"powercontext.prepared-context.v1","status":"ready","content":"purple","content_bytes":6}`)
		case "/v1/sources/content":
			id, _ := body["source_id"].(string)
			if body["content"] != "ALMATULIP721" || !strings.HasPrefix(id, "alma-user-prompt:") || sourceID != "" && id != sourceID {
				t.Errorf("capture: %v", body)
			}
			sourceID = id
			w.WriteHeader(202)
			fmt.Fprint(w, `{"status":"accepted"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	config := func(recall, capture bool) {
		e.settings(t, fmt.Sprintf(`{"memory":{"source":"powercontext","autoRetrieve":%t,"powerContext":{"serverUrl":%q,"autoCapture":%t,"scopes":{"project":"bound","default":"personal"}}}}`, recall, server.URL, capture))
	}
	config(true, true)
	for _, thread := range []string{"unbound", "blind", "inc", "missing"} {
		if ev := powerContextTurn(t, e, thread); len(ev) != 1 || ev[0].Result.Context != "" {
			t.Fatal(ev)
		}
	}
	ev := powerContextTurn(t, e, "work")
	if len(ev) != 3 || !strings.Contains(ev[2].Result.Context, "purple") || len(ev[2].Result.UsedMemories) != 1 || ev[1].Error != "" {
		t.Fatal(ev)
	}
	config(false, true)
	powerContextTurn(t, e, "work")
	e.run(t, `{"message":"retry","threadId":"work","userMessageId":"u1","recallOnly":true}`)
	config(true, false)
	powerContextTurn(t, e, "work")
	config(false, false)
	powerContextTurn(t, e, "work")
	server.Close()
	mu.Lock()
	got := strings.Join(calls, ",")
	mu.Unlock()
	if got != "/v1/context/prepare,/v1/sources/content,/v1/sources/content,/v1/context/prepare" {
		t.Fatal(got)
	}
	config(true, true)
	if ev := powerContextTurn(t, e, "work"); len(ev) != 3 || ev[1].Error == "" || ev[2].Type != "result" || ev[2].Result.Context != "" {
		t.Fatal(ev)
	}
	if len(e.f.calls) > 0 || len(e.rewrites) > 0 {
		t.Fatal("unexpected built-in retrieval")
	}
}
