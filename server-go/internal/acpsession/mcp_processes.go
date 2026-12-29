package acpsession

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// ConfiguredStdioMCP is one local stdio MCP server configured for a session.
type ConfiguredStdioMCP struct {
	Name    string
	Command string
	Args    []string
	Cwd     string
}

// BackgroundOptions carries session-scoped context for idle-reap classification.
type BackgroundOptions struct {
	MCPServers   []ConfiguredStdioMCP
	HomeDir      string
	QueryCmdLine func(pid int) string
}

// AcpPersistentDeferWarnPasses is how many consecutive eligible idle-reap
// passes a session must be deferred before emitting a persistent-deferral
// diagnostic warning.
const AcpPersistentDeferWarnPasses = 3

// ShouldWarnPersistentDeferral returns true on pass 3 and every 5 passes after.
func ShouldWarnPersistentDeferral(deferCount int) bool {
	return deferCount >= AcpPersistentDeferWarnPasses &&
		(deferCount == AcpPersistentDeferWarnPasses || (deferCount-AcpPersistentDeferWarnPasses)%5 == 0)
}

var (
	psCmdLineRE     = lazyre.New(`^(\d+)\s+(.+)$`)
	codexAcpSpawnRE = lazyre.New(`(?i)codex-acp`)
	python3VerRE    = lazyre.New(`^python3(?:\.\d+)*$`)
	shellChainRE    = lazyre.New(`(?:\r|\n|&&|\|\||[;|&` + "`" + `]|[$][(])`)
	npmExecPrefixRE = lazyre.New(`(?i)^npm\s+exec\s+`)
	scriptExtRE     = lazyre.New(`(?i)\.(?:py|js|mjs|cjs|ts|exe|cmd|bat|jar)$`)
	stripTargetExt  = lazyre.New(`(?i)\.(?:py|js|mjs|cjs|ts|exe|cmd|bat)$`)
	stripExeExtRE   = lazyre.New(`(?i)\.(?:exe|cmd|bat|com)$`)
	pep508ExtrasRE  = lazyre.New(`\[[^\]]*\]`)
	pep508VerRE     = lazyre.New(`(?:==|>=|<=|~=|!=|>|<).*`)
	winDrivePathRE  = lazyre.New(`^[a-z]:/`)
)

// IsCodexAcpCommand reports whether an ACP command/args runs Codex's adapter.
func IsCodexAcpCommand(acpCommand string, acpArgs []string) bool {
	if acpCommand == "" {
		return false
	}
	if acpCommand == "codex-acp" {
		return true
	}
	return codexAcpSpawnRE.MatchString(strings.Join(append([]string{acpCommand}, acpArgs...), " "))
}

// ParsePsCmdLines parses `ps -ww -o pid=,args= -p ...` output into pid -> cmdLine.
func ParsePsCmdLines(out string) map[int]string {
	res := map[int]string{}
	for _, line := range strings.Split(out, "\n") {
		if m := psCmdLineRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			pid, _ := strconv.Atoi(m[1])
			if pid > 0 {
				res[pid] = strings.TrimSpace(m[2])
			}
		}
	}
	return res
}

// ListProcessCmdLines lazily fetches full POSIX command lines for specific PIDs.
func ListProcessCmdLines(pids []int) map[int]string {
	if isWindows || len(pids) == 0 {
		return map[int]string{}
	}
	return queryPOSIXCmdLines(pids)
}

// FormatBackgroundProcessDiagnostics formats a diagnostic summary for
// persistently deferred sessions without exposing raw command-line arguments.
func FormatBackgroundProcessDiagnostics(procs []ProcessInfo, table []ProcessInfo) string {
	byPid := make(map[int]ProcessInfo, len(table))
	for _, p := range table {
		byPid[p.Pid] = p
	}
	const limit = 3
	n := len(procs)
	if n > limit {
		n = limit
	}
	parts := make([]string, 0, n+1)
	for i := 0; i < n; i++ {
		p := procs[i]
		parentPgid := byPid[p.Ppid].Pgid
		base := baseNameCrossPlatform(p.Comm)
		if p.Pgid > 0 || parentPgid > 0 {
			parts = append(parts, fmt.Sprintf("pid=%d ppid=%d pgid=%d parentPgid=%d comm=%s", p.Pid, p.Ppid, p.Pgid, parentPgid, base))
		} else {
			parts = append(parts, fmt.Sprintf("pid=%d ppid=%d comm=%s", p.Pid, p.Ppid, base))
		}
	}
	if len(procs) > limit {
		parts = append(parts, fmt.Sprintf("+%d more", len(procs)-limit))
	}
	return strings.Join(parts, ", ")
}

