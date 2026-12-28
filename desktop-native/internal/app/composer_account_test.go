package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestCmpACPAgentKind(t *testing.T) {
	a := New()
	defer a.Close()
	for _, tc := range []struct {
		m    *api.CmpModel
		want string
	}{
		{&api.CmpModel{ProviderID: "claude-code-acp", ProviderType: "acp"}, "claude"},
		{&api.CmpModel{ProviderID: "codex-acp", ProviderType: "acp"}, "codex"},
		{&api.CmpModel{ProviderID: "antigravity-acp", ProviderType: "acp"}, "agy"},
		{&api.CmpModel{ProviderID: "custom-agy", ProviderName: "My Antigravity", ProviderType: "acp"}, "agy"},
		{&api.CmpModel{ProviderID: "openai", ProviderType: "openai"}, ""},
		{&api.CmpModel{ProviderID: "gemini-acp", ProviderName: "Gemini CLI (ACP)", ProviderType: "acp"}, ""},
	} {
		if got := a.cmpACPAgentKind(tc.m); got != tc.want {
			t.Errorf("cmpACPAgentKind(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestCmpACPAccountChipSwitchesMidThread(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	var mu sync.Mutex
	var patches []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/herdr/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"accounts": []map[string]any{
					{"id": "g1", "name": "Work", "agent": "agy", "dir": "/home/.agy-work", "signed_in": true, "email": "work@example.com"},
					{"id": "c1", "name": "Side", "agent": "claude", "dir": "/home/.claude-side", "signed_in": true},
				},
				"found": []any{},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/threads/t1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			patches = append(patches, body)
			mu.Unlock()
			w.Write([]byte(`{"id":"t1"}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	a := New()
	defer a.Close()
	a.client = api.NewClient(srv.URL)
	a.cmpInit()
	// Pre-populate a thread with existing messages to verify switching preserves them.
	a.states["t1"] = &threadState{
		data: &api.ThreadWithMessages{
			Thread: api.Thread{ID: "t1", Metadata: json.RawMessage(`{"keep":1}`)},
			Messages: []api.Message{
				{ID: "m1"},
				{ID: "m2"},
			},
		},
	}
	// Populate cached quota to verify remaining percentage shows in the switcher.
	a.sb.quota.from = map[string]*quotaFrom{
		"": {accounts: []api.QuotaAccount{
			{ID: "agy:work", Provider: "agy", Label: "Work", GatewayQuotaCard: api.GatewayQuotaCard{
				Name:    "Antigravity",
				Windows: []api.GatewayQuotaWindow{{Name: "5 hours", Group: "Gemini Models", Used: 18}},
			}},
		}},
	}

	model := &api.CmpModel{ProviderID: "antigravity-acp", ProviderType: "acp", ID: "gemini-4-neon"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Height(400).Padding(220, 20, 20, 20).Children(func() {
			a.cmpACPAccountChip(c, theme.Light(), "t1", model)
		})
	}, 600, 400)
	frames := func(n int) {
		for range n {
			tt.Advance(50 * time.Millisecond)
			tt.Frame()
		}
	}
	for end := time.Now().Add(5 * time.Second); !a.hds.accounts.known; time.Sleep(15 * time.Millisecond) {
		frames(1)
		if time.Now().After(end) {
			t.Fatal("accounts never loaded")
		}
	}
	frames(4)
	if !tt.HasText("Default") {
		t.Fatalf("expected Default chip, got %v", tt.Texts())
	}
	if err := tt.Click("Default"); err != nil {
		t.Fatal(err)
	}
	frames(6)
	if !tt.HasText("Work") || !tt.HasText("82%") || tt.HasText("Side") {
		t.Fatalf("menu should show agy account + 82%% quota and hide claude account: %v", tt.Texts())
	}
	if err := tt.Click("Work"); err != nil {
		t.Fatal(err)
	}
	frames(6)
	if got := a.cmpACPAccount("t1", model); got != "g1" {
		t.Fatalf("active account = %q, want g1", got)
	}
	// Messages must remain intact and metadata.keep must be preserved.
	if got := len(a.states["t1"].data.Messages); got != 2 {
		t.Fatalf("message count changed to %d", got)
	}
	var meta map[string]any
	if err := json.Unmarshal(a.states["t1"].data.Metadata, &meta); err != nil || meta["acpAccountId"] != "g1" || meta["keep"] != float64(1) {
		t.Fatalf("local metadata = %s", a.states["t1"].data.Metadata)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		mu.Lock()
		n := len(patches)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("thread metadata patch never sent")
		}
	}
	mu.Lock()
	pMeta, _ := patches[0]["metadata"].(map[string]any)
	mu.Unlock()
	if pMeta["acpAccountId"] != "g1" {
		t.Fatalf("patched metadata = %v", patches[0])
	}
}

func TestProvACPAccountsSection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/herdr/accounts" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"accounts": []map[string]any{
					{"id": "g1", "name": "Work Agy", "agent": "agy", "dir": "/home/.agy-work", "signed_in": true, "email": "work@example.com"},
					{"id": "c1", "name": "Work Claude", "agent": "claude", "dir": "/home/.claude-work", "signed_in": true},
				},
				"found": []any{},
			})
			return
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	a := New()
	defer a.Close()
	a.client = api.NewClient(srv.URL)
	prov := &api.ProvConfig{ID: "antigravity-acp", Type: "acp", AcpCommand: "agy", AcpArgs: []string{"acp"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Height(400).Padding(16).Children(func() {
			a.provACPAccountsSection(c, theme.Light(), prov)
		})
	}, 640, 400)
	for end := time.Now().Add(5 * time.Second); !a.hds.accounts.known; time.Sleep(15 * time.Millisecond) {
		tt.Frame()
		if time.Now().After(end) {
			t.Fatal("accounts never loaded")
		}
	}
	tt.Frame()
	if !tt.HasText("Accounts") || tt.HasText("Default account") || tt.HasText("System login") || !tt.HasText("Work Agy") || !tt.HasText("wo***k@example.com") || tt.HasText("work@example.com") {
		t.Fatalf("expected agy accounts section with masked email and no unsigned default row, got %v", tt.Texts())
	}
	if err := tt.Click("Show full emails"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("work@example.com") {
		t.Fatalf("expected full email after clicking reveal toggle, got %v", tt.Texts())
	}
	if tt.HasText("Work Claude") {
		t.Fatalf("agy card should not list claude accounts: %v", tt.Texts())
	}
	if err := tt.Click("Add account…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.hds.accounts.open || a.hds.accounts.agent != "agy" || !a.hds.accounts.lockAgent {
		t.Fatalf("expected Add dialog locked to agy, got open=%v agent=%q lock=%v", a.hds.accounts.open, a.hds.accounts.agent, a.hds.accounts.lockAgent)
	}
}
