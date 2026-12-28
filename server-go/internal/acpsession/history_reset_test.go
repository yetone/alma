package acpsession

import (
	"slices"
	"testing"
)

func TestActivePathDivergenceStartsAfresh(t *testing.T) {
	r := resumeRig(t)
	var path []string
	ok := true
	r.m.d.ActivePath = func(string) ([]string, bool) { return slices.Clone(path), ok }
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}

	// Warmup before any user message records empty path; first turn extends it
	// and reuses the warmed session.
	s1 := r.session("t1", cfg)
	path = []string{"t1--u1"}
	if got := r.session("t1", cfg); got != s1 {
		t.Fatal("warmed session was not reused for first user message")
	}
	// Normal continuation (reply + next user turn) reuses the same session.
	path = []string{"t1--u1", "t1--a1", "t1--u2"}
	if got := r.session("t1", cfg); got != s1 {
		t.Fatal("session was recreated on normal forward turn")
	}
	// Transient DB read failure keeps the existing session.
	path, ok = []string{"t1--u1v2"}, false
	if got := r.session("t1", cfg); got != s1 {
		t.Fatal("failed activePath read recreated the session")
	}
	ok = true

	// Editing the first user message replaces t1--u1 with t1--u1v2: the live
	// session must be disposed and replaced with a brand-new session.
	path = []string{"t1--u1v2"}
	s2 := r.session("t1", cfg)
	if s2 == s1 {
		t.Fatal("reused stale ACP session after editing message")
	}
	if len(r.spawns) != 2 || r.spawns[1].ResumeSessionID != "" {
		t.Fatalf("expected fresh spawn after edit, got spawns=%+v", r.spawns)
	}
	if !slices.Equal(s2.HistoryPath(), []string{"t1--u1v2"}) {
		t.Fatalf("fresh session historyPath = %v, want [t1--u1v2]", s2.HistoryPath())
	}

	// SyncHistory advances the recorded path after the assistant reply commits.
	path = []string{"t1--u1v2", "t1--a1v2"}
	r.m.SyncHistory("t1", "p")
	if !slices.Equal(s2.HistoryPath(), []string{"t1--u1v2", "t1--a1v2"}) {
		t.Fatalf("synced historyPath = %v, want [t1--u1v2 t1--a1v2]", s2.HistoryPath())
	}

	// Deleting the assistant reply truncates activePath: next turn starts afresh.
	path = []string{"t1--u1v2"}
	s3 := r.session("t1", cfg)
	if s3 == s2 {
		t.Fatal("reused session after assistant reply was deleted/rolled back")
	}

	// Editing a later turn (keeping earlier turns intact) still resets.
	path = []string{"t1--u1v2", "t1--a1v3", "t1--u2"}
	if got := r.session("t1", cfg); got != s3 {
		t.Fatal("session was not reused when extending activePath")
	}
	path = []string{"t1--u1v2", "t1--a1v3", "t1--u2v2"}
	s4 := r.session("t1", cfg)
	if s4 == s3 {
		t.Fatal("reused session after editing a later user message")
	}
}

func TestParkedSessionNotResumedAcrossEditOrBranchSwitch(t *testing.T) {
	r := resumeRig(t)
	path := []string{"t1--u1", "t1--a1"}
	r.m.d.ActivePath = func(string) ([]string, bool) { return slices.Clone(path), true }
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}

	_ = r.session("t1", cfg)
	// Idle reap parks the agent session aligned with [t1--u1, t1--a1].
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	if r.m.Parked("t1:p") == "" {
		t.Fatal("expected idle session to be parked")
	}

	// User edits t1--u1 while the session is parked: must NOT resume the old
	// parked ACP session ID.
	path = []string{"t1--u1v2"}
	_ = r.session("t1", cfg)
	if last := r.spawns[len(r.spawns)-1]; last.ResumeSessionID != "" {
		t.Fatalf("resumed parked session %q across message edit", last.ResumeSessionID)
	}

	// If the thread already switched branches before idle reaping, the stale
	// session must not be parked at all.
	path = []string{"t1--u1", "t1--a1"} // switched back to another branch
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	if got := r.m.Parked("t1:p"); got != "" {
		t.Fatalf("parked diverged session %q", got)
	}
}

func TestForceFreshRetryResetsAndReusesNextTurn(t *testing.T) {
	r := resumeRig(t)
	path := []string{"t1--u1", "t1--a1"}
	r.m.d.ActivePath = func(string) ([]string, bool) { return slices.Clone(path), true }
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}

	s1 := r.session("t1", cfg)

	// Retry of t1--a1 starts before t1--a1 is replaced in SQLite: ForceFresh
	// must reset s1 and record the pre-target prefix [t1--u1].
	retryCfg := cfg
	retryCfg.ForceFresh = true
	retryCfg.ReplaceTarget = "t1--a1"
	s2 := r.session("t1", retryCfg)
	if s2 == s1 {
		t.Fatal("ForceFresh retry reused the old session")
	}
	if !slices.Equal(s2.HistoryPath(), []string{"t1--u1"}) {
		t.Fatalf("retry session historyPath = %v, want [t1--u1]", s2.HistoryPath())
	}

	// Once the retry commits t1--a1v2 replacing t1--a1, SyncHistory advances
	// s2 to [t1--u1, t1--a1v2], so the next normal turn reuses s2.
	path = []string{"t1--u1", "t1--a1v2"}
	r.m.SyncHistory("t1", "p")
	path = []string{"t1--u1", "t1--a1v2", "t1--u2"}
	if got := r.session("t1", cfg); got != s2 {
		t.Fatal("next normal turn after retry unnecessarily recreated session")
	}

	// ForceFresh must also skip resuming a parked session.
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	if r.m.Parked("t1:p") == "" {
		t.Fatal("expected session to be parked before retry")
	}
	retryCfg.ReplaceTarget = "t1--a2"
	_ = r.session("t1", retryCfg)
	if last := r.spawns[len(r.spawns)-1]; last.ResumeSessionID != "" {
		t.Fatalf("ForceFresh retry resumed parked session %q", last.ResumeSessionID)
	}
}
