package acpsession

import (
	"reflect"
	"testing"
	"time"
)

// sidAgent is an mgrAgent that knows its ACP session id.
type sidAgent struct {
	*mgrAgent
	sid string
}

func (a *sidAgent) AgentSessionID() string { return a.sid }

func resumeRig(t *testing.T) *mgrRig {
	r := newRig(t)
	n := 0
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.spawns = append(r.spawns, req)
		n++
		a := &mgrAgent{pid: 200 + n}
		r.agents = append(r.agents, a)
		return &sidAgent{mgrAgent: a, sid: "agent-sess-" + string(rune('0'+n))}, nil
	}
	return r
}

func TestReapedSessionIsResumed(t *testing.T) {
	r := resumeRig(t)
	r.session("t1")
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t1:p"}) {
		t.Fatalf("reap: %v", got)
	}
	if r.m.Parked("t1:p") != "agent-sess-1" {
		t.Fatalf("parked %q", r.m.Parked("t1:p"))
	}
	r.session("t1")
	if len(r.spawns) != 2 || r.spawns[1].ResumeSessionID != "agent-sess-1" {
		t.Fatalf("spawns %+v", r.spawns)
	}
	if r.m.Parked("t1:p") != "" {
		t.Fatal("parked id used twice")
	}
	// A cwd change starts over.
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	r.session("t1", SessionConfig{Command: "codex-acp", Cwd: "/other"})
	if r.spawns[2].ResumeSessionID != "" {
		t.Fatal("resumed across a cwd change")
	}
	// So does another agent command.
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	r.session("t1", SessionConfig{Command: "claude-acp", Cwd: "/other"})
	if r.spawns[3].ResumeSessionID != "" {
		t.Fatal("resumed across agents")
	}
}

// A restart resumes the session the previous process parked: the map is
// restored from storage, not started empty.
func TestParkedSessionSurvivesRestart(t *testing.T) {
	r := resumeRig(t)
	var saved []ParkedSession
	r.m.d.SaveParked = func(ps []ParkedSession) { saved = append([]ParkedSession(nil), ps...) }
	r.session("t1")
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	if len(saved) != 1 || saved[0].SessionID != "agent-sess-1" {
		t.Fatalf("saved %+v", saved)
	}
	d := r.m.d
	d.LoadParked = func() []ParkedSession { return append([]ParkedSession(nil), saved...) }
	var spawns []SpawnRequest
	d.Spawn = func(req SpawnRequest) (Agent, error) {
		spawns = append(spawns, req)
		return &sidAgent{mgrAgent: &mgrAgent{pid: 300}, sid: "agent-sess-2"}, nil
	}
	restarted := NewManager(d)
	if _, err := restarted.GetOrCreate("t1", "p", SessionConfig{Command: "codex-acp", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	if len(spawns) != 1 || spawns[0].ResumeSessionID != "agent-sess-1" {
		t.Fatalf("spawns after restart %+v", spawns)
	}
	if len(saved) != 0 {
		t.Fatalf("resumed session stayed parked: %+v", saved)
	}
}

func TestExplicitCleanupForgetsParked(t *testing.T) {
	r := resumeRig(t)
	r.session("t1")
	r.session("t2")
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	r.m.CleanupThread("t1")
	r.m.CleanupOtherProviders("t2", "q")
	if r.m.Parked("t1:p") != "" || r.m.Parked("t2:p") != "" {
		t.Fatal("cleanup kept a parked session")
	}
	r.session("t1")
	if r.spawns[2].ResumeSessionID != "" {
		t.Fatal("deleted thread resumed")
	}
}

func TestIdleLimitsSetting(t *testing.T) {
	r := resumeRig(t)
	ttl, maxIdle := 30*time.Minute, 1
	r.m.d.IdleLimits = func() (time.Duration, int) { return ttl, maxIdle }
	r.session("t1")
	r.advance(time.Minute)
	r.session("t2")
	r.advance(AcpIdleTTL)
	// Past the default TTL but inside 30 minutes: only the cap of 1 reaps,
	// and it takes the older one.
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t1:p"}) {
		t.Fatalf("reap: %v", got)
	}
	r.advance(20 * time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t2:p"}) {
		t.Fatalf("ttl reap: %v", got)
	}
}

func TestIdleLimitsFromSettings(t *testing.T) {
	for _, c := range []struct {
		in  string
		ttl time.Duration
		n   int
	}{
		{`{}`, 0, 0},
		{`{"chat":{"acpIdleTimeoutMinutes":30,"acpMaxIdleSessions":8}}`, 30 * time.Minute, 8},
		{`{"chat":{"acpIdleTimeoutMinutes":0,"acpMaxIdleSessions":"x"}}`, 0, 0},
		{`{"chat":{"acpIdleTimeoutMinutes":99999,"acpMaxIdleSessions":500}}`, MaxIdleTimeoutMinutes * time.Minute, MaxMaxIdleSessions},
		{`junk`, 0, 0},
	} {
		ttl, n := IdleLimitsFromSettings([]byte(c.in))
		if ttl != c.ttl || n != c.n {
			t.Errorf("%s: %v %d", c.in, ttl, n)
		}
	}
}
