package bots

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
)

func TestBotUpdateSlugValidationAndLinkage(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}
	orch := NewOrchestrator(reg)
	host := &fakeHost{db: db}
	orch.Attach(host)

	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})

	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt := r.Lookup(req)
		if rt == nil {
			t.Fatalf("route not found: %s %s", method, path)
		}
		if err := rt.Handler(rec, req, raw, false); err != nil {
			t.Fatalf("handler error on %s %s: %v", method, path, err)
		}
		return rec
	}

	writer, err := reg.CreateBot(ctx, CreateBotInput{Name: "Writer", Slug: "writer", Description: "Initial"})
	if err != nil {
		t.Fatalf("CreateBot writer: %v", err)
	}
	qa, err := reg.CreateBot(ctx, CreateBotInput{Name: "QA", Slug: "qa"})
	if err != nil {
		t.Fatalf("CreateBot qa: %v", err)
	}

	// Attach DM thread, SOUL.md, MEMORY.md, room membership, and group membership
	// so we can prove renaming the slug preserves every underlying bot_id link.
	dmID := "th_dm_writer"
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'Writer DM', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, dmID); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpdateBot(ctx, writer.ID, UpdateBotInput{DmThreadID: &dmID}); err != nil {
		t.Fatal(err)
	}
	if err := reg.WriteSoul(writer, "# Writer Soul\nKeep prose tight."); err != nil {
		t.Fatal(err)
	}
	if err := reg.WriteMemory(writer, "Prefers active voice.\n"); err != nil {
		t.Fatal(err)
	}
	roomID := "room_rename_1"
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES (?, 'Editorial', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO bot_rooms (thread_id, title, mode, created_at, updated_at) VALUES (?, 'Editorial', 'group', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, roomID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO bot_room_members (room_thread_id, bot_id, role, joined_at) VALUES (?, ?, 'member', '2026-01-01T00:00:00Z')`, roomID, writer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.JoinGroup(ctx, writer.ID, JoinGroupInput{
		TargetKind: "external_group",
		Platform:   "telegram",
		TargetID:   "-100999",
		Mode:       "on_mention",
	}); err != nil {
		t.Fatal(err)
	}

	origSoulPath := writer.SoulPath
	origMemDir := reg.MemoryDir(writer)

	countBotEvents := func() int {
		host.evMu.Lock()
		defer host.evMu.Unlock()
		n := 0
		for _, e := range host.events {
			if e.typ == "bot_state_changed" {
				n++
			}
		}
		return n
	}
	eventsBefore := countBotEvents()

	// Rename slug alongside avatar, color, description, and name via PUT /api/bots/:slug.
	rec := do("PUT", "/api/bots/writer", map[string]any{
		"name":        "Scribe",
		"slug":        "@Scribe_2",
		"avatar":      "🦊",
		"color":       "#527966",
		"description": "Edits release notes",
	})
	if rec.Code != 200 {
		t.Fatalf("PUT /api/bots/writer: %d %s", rec.Code, rec.Body.String())
	}
	if countBotEvents() <= eventsBefore {
		t.Fatalf("expected bot_state_changed broadcast on slug rename")
	}
	var updated BotProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal updated: %v", err)
	}
	if updated.ID != writer.ID || updated.Slug != "scribe_2" || updated.Name != "Scribe" ||
		updated.Avatar == nil || *updated.Avatar != "🦊" || updated.Color != "#527966" ||
		updated.Description != "Edits release notes" {
		t.Fatalf("unexpected updated profile: %+v", updated)
	}

	// New slug resolves; old slug no longer resolves.
	if rec := do("GET", "/api/bots/scribe_2", nil); rec.Code != 200 {
		t.Fatalf("GET /api/bots/scribe_2: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/api/bots/writer", nil); rec.Code != 404 {
		t.Fatalf("GET /api/bots/writer after rename: want 404, got %d %s", rec.Code, rec.Body.String())
	}

	// Underlying bot_id, SOUL.md, MEMORY.md, DM thread, room membership, and group routing stay intact.
	fresh, err := reg.GetBot(ctx, "scribe_2")
	if err != nil || fresh == nil {
		t.Fatalf("GetBot(scribe_2): %v %v", fresh, err)
	}
	if fresh.ID != writer.ID {
		t.Fatalf("bot ID changed: got %q want %q", fresh.ID, writer.ID)
	}
	if fresh.SoulPath != origSoulPath || reg.ReadSoul(fresh) != "# Writer Soul\nKeep prose tight." {
		t.Fatalf("SOUL linkage broken: path=%q content=%q", fresh.SoulPath, reg.ReadSoul(fresh))
	}
	if reg.MemoryDir(fresh) != origMemDir {
		t.Fatalf("MemoryDir changed: got %q want %q", reg.MemoryDir(fresh), origMemDir)
	}
	mem, err := reg.ReadMemory(fresh)
	if err != nil || mem.Memory != "Prefers active voice.\n" {
		t.Fatalf("Memory linkage broken: %+v %v", mem, err)
	}
	if fresh.DmThreadID == nil || *fresh.DmThreadID != dmID {
		t.Fatalf("DM thread lost: %v", fresh.DmThreadID)
	}
	var roomCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM bot_room_members WHERE room_thread_id = ? AND bot_id = ?`, roomID, writer.ID).Scan(&roomCount); err != nil || roomCount != 1 {
		t.Fatalf("room membership broken: count=%d err=%v", roomCount, err)
	}
	groups, err := reg.ListGroupsForBot(ctx, "scribe_2")
	if err != nil || len(groups) != 1 || groups[0].Bot == nil || groups[0].Bot.Slug != "scribe_2" {
		t.Fatalf("group membership broken: %+v %v", groups, err)
	}
	if got := reg.ResolveExternalGroupBots(ctx, "telegram", "-100999", "hey @scribe_2 review this", "", 2); len(got) != 1 || got[0].ID != writer.ID {
		t.Fatalf("new slug mention did not trigger bot: %+v", got)
	}
	if got := reg.ResolveExternalGroupBots(ctx, "telegram", "-100999", "hey @writer review this", "", 2); len(got) != 0 {
		t.Fatalf("old slug mention should not trigger bot: %+v", got)
	}

	// Idempotent same-slug updates succeed cleanly for both custom and default bots.
	for _, same := range []string{"scribe_2", "@SCRIBE_2"} {
		if rec := do("PUT", "/api/bots/scribe_2", map[string]any{"slug": same}); rec.Code != 200 {
			t.Fatalf("idempotent slug %q: want 200, got %d %s", same, rec.Code, rec.Body.String())
		}
	}
	for _, same := range []string{"alma", "@ALMA"} {
		if rec := do("PUT", "/api/bots/alma", map[string]any{"slug": same}); rec.Code != 200 {
			t.Fatalf("idempotent default slug %q: want 200, got %d %s", same, rec.Code, rec.Body.String())
		}
	}

	// Invalid slug formats and reserved @all return 400 and leave the slug unchanged.
	badSlugs := []any{
		"",
		"   ",
		"@",
		"@@scribe",
		"!!!",
		"中文",
		"bad slug!",
		"foo/bar",
		"foo.bar",
		"-leading",
		"trailing-",
		"_leading",
		"trailing_",
		strings.Repeat("a", 33),
		"all",
		"@ALL",
		nil,
		123,
	}
	for _, bad := range badSlugs {
		rec := do("PUT", "/api/bots/scribe_2", map[string]any{"slug": bad})
		if rec.Code != 400 {
			t.Fatalf("bad slug %#v: want 400, got %d %s", bad, rec.Code, rec.Body.String())
		}
		still, _ := reg.GetBot(ctx, writer.ID)
		if still == nil || still.Slug != "scribe_2" {
			t.Fatalf("bad slug %#v mutated stored slug to %+v", bad, still)
		}
	}

	// Default Alma bot slug cannot be changed to another slug.
	for _, target := range []string{"helper", "bad!"} {
		if rec := do("PUT", "/api/bots/alma", map[string]any{"slug": target}); rec.Code != 400 {
			t.Fatalf("default bot slug %q: want 400, got %d %s", target, rec.Code, rec.Body.String())
		}
		alma, _ := reg.GetBot(ctx, DefaultBotID)
		if alma == nil || alma.Slug != DefaultBotID {
			t.Fatalf("default bot slug mutated: %+v", alma)
		}
	}

	// Duplicate slugs (case-insensitive) and default slug collision return 409.
	for _, dup := range []string{qa.Slug, strings.ToUpper(qa.Slug), DefaultBotID, "@ALMA"} {
		if rec := do("PUT", "/api/bots/scribe_2", map[string]any{"slug": dup}); rec.Code != 409 {
			t.Fatalf("duplicate slug %q: want 409, got %d %s", dup, rec.Code, rec.Body.String())
		}
	}

	// Invalid non-empty color and negative budget return 400; empty color keeps existing color.
	if rec := do("PUT", "/api/bots/scribe_2", map[string]any{"color": "not-hex"}); rec.Code != 400 {
		t.Fatalf("invalid color: want 400, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("PUT", "/api/bots/scribe_2", map[string]any{"color": ""}); rec.Code != 200 {
		t.Fatalf("empty color: want 200, got %d %s", rec.Code, rec.Body.String())
	}
	if still, _ := reg.GetBot(ctx, writer.ID); still == nil || still.Color != "#527966" {
		t.Fatalf("empty color should keep existing color, got %+v", still)
	}
	if rec := do("PUT", "/api/bots/scribe_2", map[string]any{"dailyBudgetUsd": -2.5}); rec.Code != 400 {
		t.Fatalf("negative budget: want 400, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestBotUpdateCLIEndToEnd(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cliPath, err := filepath.Abs(filepath.Join("..", "..", "..", "bin", "alma"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cliPath); err != nil {
		t.Skipf("bin/alma not found: %v", err)
	}

	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	if _, err := reg.EnsureDefaultBot(ctx, "th_main"); err != nil {
		t.Fatal(err)
	}
	orch := NewOrchestrator(reg)
	orch.Attach(&fakeHost{db: db})

	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		rt := r.Lookup(req)
		if rt == nil {
			http.NotFound(w, req)
			return
		}
		if err := rt.Handler(w, req, raw, false); err != nil {
			http.Error(w, err.Error(), 500)
		}
	}))
	t.Cleanup(srv.Close)

	writer, err := reg.CreateBot(ctx, CreateBotInput{Name: "Writer", Slug: "writer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.CreateBot(ctx, CreateBotInput{Name: "QA", Slug: "qa"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.WriteMemory(writer, "CLI rename memory test\n"); err != nil {
		t.Fatal(err)
	}

	runCLI := func(args ...string) (string, string, error) {
		cmd := exec.Command(node, append([]string{cliPath}, args...)...)
		cmd.Env = append(os.Environ(), "ALMA_API_URL="+srv.URL)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		return outBuf.String(), errBuf.String(), err
	}

	// Update slug, avatar, color, description, name, budget in one CLI call.
	stdout, stderr, err := runCLI("bot", "update", "writer",
		"--name", "Release Scribe",
		"--slug", "scribe",
		"--avatar", "🦊",
		"--color", "#447478",
		"--description", "Drafts release summaries",
		"--budget", "3.5",
	)
	if err != nil {
		t.Fatalf("alma bot update failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Updated bot Release Scribe (@scribe)") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}

	got, err := reg.GetBot(ctx, "scribe")
	if err != nil || got == nil {
		t.Fatalf("GetBot(scribe): %v %v", got, err)
	}
	if got.ID != writer.ID || got.Name != "Release Scribe" || got.Avatar == nil || *got.Avatar != "🦊" ||
		got.Color != "#447478" || got.Description != "Drafts release summaries" ||
		got.DailyBudgetUsd == nil || *got.DailyBudgetUsd != 3.5 {
		t.Fatalf("persisted bot mismatch: %+v", got)
	}
	if old, _ := reg.GetBot(ctx, "writer"); old != nil {
		t.Fatalf("old slug still resolved: %+v", old)
	}
	if mem, err := reg.ReadMemory(got); err != nil || mem.Memory != "CLI rename memory test\n" {
		t.Fatalf("memory lost after CLI slug rename: %+v %v", mem, err)
	}

	// CLI rejects invalid/missing flags and server-side validation errors.
	failCases := []struct {
		name string
		args []string
	}{
		{"no flags", []string{"bot", "update", "scribe"}},
		{"missing flag value", []string{"bot", "update", "scribe", "--slug"}},
		{"unknown flag", []string{"bot", "update", "scribe", "--desc", "typo"}},
		{"invalid budget", []string{"bot", "update", "scribe", "--budget", "abc"}},
		{"invalid enabled", []string{"bot", "update", "scribe", "--enabled", "maybe"}},
		{"invalid slug format", []string{"bot", "update", "scribe", "--slug", "bad slug!"}},
		{"duplicate slug", []string{"bot", "update", "scribe", "--slug", "qa"}},
		{"default bot slug", []string{"bot", "update", "alma", "--slug", "other"}},
	}
	for _, tc := range failCases {
		stdout, stderr, err := runCLI(tc.args...)
		if err == nil {
			t.Fatalf("%s: expected failure, got exit 0 (stdout=%q stderr=%q)", tc.name, stdout, stderr)
		}
	}

	// After all rejected calls, scribe must remain untouched.
	still, _ := reg.GetBot(ctx, writer.ID)
	if still == nil || still.Slug != "scribe" || !still.Enabled || still.DailyBudgetUsd == nil || *still.DailyBudgetUsd != 3.5 {
		t.Fatalf("rejected CLI calls mutated bot: %+v", still)
	}
}
