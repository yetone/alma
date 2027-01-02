package herdr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// The New Tab menus list the agents installed on the host, and every kind
// when the host can't tell (Discord: flyingcrp).
func TestInstalledKinds(t *testing.T) {
	titles := func(l []AgentKindInfo) []AgentKind {
		out := []AgentKind{}
		for _, k := range l {
			out = append(out, k.Kind)
		}
		return out
	}
	if got := titles(InstalledKinds([]AgentKind{"agy", "claude", "codex"})); !slices.Equal(got, []AgentKind{"claude", "codex", "agy"}) {
		t.Fatalf("installed, in menu order = %v", got)
	}
	if got := InstalledKinds(nil); len(got) != len(AgentKinds) {
		t.Fatalf("unknown must list every kind, got %d", len(got))
	}
	if got := InstalledKinds([]AgentKind{"gemini"}); len(got) != len(AgentKinds) {
		t.Fatalf("none of ours must list every kind, got %d", len(got))
	}

	s := NewStore(nil)
	s.takeAgents(map[string]any{"installed": []any{"claude", "pi"}})
	if got := s.State().Installed; !slices.Equal(got, []AgentKind{"claude", "pi"}) {
		t.Fatalf("installed = %v", got)
	}
	s.takeAgents(map[string]any{"installed": nil})
	if s.State().Installed != nil {
		t.Fatal("null must be unknown")
	}
}

// A new tab in a workspace inside WSL lists the distro's agents: the store
// asks with ?workspace=, and an answer overtaken by a later ask is dropped
// (Discord: jym).
func TestInstalledAgentsInWorkspace(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("workspace") {
		case "wsl":
			_, _ = w.Write([]byte(`{"installed":["codex"],"wsl":"Ubuntu"}`))
		case "slow":
			<-release
			_, _ = w.Write([]byte(`{"installed":["pi"]}`))
		default:
			_, _ = w.Write([]byte(`{"installed":["claude","codex"]}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := NewStore(BackendFor(LocalHostID, srv.URL, ""))
	ctx := context.Background()

	s.loadAgentsIn(ctx, "wsl")
	if got := s.State().Installed; !slices.Equal(got, []AgentKind{"codex"}) {
		t.Fatalf("in WSL = %v", got)
	}
	done := make(chan struct{})
	go func() { s.loadAgentsIn(ctx, "slow"); close(done) }()
	for s.askCount() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	s.loadAgentsIn(ctx, "")
	close(release)
	<-done
	if got := s.State().Installed; !slices.Equal(got, []AgentKind{"claude", "codex"}) {
		t.Fatalf("a stale answer must not win, got %v", got)
	}
}

// What a machine or a WSL distro has replaces the agents to pick from, not
// what the computer itself can install or is signed in to: asked for the
// new-tab menu of a workspace there, it once took the account's name off
// every chat here.
func TestAgentsElsewhereKeepTheComputersAccounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("workspace") {
		case "box":
			_, _ = w.Write([]byte(`{"installed":["pi"],"machine":"box"}`))
		case "wsl":
			_, _ = w.Write([]byte(`{"installed":["codex"],"wsl":"Ubuntu"}`))
		case "signed-out":
			_, _ = w.Write([]byte(`{"installed":["claude"],"installable":["claude"],"accounts":[]}`))
		default:
			_, _ = w.Write([]byte(`{"installed":["claude"],"installable":["claude","codex"],"accounts":[{"id":"a1","name":"Work","agent":"claude"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	s := NewStore(BackendFor(LocalHostID, srv.URL, ""))
	s.loadAgentsIn(context.Background(), "")
	for ws, want := range map[string]AgentKind{"box": "pi", "wsl": "codex"} {
		s.loadAgentsIn(context.Background(), ws)
		st := s.State()
		if !slices.Equal(st.Installed, []AgentKind{want}) || len(st.Installable) != 2 || len(st.AccountsOf("claude")) != 1 {
			t.Fatalf("in %s: %v, installable %v, accounts %v", ws, st.Installed, st.Installable, st.Accounts)
		}
	}
	s.loadAgentsIn(context.Background(), "signed-out")
	if st := s.State(); len(st.Accounts) != 0 || len(st.Installable) != 1 {
		t.Fatalf("the computer's own answer: %v, %v", st.Installable, st.Accounts)
	}
}

func (s *Store) askCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agentsAsk
}
