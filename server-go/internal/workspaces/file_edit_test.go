package workspaces

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestWorkspaceFileEdit(t *testing.T) {
	dir := t.TempDir()
	db := prCheckoutDB(t)
	if _, err := db.Exec(`INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('w', ?, 'Repo', 'c', 'u')`, dir); err != nil {
		t.Fatal(err)
	}
	r := router.New("")
	(&Service{DB: func() *sql.DB { return db }}).Register(r)
	const route = "/api/workspaces/w/files/"
	const before = "print('test')\r\n"
	src := filepath.Join(dir, "sample.py")
	if err := os.WriteFile(src, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"editedContent":"ok\r\n","expectedSha256":"%x"}`, sha256.Sum256([]byte(before)))
	if _, err := db.Exec("INSERT INTO workspaces (id,path,name,remote_host_id,created_at,updated_at) VALUES ('r','/srv/proj','Remote','h','c','u')"); err != nil {
		t.Fatal(err)
	}
	routetest.Obj(t, r, http.MethodPut, "/api/workspaces/r/files/sample.py", body, 409)
	routetest.Obj(t, r, http.MethodPut, route+"..%2Foutside", body, 403)
	routetest.Obj(t, r, http.MethodPut, route+"sample.py", body, 200)
	routetest.Obj(t, r, http.MethodPut, route+"sample.py", body, 409)
	if got, err := os.ReadFile(src); err != nil || string(got) != "ok\r\n" {
		t.Fatalf("after stale save: %q, %v", got, err)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	routetest.Obj(t, r, http.MethodPut, route+"sample.py", body, 409)
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("deleted file recreated: %v", err)
	}
	routetest.Obj(t, r, http.MethodPut, route+"sample.py", `{"content":"legacy"}`, 200)
}

func TestWorkspaceFileEditUTF8(t *testing.T) {
	src := filepath.Join(t.TempDir(), "utf8.txt")
	for input, valid := range map[string]bool{"\ufffd": true, "\xf0\x90\x80": false} {
		if err := os.WriteFile(src, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		result, _, err := readPreview(src, src, -1)
		if err != nil || result.Val("content") != "\ufffd" || (result.Val("validUTF8") == true) != valid {
			t.Fatalf("preview %x: %v, %v", input, result, err)
		}
	}
}
