package turns

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func botWorkspacesRootEnv() string {
	raw := strings.TrimSpace(os.Getenv("ALMA_BOT_WORKSPACES_ROOT"))
	if raw == "" {
		return ""
	}
	return filepath.Clean(raw)
}

func isBotWorkspaceUnderRoot(isoRoot, clean string) bool {
	rel, err := filepath.Rel(isoRoot, clean)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) == 0 || parts[0] == ".deleted" {
		return false
	}
	return len(parts) == 1 || len(parts) == 2
}

func isBotIsolatedRoot(root string) (isoRoot string, ok bool) {
	isoRoot = botWorkspacesRootEnv()
	if isoRoot == "" || root == "" {
		return "", false
	}
	cleanRoot := filepath.Clean(root)
	if !isBotWorkspaceUnderRoot(isoRoot, cleanRoot) {
		return "", false
	}
	return isoRoot, true
}

func pathWithin(root, target string) bool {
	if target == root {
		return true
	}
	if strings.HasSuffix(root, string(filepath.Separator)) {
		return strings.HasPrefix(target, root)
	}
	return strings.HasPrefix(target, root+string(filepath.Separator))
}

func realishPath(p string) (string, error) {
	rest := ""
	cur := p
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if rest == "" {
				return real, nil
			}
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		if rest == "" {
			rest = filepath.Base(cur)
		} else {
			rest = filepath.Join(filepath.Base(cur), rest)
		}
		cur = parent
	}
}

