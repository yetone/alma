package herdr

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// What is typed after "@" finds a file by its name first, then by the
// folders it is in; only what holds the words as they are typed.
func TestMatchFiles(t *testing.T) {
	paths := withFolders([]string{
		"README.md", "app.go", "src/app.go", "src/app_test.go", "src/web/index.tsx", "src/web/app.css",
		"docs/guide/start.md", "docs/组件/说明.md", "webapp/main.go", "a/b/c/notes.txt", "a/b/c/notes.txt",
	})
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"", []string{"a/", "docs/", "src/", "webapp/", "app.go", "README.md"}},
		{"app.go", []string{"app.go", "src/app.go"}},
		{"app", []string{"app.go", "src/app.go", "src/web/app.css", "src/app_test.go", "webapp/", "webapp/main.go"}},
		{"web", []string{"src/web/", "webapp/", "webapp/main.go", "src/web/app.css", "src/web/index.tsx"}},
		{"src/", []string{"src/", "src/app.go", "src/app_test.go", "src/web/", "src/web/app.css", "src/web/index.tsx"}},
		{"./src/app.go", []string{"src/app.go"}},
		{`src\web\in`, []string{"src/web/index.tsx"}},
		{"src/index", []string{"src/web/index.tsx"}},
		{"index/src", nil},
		{"notes", []string{"a/b/c/notes.txt"}},
		{"组件", []string{"docs/组件/", "docs/组件/说明.md"}},
		{"READ", []string{"README.md"}},
		{"bob", nil},
		{"types/node", nil},
	} {
		got := matchFiles(paths, c.q, 30)
		if len(got) != len(c.want) || len(got) > 0 && !reflect.DeepEqual(got, c.want) {
			t.Errorf("@%s: %q, want %q", c.q, got, c.want)
		}
	}
	if got := matchFiles(paths, "a", 3); len(got) != 3 {
		t.Errorf("limit: %q", got)
	}
}

func fileRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for p, s := range map[string]string{
		".gitignore": "out/\n*.log\n", "main.go": "", "pkg/it's here.go": "", "pkg/gone.go": "", "out/main.bin": "", "debug.log": "",
		"new/fresh.go": "", ".env.example": "", "node_modules/left/main.js": "",
	} {
		write(t, filepath.Join(root, p), s)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", ".gitignore", "main.go", "pkg", ".env.example"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write(t, filepath.Join(root, ".git/info/exclude"), "node_modules\n")
	if err := os.Remove(filepath.Join(root, "pkg/gone.go")); err != nil {
		t.Fatal(err)
	}
	return root
}

// GET /api/herdr/files/search: the chat's folder, without what git ignores
// and what was deleted; a folder that is no checkout; another machine's
// folder, listed there.
func TestSearchFiles(t *testing.T) {
	repo := fileRepo(t)
	plain, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(plain, "notes/today.md"), "")
	write(t, filepath.Join(plain, "node_modules/x/today.js"), "")
	write(t, filepath.Join(plain, ".hidden/today.md"), "")
	s := &Service{PaneCwd: func(_ context.Context, pane string) (string, bool, error) {
		switch pane {
		case "p1":
			return repo, true, nil
		case "p2":
			return plain, true, nil
		}
		return "", true, nil
	}}
	reg := router.New("")
	s.Register(reg)
	check := func(reg *router.Registry, target, want string) {
		t.Helper()
		wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/files/search?"+target, "", 200), want)
	}
	check(reg, "pane=p1&q=main", `{"files":[{"path":"main.go","dir":false}]}`)
	check(reg, "pane=p1&q=", `{"files":[{"path":"new","dir":true},{"path":"pkg","dir":true},{"path":".env.example","dir":false},{"path":".gitignore","dir":false},{"path":"main.go","dir":false}]}`)
	check(reg, "pane=p1&q="+url.QueryEscape("it's"), `{"files":[{"path":"pkg/it's here.go","dir":false}]}`)
	check(reg, "pane=p1&q=gone", `{"files":[]}`)
	check(reg, "pane=p1&q=fresh", `{"files":[{"path":"new/fresh.go","dir":false}]}`)
	check(reg, "pane=p2&q=today", `{"files":[{"path":"notes/today.md","dir":false}]}`)
	check(reg, "pane=p2&q=.hid", `{"files":[{"path":".hidden","dir":true},{"path":".hidden/today.md","dir":false}]}`)
	check(reg, "cwd="+url.QueryEscape(plain)+"&q=today&limit=1", `{"files":[{"path":"notes/today.md","dir":false}]}`)
	routetest.Obj(t, reg, "GET", "/api/herdr/files/search?pane=p3&q=a", "", 404)
	routetest.Obj(t, reg, "GET", "/api/herdr/files/search?cwd=relative&q=a", "", 404)

	if runtime.GOOS == "windows" {
		return // the fake machine is this computer's sh
	}
	home := farHome(t)
	write(t, filepath.Join(home, "proj/web/index.ts"), "")
	write(t, filepath.Join(home, "proj/node_modules/index.js"), "")
	_, rt, _ := machineService(t, home)
	reg = router.New("")
	(&Service{Runtime: rt, PaneCwd: s.PaneCwd}).Register(reg)
	at := func(dir string) string { return "machine=box&cwd=" + url.QueryEscape(dir) + "&q=" }
	check(reg, at(home+"/proj")+"index", `{"files":[{"path":"web/index.ts","dir":false}]}`)
	check(reg, at(repo)+"main", `{"files":[{"path":"main.go","dir":false}]}`)
	check(reg, at(repo)+"fresh", `{"files":[{"path":"new/fresh.go","dir":false}]}`)
	check(reg, at(home+"/proj/it's here")+"x", `{"files":[]}`)
	routetest.Obj(t, reg, "GET", "/api/herdr/files/search?"+at(home+"/nope")+"x", "", 404)
}
