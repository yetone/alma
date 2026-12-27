package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
)

func TestInstructionLibrary(t *testing.T) {
	ctx := context.Background()
	db, dir := migratedDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	orch := NewOrchestrator(reg)
	r := router.New("")
	Register(r, RoutesDeps{Orchestrator: orch})
	create := func(name string) *BotProfile {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES (?, ?, ?, 1, 1)`, name, filepath.Join(dir, name), name); err != nil {
			t.Fatal(err)
		}
		b, err := reg.CreateBot(ctx, CreateBotInput{Name: name, Slug: name, WorkspaceID: &name})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, b := create("writer"), create("reviewer")
	const path = "/api/bot-instructions"
	call := func(method, path, raw string, status int, headers ...string) instructionLibrary {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(raw))
		if len(headers) > 0 {
			req.Header.Set(headers[0], headers[1])
		}
		rec := httptest.NewRecorder()
		route := r.Lookup(req)
		if route == nil || route.Handler(rec, req, []byte(raw), false) != nil || rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		var lib instructionLibrary
		if status == 200 && (json.Unmarshal(rec.Body.Bytes(), &lib) != nil || lib.Items == nil || lib.Bindings == nil) {
			t.Fatalf("bad response %s", rec.Body.String())
		}
		return lib
	}
	for _, body := range []string{`{`, `{}`, `{"name":" ","content":"ok"}`, `{"name":"a","content":42}`, `{"name":"a","content":"\n"}`} {
		call("POST", path, body, 400)
	}
	const draft = `{"name":" A ","content":"  first\nline\n"}`
	first := call("POST", path, draft, 200).Items[0]
	second := call("POST", path, `{"name":"B","content":"second"}`, 200).Items[1]
	if first.ID == "" || first.Name != "A" || first.Content != "  first\nline\n" {
		t.Fatalf("changed content: %+v", first)
	}
	one, two := `{"id":"`+first.ID+`","enabled":true}`, `{"id":"`+second.ID+`","enabled":true}`
	bind := func(botID, list string, status int) instructionLibrary {
		t.Helper()
		return call("PUT", "/api/bots/"+botID+"/instructions", `{"bindings":`+list+`}`, status)
	}
	bind(a.ID, "["+two+","+one+"]", 200)
	lib := bind(b.ID, "["+one+","+strings.Replace(two, "true", "false", 1)+"]", 200)
	if len(lib.Bindings) != 2 || lib.Bindings[b.ID][1].Enabled || lib.Bindings[a.ID][0].ID != second.ID {
		t.Fatalf("bindings: %+v", lib.Bindings)
	}
	check := func(botID, want string) {
		t.Helper()
		if got, err := reg.InstructionPrompt(ctx, botID); err != nil || got != want {
			t.Fatalf("%s prompt %q want %q, %v", botID, got, want, err)
		}
	}
	check(a.ID, "second\n\n"+first.Content)
	check(b.ID, first.Content)
	check(DefaultBotID, "")
	call("PUT", path+"/"+first.ID, `{"name":"renamed","content":"edited"}`, 200)
	check(a.ID, "second\n\nedited")
	check(b.ID, "edited")
	bind("missing", `[]`, 404)
	for _, bad := range []string{`null`, `{}`, `[{"id":"` + first.ID + `"}]`, "[" + one + "," + one + "]", "[" + one + `,{"id":"unknown","enabled":false}]`} {
		bind(a.ID, bad, 400)
	}
	call("PUT", path+"/missing", draft, 404)
	call("DELETE", path+"/missing", "", 404)
	token := orch.Tokens.Issue(TurnTokenIdentity{BotID: a.ID, ThreadID: "test"})
	call("GET", path, "", 403, "X-Alma-Turn-Token", token)
	call("POST", path, draft, 403, "X-Alma-Tool-Call-Id", "tool")
	call("PUT", path+"/"+first.ID, draft, 403, "X-Alma-Turn-Token", token)
	call("DELETE", path+"/"+first.ID, "", 403, "X-Alma-Turn-Token", "invalid")
	call("PUT", "/api/bots/"+a.ID+"/instructions", `{"turnToken":"`+token+`","bindings":[]}`, 403)
	check(a.ID, "second\n\nedited")

	// Open the same file through a new registry and connection.
	reopened, err := store.Open(filepath.Join(dir, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reg = NewRegistry(func() *sql.DB { return reopened }, dir)
	check(a.ID, "second\n\nedited")
	bind(a.ID, `[]`, 200)
	check(a.ID, "")
	check(b.ID, "edited")
	call("DELETE", path+"/"+second.ID, "", 409) // disabled, still referenced
	if err := reg.DeleteBot(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	lib = call("DELETE", path+"/"+second.ID, "", 200)
	if len(lib.Items) != 1 || len(lib.Bindings) != 0 {
		t.Fatalf("bot deletion left references or lost shared content: %+v", lib)
	}
}
