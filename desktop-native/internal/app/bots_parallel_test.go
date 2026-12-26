package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestParallelChatBinding(t *testing.T) {
	dm, model, workspace, effort := "primary", "model", "project", "high"
	b := api.BotProfile{ID: "bot", Slug: "writer", Enabled: true, DmThreadID: &dm, Model: &model, WorkspaceID: &workspace, ReasoningEffort: &effort}
	for _, owner := range []string{"bot", "other"} {
		t.Run(owner, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var body api.Thread
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					http.Error(w, "body", 400)
					return
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /api/threads":
					_ = json.NewEncoder(w).Encode(api.Thread{ID: "second"})
				case "PUT /api/threads/second":
					if body.Title != "Project B" || body.Model != model || body.WorkspaceID == nil || *body.WorkspaceID != workspace || body.ReasoningEffort != effort || sbThreadMeta(&body).BotChat != b.ID {
						t.Error("missing bot settings")
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "second", "metadata": map[string]any{"botChat": map[string]string{"botId": owner, "slug": "writer"}}})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			id, err := createParallelChat(context.Background(), api.NewClient(srv.URL), b, "Project B")
			if owner == "bot" {
				if err != nil || id != "second" || *b.DmThreadID != "primary" {
					t.Fatalf("chat %q, err %v", id, err)
				}
			} else if err == nil || id != "" {
				t.Fatal("opened a chat with a different owner")
			}
		})
	}
}

func TestParallelChatsFold(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	defer a.cancel()
	dm := "main"
	a.bots.bots = []api.BotProfile{{ID: "b", Slug: "writer", Name: "Writer", Enabled: true, DmThreadID: &dm}}
	a.bots.loaded = true
	a.client = api.NewClient("http://127.0.0.1:0")
	meta := json.RawMessage(`{"botChat":{"botId":"b","slug":"writer"}}`)
	a.threads = []api.Thread{
		{ID: "main", Title: "Primary", Metadata: json.RawMessage(`{"botDm":{"botId":"b"}}`)},
		{ID: "one", Title: "Project A", Metadata: meta},
		{ID: "two", Title: "Project B", Metadata: meta},
		{ID: "old", Title: "History", Metadata: json.RawMessage(`{"botChat":{"botId":"b"},"gtdStatus":"archived"}`)},
		{ID: "hidden", Title: "Lane", Metadata: json.RawMessage(`{"botChat":{"botId":"b"},"teamChannel":true,"botLane":{"botId":"b"}}`)},
		{ID: "branch", Title: "Branch", Metadata: meta, ParentThreadID: &dm},
		{ID: "incognito", Title: "Private", IsIncognito: true, Metadata: meta},
		{ID: "unknown", Title: "Unrelated", Metadata: json.RawMessage(`{"botChat":{"botId":"another"}}`)},
	}
	if len(a.botParallelChats()["b"]) != 2 {
		t.Fatal("missing chats")
	}
	a.threads[1].Metadata = nil
	a.sbTouch()
	if len(a.botParallelChats()["b"]) != 1 {
		t.Fatal("stale chat after metadata change")
	}
	a.threads[1].Metadata = meta
	a.sbTouch()
	if len(a.botParallelChats()["b"]) != 2 {
		t.Fatal("unexpected chat list")
	}
	tt := ui.NewTester(func(c *ui.Context) { a.sbBotsGroups(c, theme.Light()) }, 280, 480)
	tt.Frame()
	if tt.HasText("Project A") {
		t.Fatal("starts expanded")
	}
	if _, ok := tt.Find("Add a chat with Writer"); !ok {
		t.Fatal("no add button")
	}
	for _, open := range []bool{true, false} {
		if err := tt.Click("Toggle chats with Writer"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText("Project A") != open || tt.HasText("Project B") != open || tt.HasText("History") || tt.HasText("Private") || tt.HasText("Primary") || tt.HasText("Lane") || tt.HasText("Unrelated") {
			t.Fatalf("open=%v, contents %v", open, tt.Texts())
		}
	}
}
