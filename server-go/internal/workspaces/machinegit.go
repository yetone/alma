package workspaces

// Git in a folder on another of Herdr Core's machines (`hc machine add`), one
// with no Alma of its own: an agent chat's pane runs there, and the dock shows
// its changes. There is no workspace row for such a folder. Its id names the
// machine and the folder instead, and only the routes that do nothing but run
// git take it; git runs there through machine.exec (X: @flower55277).

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

// MachineRun runs a shell line on a machine: its exit code (below 0 for a
// process that was killed) and what it wrote.
type MachineRun func(machine, line string, timeoutS int) (code int, stdout []byte, err error)

const (
	// machineIDPrefix starts the id of a folder on a machine
	// (desktop-native/internal/api/machine_git.go makes them).
	machineIDPrefix = "machine~"
	// machineGitTimeout is for git calls that have no limit of their own here:
	// a line to a machine always ends.
	machineGitTimeout = 90 * time.Second
	// machineNoDir is the line's exit code for a folder that can't be entered.
	machineNoDir = 96
)

// farError is a machine git couldn't be run on: not git's own words.
type farError struct{ err error }

func (e *farError) Error() string { return e.err.Error() }
func (e *farError) Unwrap() error { return e.err }

// machineFolder is the machine and the absolute folder id names.
func machineFolder(id string) (machine, dir string, ok bool) {
	rest, ok := strings.CutPrefix(id, machineIDPrefix)
	if !ok {
		return "", "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return "", "", false
	}
	machine, dir, ok = strings.Cut(string(b), "\x00")
	if !ok || machine == "" || !path.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		return "", "", false
	}
	return machine, path.Clean(dir), true
}

// machineGit is gitReadWorkspace for a folder on a machine; here is false for
// any other id. A request it refused is answered, with no runner.
func (s *Service) machineGit(w http.ResponseWriter, r *http.Request, db *sql.DB) (ws *workspace, g *git, here bool, err error) {
	id := router.Param(r, "id")
	machine, dir, ok := machineFolder(id)
	if !ok {
		return nil, nil, false, nil
	}
	if s.Machine == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "herdr-core is not running")
		return nil, nil, true, nil
	}
	if !machineGitRoute(r.URL.Path) {
		httpx.Error(w, r, http.StatusNotImplemented, "Not supported for a folder on "+machine)
		return nil, nil, true, nil
	}
	ws = &workspace{obj: obj("id", id, "name", path.Base(dir), "path", dir)}
	g = &git{cwd: dir, far: machineRunner(s.Machine, machine)}
	if db != nil {
		g.prefs = storedPrefs(context.WithoutCancel(r.Context()), db)
	}
	return ws, g, true, inRepo(w, r, ws, g)
}

// machineGitRoute is whether a git route works on a machine's folder: the
// others read and write files beside git, or make workspaces.
func machineGitRoute(p string) bool {
	_, route, _ := strings.Cut(p, "/git/")
	for _, no := range []string{"init", "worktrees", "rebase", "conflicts"} {
		if route == no || strings.HasPrefix(route, no+"/") {
			return false
		}
	}
	return true
}

// machineRunner runs git on machine.
func machineRunner(run MachineRun, machine string) farGit {
	return func(cwd string, timeout time.Duration, args []string) ([]byte, []byte, int, error) {
		if timeout <= 0 {
			timeout = machineGitTimeout
		}
		mark := machineMark()
		code, out, err := run(machine, machineGitLine(cwd, mark, args), int(math.Ceil(timeout.Seconds())))
		if err != nil {
			return nil, nil, 0, err
		}
		if code == machineNoDir {
			return nil, nil, 0, errors.New("The folder isn't there on " + machine + ": " + cwd)
		}
		if code < 0 {
			return nil, nil, 0, errors.New("Git command timed out")
		}
		var stderr []byte
		if i := bytes.LastIndex(out, []byte(mark)); i >= 0 {
			out, stderr = out[:i], out[i+len(mark):]
		}
		return out, stderr, code, nil
	}
}

func machineMark() string {
	var b [9]byte
	_, _ = rand.Read(b[:])
	return "\n--" + hex.EncodeToString(b[:]) + "--\n"
}

// machineGitLine runs git in cwd. machine.exec hands back what was written to
// stdout alone, so a git that failed has its words after mark. No optional
// locks: the agent there works in the same repository, and a status must not
// get in its way.
func machineGitLine(cwd, mark string, args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = machineQuote(a)
	}
	return "export GIT_TERMINAL_PROMPT=0 GIT_OPTIONAL_LOCKS=0\n" +
		"cd -- " + machineQuote(cwd) + " 2>/dev/null || exit " + strconv.Itoa(machineNoDir) + "\n" +
		"{ e=$( { git " + strings.Join(q, " ") + "; } 2>&1 1>&3 3>&- </dev/null ); c=$?; } 3>&1\n" +
		"[ $c -eq 0 ] || printf '%s%s' " + machineQuote(mark) + " \"$e\"\n" +
		"exit $c\n"
}

func machineQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// machineRepos is the repositories at and below dir on its machine, as
// gitRepos finds them in a local folder: "" for dir itself, then the nearest
// ones down, no deeper than repoDepth.
func machineRepos(run MachineRun, machine, dir string) ([]string, error) {
	skip := make([]string, 0, len(repoSkipped))
	for n := range repoSkipped {
		skip = append(skip, "-name "+machineQuote(n))
	}
	slices.Sort(skip)
	line := "cd -- " + machineQuote(dir) + " 2>/dev/null || exit " + strconv.Itoa(machineNoDir) + "\n" +
		"[ -e .git ] && printf './\\n'\n" +
		// A home folder or the root holds everything there is.
		"case \"$PWD\" in /|\"$HOME\") exit 0;; esac\n" +
		"find . -mindepth 1 -maxdepth " + strconv.Itoa(repoDepth) + " \\( -name '.*' -o " + strings.Join(skip, " -o ") + " \\) -prune -o" +
		" -type d -exec test -e '{}/.git' \\; -print -prune 2>/dev/null | head -n " + strconv.Itoa(maxNestedRepos) + "\n" +
		"exit 0\n"
	code, out, err := run(machine, line, 20)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, nil
	}
	var repos []string
	for _, l := range splitLines(string(out)) {
		if p := strings.TrimPrefix(l, "./"); !slices.Contains(repos, p) {
			repos = append(repos, p)
		}
	}
	slices.Sort(repos)
	return repos, nil
}
