package acpsession

import (
	"testing"
)

func TestAccountAgentFor(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		args []string
		want string
	}{
		{"claude-code-acp", nil, "claude"},
		{"npx", []string{"-y", "acp-extension-claude"}, "claude"},
		{"codex-acp", nil, "codex"},
		{"npx", []string{"-y", "@agentclientprotocol/codex-acp@latest"}, "codex"},
		{"agy", []string{"acp"}, "agy"},
		{"/Users/me/.local/bin/agy", []string{"acp"}, "agy"},
		{"agy-acp", nil, "agy"},
		{"gemini", []string{"--experimental-acp"}, ""},
		{"dsh", []string{"--profile", "acp"}, ""},
	} {
		if got := AccountAgentFor(tc.cmd, tc.args); got != tc.want {
			t.Errorf("AccountAgentFor(%q, %v) = %q, want %q", tc.cmd, tc.args, got, tc.want)
		}
	}
}

func TestWithAccountEnv(t *testing.T) {
	origVal := "/old/claude"
	keepVal := "1"
	base := map[string]*string{
		"CLAUDE_CONFIG_DIR": &origVal,
		"CUSTOM_FLAG":       &keepVal,
	}
	got := WithAccountEnv(base, map[string]string{"CLAUDE_CONFIG_DIR": "/new/claude"})
	if *got["CLAUDE_CONFIG_DIR"] != "/new/claude" {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want /new/claude", *got["CLAUDE_CONFIG_DIR"])
	}
	if *got["CUSTOM_FLAG"] != "1" {
		t.Fatalf("CUSTOM_FLAG = %q, want 1", *got["CUSTOM_FLAG"])
	}
	// Original map is untouched.
	if *base["CLAUDE_CONFIG_DIR"] != "/old/claude" {
		t.Fatalf("mutated input map: %q", *base["CLAUDE_CONFIG_DIR"])
	}
}

// Switching accounts mid-thread must dispose the previous agent, discard any
// parked session id so the new account never attempts session/resume on the
// old account's session, and spawn a fresh isolated agent so bounded history
// replay carries the conversation forward seamlessly.
func TestManagerAccountSwitchDisposesAndStartsFresh(t *testing.T) {
	r := newRig(t)
	strPtr := func(s string) *string { return &s }

	cfgDefault := SessionConfig{Command: "claude-code-acp", Cwd: "/proj"}
	s1, err := r.m.GetOrCreate("t1", "claude-acp", cfgDefault)
	if err != nil {
		t.Fatal(err)
	}
	// Same config reuses session.
	s1Again, err := r.m.GetOrCreate("t1", "claude-acp", cfgDefault)
	if err != nil || s1Again != s1 {
		t.Fatalf("expected reuse: err=%v same=%v", err, s1Again == s1)
	}

	// Simulate an idle-reaped parked session on the default account, then switch to account A.
	r.m.park(s1, "sess-default-1", "sys", r.now)
	cfgA := SessionConfig{
		Command:        "claude-code-acp",
		Cwd:            "/proj",
		AccountID:      "acct-a",
		APIProviderEnv: map[string]*string{"CLAUDE_CONFIG_DIR": strPtr("/home/.claude-work")},
	}
	sA, err := r.m.GetOrCreate("t1", "claude-acp", cfgA)
	if err != nil {
		t.Fatal(err)
	}
	if sA == s1 {
		t.Fatal("account switch reused previous session")
	}
	if len(r.disposed) != 1 || r.disposed[0] != "t1:claude-acp" {
		t.Fatalf("disposed = %v, want [t1:claude-acp]", r.disposed)
	}
	spawnA := r.spawns[len(r.spawns)-1]
	if spawnA.ResumeSessionID != "" {
		t.Fatalf("account switch must not resume old account's session: got %q", spawnA.ResumeSessionID)
	}
	if spawnA.Env["CLAUDE_CONFIG_DIR"] != "/home/.claude-work" {
		t.Fatalf("account A env missing CLAUDE_CONFIG_DIR: %v", spawnA.Env)
	}

	// Switch from account A to account B mid-thread.
	cfgB := SessionConfig{
		Command:        "claude-code-acp",
		Cwd:            "/proj",
		AccountID:      "acct-b",
		APIProviderEnv: map[string]*string{"CLAUDE_CONFIG_DIR": strPtr("/home/.claude-personal")},
	}
	sB, err := r.m.GetOrCreate("t1", "claude-acp", cfgB)
	if err != nil {
		t.Fatal(err)
	}
	if sB == sA {
		t.Fatal("account A -> B reused session")
	}
	spawnB := r.spawns[len(r.spawns)-1]
	if spawnB.ResumeSessionID != "" {
		t.Fatalf("account B resumed stale session: %q", spawnB.ResumeSessionID)
	}
	if spawnB.Env["CLAUDE_CONFIG_DIR"] != "/home/.claude-personal" {
		t.Fatalf("account B env missing CLAUDE_CONFIG_DIR: %v", spawnB.Env)
	}

	// Switch back to account A: must also start fresh so turns done on B are replayed.
	sABack, err := r.m.GetOrCreate("t1", "claude-acp", cfgA)
	if err != nil {
		t.Fatal(err)
	}
	if sABack == sB {
		t.Fatal("account B -> A reused session")
	}
	spawnABack := r.spawns[len(r.spawns)-1]
	if spawnABack.ResumeSessionID != "" {
		t.Fatalf("switching back to account A resumed stale session: %q", spawnABack.ResumeSessionID)
	}
}
