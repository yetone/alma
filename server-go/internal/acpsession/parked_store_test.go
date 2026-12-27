package acpsession

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func parkedRig(t *testing.T, dir string, now time.Time) *mgrRig {
	t.Helper()
	r := newRigAt(t, dir, now)
	n := 0
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.spawns = append(r.spawns, req)
		n++
		a := &mgrAgent{pid: 200 + n}
		r.agents = append(r.agents, a)
		return &sidAgent{mgrAgent: a, sid: fmt.Sprintf("agent-sess-%d", n)}, nil
	}
	return r
}

type sysAgent struct {
	*sidAgent
	sys string
}

func (a *sysAgent) SessionSystemPrompt() string { return a.sys }

func readParkedFile(t *testing.T, dir string) parkedFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ParkedSessionsFile))
	if err != nil {
		t.Fatal(err)
	}
	var f parkedFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestParkedSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	key := "secret-api-key"
	cfg := SessionConfig{
		Command:               "codex-acp",
		Cwd:                   "/w",
		APIProviderEnv:        map[string]*string{"ANTHROPIC_API_KEY": &key},
		AdditionalDirectories: []string{"/extra"},
		CompactionMark:        "t1--compaction-1",
	}
	r := parkedRig(t, dir, now)
	r.session("t1", cfg)
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"t1:p"}) {
		t.Fatalf("reap: %v", got)
	}
	if r.m.Parked("t1:p") != "agent-sess-1" {
		t.Fatalf("parked %q", r.m.Parked("t1:p"))
	}
	b, err := os.ReadFile(filepath.Join(dir, ParkedSessionsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), key) {
		t.Fatal("parked sessions file holds the API key")
	}

	r2 := parkedRig(t, dir, r.m.d.Now())
	if r2.m.Parked("t1:p") != "agent-sess-1" {
		t.Fatalf("restored parked %q", r2.m.Parked("t1:p"))
	}
	r2.session("t1", cfg)
	if len(r2.spawns) != 1 || r2.spawns[0].ResumeSessionID != "agent-sess-1" {
		t.Fatalf("spawns %+v", r2.spawns)
	}
	if r2.m.Parked("t1:p") != "" {
		t.Fatal("parked id used twice")
	}
	if f := readParkedFile(t, dir); len(f.Sessions) != 0 {
		t.Fatalf("unpark left %v", f.Sessions)
	}
}

func TestParkedSystemPromptSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	cfg := SessionConfig{Command: "agy", Cwd: "/w"}
	r := parkedRig(t, dir, now)
	n := 0
	r.m.d.Spawn = func(req SpawnRequest) (Agent, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.spawns = append(r.spawns, req)
		n++
		a := &mgrAgent{pid: 200 + n}
		r.agents = append(r.agents, a)
		return &sysAgent{sidAgent: &sidAgent{mgrAgent: a, sid: fmt.Sprintf("agent-sess-%d", n)}, sys: "You are Alma."}, nil
	}
	r.session("t1", cfg)
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())

	r2 := parkedRig(t, dir, r.m.d.Now())
	r2.session("t1", cfg)
	if len(r2.spawns) != 1 || r2.spawns[0].ResumeSessionID != "agent-sess-1" || r2.spawns[0].ResumeSystem != "You are Alma." {
		t.Fatalf("spawns %+v", r2.spawns)
	}
}

func TestParkedExpiresAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	r := parkedRig(t, dir, now)
	r.session("t1", cfg)
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())

	r2 := parkedRig(t, dir, r.m.d.Now().Add(parkedTTL+time.Second))
	if r2.m.Parked("t1:p") != "" {
		t.Fatal("expired parked session restored")
	}
	r2.session("t1", cfg)
	if r2.spawns[0].ResumeSessionID != "" {
		t.Fatal("resumed an expired session")
	}
	if f := readParkedFile(t, dir); len(f.Sessions) != 0 {
		t.Fatalf("expired entry kept on disk: %v", f.Sessions)
	}
}

func TestParkedExpiresInMemory(t *testing.T) {
	r := parkedRig(t, t.TempDir(), time.Unix(1_700_000_000, 0))
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	r.session("t1", cfg)
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	r.advance(parkedTTL + time.Second)
	if r.m.Parked("t1:p") != "" {
		t.Fatal("expired parked id reported")
	}
	r.session("t1", cfg)
	if len(r.spawns) != 2 || r.spawns[1].ResumeSessionID != "" {
		t.Fatalf("resumed an expired session: %+v", r.spawns)
	}
}

