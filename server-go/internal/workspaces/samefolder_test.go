package workspaces

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// One folder added by another path is the project it is already: a second one
// was made, and deleting the first hid its chats (alma-releases#1191).
func TestCreateSameFolderByAnotherPath(t *testing.T) {
	db := sessionDB(t)
	if _, err := db.Exec(`CREATE TABLE remote_hosts (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: func() *sql.DB { return db }}
	r := router.New("")
	s.Register(r)
	base := t.TempDir()
	dir := filepath.Join(base, "cloud", "notes")
	other := filepath.Join(base, "other", "notes")
	for _, d := range []string{dir, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "cloud"), link); err != nil {
		t.Skip("no links here: ", err)
	}
	post := func(path string, want int) *jsonx.Object {
		t.Helper()
		body := jsonx.MarshalString(obj("path", path, "name", "Notes"))
		return routetest.Obj(t, r, http.MethodPost, "/api/workspaces", body, want)
	}
	id := post(dir, 201).Val("id")
	// The same text again is still refused.
	post(dir, 409)
	// Through the link, or with a slash at the end: the project there is.
	for _, p := range []string{filepath.Join(link, "notes"), dir + string(filepath.Separator)} {
		if got := post(p, 200); got.Val("id") != id || got.Val("path") != dir {
			t.Fatalf("%s gave %s, want the project %v", p, jsonx.MarshalString(got), id)
		}
	}
	// Archived, it comes back.
	if _, err := db.Exec(`UPDATE workspaces SET archived_at = '2026-12-31' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if got := post(filepath.Join(link, "notes"), 200); got.Val("id") != id || got.Val("archivedAt") != nil {
		t.Fatalf("not restored: %s", jsonx.MarshalString(got))
	}
	// Another folder of the same name is another project.
	if got := post(other, 201); got.Val("id") == id {
		t.Fatal("two folders, one project")
	}
}