var shellWrappers = map[string]bool{
	"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "cmd.exe": true,
}

var consolePlumbingComms = map[string]bool{
	"conhost": true, "conhost.exe": true, "openconsole": true, "openconsole.exe": true,
}

var dedicatedAgentHelperComms = map[string]bool{
	"codex-acp": true, "codex-acp.exe": true,
	"codex-code-mode-host": true, "codex-code-mode-host.exe": true,
	"claude-agent-acp": true, "claude-agent-acp.exe": true,
	"claude-code-acp": true, "claude-code-acp.exe": true,
	"agy-acp": true, "agy-acp.exe": true,
	"antigravity": true, "antigravity.exe": true,
	"magpie": true, "magpie.exe": true,
	"cua_node": true, "cua_node.exe": true,
}

var agentBinaryComms = map[string]bool{
	"codex": true, "codex.exe": true,
	"claude": true, "claude.exe": true,
	"claude-code": true, "claude-code.exe": true,
	"agy": true, "agy.exe": true,
}

var genericSameGroupInfraComms = map[string]bool{
	"node": true, "node.exe": true, "npm": true, "npx": true,
}

var nodeInfraMarkers = []string{
	"node_repl", "code-mode-host", "codex-acp", "claude-code-acp",
	"claude-agent-acp", "@anthropic-ai/claude-code", "acp_tool_proxy_port",
	"mcp protocol version", "tool-proxy", "mcp-server", "@mcpc-tech/acp-ai-provider",
	"cua_node",
}

var packageLaunchers = map[string]bool{
	"npx": true, "npm": true, "pnpx": true, "pnpm": true,
	"bunx": true, "yarn": true, "uvx": true, "uv": true, "pipx": true,
}

var launcherSubcommands = map[string]bool{
	"exec": true, "dlx": true, "run": true, "tool": true,
}

var launcherValueFlags = map[string]bool{
	"-p": true, "--package": true, "--from": true, "--with": true,
	"--with-editable": true, "--with-requirements": true, "--python": true,
	"--directory": true, "-c": true, "--project": true, "--prefix": true,
	"--index-url": true, "--extra-index-url": true, "--find-links": true,
	"--cache-dir": true, "--cwd": true,
}

var runtimeValueFlags = map[string]bool{
	"-r": true, "--require": true, "--import": true, "--loader": true,
	"--experimental-loader": true, "--conditions": true, "-c": true,
	"--env-file": true, "--env-file-if-exists": true, "--max-old-space-size": true,
	"-w": true, "-x": true, "--check-hash-based-pycs": true,
	"-cp": true, "-classpath": true, "--class-path": true, "-i": true,
}

var genericMCPTargetStopwords = map[string]bool{
	"run": true, "exec": true, "start": true, "serve": true, "stdio": true,
	"mcp": true, "server": true, "index": true, "main": true, "app": true,
	"cli": true, "bin": true, "dist": true, "src": true, "node": true,
	"npm": true, "npx": true, "python": true, "python3": true, "uv": true,
	"uvx": true, "bun": true, "bunx": true, "deno": true, "pnpm": true,
	"pnpx": true, "yarn": true, "pipx": true, "sh": true, "bash": true,
	"zsh": true, "cmd": true, "powershell": true, "pwsh": true,
}

func stripExeExt(baseLower string) string {
	return stripExeExtRE.ReplaceAllString(baseLower, "")
}

func runtimeFamilyOf(baseLower string) string {
	b := stripExeExt(baseLower)
	switch {
	case b == "node":
		return "node"
	case b == "python" || b == "pythonw" || b == "py" || python3VerRE.MatchString(b):
		return "python"
	case b == "deno":
		return "deno"
	case b == "bun":
		return "bun"
	case b == "ruby":
		return "ruby"
	case b == "perl":
		return "perl"
	case b == "java" || b == "javaw":
		return "java"
	case b == "php":
		return "php"
	case b == "dotnet":
		return "dotnet"
	case b == "go":
		return "go"
	case b == "cargo":
		return "cargo"
	case commandRoots[b] || b == "cmd" || b == "powershell" || b == "wsl" || b == "git-bash" || b == "mintty":
		return "shell"
	default:
		return ""
	}
}

// TokenizeCommandLine splits a process command line respecting simple quotes.
func TokenizeCommandLine(cmdLine string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	inToken := false
	runes := []rune(cmdLine)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if quote == '"' && ch == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
				i++
				cur.WriteRune(runes[i])
			} else {
				cur.WriteRune(ch)
			}
			inToken = true
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			inToken = true
			continue
		}
		if unicode.IsSpace(ch) {
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(ch)
		inToken = true
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out
}

