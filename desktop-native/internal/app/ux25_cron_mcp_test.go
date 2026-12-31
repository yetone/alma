package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Edit scheduled task → Advanced lists the enabled MCP servers, each with
// a switch; the ones on are the task's payload.mcpServerIds, and a server
// turned off is sent as gone (Discord: dcca233 — a cron run had no MCP).
func TestCronEditMCPServers(t *testing.T) {
	fxWithLang(t, "en")
	var mu sync.Mutex
	var put map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cronEmptyRoster(w, r) {
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/cron/jobs":
			w.Write([]byte(`[{"id":"j1","name":"Mail","scheduleType":"cron","schedule":"0 9 * * *","executionMode":"isolated",
				"payload":{"agentTurn":"Check my mail","mcpServerIds":["gmail"]},"enabled":true,"runCount":0}]`))
		case r.Method == "GET" && r.URL.Path == "/api/mcp-servers":
			w.Write([]byte(`[{"id":"gmail","name":"gmail","enabled":true,"config":{"command":"x"}},
				{"id":"notion","name":"notion","enabled":true,"config":{"command":"y"}},
				{"id":"off","name":"off","enabled":false,"config":{"command":"z"}}]`))
		case r.Method == "PUT" && r.URL.Path == "/api/cron/jobs/j1":
			json.Unmarshal(b, &put)
			w.Write([]byte(`{}`))
		case r.Method == "GET":
			w.Write([]byte(`[]`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	a := New()
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{}
	a.showSettings("cron", "")
	tt := ui.NewTester(a.SettingsView, 1000, 1000)
	frames := func() {
		for i := 0; i < 30; i++ {
			time.Sleep(5 * time.Millisecond)
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	edits := tt.FindAll("Edit")
	if len(edits) != 1 {
		t.Fatalf("want one Edit button, got %d: %q", len(edits), tt.Texts())
	}
	tt.ClickAt(edits[0].X+edits[0].W/2, edits[0].Y+edits[0].H/2)
	frames()
	frames()
	st := pageState[cronState](&a.sw, "cron")
	if !st.form.adv || !st.form.hasMCP("gmail") || st.form.hasMCP("notion") {
		t.Fatalf("form = %+v", st.form)
	}
	if !tt.HasText("MCP servers") || !tt.HasText("gmail") || !tt.HasText("notion") || tt.HasText("off") {
		t.Fatalf("MCP field: %q", tt.Texts())
	}
	artThumbShot(t, tt, "cron-edit-mcp")
	st.form.toggleMCP("notion")
	st.form.toggleMCP("gmail")
	frames()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	frames()
	mu.Lock()
	defer mu.Unlock()
	pl, _ := put["payload"].(map[string]any)
	if got, _ := json.Marshal(pl["mcpServerIds"]); string(got) != `["notion"]` {
		t.Fatalf("PUT payload = %v", pl)
	}

	// A new task with none sends no mcpServerIds; with one, it sends it.
	f := cronNewForm(time.Now())
	f.prompt = "hi"
	b, _ := f.body(time.Now())
	if _, has := b["payload"].(map[string]any)["mcpServerIds"]; has {
		t.Fatalf("body without MCP = %v", b)
	}
	f.toggleMCP("gmail")
	b, _ = f.body(time.Now())
	if got, _ := json.Marshal(b["payload"].(map[string]any)["mcpServerIds"]); string(got) != `["gmail"]` {
		t.Fatalf("body = %v", b)
	}
}
