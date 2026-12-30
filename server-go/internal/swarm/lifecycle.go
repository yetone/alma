package swarm

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (st *State) memberLimit() int {
	if st.MaxMembers >= 2 && st.MaxMembers <= membersMax {
		return st.MaxMembers
	}
	return defaultMembers
}

// managed is the swarm the coordinator or the person can change.
func (s *Service) managed(b *jsonx.Object) (*State, error) {
	st, by, err := s.actor(b)
	if err != nil {
		return nil, err
	}
	if by != Coordinator && by != You {
		return nil, fail(403, "coordinator_only", "only the coordinator manages the swarm")
	}
	return st, nil
}

type LimitOf struct {
	MaxMembers int `json:"maxMembers"`
}

// Limit changes the live member limit, including the coordinator.
func (s *Service) Limit(b *jsonx.Object) (*LimitOf, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.managed(b)
	if err != nil {
		return nil, err
	}
	n, _ := b.Val("maxMembers").(float64)
	if i, ok := b.Val("maxMembers").(int); ok {
		n = float64(i)
	}
	if n != math.Trunc(n) || n < 2 || n > membersMax {
		return nil, fail(400, "bad_limit", fmt.Sprintf("maxMembers must be an integer from 2 to %d", membersMax))
	}
	if live := st.Members.liveCount(); int(n) < live {
		return nil, fail(409, "below_live", fmt.Sprintf("there are %d live members; kill workers first", live))
	}
	st.MaxMembers = int(n)
	s.save(st)
	return &LimitOf{st.MaxMembers}, nil
}

type Pruned struct {
	Pruned []string `json:"pruned"`
}

// Prune drops killed members, not their posts. A helper keeps its nearest
// surviving parent (members are in the order they joined).
func (s *Service) Prune(b *jsonx.Object) (*Pruned, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.managed(b)
	if err != nil {
		return nil, err
	}
	pruned := []string{}
	parents := map[string]string{}
	var kept Members
	for _, m := range st.Members.Values() {
		if parent, ok := parents[m.Parent]; ok {
			m.Parent = parent
		}
		if !m.Killed {
			kept.list = append(kept.list, m)
			continue
		}
		pruned = append(pruned, m.Name)
		parents[m.Name] = firstNonEmpty(m.Parent, Coordinator)
		name := firstNonEmpty(m.Group, m.Name)
		if !contains(st.RetiredNames, name) {
			st.RetiredNames = append(st.RetiredNames, name)
		}
		if l := s.live[st.ID]; l != nil {
			l.forget(m.Name)
		}
	}
	if len(pruned) > 0 {
		st.Members = kept
		// Not a reply from the person, nor a read by the coordinator.
		s.append(st, MonitorName, fmt.Sprintf("Pruned killed members: %d.", len(pruned)), "", "system")
	}
	return &Pruned{pruned}, nil
}

// Reset frees the coordinator's chat for another swarm. Detach first, so
// neither a sweep nor another request can reopen a worker during the closes.
func (s *Service) Reset(b *jsonx.Object) (*OK, error) {
	h := s.hostOrNil()
	s.mu.Lock()
	panes, err := s.detach(b, h)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var unclosed []string
	for _, pane := range panes {
		if err := s.closePane(h, pane); err != nil {
			unclosed = append(unclosed, pane)
		}
	}
	if len(unclosed) > 0 {
		return nil, fail(502, "close_failed", "the swarm was reset; check these worker panes, which may still be open: "+strings.Join(unclosed, ", "))
	}
	return &OK{true}, nil
}

func (s *Service) detach(b *jsonx.Object, h Host) ([]string, error) {
	st, err := s.managed(b)
	if err != nil {
		return nil, err
	}
	var panes []string
	for _, m := range st.Members.Values() {
		if m.Killed || m.Role != "worker" {
			continue
		}
		if b.Val("force") != true {
			return nil, fail(409, "live_workers", "kill live workers first or run `alma swarm reset --force`")
		}
		if m.PaneID != "" {
			panes = append(panes, m.PaneID)
		}
	}
	if len(panes) > 0 && h == nil {
		return nil, fail(503, "herdr_unavailable", "herdr is not running here")
	}
	// Only swarm.json makes a swarm discoverable. Moving the entire
	// directory would break git worktrees and could lose uncommitted work.
	id := st.ID
	if !strings.HasPrefix(id, "sw_") || filepath.Base(id) != id {
		return nil, fail(400, "bad_id", "invalid swarm id")
	}
	dir := s.dirOf(id)
	if err := os.Rename(filepath.Join(dir, "swarm.json"), filepath.Join(dir, "swarm.reset.json")); err != nil {
		return nil, err
	}
	if l := s.live[id]; l != nil {
		for _, timer := range l.delivering {
			if timer != nil {
				timer.Stop()
			}
		}
	}
	delete(s.swarms, id)
	s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
	delete(s.posts, id)
	delete(s.plans, id)
	delete(s.live, id)
	s.wakeWaiters()
	s.changed(id)
	return panes, nil
}