func isUserSubagentInvocation(baseLower, cmdLine string) bool {
	if cmdLine == "" {
		return false
	}
	tokens := TokenizeCommandLine(cmdLine)
	if len(tokens) < 2 {
		return false
	}
	b := stripExeExt(baseLower)
	if b == "codex" {
		for i := 1; i < len(tokens); i++ {
			t := tokens[i]
			if t == "--" {
				break
			}
			if strings.HasPrefix(t, "-") {
				if (t == "-c" || t == "--config" || t == "-p" || t == "--profile" || t == "-m" || t == "--model" || t == "-C" || t == "--cd") && i+1 < len(tokens) {
					i++
				}
				continue
			}
			return t == "exec" || t == "e"
		}
		return false
	}
	if b == "claude" || b == "claude-code" {
		for i := 1; i < len(tokens); i++ {
			t := tokens[i]
			if t == "--" {
				break
			}
			if t == "-p" || t == "--print" {
				return true
			}
		}
	}
	return false
}

func isVerifiedNodeInfra(cmdLine string) bool {
	if cmdLine == "" {
		return false
	}
	lower := strings.ToLower(cmdLine)
	for _, marker := range nodeInfraMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isVerifiedAgentHelper(baseLower, cmdLine string) bool {
	if baseLower == "" || consolePlumbingComms[baseLower] {
		return true
	}
	if dedicatedAgentHelperComms[baseLower] || strings.HasPrefix(baseLower, "language_server_") {
		return true
	}
	if agentBinaryComms[baseLower] {
		return !isUserSubagentInvocation(baseLower, cmdLine)
	}
	if (baseLower == "git" || baseLower == "git.exe") && strings.Contains(strings.ToLower(cmdLine), "fsmonitor--daemon run") {
		return true
	}
	if (baseLower == "node" || baseLower == "node.exe") && isVerifiedNodeInfra(cmdLine) {
		return true
	}
	return false
}

func normalizePathSlashes(p string) string {
	s := strings.ReplaceAll(p, `\`, "/")
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	s = strings.TrimSuffix(s, "/")
	return strings.ToLower(s)
}

func expandHomePath(raw, homeDir string) string {
	if homeDir == "" {
		return raw
	}
	if raw == "~" {
		return homeDir
	}
	if strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		return filepath.Join(homeDir, raw[2:])
	}
	return raw
}

func appendUniqueStr(dst []string, val string) []string {
	if val == "" {
		return dst
	}
	for _, x := range dst {
		if x == val {
			return dst
		}
	}
	return append(dst, val)
}

func extractPackageNameTokens(spec string) []string {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return nil
	}
	var out []string
	add := func(tok string) {
		lower := strings.ToLower(strings.TrimSpace(tok))
		if len(lower) >= 2 && !genericMCPTargetStopwords[lower] {
			out = appendUniqueStr(out, lower)
		}
	}
	clean := trimmed
	if strings.HasPrefix(clean, "@") {
		if slash := strings.IndexByte(clean, '/'); slash > 0 {
			if at := strings.IndexByte(clean[slash+1:], '@'); at >= 0 {
				clean = clean[:slash+1+at]
			}
			add(clean)
			add(clean[slash+1:])
		}
	} else {
		if at := strings.IndexByte(clean, '@'); at > 0 {
			clean = clean[:at]
		}
		clean = pep508ExtrasRE.ReplaceAllString(clean, "")
		clean = pep508VerRE.ReplaceAllString(clean, "")
		add(clean)
		if strings.Contains(clean, "-") {
			add(strings.ReplaceAll(clean, "-", "_"))
		}
		if strings.Contains(clean, "_") {
			add(strings.ReplaceAll(clean, "_", "-"))
		}
	}
	return out
}

type compiledMCPMatcher struct {
	kind            string // "launcher", "runtime", "binary"
	cmdBase         string
	cmdStem         string
	runtimeFamily   string
	pathTargets     []string
	nameTargets     []string
	allowShellChain bool
}

func addTargetFromArg(arg, cwd, homeDir string, pathTargets, nameTargets *[]string) {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return
	}
	expanded := expandHomePath(trimmed, homeDir)
	if strings.ContainsAny(expanded, `/\`) {
		*pathTargets = appendUniqueStr(*pathTargets, normalizePathSlashes(expanded))
		if cwd != "" && !filepath.IsAbs(expanded) && !strings.HasPrefix(expanded, "/") && !winDrivePathRE.MatchString(strings.ToLower(strings.ReplaceAll(expanded, `\`, "/"))) {
			*pathTargets = appendUniqueStr(*pathTargets, normalizePathSlashes(filepath.Join(cwd, expanded)))
		}
		return
	}
	for _, tok := range extractPackageNameTokens(trimmed) {
		*nameTargets = appendUniqueStr(*nameTargets, tok)
	}
	if strings.Contains(trimmed, ".") && !strings.HasPrefix(trimmed, ".") && !scriptExtRE.MatchString(trimmed) {
		slashed := strings.ToLower(strings.ReplaceAll(trimmed, ".", "/"))
		*pathTargets = appendUniqueStr(*pathTargets, slashed)
	}
}

func compileMCPMatcher(server ConfiguredStdioMCP, homeDir string) *compiledMCPMatcher {
	command := strings.TrimSpace(server.Command)
	if command == "" {
		return nil
	}
	cmdBase := strings.ToLower(baseNameCrossPlatform(command))
	cmdStem := stripExeExt(cmdBase)
	if cmdStem == "" {
		return nil
	}
	var args []string
	for _, a := range server.Args {
		if t := strings.TrimSpace(a); t != "" {
			args = append(args, t)
		}
	}
	var pathTargets, nameTargets []string
	cwd := server.Cwd

	if packageLaunchers[cmdStem] {
		var pkgFlagTargets []string
		seenPositional := false
		inSubRuntime := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			lower := strings.ToLower(a)
			if !seenPositional {
				if a == "--" {
					seenPositional = true
					continue
				}
				if launcherSubcommands[lower] {
					continue
				}
				if launcherValueFlags[lower] {
					if i+1 < len(args) {
						next := args[i+1]
						if lower == "-p" || lower == "--package" || lower == "--from" {
							addTargetFromArg(next, cwd, homeDir, &pathTargets, &pkgFlagTargets)
						}
						i++
					}
					continue
				}
				if strings.HasPrefix(a, "-") {
					if eq := strings.IndexByte(a, '='); eq > 0 {
						flag := lower[:eq]
						if flag == "--package" || flag == "--from" {
							addTargetFromArg(a[eq+1:], cwd, homeDir, &pathTargets, &pkgFlagTargets)
						}
					}
					continue
				}
				seenPositional = true
				rt := runtimeFamilyOf(strings.ToLower(baseNameCrossPlatform(a)))
				if rt != "" && rt != "shell" {
					inSubRuntime = true
					continue
				}
				addTargetFromArg(a, cwd, homeDir, &pathTargets, &nameTargets)
				break
			}
			if inSubRuntime {
				if lower == "-m" || lower == "-jar" {
					if i+1 < len(args) {
						addTargetFromArg(args[i+1], cwd, homeDir, &pathTargets, &nameTargets)
					}
					break
				}
				if strings.HasPrefix(a, "-") {
					if runtimeValueFlags[lower] && i+1 < len(args) {
						i++
					}
					continue
				}
				addTargetFromArg(a, cwd, homeDir, &pathTargets, &nameTargets)
				break
			}
			rt := runtimeFamilyOf(strings.ToLower(baseNameCrossPlatform(a)))
			if rt != "" && rt != "shell" {
				inSubRuntime = true
				continue
			}
			addTargetFromArg(a, cwd, homeDir, &pathTargets, &nameTargets)
			break
		}
		for _, tok := range pkgFlagTargets {
			nameTargets = appendUniqueStr(nameTargets, tok)
		}
		if len(pathTargets) == 0 && len(nameTargets) == 0 {
			return nil
		}
		return &compiledMCPMatcher{
			kind:        "launcher",
			cmdBase:     cmdBase,
			cmdStem:     cmdStem,
			pathTargets: pathTargets,
			nameTargets: nameTargets,
		}
	}

	if rt := runtimeFamilyOf(cmdBase); rt != "" {
		allowShellChain := false
		if rt == "shell" {
			for i := 0; i < len(args); i++ {
				lower := strings.ToLower(args[i])
				if (lower == "-c" || lower == "-lc" || lower == "/c" || lower == "-command") && i+1 < len(args) {
					payload := args[i+1]
					allowShellChain = shellChainRE.MatchString(payload)
					for _, tok := range TokenizeCommandLine(payload) {
						if strings.HasPrefix(tok, "-") {
							continue
						}
						if runtimeFamilyOf(strings.ToLower(baseNameCrossPlatform(tok))) != "" {
							continue
						}
						addTargetFromArg(tok, cwd, homeDir, &pathTargets, &nameTargets)
						if len(pathTargets) > 0 || len(nameTargets) > 0 {
							break
						}
					}
					break
				}
			}
		} else {
			for i := 0; i < len(args); i++ {
				a := args[i]
				lower := strings.ToLower(a)
				if lower == "-m" || lower == "-jar" {
					if i+1 < len(args) {
						addTargetFromArg(args[i+1], cwd, homeDir, &pathTargets, &nameTargets)
					}
					break
				}
				if lower == "run" && (rt == "deno" || rt == "bun" || rt == "go" || rt == "cargo") {
					continue
				}
				if strings.HasPrefix(a, "-") {
					if runtimeValueFlags[lower] && i+1 < len(args) {
						i++
					}
					continue
				}
				addTargetFromArg(a, cwd, homeDir, &pathTargets, &nameTargets)
				break
			}
		}
		if len(pathTargets) == 0 && len(nameTargets) == 0 {
			return nil
		}
		return &compiledMCPMatcher{
			kind:            "runtime",
			cmdBase:         cmdBase,
			cmdStem:         cmdStem,
			runtimeFamily:   rt,
			pathTargets:     pathTargets,
			nameTargets:     nameTargets,
			allowShellChain: allowShellChain,
		}
	}

	for _, a := range args {
		if strings.ContainsAny(a, `/\`) {
			addTargetFromArg(a, cwd, homeDir, &pathTargets, &nameTargets)
		}
	}
	return &compiledMCPMatcher{
		kind:        "binary",
		cmdBase:     cmdBase,
		cmdStem:     cmdStem,
		pathTargets: pathTargets,
		nameTargets: nameTargets,
	}
}

func tokenMatchesPathTarget(token, target string) bool {
	norm := normalizePathSlashes(token)
	if norm == "" {
		return false
	}
	if norm == target {
		return true
	}
	if !strings.HasPrefix(target, "/") && !winDrivePathRE.MatchString(target) && strings.HasSuffix(norm, "/"+target) {
		return true
	}
	return false
}

func tokenMatchesNameTarget(token, target string) bool {
	norm := normalizePathSlashes(token)
	if norm == "" {
		return false
	}
	if norm == target {
		return true
	}
	afterEq := norm
	if eq := strings.IndexByte(norm, '='); eq >= 0 {
		afterEq = norm[eq+1:]
	}
	if afterEq == target || strings.HasPrefix(afterEq, target+"@") {
		return true
	}
	if strings.Contains(target, "/") && (strings.HasSuffix(afterEq, "/"+target) || strings.Contains(afterEq, "/"+target+"/")) {
		return true
	}
	var segments []string
	for _, seg := range strings.Split(afterEq, "/") {
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	for i, seg := range segments {
		if seg == target {
			return true
		}
		if i == len(segments)-1 {
			if stripTargetExt.ReplaceAllString(seg, "") == target {
				return true
			}
		}
	}
	return false
}

func tokensMatchTargets(tokens []string, m *compiledMCPMatcher) bool {
	for _, target := range m.pathTargets {
		for _, tok := range tokens {
			if tokenMatchesPathTarget(tok, target) {
				return true
			}
		}
	}
	for _, target := range m.nameTargets {
		for _, tok := range tokens {
			if tokenMatchesNameTarget(tok, target) {
				return true
			}
		}
	}
	return false
}

func isLauncherCacheTransport(p ProcessInfo, cmdLine string, m *compiledMCPMatcher) bool {
	if m.kind != "launcher" || cmdLine == "" {
		return false
	}
	norm := normalizePathSlashes(cmdLine)
	commBase := strings.ToLower(baseNameCrossPlatform(p.Comm))
	tokens := TokenizeCommandLine(cmdLine)
	argv0Base := ""
	if len(tokens) > 0 {
		argv0Base = strings.ToLower(baseNameCrossPlatform(tokens[0]))
	}
	family := runtimeFamilyOf(commBase)
	if family == "" {
		family = runtimeFamilyOf(argv0Base)
	}
	switch m.cmdStem {
	case "npx", "npm", "pnpx", "pnpm", "yarn", "bunx":
		return (family == "node" || family == "bun") &&
			(strings.Contains(norm, "/.npm/_npx/") || strings.Contains(norm, "/node_modules/.bin/") || strings.Contains(norm, "/dlx/"))
	case "uvx", "uv", "pipx":
		return family == "python" &&
			(strings.Contains(norm, "/.cache/uv/") || strings.Contains(norm, "/uv/archive") || strings.Contains(norm, "/pipx/"))
	}
	return false
}

func isLauncherProcess(p ProcessInfo, cmdLine string) bool {
	commStem := stripExeExt(strings.ToLower(baseNameCrossPlatform(p.Comm)))
	if packageLaunchers[commStem] {
		return true
	}
	haystack := strings.TrimSpace(cmdLine)
	if haystack == "" {
		haystack = strings.TrimSpace(p.Comm)
	}
	if npmExecPrefixRE.MatchString(haystack) || npmExecPrefixRE.MatchString(strings.TrimSpace(p.Comm)) {
		return true
	}
	tokens := TokenizeCommandLine(haystack)
	if len(tokens) > 0 {
		argv0Stem := stripExeExt(strings.ToLower(baseNameCrossPlatform(tokens[0])))
		return packageLaunchers[argv0Stem]
	}
	return false
}

func isCompatibleLauncherRuntime(cmdStem, pFamily string) bool {
	if pFamily == "" || pFamily == "shell" {
		return false
	}
	switch cmdStem {
	case "uvx", "uv", "pipx":
		return pFamily == "python"
	case "npx", "npm", "pnpx", "pnpm", "bunx", "yarn":
		return pFamily == "node" || pFamily == "bun" || pFamily == "deno"
	default:
		return true
	}
}

func matchesMCPDirectly(p ProcessInfo, cmdLine string, m *compiledMCPMatcher) bool {
	commBase := strings.ToLower(baseNameCrossPlatform(p.Comm))
	commStem := stripExeExt(commBase)
	haystack := strings.TrimSpace(cmdLine)
	if haystack == "" {
		haystack = strings.TrimSpace(p.Comm)
	}
	if haystack == "" {
		return false
	}
	tokens := TokenizeCommandLine(haystack)
	argv0Base := ""
	if len(tokens) > 0 {
		argv0Base = strings.ToLower(baseNameCrossPlatform(tokens[0]))
	}
	argv0Stem := stripExeExt(argv0Base)
	argTokens := tokens
	if len(tokens) > 1 {
		argTokens = tokens[1:]
	}

	switch m.kind {
	case "binary":
		if commStem != m.cmdStem && argv0Stem != m.cmdStem {
			return false
		}
		if cmdLine != "" && len(m.pathTargets) > 0 {
			return tokensMatchTargets(argTokens, m)
		}
		return true
	case "runtime":
		if cmdLine == "" {
			return false
		}
		family := runtimeFamilyOf(commBase)
		if family == "" {
			family = runtimeFamilyOf(argv0Base)
		}
		if family != m.runtimeFamily {
			return false
		}
		if m.runtimeFamily == "shell" && !m.allowShellChain && shellChainRE.MatchString(cmdLine) {
			return false
		}
		return tokensMatchTargets(argTokens, m)
	}

	if npmExecPrefixRE.MatchString(haystack) || npmExecPrefixRE.MatchString(strings.TrimSpace(p.Comm)) {
		return tokensMatchTargets(tokens, m)
	}
	if packageLaunchers[commStem] || packageLaunchers[argv0Stem] {
		return tokensMatchTargets(argTokens, m)
	}
	for _, target := range m.nameTargets {
		if commStem == target || argv0Stem == target {
			return true
		}
	}
	family := runtimeFamilyOf(commBase)
	if family == "" {
		family = runtimeFamilyOf(argv0Base)
	}
	if cmdLine != "" && isCompatibleLauncherRuntime(m.cmdStem, family) {
		return tokensMatchTargets(argTokens, m)
	}
	return false
}

// ExtractConfiguredStdioMCPs converts ACP session/new mcpServers entries into
// stdio match specifications.
func ExtractConfiguredStdioMCPs(raw []any, cwd string) []ConfiguredStdioMCP {
	var out []ConfiguredStdioMCP
	for _, item := range raw {
		var name, cmd string
		var args []string
		switch v := item.(type) {
		case *jsjson.Object:
			if v == nil {
				continue
			}
			name = v.GetString("name")
			cmd = strings.TrimSpace(v.GetString("command"))
			if rawArgs, ok := v.Get("args"); ok {
				if arr, ok := rawArgs.([]any); ok {
					for _, a := range arr {
						if s, ok := a.(string); ok {
							args = append(args, s)
						}
					}
				}
			}
		case map[string]any:
			name, _ = v["name"].(string)
			if s, ok := v["command"].(string); ok {
				cmd = strings.TrimSpace(s)
			}
			switch rawArgs := v["args"].(type) {
			case []any:
				for _, a := range rawArgs {
					if s, ok := a.(string); ok {
						args = append(args, s)
					}
				}
			case []string:
				args = append(args, rawArgs...)
			}
		}
		if cmd != "" {
			out = append(out, ConfiguredStdioMCP{Name: name, Command: cmd, Args: args, Cwd: cwd})
		}
	}
	return out
}

type parsedTomlMCP struct {
	server     ConfiguredStdioMCP
	enabled    bool
	hasEnabled bool
}

var (
	tomlCmdRE     = lazyre.New(`^command\s*=\s*(?:"((?:[^"\\]|\\.)*)"|'([^']*)')$`)
	tomlEnabledRE = lazyre.New(`^enabled\s*=\s*(true|false)$`)
	tomlArgsRE    = lazyre.New(`^args\s*=\s*\[(.*)$`)
	tomlEscRE     = lazyre.New(`\\(.)`)
)

func stripTomlComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' {
			return line[:i]
		}
	}
	return line
}

func parseTomlTableHeader(header string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(header); i++ {
		ch := header[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' && i+1 < len(header) {
				i++
				cur.WriteByte(header[i])
			} else if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '.' {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		parts = append(parts, s)
	}
	return parts
}

func parseTomlStringList(raw string) []string {
	var res []string
	for i := 0; i < len(raw); {
		ch := raw[i]
		if ch == '#' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '"' {
			i++
			var val strings.Builder
			for i < len(raw) && raw[i] != '"' {
				if raw[i] == '\\' && i+1 < len(raw) {
					i++
					val.WriteByte(raw[i])
				} else {
					val.WriteByte(raw[i])
				}
				i++
			}
			if i < len(raw) {
				i++
			}
			res = append(res, val.String())
			continue
		}
		if ch == '\'' {
			i++
			var val strings.Builder
			for i < len(raw) && raw[i] != '\'' {
				val.WriteByte(raw[i])
				i++
			}
			if i < len(raw) {
				i++
			}
			res = append(res, val.String())
			continue
		}
		i++
	}
	return res
}

// ParseCodexTomlMCPServers parses `[mcp_servers.<name>]` stdio entries from Codex's config.toml.
func ParseCodexTomlMCPServers(text string) map[string]parsedTomlMCP {
	out := map[string]parsedTomlMCP{}
	currentName := ""
	collectingArgs := false
	var argsBuf strings.Builder

	ensure := func(name string) parsedTomlMCP {
		if e, ok := out[name]; ok {
			return e
		}
		e := parsedTomlMCP{server: ConfiguredStdioMCP{Name: name}, enabled: true}
		out[name] = e
		return e
	}

	for _, rawLine := range strings.Split(text, "\n") {
		rawLine = strings.TrimSuffix(rawLine, "\r")
		if collectingArgs {
			stripped := stripTomlComment(rawLine)
			if closeIdx := strings.IndexByte(stripped, ']'); closeIdx >= 0 {
				argsBuf.WriteByte('\n')
				argsBuf.WriteString(stripped[:closeIdx])
				if currentName != "" {
					e := ensure(currentName)
					e.server.Args = parseTomlStringList(argsBuf.String())
					out[currentName] = e
				}
				collectingArgs = false
				argsBuf.Reset()
			} else {
				argsBuf.WriteByte('\n')
				argsBuf.WriteString(stripped)
			}
			continue
		}
		line := strings.TrimSpace(stripTomlComment(rawLine))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") {
			currentName = ""
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inner := strings.TrimSpace(line[1 : len(line)-1])
			if !strings.HasPrefix(inner, "[") {
				parts := parseTomlTableHeader(inner)
				if len(parts) == 2 && parts[0] == "mcp_servers" && parts[1] != "" {
					currentName = parts[1]
					ensure(currentName)
				} else {
					currentName = ""
				}
			} else {
				currentName = ""
			}
			continue
		}
		if currentName == "" {
			continue
		}
		e := ensure(currentName)
		if idx := tomlCmdRE.FindStringSubmatchIndex(line); idx != nil {
			if idx[2] >= 0 {
				e.server.Command = tomlEscRE.ReplaceAllString(line[idx[2]:idx[3]], "$1")
			} else if idx[4] >= 0 {
				e.server.Command = line[idx[4]:idx[5]]
			}
			out[currentName] = e
			continue
		}
		if m := tomlEnabledRE.FindStringSubmatch(line); m != nil {
			e.enabled = m[1] == "true"
			e.hasEnabled = true
			out[currentName] = e
			continue
		}
		if m := tomlArgsRE.FindStringSubmatch(line); m != nil {
			rest := m[1]
			if closeIdx := strings.IndexByte(rest, ']'); closeIdx >= 0 {
				e.server.Args = parseTomlStringList(rest[:closeIdx])
				out[currentName] = e
			} else {
				collectingArgs = true
				argsBuf.Reset()
				argsBuf.WriteString(rest)
			}
		}
	}
	return out
}

