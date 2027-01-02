package bots

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/fileagents"
	"github.com/yetone/alma/server-go/internal/router"
)

func roleTestHome(t *testing.T) (agents string) {
	t.Helper()
	home, none := t.TempDir(), ""
	was := roleRoots
	roleRoots = fileagents.Roots{Home: home, ClaudeConfigDir: &none}
	t.Cleanup(func() { roleRoots = was })
	return filepath.Join(home, ".config", "alma", "agents")
}

func roleZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range files {
		w, err := z.Create("team-0123abc/" + name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(text))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func roleText(name, body string) string {
	return "---\nname: " + name + "\ndescription: Does " + name + ".\n---\n" + body + "\n"
}

func roleNames(rs []Role) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Name)
	}
	return strings.Join(out, ",")
}

func TestParseRoleLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/me/team":                                   "me/team HEAD ",
		" github.com/me/team/ ":                                        "me/team HEAD ",
		"http://www.github.com/me/team.git":                            "me/team HEAD ",
		"https://github.com/me/team?tab=readme-ov-file#roles":          "me/team HEAD ",
		"https://github.com/me/team/issues":                            "me/team HEAD ",
		"https://github.com/me/team/tree/v1.2/design/web":              "me/team v1.2 design/web",
		"https://github.com/me/team/blob/main/a%20b.md":                "me/team main a b.md",
		"https://raw.githubusercontent.com/me/team/main/x/a.md":        "me/team main x/a.md",
		"https://raw.githubusercontent.com/me/t/refs/heads/dev/x/a.md": "me/t dev x/a.md",
		"":                            "",
		"frontend":                    "",
		"me/team":                     "",
		"https://github.com/me":       "",
		"https://gitlab.com/me/team":  "",
		"https://github.com.evil/a/b": "",
		"https://u:p@github.com/a/b":  "",
		"file://github.com/a/b":       "",
		"https://github.com/me/../x":  "",
		"https://github.com/me/team/tree/main/%2e%2e/x": "",
		"https://github.com/-me/team":                   "",
	} {
		got := ""
		if l, ok := parseRoleLink(in); ok {
			got = l.from() + " " + l.ref + " " + l.path
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// A link brings its role files in; again, it brings what changed, and never
// writes over one the person edited; then they can all go again.
func TestImportRoles(t *testing.T) {
	agents := roleTestHome(t)
	dir := filepath.Join(agents, "me-team")
	repo := map[string]string{
		"README.md":                         "# The team\n",
		".github/x.md":                      roleText("Hidden", "no"),
		"design/ui.md":                      roleText("UI Designer", "one"),
		"dev/web.md":                        roleText("Frontend Developer", "one"),
		"dev/old.md":                        roleText("Old Hand", "one"),
		"extra/tools/web-again.md":          roleText("Frontend Developer", "a copy"),
		"a/b/c/d/deep.md":                   roleText("Deep Diver", "one"),
		"dev/notes.txt":                     roleText("Not Markdown", "no"),
		"../../escape.md":                   roleText("Escape", "no"),
		"big.md":                            roleText("Too Big", strings.Repeat("x", maxRoleFile)),
		"marketing/xhs: 小红书?.md":            roleText("小红书运营", "one"),
		"dev/" + "con.md":                   roleText("Reserved", "one"),
		"dev/no-description-only-a-name.md": "---\nname: Nobody\n---\nx\n",
	}
	asked := ""
	fetch := func(_ context.Context, url string) (int, []byte, error) {
		asked = url
		return 200, roleZip(t, repo), nil
	}
	ctx := context.Background()
	res, err := ImportRoles(ctx, "https://github.com/me/team", fetch)
	if err != nil {
		t.Fatal(err)
	}
	if asked != "https://github.com/me/team/archive/HEAD.zip" {
		t.Fatal(asked)
	}
	if *res != (RoleImport{From: "me/team", Added: 6}) {
		t.Fatalf("%+v", *res)
	}
	names := roleNames(ListRoles())
	for _, n := range []string{"UI Designer", "Frontend Developer", "Old Hand", "Deep Diver", "小红书运营", "Reserved"} {
		if !strings.Contains(names, n) {
			t.Errorf("%s is missing from %s", n, names)
		}
	}
	for _, n := range []string{"Hidden", "Escape", "Too Big", "Nobody"} {
		if strings.Contains(names, n) {
			t.Errorf("%s should not be in %s", n, names)
		}
	}
	if f := fileagents.Find("Frontend Developer", roleRoots); f == nil || !strings.Contains(f.Body, "one") {
		t.Fatalf("not the one nearer the top: %+v", f)
	}
	for _, f := range []string{"dev/_con.md", "marketing/xhs- 小红书-.md", "a/b/c-d-deep.md"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Error(err)
		}
	}
	if c := ListRoleCollections(); len(c) != 1 || c[0] != (RoleCollection{"me/team", 6}) {
		t.Fatalf("%+v", c)
	}

	// The same again: nothing to do.
	if res, err = ImportRoles(ctx, "github.com/me/team", fetch); err != nil || *res != (RoleImport{From: "me/team"}) {
		t.Fatalf("%+v %v", res, err)
	}

	// One edited here, one changed there, one gone, one new.
	edited := filepath.Join(dir, "design", "ui.md")
	if err := os.WriteFile(edited, []byte(roleText("UI Designer", "my words")), 0o644); err != nil {
		t.Fatal(err)
	}
	repo["design/ui.md"] = roleText("UI Designer", "two")
	repo["dev/web.md"] = roleText("Frontend Developer", "two")
	repo["dev/api.md"] = roleText("Backend Architect", "two")
	delete(repo, "dev/old.md")
	if res, err = ImportRoles(ctx, "github.com/me/team", fetch); err != nil ||
		*res != (RoleImport{From: "me/team", Added: 1, Updated: 1, Removed: 1, Kept: 1}) {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(edited); !strings.Contains(string(b), "my words") {
		t.Fatalf("the edit is lost: %s", b)
	}

	// A folder of it alone leaves the rest where it is.
	delete(repo, "dev/api.md")
	delete(repo, "a/b/c/d/deep.md")
	if res, err = ImportRoles(ctx, "https://github.com/me/team/tree/main/dev", fetch); err != nil ||
		*res != (RoleImport{From: "me/team", Removed: 1}) {
		t.Fatalf("%+v %v", res, err)
	}
	if n := roleNames(ListRoles()); !strings.Contains(n, "Deep Diver") || strings.Contains(n, "Backend Architect") {
		t.Fatal(n)
	}

	// All gone again, but for the edited one and what isn't Alma's.
	if _, err := RemoveRoles("me/other"); err == nil {
		t.Fatal("removed what was never brought in")
	}
	if res, err = RemoveRoles("me/team"); err != nil || res.Removed != 4 || res.Kept != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if n := roleNames(ListRoles()); n != "UI Designer" {
		t.Fatal(n)
	}
	if _, err := os.Stat(filepath.Join(dir, "dev")); !os.IsNotExist(err) {
		t.Fatal("an empty folder stays", err)
	}
	if len(ListRoleCollections()) != 0 {
		t.Fatal("still listed")
	}
	// Brought in again, the edited one is the person's own file.
	if res, err = ImportRoles(ctx, "github.com/me/team", fetch); err != nil || res.Kept != 1 || res.Added != 3 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestImportRolesSaysWhatIsWrong(t *testing.T) {
	agents := roleTestHome(t)
	ctx := context.Background()
	answer := func(status int, body []byte, err error) func(context.Context, string) (int, []byte, error) {
		return func(context.Context, string) (int, []byte, error) { return status, body, err }
	}
	for name, c := range map[string]struct {
		link   string
		fetch  func(context.Context, string) (int, []byte, error)
		status int
	}{
		"not a link":  {"frontend", answer(200, nil, nil), 400},
		"not there":   {"github.com/me/none", answer(404, nil, nil), 404},
		"no network":  {"github.com/me/team", answer(0, nil, errors.New("timeout")), 502},
		"no archive":  {"github.com/me/team", answer(200, []byte("<html>"), nil), 502},
		"no roles":    {"github.com/me/team", answer(200, roleZip(t, map[string]string{"README.md": "# Hi"}), nil), 422},
		"other place": {"github.com/me/team/tree/main/x", answer(200, roleZip(t, map[string]string{"a.md": roleText("A", "")}), nil), 422},
	} {
		_, err := ImportRoles(ctx, c.link, c.fetch)
		var be *Error
		if !errors.As(err, &be) || be.Status != c.status {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(agents); !os.IsNotExist(err) {
		t.Fatal("a failed import left something behind")
	}
}

// A link inside the collection's folder never leads a write out of it.
func TestImportRolesStaysInItsFolder(t *testing.T) {
	agents := roleTestHome(t)
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(agents, "me-team"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(agents, "me-team", "dev")); err != nil {
		t.Skip(err)
	}
	_, err := ImportRoles(context.Background(), "github.com/me/team", func(context.Context, string) (int, []byte, error) {
		return 200, roleZip(t, map[string]string{"dev/a.md": roleText("A", "x")}), nil
	})
	if es, _ := os.ReadDir(out); err == nil || len(es) != 0 {
		t.Fatalf("wrote outside: %v %v", es, err)
	}
}

func TestRoleImportRoutes(t *testing.T) {
	roleTestHome(t)
	db, cfg := migratedDB(t)
	orch := NewOrchestrator(NewRegistry(func() *sql.DB { return db }, cfg))
	orch.Attach(&fakeHost{db: db})
	reg := router.New("")
	Register(reg, RoutesDeps{Orchestrator: orch, FetchURL: func(context.Context, string) (int, []byte, error) {
		return 200, roleZip(t, map[string]string{"dev/a.md": roleText("Backend Architect", "x")}), nil
	}})
	ask := func(method, path, body string, tool bool) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if tool {
			req.Header.Set("X-Alma-Tool-Call-Id", "call-1")
		}
		w := httptest.NewRecorder()
		rt := reg.Lookup(req)
		if rt == nil {
			t.Fatalf("no route %s %s", method, path)
		}
		if err := rt.Handler(w, req, []byte(body), false); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := ask("GET", "/api/bots/templates", "", false); code != 200 || out["collections"] == nil {
		t.Fatal(code, out)
	}
	if code, _ := ask("POST", "/api/bots/roles/import", `{"url":"github.com/me/team"}`, true); code != 403 {
		t.Fatal("a bot brought roles in", code)
	}
	code, out := ask("POST", "/api/bots/roles/import", `{"url":"github.com/me/team"}`, false)
	if code != 200 || len(out["roles"].([]any)) != 1 || len(out["collections"].([]any)) != 1 {
		t.Fatal(code, out)
	}
	if code, out = ask("POST", "/api/bots/roles/remove", `{"from":"me/team"}`, false); code != 200 || len(out["roles"].([]any)) != 0 {
		t.Fatal(code, out)
	}
	if code, _ = ask("POST", "/api/bots/roles/remove", `{"from":"../.."}`, false); code != 404 {
		t.Fatal(code)
	}
}
