package herdr

// GET /api/herdr/files/search?pane=&q=: the files and folders of a chat's
// folder that match what is typed after an "@" in its composer, best first
// (GitHub: #1765). A chat that has no pane yet names its folder instead
// (cwd=, and machine= for one of hc's machines).
//
// In a checkout the list is git's own, so what it ignores stays out; any
// other folder is walked as the dock's Files walks it. A chat on another of
// hc's machines has its folder listed there, through machine.exec, whatever
// Alma that machine has.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/workspaces"
)

const (
	fileSearchLimit = 30
	// fileListTTL is how long a folder's list answers the keys typed after
	// the first: a word takes a few seconds.
	fileListTTL = 15 * time.Second
	fileListMax = 100_000
)

var errNoFolder = errors.New("folder not found")

// fileList is a folder's entries, paths with "/", a folder's ending in one.
type fileList struct {
	once  sync.Once
	paths []string
	err   error
}

type fileLists struct {
	mu sync.Mutex
	m  map[string]*fileList
}

// get is key's list, made by load once for all who ask meanwhile.
func (l *fileLists) get(key string, load func() ([]string, error)) ([]string, error) {
	l.mu.Lock()
	e := l.m[key]
	if e == nil {
		e = &fileList{}
		if l.m == nil {
			l.m = map[string]*fileList{}
		}
		l.m[key] = e
	}
	l.mu.Unlock()
	e.once.Do(func() {
		e.paths, e.err = load()
		drop := func() {
			l.mu.Lock()
			if l.m[key] == e {
				delete(l.m, key)
			}
			l.mu.Unlock()
		}
		if e.err != nil {
			drop()
			return
		}
		time.AfterFunc(fileListTTL, drop)
	})
	return e.paths, e.err
}

// withFolders adds the folders the files are in, and drops what is there
// twice (git names a file in conflict once a side).
func withFolders(files []string) []string {
	seen := make(map[string]bool, len(files))
	out := make([]string, 0, len(files)+len(files)/8)
	add := func(p string) bool {
		if seen[p] {
			return false
		}
		seen[p] = true
		out = append(out, p)
		return true
	}
	for _, f := range files {
		if f == "" || !add(f) {
			continue
		}
		for i := strings.LastIndexByte(strings.TrimSuffix(f, "/"), '/'); i > 0; i = strings.LastIndexByte(f[:i], '/') {
			if !add(f[:i+1]) {
				break
			}
		}
	}
	return out
}

// folderFiles lists a folder of this computer.
func folderFiles(ctx context.Context, root string, hidden bool) ([]string, error) {
	if !hidden {
		if listed, ok := gitFiles(ctx, root); ok {
			return withFolders(listed), nil
		}
	}
	tree, err := workspaces.TreeAt(root, "", hidden, -1)
	if err != nil {
		return nil, err
	}
	var out []string
	var add func(nodes []any)
	add = func(nodes []any) {
		for _, n := range nodes {
			o, ok := jsonx.AsObject(n)
			if !ok {
				continue
			}
			p, _ := o.Val("path").(string)
			if o.Val("type") == "directory" {
				p += "/"
			}
			out = append(out, p)
			if ch, ok := o.Val("children").([]any); ok {
				add(ch)
			}
		}
	}
	add(tree)
	return out, nil
}

// gitFiles is git's list of a folder in a checkout; ok is false where there
// is none, and for a folder the checkout around it ignores whole.
func gitFiles(ctx context.Context, root string) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	worktreeProcAttr(cmd)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, false
	}
	return splitFiles(out), true
}

func splitFiles(out []byte) []string {
	files := strings.Split(string(out), "\x00")
	files = files[:len(files)-1] // after the last one, or one cut short
	if len(files) > fileListMax {
		files = files[:fileListMax]
	}
	for i, f := range files {
		files[i] = strings.TrimPrefix(f, "./")
	}
	return files
}

// MachineFilesScript lists dir on another machine, each file ending in a
// NUL: git's list, else a walk without hidden folders and dependencies.
// Exit 3 when dir can't be entered.
func MachineFilesScript(dir string) string {
	return "cd -- " + machineShq(dir) + " 2>/dev/null || exit 3\n" +
		"{ git ls-files -z --cached --others --exclude-standard 2>/dev/null || " +
		`find . -maxdepth 7 \( -name node_modules -o -name dist -o -name build -o -name '.*' ! -name . \) -prune -o -type f -print0 2>/dev/null; } | head -c 6291456` + "\n"
}