func defaultReadSmallFile(filePath string) string {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() > 8*1024*1024 {
		return ""
	}
	b, err := os.ReadFile(filePath)
	if err != nil {
		return ""
	}
	return string(b)
}

// ReadCodexConfigMCPServers reads local stdio MCP servers from Codex user & project config.toml.
func ReadCodexConfigMCPServers(codexHomeEnv, home, cwd string, readFile func(string) string) []ConfiguredStdioMCP {
	if readFile == nil {
		readFile = defaultReadSmallFile
	}
	var codexHome string
	if raw := strings.TrimSpace(codexHomeEnv); raw != "" {
		codexHome = expandHomePath(raw, home)
	} else if home != "" {
		codexHome = filepath.Join(home, ".codex")
	}
	var files []string
	if codexHome != "" {
		files = append(files, filepath.Join(codexHome, "config.toml"))
	}
	if cwd != "" {
		files = append(files, filepath.Join(cwd, ".codex", "config.toml"))
	}
	merged := map[string]parsedTomlMCP{}
	var order []string
	for _, f := range files {
		text := readFile(f)
		if text == "" {
			continue
		}
		for name, entry := range ParseCodexTomlMCPServers(text) {
			prev, existed := merged[name]
			if !existed {
				order = append(order, name)
			}
			cmd := entry.server.Command
			if cmd == "" {
				cmd = prev.server.Command
			}
			args := entry.server.Args
			if len(args) == 0 {
				args = prev.server.Args
			}
			enabled := true
			if existed {
				enabled = prev.enabled
			}
			if entry.hasEnabled {
				enabled = entry.enabled
			}
			merged[name] = parsedTomlMCP{
				server:     ConfiguredStdioMCP{Name: name, Command: cmd, Args: args, Cwd: cwd},
				enabled:    enabled,
				hasEnabled: existed || entry.hasEnabled,
			}
		}
	}
	var out []ConfiguredStdioMCP
	for _, name := range order {
		e := merged[name]
		if e.enabled && e.server.Command != "" {
			out = append(out, e.server)
		}
	}
	return out
}

