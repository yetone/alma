package acpsession

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var acpBwrapLookPath = exec.LookPath

type acpBwrapOpts struct {
	IsoRoot      string
	Cwd          string
	HomeDir      string
	BotConfigDir string
	StateRoot    string
	TurnDir      string
	Command      string
	Args         []string
}

func acpPathWithinDir(root, target string) bool {
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	if cleanTarget == cleanRoot {
		return true
	}
	if strings.HasSuffix(cleanRoot, string(filepath.Separator)) {
		return strings.HasPrefix(cleanTarget, cleanRoot)
	}
	return strings.HasPrefix(cleanTarget, cleanRoot+string(filepath.Separator))
}

func isACPBwrapIsolatedWorkspace(cwd string) (isoRoot string, ok bool) {
	if os.Getenv("ALMA_BOT_BWRAP") == "0" {
		return "", false
	}
	rawRoot := strings.TrimSpace(os.Getenv("ALMA_BOT_WORKSPACES_ROOT"))
	if rawRoot == "" || strings.TrimSpace(cwd) == "" {
		return "", false
	}
	isoRoot = filepath.Clean(rawRoot)
	cleanCwd := filepath.Clean(cwd)
	rel, err := filepath.Rel(isoRoot, cleanCwd)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) == 0 || parts[0] == ".deleted" || len(parts) > 2 {
		return "", false
	}
	return isoRoot, true
}

