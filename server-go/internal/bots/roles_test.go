package bots

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/fileagents"
	"github.com/yetone/alma/server-go/internal/router"
)

// A new bot starts from a role file: its name, its role, its personality.
func TestBotFromARoleFile(t *testing.T) {
	home, none := t.TempDir(), ""
	was := roleRoots
	roleRoots = fileagents.Roots{Home: home, ClaudeConfigDir: &none}
	t.Cleanup(func() { roleRoots = was })
	dir := filepath.Join(home, ".claude", "agents", "engineering")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("界面", 200)
	for file, text := range map[string]string{
		"fe.md":   "---\nname: Frontend Developer\ndescription: Builds the web side.\ncolor: cyan\n---\n\n# Frontend Developer Personality\n\nYou are **Frontend Developer**.\n",
		"long.md": "---\nname: 设计师\ndescription: " + long + "\n---\nYou draw.\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	db, cfg := migratedDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, cfg)
	_, _ = reg.EnsureDefaultBot(ctx, "th_main")
	orch := NewOrchestrator(reg)
	orch.Attach(&fakeHost{db: db})
	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})
	do := func(method, path string, body any, out any) int {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rt := r.Lookup(req)
		if rt == nil {
			t.Fatalf("no route %s %s", method, path)
		}
		if err := rt.Handler(w, req, raw, false); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		_ = json.Unmarshal(w.Body.Bytes(), out)
		return w.Code
	}

	var list struct {
		Templates []BotTemplate `json:"templates"`
		Roles     []Role        `json:"roles"`
	}
	if code := do("GET", "/api/bots/templates", nil, &list); code != 200 || len(list.Templates) == 0 || len(list.Roles) != 2 ||
		list.Roles[0] != (Role{Name: "Frontend Developer", Description: "Builds the web side.", Source: "user"}) {
		t.Fatalf("%d %+v", code, list)
	}

	var made map[string]any
	if code := do("POST", "/api/bots", map[string]any{"role": "frontend developer", "createDm": false}, &made); code != 200 {
		t.Fatalf("%d %v", code, made)
	}
	all, err := reg.ListBots(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var fe *BotProfile
	for _, b := range all {
		if b.Name == "Frontend Developer" {
			fe = &b
		}
	}
	if fe == nil || fe.Slug != "frontend-developer" || fe.Description != "Builds the web side." {
		t.Fatalf("made %+v of %v", fe, made)
	}
	soul := reg.ReadSoul(fe)
	if !strings.HasPrefix(soul, "# Frontend Developer Personality\n\nYou are **Frontend Developer**.\n") ||
		strings.Contains(soul, "color: cyan") || strings.Count(soul, "\n## Evolved Traits\n") != 1 || !strings.Contains(soul, "Match the user's language") {
		t.Errorf("its personality:\n%s", soul)
	}

	// What the user typed wins, and a long role ends on a whole character.
	own, err := reg.CreateBot(ctx, CreateBotInput{Name: "Mira", Role: "设计师"})
	if err != nil || own.Name != "Mira" || !utf8.ValidString(own.Description) || !strings.HasPrefix(own.Description, "界面界面") {
		t.Errorf("%v %+v", err, own)
	}
	if soul := reg.ReadSoul(own); !strings.HasPrefix(soul, "# Mira\n\nYou draw.\n") {
		t.Errorf("Mira's personality:\n%s", soul)
	}
	if code := do("POST", "/api/bots", map[string]any{"name": "X", "role": "gone"}, &made); code != 404 {
		t.Errorf("a role file that isn't there: %d", code)
	}
}