func collectJSONMCPServers(raw any, cwd string, into map[string]ConfiguredStdioMCP) {
	m, ok := raw.(map[string]any)
	if !ok {
		return
	}
	for name, val := range m {
		obj, ok := val.(map[string]any)
		if !ok {
			continue
		}
		if dis, _ := obj["disabled"].(bool); dis {
			delete(into, name)
			continue
		}
		if en, ok := obj["enabled"].(bool); ok && !en {
			delete(into, name)
			continue
		}
		cmd, _ := obj["command"].(string)
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			continue
		}
		var args []string
		if rawArgs, ok := obj["args"].([]any); ok {
			for _, a := range rawArgs {
				if s, ok := a.(string); ok {
					args = append(args, s)
				}
			}
		}
		into[name] = ConfiguredStdioMCP{Name: name, Command: cmd, Args: args, Cwd: cwd}
	}
}

// ReadClaudeConfigMCPServers reads local stdio MCP servers from ~/.claude.json and <cwd>/.mcp.json.
func ReadClaudeConfigMCPServers(home, cwd string, readFile func(string) string) []ConfiguredStdioMCP {
	if readFile == nil {
		readFile = defaultReadSmallFile
	}
	merged := map[string]ConfiguredStdioMCP{}
	if home != "" {
		if text := readFile(filepath.Join(home, ".claude.json")); text != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(text), &parsed) == nil {
				collectJSONMCPServers(parsed["mcpServers"], cwd, merged)
				if cwd != "" {
					if projects, ok := parsed["projects"].(map[string]any); ok {
						if proj, ok := projects[cwd].(map[string]any); ok {
							collectJSONMCPServers(proj["mcpServers"], cwd, merged)
						}
					}
				}
			}
		}
	}
	if cwd != "" {
		if text := readFile(filepath.Join(cwd, ".mcp.json")); text != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(text), &parsed) == nil {
				collectJSONMCPServers(parsed["mcpServers"], cwd, merged)
			}
		}
	}
	out := make([]ConfiguredStdioMCP, 0, len(merged))
	for _, s := range merged {
		out = append(out, s)
	}
	return out
}
