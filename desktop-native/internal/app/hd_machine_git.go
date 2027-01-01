package app

// Git of a pane's folder on a machine with no Alma of its own: the Commit
// tab's calls go to the computer that has the machine in its mesh, whose
// server runs git there (server-go internal/workspaces/machinegit.go).

import (
	"errors"
	"net/http"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// hdMachGitPoll is artGitPoll over the line to a machine: every status is a
// process started there.
const hdMachGitPoll = 15 * time.Second

// gitMach is the machine's folder the dock's git is about, nil when it is a
// workspace's.
func (s *artState) gitMach() *hdMachSt {
	if s.wsID != "" {
		return nil
	}
	return s.hdMach
}

// gitWS is what the git routes call the folder the Commit tab is on: the
// workspace's id, or one that names a machine's folder.
func (s *artState) gitWS() string {
	if m := s.gitMach(); m != nil {
		return api.MachineGitWorkspace(m.machine, m.root)
	}
	return s.wsID
}

// gitRoot is that folder's path.
func (s *artState) gitRoot() string {
	if m := s.gitMach(); m != nil {
		return m.root
	}
	return s.wsPath
}

// gitCl is the client its git calls go through.
func (s *artState) gitCl(a *App) *api.Client {
	if m := s.gitMach(); m != nil {
		return a.hdMachClient(m)
	}
	return s.cl(a)
}

func (s *artState) gitPoll() time.Duration {
	if s.gitMach() != nil {
		return hdMachGitPoll
	}
	return artGitPoll
}

// hdMachNoGit is whether err is the answer of a server from before git on a
// machine: to it the folder's id is a workspace it doesn't have.
func hdMachNoGit(err error) bool {
	var he *api.Error
	return errors.As(err, &he) && he.Status == http.StatusNotFound
}
