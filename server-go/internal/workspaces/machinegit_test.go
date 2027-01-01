package workspaces

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func machineTestID(machine, dir string) string {
	return machineIDPrefix + base64.RawURLEncoding.EncodeToString([]byte(machine+"\x00"+dir))
}

// machineShell is a machine that is this computer: stdout alone comes back,
// as machine.exec has it.
func machineShell(t *testing.T, lines *[]string) MachineRun {
	t.Helper()
	return func(machine, line string, _ int) (int, []byte, error) {
		*lines = append(*lines, line)
		if machine != "lab" {
			return 0, nil, errors.New("unknown machine " + machine)
		}
		cmd := exec.Command("sh", "-c", line)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			return 0, nil, err
		}
		return cmd.ProcessState.ExitCode(), out.Bytes(), nil
	}
}

func machineRig(t *testing.T) (r *router.Registry, plain, main string, lines *[]string, s *Service) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the line is for a POSIX shell")
	}
	_, plain, main = nestRig(t)
	lines = &[]string{}
	db := prCheckoutDB(t)
	if _, err := db.Exec(`CREATE TABLE remote_hosts (id TEXT PRIMARY KEY); CREATE TABLE IF NOT EXISTS chat_threads (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	s = &Service{DB: func() *sql.DB { return db }, Machine: machineShell(t, lines)}
	r = router.New("")
	s.Register(r)
	return r, plain, main, lines, s
}

// A machine that doesn't answer, or a folder gone from it, is said: neither is
// "not a repository".
func TestMachineGitSaysWhatWentWrong(t *testing.T) {
	r, plain, _, _, _ := machineRig(t)
	for id, want := range map[string]string{
		machineTestID("ghost", plain):                         "unknown machine ghost",
		machineTestID("lab", filepath.Join(plain, "nowhere")): "The folder isn't there on lab",
	} {
		for _, route := range []string{"status", "is-repo"} {
			rec, _ := routetest.Do(t, r, http.MethodGet, "/api/workspaces/"+id+"/git/"+route, "")
			if rec.Code != 500 || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: %d %s, want 500 with %q", route, rec.Code, rec.Body, want)
			}
		}
	}
}

// The dock's commit tab on a folder of another machine: what git there says,
// in the shapes of a workspace's.
func TestMachineGitRunsThere(t *testing.T) {
	r, _, main, lines, _ := machineRig(t)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(main, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("it's a file.txt", "one\n")
	write("gone.txt", "x\n")
	for _, a := range [][]string{{"add", "it's a file.txt", "gone.txt"}, {"commit", "-qm", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", main}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	write("it's a file.txt", "two\n")
	if err := os.Remove(filepath.Join(main, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	at := "/api/workspaces/" + machineTestID("lab", main) + "/git/"

	st := jsonx.MarshalString(routetest.Obj(t, r, http.MethodGet, at+"status", "", 200))
	for _, want := range []string{"it's a file.txt", "gone.txt", `"deleted"`, `"modified"`} {
		if !strings.Contains(st, want) {
			t.Errorf("status has no %s: %s", want, st)
		}
	}
	diff := jsonx.MarshalString(routetest.Want(t, r, http.MethodGet, at+"diff?file="+url.QueryEscape("it's a file.txt"), "", 200))
	if !strings.Contains(diff, "-one") || !strings.Contains(diff, "+two") {
		t.Errorf("diff: %s", diff)
	}
	routetest.Want(t, r, http.MethodPost, at+"stage", `{"paths":["it's a file.txt"]}`, 200)
	routetest.Want(t, r, http.MethodPost, at+"commit", `{"message":"it's \"$(echo 2)\" `+"`x`"+`"}`, 200)
	if log := jsonx.MarshalString(routetest.Want(t, r, http.MethodGet, at+"log", "", 200)); !strings.Contains(log, `$(echo 2)`) {
		t.Errorf("log: %s", log)
	}
	// A git that fails says why, as it does here.
	rec, _ := routetest.Do(t, r, http.MethodPost, at+"checkout", `{"branch":"nowhere"}`)
	if rec.Code < 400 || !strings.Contains(rec.Body.String(), "nowhere") {
		t.Errorf("checkout: %d %s", rec.Code, rec.Body)
	}
	for _, l := range *lines {
		if !strings.Contains(l, "GIT_OPTIONAL_LOCKS=0") {
			t.Errorf("takes the agent's locks: %s", l)
		}
	}
}

func TestMachineGitListsItsRepos(t *testing.T) {
	r, plain, main, _, _ := machineRig(t)
	for dir, want := range map[string]string{
		plain:                      `{"repos":[{"path":"a/b/deep"},{"path":"projects/api"},{"path":"projects/web"},{"path":"tool"}]}`,
		main:                       `{"repos":[{"path":""},{"path":"sub"}]}`,
		filepath.Join(main, "sub"): `{"repos":[{"path":""}]}`,
		os.Getenv("HOME"):          `{"repos":[]}`,
		"/nowhere/at/all":          `{"repos":[]}`,
	} {
		got := jsonx.MarshalString(routetest.Obj(t, r, http.MethodGet, "/api/workspaces/"+machineTestID("lab", dir)+"/git/repos", "", 200))
		if got != want {
			t.Errorf("%s: %s, want %s", dir, got, want)
		}
	}
	at := "/api/workspaces/" + machineTestID("lab", plain) + "/git/status?repo="
	if got := jsonx.MarshalString(routetest.Obj(t, r, http.MethodGet, at+"projects/web", "", 200)); !strings.Contains(got, "a.txt") {
		t.Errorf("a repository below the folder: %s", got)
	}
	if rec, _ := routetest.Do(t, r, http.MethodGet, at+url.QueryEscape("../outside"), ""); rec.Code != 403 {
		t.Errorf("out of the folder: %d", rec.Code)
	}
}

// What needs more than git on that machine is refused, never run here.
func TestMachineGitRefusesTheRest(t *testing.T) {
	r, _, main, lines, s := machineRig(t)
	at := "/api/workspaces/" + machineTestID("lab", main)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/git/init", ""},
		{http.MethodGet, "/git/worktrees", ""},
		{http.MethodPost, "/git/rebase", `{"onto":"main"}`},
		{http.MethodGet, "/git/conflicts", ""},
	} {
		if rec, _ := routetest.Do(t, r, c.method, at+c.path, c.body); rec.Code < 400 {
			t.Errorf("%s: %d %s", c.path, rec.Code, rec.Body)
		}
	}
	if rec, _ := routetest.Do(t, r, http.MethodGet, at, ""); rec.Code != 404 {
		t.Errorf("a machine's folder is no workspace: %d", rec.Code)
	}
	if len(*lines) != 0 {
		t.Errorf("ran %q", *lines)
	}
	s.Machine = nil
	if rec, _ := routetest.Do(t, r, http.MethodGet, at+"/git/status", ""); rec.Code != 503 {
		t.Errorf("without herdr-core: %d", rec.Code)
	}
}

func TestMachineFolder(t *testing.T) {
	if m, d, ok := machineFolder(machineTestID("lab", "/srv/a b/../c")); !ok || m != "lab" || d != "/srv/c" {
		t.Errorf("%q %q %v", m, d, ok)
	}
	for _, id := range []string{"w1", machineIDPrefix, machineIDPrefix + "!!", machineTestID("lab", "rel"), machineTestID("", "/a"), machineTestID("lab", "/a\x00b")} {
		if _, _, ok := machineFolder(id); ok {
			t.Errorf("%q names a folder", id)
		}
	}
}
