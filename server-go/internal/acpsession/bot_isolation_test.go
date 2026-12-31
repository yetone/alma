package acpsession

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func containsArgSeq(args []string, want ...string) bool {
	if len(want) == 0 || len(args) < len(want) {
		return false
	}
	for idx := 0; idx <= len(args)-len(want); idx++ {
		if slices.Equal(args[idx:idx+len(want)], want) {
			return true
		}
	}
	return false
}

func TestWrapACPWithBwrapIsolatedBot(t *testing.T) {
	root := t.TempDir()
	homeDir := filepath.Join(root, "home")
	isoRoot := filepath.Join(homeDir, "bot-workspaces")
	cwd := filepath.Join(isoRoot, "bot-alpha")
	botCfg := filepath.Join(homeDir, ".config", "alma", "bots", "bot_alpha")
	turnDir := filepath.Join(root, "alma-acp-turns")
	for _, dir := range []string{
		cwd,
		botCfg,
		turnDir,
		filepath.Join(homeDir, ".claude"),
		filepath.Join(homeDir, ".codex"),
		filepath.Join(homeDir, ".pi", "agent"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sharedFiles := []string{
		filepath.Join(homeDir, ".claude", "settings.json"),
		filepath.Join(homeDir, ".codex", "config.toml"),
		filepath.Join(homeDir, ".codex", "magpie-models.json"),
		filepath.Join(homeDir, ".pi", "agent", "models.json"),
		filepath.Join(homeDir, ".pi", "agent", "settings.json"),
	}
	for _, file := range sharedFiles {
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", isoRoot)
	t.Setenv("ALMA_BOT_BWRAP", "1")
	t.Setenv("ALMA_USER_DATA_DIR", filepath.Join(homeDir, ".config", "alma"))
	prevLook := acpBwrapLookPath
	acpBwrapLookPath = func(file string) (string, error) {
		if file == "bwrap" {
			return "/usr/bin/bwrap", nil
		}
		return prevLook(file)
	}
	t.Cleanup(func() { acpBwrapLookPath = prevLook })

	req := SpawnRequest{
		Command: "/opt/alma-agents/bin/claude-code-acp",
		Args:    []string{"--stdio"},
		Cwd:     cwd,
		Env: map[string]string{
			"HOME":                homeDir,
			TurnFileEnv:           filepath.Join(turnDir, "abc.json"),
			"CLAUDE_MODEL_CONFIG": `{"contextWindow":200000}`,
		},
		Config: SessionConfig{
			Command: "claude-code-acp",
			Args:    []string{},
			Cwd:     cwd,
			BotID:   "bot_alpha",
			APIProviderEnv: map[string]*string{
				"CLAUDE_CODE_AUTO_COMPACT_WINDOW": ptrStr("200000"),
			},
		},
	}

	cmd, args, env := wrapACPWithBwrap(req)
	if cmd != "/usr/bin/bwrap" {
		t.Fatalf("expected /usr/bin/bwrap, got %q", cmd)
	}
	stateRoot := filepath.Join(botCfg, "acp-home")
	expectedSeqs := [][]string{
		{"--die-with-parent"},
		{"--unshare-user"},
		{"--ro-bind", "/", "/"},
		{"--ro-bind", turnDir, turnDir},
		{"--tmpfs", homeDir},
		{"--bind", cwd, cwd},
		{"--bind", botCfg, botCfg},
		{"--bind", filepath.Join(stateRoot, "cache"), filepath.Join(homeDir, ".cache")},
		{"--bind", filepath.Join(stateRoot, "claude"), filepath.Join(homeDir, ".claude")},
		{"--bind", filepath.Join(stateRoot, "codex"), filepath.Join(homeDir, ".codex")},
		{"--bind", filepath.Join(stateRoot, "pi"), filepath.Join(homeDir, ".pi")},
		{"--chdir", cwd, "--", "/opt/alma-agents/bin/claude-code-acp", "--stdio"},
	}
	for _, seq := range expectedSeqs {
		if !containsArgSeq(args, seq...) {
			t.Fatalf("missing arg seq %v in %v", seq, args)
		}
	}
	for _, file := range sharedFiles {
		if !containsArgSeq(args, "--ro-bind", file, file) {
			t.Fatalf("missing ro-bind for %s in %v", file, args)
		}
	}
	if env["CLAUDE_CONFIG_DIR"] != filepath.Join(homeDir, ".claude") {
		t.Fatalf("unexpected CLAUDE_CONFIG_DIR=%q", env["CLAUDE_CONFIG_DIR"])
	}
	if env["ALMA_BOT_WORKSPACE"] != cwd || env["TMPDIR"] != "/tmp" {
		t.Fatalf("unexpected sandbox env: %v", env)
	}
	if !acpPathExistsFile(filepath.Join(stateRoot, "claude", ".claude.json")) {
		t.Fatalf("expected claude onboarding state seeded inside %s", stateRoot)
	}

	settings := ProviderSettings(req, ModelSpawnOptions{})
	if settings.Command != "/usr/bin/bwrap" {
		t.Fatalf("expected ProviderSettings.Command=/usr/bin/bwrap, got %q", settings.Command)
	}
	if settings.Session == nil {
		t.Fatalf("expected non-nil ProviderSettings.Session")
	}
	if meta, ok := settings.Session.Get("_meta"); !ok || meta == nil {
		t.Fatalf("expected Claude Code _meta preserved when wrapped with bwrap")
	}
	if !strings.Contains(strings.Join(settings.Args, " "), "claude-code-acp") {
		t.Fatalf("expected original agent command in bwrap args: %v", settings.Args)
	}
}

func TestWrapACPWithBwrapPassthroughs(t *testing.T) {
	root := t.TempDir()
	isoRoot := filepath.Join(root, "bot-workspaces")
	cwd := filepath.Join(isoRoot, "bot-a")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLook := acpBwrapLookPath
	acpBwrapLookPath = func(string) (string, error) { return "/usr/bin/bwrap", nil }
	t.Cleanup(func() { acpBwrapLookPath = prevLook })
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", isoRoot)
	t.Setenv("ALMA_BOT_BWRAP", "1")

	cases := []struct {
		name string
		env  map[string]string
		req  SpawnRequest
	}{
		{
			name: "non-isolated workspace",
			req:  SpawnRequest{Command: "pi-acp", Args: []string{}, Cwd: filepath.Join(root, "plain")},
		},
		{
			name: "disabled by env",
			env:  map[string]string{"ALMA_BOT_BWRAP": "0"},
			req:  SpawnRequest{Command: "codex-acp", Args: []string{}, Cwd: cwd},
		},
		{
			name: "remote SSH launch",
			req:  SpawnRequest{Command: "ssh", Args: []string{"host"}, Cwd: cwd, Config: SessionConfig{SpawnCwd: root}},
		},
	}
	for _, tc := range cases {
		for k, v := range tc.env {
			t.Setenv(k, v)
		}
		cmd, _, _ := wrapACPWithBwrap(tc.req)
		if cmd != tc.req.Command {
			t.Fatalf("%s: expected passthrough %q, got %q", tc.name, tc.req.Command, cmd)
		}
		t.Setenv("ALMA_BOT_BWRAP", "1")
	}
}

func ptrStr(s string) *string { return &s }

func TestWrapACPDepth2WorkspaceAndEnvStrip(t *testing.T) {
	root := t.TempDir()
	isoRoot := filepath.Join(root, "bot-workspaces")
	cwdA := filepath.Join(isoRoot, "acc_a", "pix")
	cwdB := filepath.Join(isoRoot, "acc_b", "pix")
	for _, d := range []string{cwdA, cwdB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevLook := acpBwrapLookPath
	acpBwrapLookPath = func(file string) (string, error) {
		if file == "bwrap" {
			return "/usr/bin/bwrap", nil
		}
		return prevLook(file)
	}
	t.Cleanup(func() { acpBwrapLookPath = prevLook })
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", isoRoot)
	t.Setenv("ALMA_BOT_BWRAP", "1")
	t.Setenv("ALMA_USER_DATA_DIR", filepath.Join(root, ".config", "alma"))

	reqA := SpawnRequest{
		Command: "codex-acp",
		Cwd:     cwdA,
		Env: map[string]string{
			"HOME":                      root,
			"ALMA_SAFE_STORAGE_KEY":     "secret-key",
			"ALMA_INTERNAL_ADMIN_TOKEN": "admin-tok",
			"ALMA_BRIDGE_SECRET":        "bridge-sec",
		},
		Config: SessionConfig{Command: "codex-acp", Cwd: cwdA, BotID: "pix_a"},
	}
	reqB := reqA
	reqB.Cwd = cwdB
	reqB.Config = SessionConfig{Command: "codex-acp", Cwd: cwdB, BotID: "pix_b"}

	cmdA, argsA, envA := wrapACPWithBwrap(reqA)
	cmdB, argsB, _ := wrapACPWithBwrap(reqB)
	if cmdA != "/usr/bin/bwrap" || cmdB != "/usr/bin/bwrap" {
		t.Fatalf("expected depth-2 ACP workspaces wrapped with bwrap, got %q / %q", cmdA, cmdB)
	}
	for _, k := range []string{"ALMA_SAFE_STORAGE_KEY", "ALMA_INTERNAL_ADMIN_TOKEN", "ALMA_BRIDGE_SECRET"} {
		if _, exists := envA[k]; exists {
			t.Fatalf("expected server secret %s stripped from ACP env", k)
		}
	}
	// Distinct fallback state roots for two accounts sharing folder name "pix".
	findCacheBind := func(args []string) string {
		target := filepath.Join(root, ".cache")
		for i := 0; i+2 < len(args); i++ {
			if args[i] == "--bind" && args[i+2] == target {
				return args[i+1]
			}
		}
		return ""
	}
	if cacheA, cacheB := findCacheBind(argsA), findCacheBind(argsB); cacheA == "" || cacheB == "" || cacheA == cacheB {
		t.Fatalf("expected distinct sandbox cache dirs for acc_a vs acc_b, got %q vs %q", cacheA, cacheB)
	}
}