func botConfigDirForID(botID string) string {
	botID = strings.TrimSpace(botID)
	if botID == "" || botID == "." || botID == ".." || strings.ContainsAny(botID, `/\`) {
		return ""
	}
	if d := strings.TrimSpace(os.Getenv("ALMA_USER_DATA_DIR")); d != "" {
		return filepath.Join(filepath.Clean(d), "bots", botID)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "alma", "bots", botID)
}

func botConfigDirFromTurn(t *turn, nt *nodebridge.TurnNativeTools) string {
	botID := ""
	if nt != nil && nt.Bash != nil && nt.Bash.Env != nil {
		botID = nt.Bash.Env["ALMA_BOT_ID"]
	}
	if botID == "" && t != nil && t.r != nil && t.r.BotBashEnv != nil && t.p != nil {
		if env := t.r.BotBashEnv(t.p.ThreadID); len(env) > 0 {
			botID = env["ALMA_BOT_ID"]
		}
	}
	return botConfigDirForID(botID)
}

func checkBotPathAllowed(root, botConfigDir, resolved string) error {
	if _, ok := isBotIsolatedRoot(root); !ok {
		return nil
	}
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(resolved)
	realRoot, err := realishPath(cleanRoot)
	if err != nil {
		realRoot = cleanRoot
	}
	realTarget, err := realishPath(cleanTarget)
	if err != nil {
		return &nativeToolError{Msg: fmt.Sprintf("Access denied: this bot is isolated to its own workspace folder (%s)", cleanRoot)}
	}
	if pathWithin(cleanRoot, cleanTarget) && pathWithin(realRoot, realTarget) {
		return nil
	}
	if botConfigDir != "" {
		cleanBot := filepath.Clean(botConfigDir)
		realBot, berr := realishPath(cleanBot)
		if berr != nil {
			realBot = cleanBot
		}
		if pathWithin(cleanBot, cleanTarget) && pathWithin(realBot, realTarget) {
			return nil
		}
	}
	return &nativeToolError{Msg: fmt.Sprintf("Access denied: this bot is isolated to its own workspace folder (%s)", cleanRoot)}
}

func globPatternEscapes(pattern string) bool {
	if strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, "~") {
		return true
	}
	for _, seg := range strings.Split(filepath.ToSlash(pattern), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

var bwrapLookPath = exec.LookPath

func buildBwrapArgs(isoRoot, cwd, homeDir, botID string, shellFile string, shellArgs []string, command string) []string {
	args := []string{
		"--die-with-parent",
		"--unshare-user",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
		"--tmpfs", isoRoot,
		"--bind", cwd, cwd,
	}
	if homeDir != "" {
		dataDir := filepath.Join(homeDir, ".local", "share", "alma")
		if st, err := os.Stat(dataDir); err == nil && st.IsDir() {
			args = append(args, "--tmpfs", dataDir)
		}
		botsRoot := filepath.Join(homeDir, ".config", "alma", "bots")
		if st, err := os.Stat(botsRoot); err == nil && st.IsDir() {
			args = append(args, "--tmpfs", botsRoot)
				if botID != "" && botID != "." && botID != ".." && !strings.ContainsAny(botID, `/\`) {
				botDir := filepath.Join(botsRoot, botID)
				if bst, berr := os.Stat(botDir); berr == nil && bst.IsDir() {
					args = append(args, "--bind", botDir, botDir)
				}
			}
		}
			for _, maskDir := range []string{
				filepath.Join(homeDir, ".config", "alma", "cron"),
				filepath.Join(homeDir, "Documents"),
				filepath.Join(homeDir, "browser-profile"),
				filepath.Join(homeDir, "browser-profiles"),
			} {
				if st, err := os.Stat(maskDir); err == nil && st.IsDir() {
					args = append(args, "--tmpfs", maskDir)
				}
			}
			for _, maskFile := range []string{
				filepath.Join(homeDir, ".config", "alma", "webhooks.json"),
				filepath.Join(homeDir, ".config", "alma", "easytier.toml"),
			} {
				if st, err := os.Stat(maskFile); err == nil && !st.IsDir() {
					args = append(args, "--ro-bind", "/dev/null", maskFile)
				}
			}
			if botID != "alma" {
				for _, legacyFile := range []string{
					filepath.Join(homeDir, ".config", "alma", "SOUL.md"),
					filepath.Join(homeDir, ".config", "alma", "MEMORY.md"),
				} {
					if st, err := os.Stat(legacyFile); err == nil && !st.IsDir() {
						args = append(args, "--ro-bind", "/dev/null", legacyFile)
					}
				}
				for _, legacyDir := range []string{
					filepath.Join(homeDir, ".config", "alma", "memory"),
					filepath.Join(homeDir, ".config", "alma", "people"),
				} {
					if st, err := os.Stat(legacyDir); err == nil && st.IsDir() {
						args = append(args, "--tmpfs", legacyDir)
					}
				}
			}
	}
	if pixDir := strings.TrimSpace(os.Getenv("ALMA_PIX_UPDATES_DIR")); pixDir != "" {
		cleanPix := filepath.Clean(pixDir)
		if st, err := os.Stat(cleanPix); err == nil && st.IsDir() {
			args = append(args, "--tmpfs", cleanPix)
		}
	}
	vncProfile := strings.TrimSpace(os.Getenv("ALMA_VNC_PROFILE_DIR"))
	if vncProfile == "" && homeDir != "" {
		vncProfile = filepath.Join(homeDir, "browser-profile")
	}
	if vncProfile != "" {
		cleanVNC := filepath.Clean(vncProfile)
		if st, err := os.Stat(cleanVNC); err == nil && st.IsDir() {
			args = append(args, "--tmpfs", cleanVNC)
		}
	}
	smtpCfg := strings.TrimSpace(os.Getenv("ALMA_SMTP_CONFIG"))
	if smtpCfg == "" && homeDir != "" {
		smtpCfg = filepath.Join(homeDir, ".config", "alma", "smtp.json")
	}
	if smtpCfg != "" {
		cleanSMTP := filepath.Clean(smtpCfg)
		if st, err := os.Stat(cleanSMTP); err == nil && !st.IsDir() {
			args = append(args, "--ro-bind", "/dev/null", cleanSMTP)
		}
	}
	args = append(args, "--chdir", cwd, "--", shellFile)
	args = append(args, shellArgs...)
	args = append(args, command)
	return args
}

func wrapBashWithBwrap(sp bashSpawn, root string, cfg *nodebridge.TurnNativeBash, command string, env map[string]string) bashSpawn {
	isoRoot, ok := isBotIsolatedRoot(root)
	if !ok || os.Getenv("ALMA_BOT_BWRAP") == "0" {
		return sp
	}
	bwrapPath, err := bwrapLookPath("bwrap")
	if err != nil || bwrapPath == "" {
		return sp
	}
	cwd := resolveBashCwd(root, cfg.ScratchDir)
	if !isBotWorkspaceUnderRoot(isoRoot, filepath.Clean(cwd)) {
		return sp
	}
	homeDir := env["HOME"]
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	botID := env["ALMA_BOT_ID"]
	delete(env, "ALMA_SAFE_STORAGE_KEY")
	delete(env, "ALMA_INTERNAL_ADMIN_TOKEN")
	delete(env, "ALMA_BRIDGE_SECRET")
	env["ALMA_BOT_WORKSPACE"] = cwd
	env["TMPDIR"] = "/tmp"
	sp.file = bwrapPath
	sp.args = buildBwrapArgs(isoRoot, cwd, homeDir, botID, cfg.Shell, cfg.ShellArgs, command)
	sp.env = bashEnvList(env)
	sp.cwd = cwd
	return sp
}
