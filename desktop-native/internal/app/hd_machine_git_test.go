package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdGitRig is a computer whose mesh has mac2, a machine without an Alma: git
// in its folders is run by the computer's own server.
type hdGitRig struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
	old   bool // the server is from before git on a machine
}

func (r *hdGitRig) got(part string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, q := range r.asked {
		if strings.Contains(q, part) {
			n++
		}
	}
	return n
}

func newHdGitRig(t *testing.T) *hdGitRig {
	r := &hdGitRig{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		r.mu.Lock()
		old := r.old
		r.asked = append(r.asked, strings.TrimSpace(q.Method+" "+q.URL.Path+" "+string(body)))
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		ws, route, ok := strings.Cut(strings.TrimPrefix(q.URL.Path, "/api/workspaces/"), "/git/")
		switch {
		case strings.HasPrefix(q.URL.Path, "/api/herdr/machine-alma/"):
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"There is no Alma running on mac2","code":"no_alma"}`)
		case q.URL.Path == "/api/herdr/machine/list":
			_, _ = io.WriteString(w, `{"entries":[{"name":"README.md","dir":false}]}`)
		case ok && !old && route == "status":
			st := artGManyStatus(0, 0, 0)
			st.Staged = []api.ArtGitChange{{Path: "train/config.yaml", Status: "modified", Staged: true}}
			if ws == api.MachineGitWorkspace("mac2", hdFarTestDir) {
				st.Unstaged = []api.ArtGitChange{
					{Path: "train/loop.py", Status: "modified"},
					{Path: "scripts/eval.sh", Status: "deleted"},
				}
			}
			_ = json.NewEncoder(w).Encode(st)
		case ok && !old && route == "log":
			_, _ = io.WriteString(w, `{"commits":[{"hash":"a1b2c3d4","shortHash":"a1b2c3d","message":"Log the learning rate","author":"me","date":"2027-01-01T10:00:00Z"}]}`)
		case ok && !old:
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"Workspace not found"}`)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

// The dock of a chat on a machine without an Alma shows the folder's git, as
// the computer that reaches the machine runs it there, and the chat's own
// changes (X: @flower55277).
func TestHdMachineGit(t *testing.T) {
	rig := newHdGitRig(t)
	sel := &hdcSel{HostID: "local", Machine: "mac2", Pane: herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}}
	a, s, pump := hdFarApp(t, rig.URL, sel)
	// What the pane before left: a workspace on this computer.
	s.threadID, s.wsID, s.wsPath = "herdr:local:before", "w1", "/Users/me/other"
	s.fileWrites = []json.RawMessage{[]byte(`{}`)}
	s.git = &api.ArtGitStatus{IsGitRepo: true}

	tt := ui.NewTester(func(c *ui.Context) {
		if s.hdMach != nil {
			a.hdMachFiles(c, theme.Light(), s)
		}
	}, 420, 640)
	bind := func() {
		t.Helper()
		a.artHdBind(artHdOwnerOf(sel))
		artConvWait(t, "the folder to read", func() bool {
			pump()
			return s.hdMach != nil && s.hdMach.root == sel.Pane.Cwd && !s.binding
		})
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		artConvWait(t, what, func() bool {
			pump()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			return ok()
		})
	}
	bind()
	if s.wsID != "" || s.wsPath != "" || s.threadID != artHdOwnerOf(sel) || s.git != nil || s.fileWrites != nil {
		t.Fatalf("the pane before is still there: ws=%q %q thread=%q git=%v writes=%d", s.wsID, s.wsPath, s.threadID, s.git, len(s.fileWrites))
	}

	s.tab = artTabCommit
	until("its changes", func() bool { return tt.HasText("loop.py") && tt.HasText("config.yaml") })
	until("its commits", func() bool { return tt.HasText("Log the learning rate") })
	botIMShot(t, tt, "machine-git-commit.png")
	ws := api.MachineGitWorkspace("mac2", hdFarTestDir)
	if rig.got("GET /api/workspaces/"+url.PathEscape(ws)+"/git/status") == 0 {
		t.Errorf("git wasn't asked about mac2's folder: %q", rig.asked)
	}
	if n := rig.got("/workspaces/w1/") + rig.got("/worktree"); n != 0 {
		t.Errorf("the workspace before was asked %d times: %q", n, rig.asked)
	}
	if s.gitPoll() != hdMachGitPoll {
		t.Errorf("mac2 is asked every %v", s.gitPoll())
	}

	// The same pane looked at again, as the dock does while it waits for an
	// Alma there: what is on screen stays.
	was := s.gitp.status
	a.artHdReadOnly(s, artHdOwnerOf(sel), sel, s.client)
	if s.gitp.status != was || was == nil {
		t.Error("the status was let go")
	}

	// Its own changes, out of the transcript.
	s.tab = artTabDiff
	until("no changes yet", func() bool { return tt.HasText("No file changes") })
	s.tab = artTabPreview
	until("a tab that needs an Alma there", func() bool { return tt.HasText("only its files and changes") })

	// The agent went to another folder: its git, not the one before.
	sel.Pane.Cwd = "/Users/me/other"
	s.tab = artTabCommit
	bind()
	until("the other folder's changes", func() bool { return tt.HasText("config.yaml") && !tt.HasText("loop.py") })

	// A computer whose Alma is older says what to do.
	rig.mu.Lock()
	rig.old = true
	rig.mu.Unlock()
	sel.Pane.Cwd = hdFarTestDir
	bind()
	until("the update asked for", func() bool { return tt.HasText("Update Alma on the computer that connects to mac2") })
}