// matchFiles is what the "@" list shows for query: names first, then
// folders on the way, the ones nearer the top before the deeper. Only what
// holds the query as it is typed matches, each part of it between slashes
// in its turn: Return takes the first row, and a looser match would take
// it from a message that just has an "@" in it.
func matchFiles(paths []string, query string, limit int) []string {
	q := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(query, `\`, "/"), "./"))
	type hit struct {
		p           string
		rank, depth int
	}
	var hits []hit
	parts := strings.Split(strings.Trim(q, "/"), "/")
	for _, p := range paths {
		whole := strings.TrimSuffix(p, "/")
		depth := strings.Count(whole, "/")
		if q == "" {
			if depth == 0 {
				rank := 1
				if whole != p {
					rank = 0
				}
				hits = append(hits, hit{p, rank, 0})
			}
			continue
		}
		low := strings.ToLower(p)
		base := path.Base(low)
		rank := -1
		switch at := strings.Index(base, q); {
		case base == q || strings.TrimSuffix(base, path.Ext(base)) == q:
			rank = 0
		case at == 0:
			rank = 1
		case at > 0 && !isWordByte(base[at-1]):
			rank = 2
		case at > 0:
			rank = 3
		case strings.HasPrefix(low, q):
			rank = 4
		case strings.Contains(low, "/"+q):
			rank = 5
		case len(parts) > 1 && inTurn(low, parts):
			rank = 6
		case strings.Contains(low, q):
			rank = 7
		}
		if rank >= 0 {
			hits = append(hits, hit{p, rank, depth})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		if a.rank < 4 && q != "" && len(a.p) != len(b.p) {
			return len(a.p) < len(b.p)
		}
		return strings.ToLower(a.p) < strings.ToLower(b.p)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.p
	}
	return out
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b >= 0x80
}

// inTurn: each part is in a folder or the name of p, in the order typed.
func inTurn(p string, parts []string) bool {
	segs := strings.Split(strings.TrimSuffix(p, "/"), "/")
	for _, part := range parts {
		for len(segs) > 0 && !strings.Contains(segs[0], part) {
			segs = segs[1:]
		}
		if len(segs) == 0 {
			return false
		}
		segs = segs[1:]
	}
	return true
}

// namesHidden: the query is about a hidden file (".env", "app/.eslintrc").
func namesHidden(query string) bool {
	return strings.HasPrefix(query, ".") && !strings.HasPrefix(query, "./") || strings.Contains(query, "/.")
}

func (s *Service) searchFiles(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	if s.PaneCwd == nil {
		return httpx.ErrDefer
	}
	q, ok := paneQuery(r)
	if !ok {
		return httpx.ErrDefer
	}
	cwd, machine := q["cwd"], q["machine"]
	if pane := q["pane"]; pane != "" {
		at, found, err := s.PaneCwd(r.Context(), pane)
		if err != nil || !found {
			return httpx.ErrDefer
		}
		cwd, machine = at, ""
		if s.Runtime != nil && s.Runtime.Router != nil {
			machine = MachineOf(s.Runtime.Router.remoteAddress(pane))
		}
		if machine != "" && !path.IsAbs(cwd) {
			machine = "" // a WSL distro's, named as Windows names it
		}
	}
	limit := fileSearchLimit
	if n, err := strconv.Atoi(q["limit"]); err == nil && n > 0 && n < limit {
		limit = n
	}
	if cwd == "" || machine != "" && !path.IsAbs(cwd) {
		httpx.Error(w, r, http.StatusNotFound, "no folder for this chat")
		return nil
	}
	query := strings.TrimSpace(q["q"])
	var found []string
	if machine != "" {
		paths, err := s.fileLists.get(machine+"\x00"+cwd, func() ([]string, error) {
			res, err := s.MachineRun(machine, MachineFilesScript(cwd), 20)
			if err != nil {
				return nil, err
			}
			if res.Code == 3 {
				return nil, errNoFolder
			}
			return withFolders(splitFiles(res.Stdout)), nil
		})
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, errNoFolder) {
				status = http.StatusNotFound
			}
			httpx.Error(w, r, status, err.Error())
			return nil
		}
		found = matchFiles(paths, query, limit)
	} else {
		if runtime.GOOS == "windows" && linuxAbs(cwd) {
			cwd = hostDir(cwd) // a folder in WSL
		}
		root := ""
		if filepath.IsAbs(cwd) {
			root, _ = realpath(cwd)
		}
		if root == "" {
			httpx.Error(w, r, http.StatusNotFound, errNoFolder.Error())
			return nil
		}
		list := func(hidden bool) ([]string, error) {
			key := "\x00" + root
			if hidden {
				key += "\x00hidden"
			}
			return s.fileLists.get(key, func() ([]string, error) {
				// Not the request's: others wait for this list too.
				return folderFiles(context.Background(), root, hidden)
			})
		}
		paths, err := list(false)
		if err != nil {
			return paneFail(w, r, err.Error())
		}
		found = matchFiles(paths, query, limit)
		if len(found) == 0 && namesHidden(query) {
			if paths, err = list(true); err == nil {
				found = matchFiles(paths, query, limit)
			}
		}
		// git goes on naming a file that was deleted and not staged.
		there := found[:0]
		for _, p := range found {
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p))); err == nil {
				there = append(there, p)
			}
		}
		found = there
	}
	out := make([]any, len(found))
	for i, p := range found {
		name := strings.TrimSuffix(p, "/")
		out[i] = obj("path", name, "dir", name != p)
	}
	httpx.JSON(w, r, http.StatusOK, obj("files", out))
	return nil
}
