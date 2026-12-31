package turns

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCheckBotPathAllowed(t *testing.T) {
	base := t.TempDir()
	isoRoot := filepath.Join(base, "bot-workspaces")
	botARoot := filepath.Join(isoRoot, "bot-a")
	botBRoot := filepath.Join(isoRoot, "bot-b")
	botAConfig := filepath.Join(base, "config", "bots", "bot_1")
	dataDir := filepath.Join(base, "data")
	for _, d := range []string{botARoot, botBRoot, botAConfig, dataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secretB := filepath.Join(botBRoot, "secret.txt")
	if err := os.WriteFile(secretB, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(botARoot, "escape")
	if err := os.Symlink(secretB, escapeLink); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", isoRoot)

	w := &nativeWorkspace{root: botARoot, botConfigDir: botAConfig}

	// Allowed inside bot root and bot config dir (including non-existent new file).
	for _, okTarget := range []string{
		"hello.txt",
		"sub/new.txt",
		filepath.Join(botARoot, "abs.txt"),
		filepath.Join(botAConfig, "MEMORY.md"),
	} {
		if _, err := w.resolve(okTarget); err != nil {
			t.Errorf("expected allowed %q, got err: %v", okTarget, err)
		}
	}

	// Blocked traversal, sibling bot, symlink escape, and data dir.
	for _, badTarget := range []string{
		"../bot-b/secret.txt",
		secretB,
		escapeLink,
		filepath.Join(dataDir, "chat_threads.db"),
	} {
		_, err := w.resolve(badTarget)
		var te *nativeToolError
		if !errors.As(err, &te) {
			t.Fatalf("expected *nativeToolError for %q, got %T: %v", badTarget, err, err)
		}
		if !strings.Contains(te.Msg, "isolated") {
			t.Errorf("unexpected error message for %q: %q", badTarget, te.Msg)
		}
	}

	if !globPatternEscapes("../bot-b/*") || !globPatternEscapes("/etc/*") || !globPatternEscapes("~/*") {
		t.Fatal("expected escaping glob patterns to be flagged")
	}
	if globPatternEscapes("**/*.go") || globPatternEscapes("src/file.txt") {
		t.Fatal("expected safe glob patterns not to be flagged")
	}
}

func TestBuildBwrapArgs(t *testing.T) {
	base := t.TempDir()
	isoRoot := filepath.Join(base, "bot-workspaces")
	cwd := filepath.Join(isoRoot, "bot-a")
	dataDir := filepath.Join(base, ".local", "share", "alma")
	botsRoot := filepath.Join(base, ".config", "alma", "bots")
	ownBotDir := filepath.Join(botsRoot, "bot_abc")
	for _, d := range []string{cwd, dataDir, ownBotDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	args := buildBwrapArgs(isoRoot, cwd, base, "bot_abc", "/bin/bash", []string{"-c"}, "ls")
	for _, want := range []string{"--die-with-parent", "--unshare-user", "--ro-bind", "--tmpfs", isoRoot, dataDir, botsRoot, ownBotDir, "--chdir", cwd} {
		if !slices.Contains(args, want) {
			t.Fatalf("missing %q in bwrap args: %v", want, args)
		}
	}
	idxBindIso := slices.Index(args, isoRoot)
	idxBindCwd := slices.Index(args, cwd)
	if idxBindIso < 0 || idxBindCwd < idxBindIso {
		t.Fatalf("expected tmpfs %s before bind %s in args: %v", isoRoot, cwd, args)
	}
	pixUpdatesDir := filepath.Join(base, "pix-updates")
	if err := os.MkdirAll(pixUpdatesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALMA_PIX_UPDATES_DIR", pixUpdatesDir)
	argsWithPix := buildBwrapArgs(isoRoot, cwd, base, "bot_abc", "/bin/bash", []string{"-c"}, "ls")
	idxPix := slices.Index(argsWithPix, pixUpdatesDir)
	if idxPix <= 0 || argsWithPix[idxPix-1] != "--tmpfs" {
		t.Fatalf("expected --tmpfs %s in bwrap args: %v", pixUpdatesDir, argsWithPix)
	}
}

func TestBwrapMultiTenantDepth2AndSensitiveMasks(t *testing.T) {
	base := t.TempDir()
	isoRoot := filepath.Join(base, "bot-workspaces")
	cwd := filepath.Join(isoRoot, "acc_alice", "pix")
	for _, d := range []string{
		cwd,
		filepath.Join(base, ".local", "share", "alma"),
		filepath.Join(base, ".config", "alma", "bots", "pix_alice"),
		filepath.Join(base, ".config", "alma", "cron"),
		filepath.Join(base, ".config", "alma", "memory"),
		filepath.Join(base, ".config", "alma", "people"),
		filepath.Join(base, "Documents"),
		filepath.Join(base, "browser-profile"),
		filepath.Join(base, "browser-profiles"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(base, ".config", "alma", "webhooks.json"),
		filepath.Join(base, ".config", "alma", "easytier.toml"),
		filepath.Join(base, ".config", "alma", "smtp.json"),
		filepath.Join(base, ".config", "alma", "SOUL.md"),
		filepath.Join(base, ".config", "alma", "MEMORY.md"),
	} {
		if err := os.WriteFile(f, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ALMA_BOT_WORKSPACES_ROOT", isoRoot)
	if gotRoot, ok := isBotIsolatedRoot(cwd); !ok || gotRoot != isoRoot {
		t.Fatalf("expected depth-2 workspace %s isolated under %s, got ok=%v root=%q", cwd, isoRoot, ok, gotRoot)
	}
	if _, ok := isBotIsolatedRoot(filepath.Join(isoRoot, ".deleted", "old")); ok {
		t.Fatal(".deleted directory must not count as active isolated root")
	}
	if _, ok := isBotIsolatedRoot(filepath.Join(isoRoot, "acc_alice", "pix", "nested")); ok {
		t.Fatal("depth-3 subdir must not be treated as workspace root")
	}
	args := buildBwrapArgs(isoRoot, cwd, base, "pix_alice", "/bin/bash", []string{"-c"}, "ls")
	for _, dir := range []string{
		filepath.Join(base, ".local", "share", "alma"),
		filepath.Join(base, ".config", "alma", "cron"),
		filepath.Join(base, ".config", "alma", "memory"),
		filepath.Join(base, ".config", "alma", "people"),
		filepath.Join(base, "Documents"),
		filepath.Join(base, "browser-profile"),
		filepath.Join(base, "browser-profiles"),
	} {
		idx := slices.Index(args, dir)
		if idx <= 0 || args[idx-1] != "--tmpfs" {
			t.Fatalf("expected --tmpfs %s in args: %v", dir, args)
		}
	}
	for _, file := range []string{
		filepath.Join(base, ".config", "alma", "webhooks.json"),
		filepath.Join(base, ".config", "alma", "easytier.toml"),
		filepath.Join(base, ".config", "alma", "smtp.json"),
		filepath.Join(base, ".config", "alma", "SOUL.md"),
		filepath.Join(base, ".config", "alma", "MEMORY.md"),
	} {
		idx := slices.Index(args, file)
		if idx <= 1 || args[idx-2] != "--ro-bind" || args[idx-1] != "/dev/null" {
			t.Fatalf("expected --ro-bind /dev/null %s in args: %v", file, args)
		}
	}
}