func validACPSandboxBotID(botID string) bool {
	trimmed := strings.TrimSpace(botID)
	return trimmed != "" && trimmed != "." && trimmed != ".." && !strings.ContainsAny(trimmed, `/\`)
}

func acpBotConfigDir(homeDir, botID string) string {
	if !validACPSandboxBotID(botID) {
		return ""
	}
	trimmed := strings.TrimSpace(botID)
	if dir := strings.TrimSpace(os.Getenv("ALMA_USER_DATA_DIR")); dir != "" {
		return filepath.Join(filepath.Clean(dir), "bots", trimmed)
	}
	if homeDir == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(homeDir), ".config", "alma", "bots", trimmed)
}

func acpPathExistsDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func acpPathExistsFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func ensureACPBotStateDirs(stateRoot string) error {
	dirs := []string{
		filepath.Join(stateRoot, "cache"),
		filepath.Join(stateRoot, "claude"),
		filepath.Join(stateRoot, "codex"),
		filepath.Join(stateRoot, "pi", "agent"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	claudeState := filepath.Join(stateRoot, "claude", ".claude.json")
	if !acpPathExistsFile(claudeState) {
		if err := os.WriteFile(claudeState, []byte("{\"hasCompletedOnboarding\":true}\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func buildACPBwrapArgs(opts acpBwrapOpts) []string {
	args := []string{
		"--die-with-parent",
		"--unshare-user",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
	}
	if acpPathExistsDir(opts.TurnDir) {
		args = append(args, "--ro-bind", opts.TurnDir, opts.TurnDir)
	}
	if opts.HomeDir != "" {
		args = append(args, "--tmpfs", opts.HomeDir)
	}
	if opts.HomeDir == "" || !acpPathWithinDir(opts.HomeDir, opts.IsoRoot) {
		args = append(args, "--tmpfs", opts.IsoRoot)
	}
	if pixDir := strings.TrimSpace(os.Getenv("ALMA_PIX_UPDATES_DIR")); pixDir != "" {
		cleanPix := filepath.Clean(pixDir)
		if (opts.HomeDir == "" || !acpPathWithinDir(opts.HomeDir, cleanPix)) && acpPathExistsDir(cleanPix) {
			args = append(args, "--tmpfs", cleanPix)
		}
	}
	args = append(args, "--bind", opts.Cwd, opts.Cwd)
	if acpPathExistsDir(opts.BotConfigDir) {
		args = append(args, "--bind", opts.BotConfigDir, opts.BotConfigDir)
	}
	if opts.HomeDir != "" && opts.StateRoot != "" {
		cacheTarget := filepath.Join(opts.HomeDir, ".cache")
		args = append(args, "--bind", filepath.Join(opts.StateRoot, "cache"), cacheTarget)

		claudeTarget := filepath.Join(opts.HomeDir, ".claude")
		args = append(args, "--bind", filepath.Join(opts.StateRoot, "claude"), claudeTarget)
		claudeSettings := filepath.Join(claudeTarget, "settings.json")
		if acpPathExistsFile(claudeSettings) {
			args = append(args, "--ro-bind", claudeSettings, claudeSettings)
		}

		codexTarget := filepath.Join(opts.HomeDir, ".codex")
		args = append(args, "--bind", filepath.Join(opts.StateRoot, "codex"), codexTarget)
		for _, rel := range []string{"config.toml", "magpie-models.json"} {
			hostFile := filepath.Join(codexTarget, rel)
			if acpPathExistsFile(hostFile) {
				args = append(args, "--ro-bind", hostFile, hostFile)
			}
		}

		piTarget := filepath.Join(opts.HomeDir, ".pi")
		args = append(args, "--bind", filepath.Join(opts.StateRoot, "pi"), piTarget)
		for _, rel := range []string{filepath.Join("agent", "models.json"), filepath.Join("agent", "settings.json")} {
			hostFile := filepath.Join(piTarget, rel)
			if acpPathExistsFile(hostFile) {
				args = append(args, "--ro-bind", hostFile, hostFile)
			}
		}
	}
	args = append(args, "--chdir", opts.Cwd, "--", opts.Command)
	args = append(args, opts.Args...)
	return args
}

func wrapACPWithBwrap(req SpawnRequest) (command string, args []string, env map[string]string) {
	if req.Config.SpawnCwd != "" || req.Command == "" {
		return req.Command, req.Args, req.Env
	}
	isoRoot, ok := isACPBwrapIsolatedWorkspace(req.Cwd)
	if !ok {
		return req.Command, req.Args, req.Env
	}
	bwrapPath, err := acpBwrapLookPath("bwrap")
	if err != nil || bwrapPath == "" {
		return req.Command, req.Args, req.Env
	}
	cleanCwd := filepath.Clean(req.Cwd)
	homeDir := strings.TrimSpace(req.Env["HOME"])
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	homeDir = strings.TrimSpace(homeDir)
	if homeDir != "" {
		homeDir = filepath.Clean(homeDir)
	}
	botCfgDir := acpBotConfigDir(homeDir, req.Config.BotID)
	stateRoot := ""
	if acpPathExistsDir(botCfgDir) {
		stateRoot = filepath.Join(botCfgDir, "acp-home")
	} else if homeDir != "" {
		sum := sha256.Sum256([]byte(cleanCwd))
		stateRoot = filepath.Join(homeDir, ".cache", "alma-acp-sandboxes", filepath.Base(cleanCwd)+"-"+hex.EncodeToString(sum[:6]))
	}
	if stateRoot != "" {
		if err := ensureACPBotStateDirs(stateRoot); err != nil {
			log.Printf("[ACP] bwrap state dir init failed for %s: %v", stateRoot, err)
		}
	}
	turnDir := ""
	if turnFile := strings.TrimSpace(req.Env[TurnFileEnv]); turnFile != "" {
		turnDir = filepath.Dir(filepath.Clean(turnFile))
	}
	wrappedEnv := make(map[string]string, len(req.Env)+3)
	for key, val := range req.Env {
		wrappedEnv[key] = val
	}
	delete(wrappedEnv, "ALMA_SAFE_STORAGE_KEY")
	delete(wrappedEnv, "ALMA_INTERNAL_ADMIN_TOKEN")
	delete(wrappedEnv, "ALMA_BRIDGE_SECRET")
	wrappedEnv["ALMA_BOT_WORKSPACE"] = cleanCwd
	wrappedEnv["TMPDIR"] = "/tmp"
	if homeDir != "" {
		wrappedEnv["CLAUDE_CONFIG_DIR"] = filepath.Join(homeDir, ".claude")
	}
	wrappedArgs := buildACPBwrapArgs(acpBwrapOpts{
		IsoRoot:      isoRoot,
		Cwd:          cleanCwd,
		HomeDir:      homeDir,
		BotConfigDir: botCfgDir,
		StateRoot:    stateRoot,
		TurnDir:      turnDir,
		Command:      req.Command,
		Args:         req.Args,
	})
	return bwrapPath, wrappedArgs, wrappedEnv
}