func TestParkedFingerprintMismatch(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	key, other := "k1", "k2"
	base := SessionConfig{
		Command:               "codex-acp",
		Cwd:                   "/w",
		APIProviderEnv:        map[string]*string{"ANTHROPIC_API_KEY": &key},
		AdditionalDirectories: []string{"/extra"},
	}
	cases := []struct {
		name string
		cfg  SessionConfig
	}{
		{"command", SessionConfig{Command: "claude-acp", Cwd: "/w", APIProviderEnv: base.APIProviderEnv, AdditionalDirectories: base.AdditionalDirectories}},
		{"cwd", SessionConfig{Command: "codex-acp", Cwd: "/other", APIProviderEnv: base.APIProviderEnv, AdditionalDirectories: base.AdditionalDirectories}},
		{"env", SessionConfig{Command: "codex-acp", Cwd: "/w", APIProviderEnv: map[string]*string{"ANTHROPIC_API_KEY": &other}, AdditionalDirectories: base.AdditionalDirectories}},
		{"additional directories", SessionConfig{Command: "codex-acp", Cwd: "/w", APIProviderEnv: base.APIProviderEnv, AdditionalDirectories: []string{"/other"}}},
		{"compaction mark", SessionConfig{Command: "codex-acp", Cwd: "/w", APIProviderEnv: base.APIProviderEnv, AdditionalDirectories: base.AdditionalDirectories, CompactionMark: "t1--compaction-2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			r := parkedRig(t, dir, now)
			r.session("t1", base)
			r.advance(AcpIdleTTL)
			r.m.ReapIdle(r.m.d.Now())
			r2 := parkedRig(t, dir, r.m.d.Now())
			r2.session("t1", c.cfg)
			if r2.spawns[0].ResumeSessionID != "" {
				t.Fatalf("resumed across a changed %s", c.name)
			}
			if r2.m.Parked("t1:p") != "" {
				t.Fatal("mismatched parked session kept")
			}
			if f := readParkedFile(t, dir); len(f.Sessions) != 0 {
				t.Fatalf("mismatched entry kept on disk: %v", f.Sessions)
			}
		})
	}
}

func TestParkedCleanupPersists(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	r := parkedRig(t, dir, now)
	r.session("t1", cfg)
	r.session("t2", cfg)
	r.advance(AcpIdleTTL)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 2 {
		t.Fatalf("reap: %v", got)
	}
	r.m.CleanupThread("t1")

	r2 := parkedRig(t, dir, r.m.d.Now())
	if r2.m.Parked("t1:p") != "" {
		t.Fatal("deleted thread's parked session restored")
	}
	if r2.m.Parked("t2:p") == "" {
		t.Fatal("other thread's parked session lost")
	}
}

func TestParkedLoadCapsAtMaxParked(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	f := parkedFile{Version: parkedFileVersion, Sessions: map[string]parkedFileEntry{}}
	for i := 0; i < maxParked+5; i++ {
		tid := fmt.Sprintf("t%03d", i)
		f.Sessions[SessionKey(tid, "p")] = parkedFileEntry{
			ID: fmt.Sprintf("id-%03d", i), ThreadID: tid, ProviderID: "p",
			Fingerprint: parkedFingerprint(cfg), At: now.Add(time.Duration(i) * time.Second),
		}
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ParkedSessionsFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := parkedRig(t, dir, now.Add(time.Hour))
	kept := 0
	for i := 0; i < maxParked+5; i++ {
		if r.m.Parked(SessionKey(fmt.Sprintf("t%03d", i), "p")) != "" {
			kept++
		}
	}
	if kept != maxParked {
		t.Fatalf("kept %d, want %d", kept, maxParked)
	}
	if r.m.Parked(SessionKey("t000", "p")) != "" {
		t.Fatal("oldest entry kept")
	}
	if r.m.Parked(SessionKey(fmt.Sprintf("t%03d", maxParked+4), "p")) == "" {
		t.Fatal("newest entry dropped")
	}
	if got := len(readParkedFile(t, dir).Sessions); got != maxParked {
		t.Fatalf("file kept %d entries, want %d", got, maxParked)
	}
}

func TestParkedCorruptFileIgnored(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ParkedSessionsFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	r := parkedRig(t, dir, now)
	if r.m.Parked("t1:p") != "" {
		t.Fatal("read a corrupt file")
	}
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	r.session("t1", cfg)
	r.advance(AcpIdleTTL)
	r.m.ReapIdle(r.m.d.Now())
	r2 := parkedRig(t, dir, r.m.d.Now())
	if r2.m.Parked("t1:p") != "agent-sess-1" {
		t.Fatal("parking did not rewrite the corrupt file")
	}
}

func TestParkedIdleLiveSessionsOnShutdown(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	cfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	r := parkedRig(t, dir, now)
	r.session("t1", cfg)
	s2 := r.session("t2", cfg)
	s2.mu.Lock()
	s2.activePrompts = 1
	s2.mu.Unlock()
	r.m.CleanupAll()

	r2 := parkedRig(t, dir, now.Add(time.Minute))
	if r2.m.Parked("t1:p") != "agent-sess-1" {
		t.Fatalf("idle session not parked on shutdown: %q", r2.m.Parked("t1:p"))
	}
	if r2.m.Parked("t2:p") != "" {
		t.Fatal("in-flight session parked on shutdown")
	}
	r2.session("t1", cfg)
	if len(r2.spawns) != 1 || r2.spawns[0].ResumeSessionID != "agent-sess-1" {
		t.Fatalf("spawns %+v", r2.spawns)
	}
}
