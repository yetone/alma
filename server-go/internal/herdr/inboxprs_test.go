package herdr

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPRNeed(t *testing.T) {
	for _, c := range []struct {
		pr   herdrPR
		want string
	}{
		{herdrPR{checks: "success"}, "review"},
		{herdrPR{}, "review"},
		{herdrPR{checks: "pending"}, ""},
		{herdrPR{checks: "pending", review: "APPROVED"}, ""},
		{herdrPR{checks: "success", review: "APPROVED"}, "merge"},
		{herdrPR{checks: "pending", review: "CHANGES_REQUESTED"}, "changes"},
		{herdrPR{mergeable: "CONFLICTING", review: "APPROVED"}, "conflict"},
		{herdrPR{checks: "failure", mergeable: "CONFLICTING"}, "fail"},
	} {
		if got := prNeed(&c.pr); got != c.want {
			t.Errorf("%+v: %q, want %q", c.pr, got, c.want)
		}
	}
}

// The branch and gh's answer as another computer's shell gives them.
func TestFarPR(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script is a POSIX shell's")
	}
	dir, bin := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=a", "-c", "user.email=a@b.c"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	gh := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(cwd string) (*herdrPR, bool) {
		t.Helper()
		c := exec.Command("sh", "-c", "echo hello from the profile;"+farPRScript(cwd))
		c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		return readFarPR(out)
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "x")
	gh(`echo asked >&2; exit 9`)
	for _, cwd := range []string{dir, bin, filepath.Join(dir, "it's gone")} {
		if pr, ok := ask(cwd); pr != nil || !ok {
			t.Fatal(cwd, pr, ok)
		}
	}
	git("checkout", "-q", "-b", "feat/dark")
	gh(`echo "a notice" >&2; echo '{"number":7,"url":"https://github.com/a/b/pull/7","title":"'"$3"'","state":"OPEN","isDraft":false,"headRefName":"feat/dark","headRefOid":"abc"}'`)
	if pr, ok := ask(dir); !ok || pr == nil || pr.number != 7 || pr.title != "feat/dark" || prNeed(pr) != "review" {
		t.Fatal(pr, ok)
	}
	gh(`echo 'no pull requests found for branch "feat/dark"' >&2; exit 1`)
	if pr, ok := ask(dir); pr != nil || !ok {
		t.Fatal(pr, ok)
	}
	gh(`echo 'error connecting to api.github.com' >&2; exit 1`)
	if pr, ok := ask(dir); pr != nil || ok {
		t.Fatal(pr, ok)
	}

	n := 0
	var f farPRs
	run := func(_, line string, _ int) ([]byte, error) { n++; return []byte("PR\n"), nil }
	f.of("box", "/a", run)
	f.of("box", "/a", run)
	f.of("mac", "/a", run)
	if n != 2 || !strings.Contains(farPRScript("/it's"), `'/it'\''s'`) {
		t.Fatal(n)
	}
}
