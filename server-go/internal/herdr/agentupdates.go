package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/lazyre"
)

// The coding agents on this computer, their versions, and updating them
// (Discord: jjb): each CLI has its own way (an updater inside it, npm,
// Homebrew), and keeping ten of them current meant opening a terminal for
// each. Alma runs the CLI's own update command, so whatever installed it
// updates it.

// agentUpdate is how one CLI is updated and where its newest version is
// named.
type agentUpdate struct {
	Kind string
	// Args is the CLI's own update command, without the CLI.
	Args []string
	// Latest is a JSON document with a "version", or a releases/latest page
	// that leads to the newest tag.
	Latest string
}

const npmLatest = "https://registry.npmjs.org/%s/latest"

func npm(pkg string) string { return fmt.Sprintf(npmLatest, pkg) }

// codexDaemonKind 是 AgentUpdates 队列里 Codex 共享 daemon 的同步任务名，不放进 agentUpdates 列表。
const codexDaemonKind = "codex-daemon"

// codexDaemonMinVersion 是首个在 Windows 下为 hooks 设置 CREATE_NO_WINDOW 的 Codex 版本。
const codexDaemonMinVersion = "0.177.4"

// codexDaemonProbeCode 标记 daemon 状态探测失败，供前端区别于 CLI 不支持管理 daemon。
const codexDaemonProbeCode = "probe"

// agentDaemonTTL 是 daemon 状态的缓存时间，避免每次列出智能体都启动一次 Codex CLI。
const agentDaemonTTL = 30 * time.Second

var (
	errCodexDaemonNotInstalled     = errors.New("Codex is not installed")
	errCodexDaemonUnsupported      = errors.New("this Codex CLI does not support managed daemon updates")
	errCodexDaemonProbeFailed      = errors.New("could not read the Codex daemon status")
	errCodexDaemonUpdateCodexFirst = errors.New("update Codex before updating the shared daemon")
	errCodexDaemonConfirmRequired  = errors.New("updating the shared daemon requires confirmation")
	errCodexDaemonVersionUnknown   = errors.New("could not verify the Codex version")
)

var agentUpdates = []agentUpdate{
	{Kind: "claude", Args: []string{"update"}, Latest: npm("@anthropic-ai/claude-code")},
	{Kind: "codex", Args: []string{"update"}, Latest: npm("@openai/codex")},
	{Kind: "pi", Args: []string{"update", "--self"}, Latest: npm("@earendil-works/pi-coding-agent")},
	{Kind: "omp", Args: []string{"update"}, Latest: npm("@oh-my-pi/pi-coding-agent")},
	{Kind: "amp", Args: []string{"update"}, Latest: npm("@ampcode/cli")},
	// npm's opencode-ai is still the old 1.x line.
	{Kind: "opencode", Args: []string{"upgrade"}, Latest: "https://github.com/anomalyco/opencode/releases/latest"},
	{Kind: "devin", Args: []string{"update"}, Latest: "https://static.devin.ai/cli/current/manifest.json"},
	{Kind: "hermes", Args: []string{"update", "--yes"}, Latest: "https://github.com/NousResearch/hermes-agent/releases/latest"},
	{Kind: "agy", Args: []string{"update"}, Latest: agyManifest},
	{Kind: "grok", Args: []string{"update"}, Latest: npm("@xai-official/grok")},
}

const agyManifest = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/%s_%s.json"

func agentUpdateOf(kind string) *agentUpdate {
	for i := range agentUpdates {
		if agentUpdates[i].Kind == kind {
			return &agentUpdates[i]
		}
	}
	return nil
}

// agentNames are the kinds' names as the apps show them (desktop-native
// herdr.AgentKinds).
var agentNames = map[string]string{
	"claude": "Claude Code", "codex": "Codex", "pi": "pi", "omp": "omp", "amp": "Amp",
	"opencode": "OpenCode", "devin": "Devin", "hermes": "Hermes", "agy": "Antigravity", "grok": "Grok Build",
}

var versionRe = lazyre.New(`\d+\.\d+(?:\.\d+)*(?:[-+][0-9A-Za-z.\-]+)?`)

// parseVersion is the first version named in a CLI's --version, "" for
// none: "2.1.332 (Claude Code)", "codex-cli 0.180.0", "opencode v2.5.1".
func parseVersion(out string) string {
	return versionRe.FindString(ansiRe.ReplaceAllString(out, ""))
}

// newerVersion: b is newer than a. Only the numbers count: what follows
// them is a build's name (amp's 0.0.1797912038-g99059a).
func newerVersion(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, y := versionNumbers(a), versionNumbers(b)
	for i := range max(len(x), len(y)) {
		var m, n int
		if i < len(x) {
			m = x[i]
		}
		if i < len(y) {
			n = y[i]
		}
		if m != n {
			return n > m
		}
	}
	return false
}

func versionNumbers(v string) []int {
	v, _, _ = strings.Cut(v, "-")
	v, _, _ = strings.Cut(v, "+")
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

// codexVersionLess 按 SemVer 顺序比较 Codex 版本，避免把 alpha 预发布版当作正式版。
func codexVersionLess(version, otherVersion string) bool {
	if version == "" || otherVersion == "" {
		return false
	}
	versionCore, versionPrerelease := codexVersionParts(version)
	otherCore, otherPrerelease := codexVersionParts(otherVersion)
	if newerVersion(versionCore, otherCore) {
		return true
	}
	if newerVersion(otherCore, versionCore) {
		return false
	}
	if versionPrerelease == otherPrerelease || versionPrerelease == "" {
		return false
	}
	if otherPrerelease == "" {
		return true
	}
	return codexPrereleaseLess(versionPrerelease, otherPrerelease)
}

func codexVersionParts(version string) (string, string) {
	version, _, _ = strings.Cut(version, "+")
	core, prerelease, _ := strings.Cut(version, "-")
	return core, prerelease
}

func codexPrereleaseLess(prerelease, otherPrerelease string) bool {
	parts := strings.Split(prerelease, ".")
	otherParts := strings.Split(otherPrerelease, ".")
	for i := 0; i < min(len(parts), len(otherParts)); i++ {
		part, otherPart := parts[i], otherParts[i]
		if part == otherPart {
			continue
		}
		partNumeric, otherPartNumeric := codexNumericIdentifier(part), codexNumericIdentifier(otherPart)
		if partNumeric && otherPartNumeric {
			return codexNumericIdentifierLess(part, otherPart)
		}
		if partNumeric != otherPartNumeric {
			return partNumeric
		}
		return part < otherPart
	}
	return len(parts) < len(otherParts)
}

func codexNumericIdentifier(identifier string) bool {
	if identifier == "" {
		return false
	}
	for _, digit := range identifier {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func codexNumericIdentifierLess(identifier, otherIdentifier string) bool {
	identifier = strings.TrimLeft(identifier, "0")
	otherIdentifier = strings.TrimLeft(otherIdentifier, "0")
	if identifier == "" {
		identifier = "0"
	}
	if otherIdentifier == "" {
		otherIdentifier = "0"
	}
	if len(identifier) != len(otherIdentifier) {
		return len(identifier) < len(otherIdentifier)
	}
	return identifier < otherIdentifier
}

// buildRe is the build named after a version's numbers.
var buildRe = lazyre.New(`(?:\+.*|-g[0-9a-f]{6,}.*)$`)

// shownVersion is v without its build: "0.0.1797912038", "0.21.5".
func shownVersion(v string) string { return buildRe.ReplaceAllString(v, "") }

// AgentLine is one coding agent as Settings lists it.
type AgentLine struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	// Installable: Alma has an installer for it on this computer.
	Installable bool   `json:"installable"`
	Version     string `json:"version,omitempty"`
	Latest      string `json:"latest,omitempty"`
	// Update: Latest is newer than Version.
	Update bool `json:"update"`
	// Phase is queued, installing, updating, failed, or "" when nothing is
	// going on.
	Phase    string   `json:"phase,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
	Error    string   `json:"error,omitempty"`
	Code     string   `json:"code,omitempty"`
	Log      string   `json:"log,omitempty"`
	// Daemon 是 Codex 共享 app-server daemon 的状态，只有 Codex 行会带。
	Daemon *CodexDaemon `json:"daemon,omitempty"`
}

// CodexDaemon 是 Codex 共享 app-server daemon 的状态；CLI 不支持管理 daemon 时为 nil。
type CodexDaemon struct {
	Running    bool   `json:"running"`
	Version    string `json:"version,omitempty"`
	CliVersion string `json:"cliVersion,omitempty"`
	Outdated   bool   `json:"outdated,omitempty"`
	CanUpdate  bool   `json:"canUpdate,omitempty"`
	CanRetry   bool   `json:"canRetry,omitempty"`
	// Sessions 是打开着的 Codex 会话数；重启共享 daemon 会中断它们。
	Sessions int    `json:"sessions,omitempty"`
	Phase    string `json:"phase,omitempty"`
	Error    string `json:"error,omitempty"`
	Code     string `json:"code,omitempty"`
	Log      string `json:"log,omitempty"`
}

// AgentUpdatesOptions are what AgentUpdates works with; the zero values are
// the real ones.
type AgentUpdatesOptions struct {
	GOOS, Arch string
	// Installed are the kinds on this computer.
	Installed func() []string
	// Forget: look again, one was just installed or updated.
	Forget func()
	// Env is the environment the CLIs run in: the user's login shell's.
	Env func(ctx context.Context) []string
	// AgyPath is where Antigravity's installer puts it.
	AgyPath string
	// Setup installs the ones that aren't here (nil: none can be).
	Setup *AgentSetup
	// Run runs a CLI with no input, its output (both streams) to log.
	Run func(ctx context.Context, env []string, file string, args []string, log func(string)) error
	// Latest reads a version's page.
	Latest func(ctx context.Context, url string) string
	Now    func() time.Time
	// ActiveCodex 是当前打开着的 Codex 会话数；重启共享 daemon 会中断它们。
	ActiveCodex func() int
}

const (
	agentVersionTimeout = 10 * time.Second
	agentUpdateTimeout  = 10 * time.Minute
	agentVersionsTTL    = time.Minute
	agentLatestTTL      = time.Hour
	// agentLatestRetry: a page that didn't answer is asked again sooner.
	agentLatestRetry = 2 * time.Minute
)

type latestSeen struct {
	version string
	at      time.Time
}

type agentJob struct{ phase, err, code, log string }

// AgentUpdates knows the agents' versions and updates them, one after
// another: two npm or Homebrew runs at once trip over each other's lock.
type AgentUpdates struct {
	o AgentUpdatesOptions

	look sync.Mutex // one look at the versions at a time

	mu       sync.Mutex
	versions map[string]string
	looked   time.Time
	latest   map[string]latestSeen
	jobs     map[string]agentJob
	queue    []string
	running  bool
	// kept: an update ran and the version stayed, so Latest isn't to be
	// had here yet (a stable channel, Homebrew's formula a day behind).
	// It isn't offered again until something newer is out.
	kept map[string]string
	// daemon 是最近一次探测到的 Codex 共享 daemon 状态，daemonKnown 区分“尚未探测”和“不支持”。
	daemonLook   sync.Mutex
	daemon       *CodexDaemon
	daemonKnown  bool
	daemonLooked time.Time
}

// NewAgentUpdates makes it.
func NewAgentUpdates(o AgentUpdatesOptions) *AgentUpdates {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Run == nil {
		o.Run = runAgentCLI
	}
	if o.Latest == nil {
		o.Latest = latestVersion
	}
	if o.Forget == nil {
		o.Forget = func() {}
	}
	return &AgentUpdates{o: o, latest: map[string]latestSeen{}, jobs: map[string]agentJob{}, kept: map[string]string{}}
}

// Lines is every agent Alma knows, the installed ones with their versions.
// It looks when what it knows is old, or when fresh asks.
func (u *AgentUpdates) Lines(ctx context.Context, fresh bool) []AgentLine {
	installed := u.o.Installed()
	u.lookup(ctx, installed, fresh)
	var daemon *CodexDaemon
	var daemonErr error
	if containsString(installed, "codex") {
		daemon, daemonErr = u.codexDaemon(ctx, fresh)
		if daemonErr != nil {
			daemon = &CodexDaemon{Code: codexDaemonProbeCode, Error: daemonErr.Error()}
		}
	}
	var states []AgentInstallState
	installable := map[string]bool{}
	if u.o.Setup != nil {
		states = u.o.Setup.States()
		for _, k := range u.o.Setup.Installable() {
			installable[k] = true
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]AgentLine, 0, len(taskAgents))
	for _, k := range taskAgents {
		l := AgentLine{Kind: k, Name: agentNames[k], Installed: containsString(installed, k), Installable: installable[k]}
		if l.Installed {
			l.Version, l.Latest = shownVersion(u.versions[k]), shownVersion(u.latest[k].version)
			l.Update = u.hasUpdateLocked(k, l.Version, l.Latest)
		}
		// An update that failed, and was done by hand since, is over.
		if j, ok := u.jobs[k]; ok && (j.phase != "failed" || l.Update || l.Version == "" || l.Latest == "") {
			l.Phase, l.Error, l.Code, l.Log = j.phase, j.err, j.code, j.log
		}
		if l.Phase == "" && !l.Installed {
			for _, st := range states {
				if st.Kind == k && st.Phase != "installed" {
					l.Phase, l.Progress, l.Error, l.Code, l.Log = st.Phase, st.Progress, st.Error, st.Code, st.Log
				}
			}
		}
		if k == "codex" && l.Installed {
			j, hasJob := u.jobs[codexDaemonKind]
			if daemon != nil || hasJob {
				var d CodexDaemon
				if daemon != nil {
					d = *daemon
				}
				cliRaw := u.versions[k]
				d = codexDaemonWithCLI(d, cliRaw, l.Update)
				d.Sessions = 0
				if u.o.ActiveCodex != nil {
					d.Sessions = u.o.ActiveCodex()
				}
				if hasJob && j.phase == "failed" && daemonErr == nil && d.Running && d.Version != "" && cliRaw != "" && !d.Outdated {
					delete(u.jobs, codexDaemonKind)
					hasJob = false
				}
				if hasJob && daemonErr == nil && (j.phase != "failed" || d.Outdated || !d.Running) {
					d.Phase, d.Error, d.Code, d.Log = j.phase, j.err, j.code, j.log
				}
				if hasJob && daemonErr == nil && j.phase == "failed" && !d.Running && codexCLIReady(cliRaw, l.Update) {
					d.CanRetry = true
				}
				l.Daemon = &d
			}
		}
		if l.Installed || l.Installable {
			out = append(out, l)
		}
	}
	return out
}

func (u *AgentUpdates) hasUpdateLocked(kind, version, latest string) bool {
	newer := newerVersion
	if kind == "codex" {
		newer = codexVersionLess
	}
	return newer(version, latest) && (u.kept[kind] == "" || newer(u.kept[kind], latest))
}

func codexCLIReady(cliRaw string, cliUpdate bool) bool {
	return cliRaw != "" && !codexVersionLess(cliRaw, codexDaemonMinVersion) && !cliUpdate
}

// codexDaemonWithCLI 根据当前 CLI 版本和待处理的 CLI 更新，计算 daemon 是否落后以及是否可以同步；CLI 自己仍低于安全版本或还有 CLI 更新时，不允许把 daemon 钉到旧版。
func codexDaemonWithCLI(d CodexDaemon, cliRaw string, cliUpdate bool) CodexDaemon {
	d.CliVersion = shownVersion(cliRaw)
	d.Outdated = d.Running && d.Version != "" && cliRaw != "" &&
		(codexVersionLess(d.Version, cliRaw) || codexVersionLess(d.Version, codexDaemonMinVersion))
	d.CanUpdate = d.Outdated && codexCLIReady(cliRaw, cliUpdate)
	return d
}

// codexDaemon 返回缓存的 Codex 共享 daemon 状态；缓存过期或 fresh 时重新查询。
func (u *AgentUpdates) codexDaemon(ctx context.Context, fresh bool) (*CodexDaemon, error) {
	return u.codexDaemonProbe(ctx, fresh, false)
}

func (u *AgentUpdates) codexDaemonProbe(ctx context.Context, fresh, force bool) (*CodexDaemon, error) {
	u.daemonLook.Lock()
	defer u.daemonLook.Unlock()
	now := u.o.Now()
	u.mu.Lock()
	daemonBusy := u.jobs[codexDaemonKind].phase == "queued" || u.jobs[codexDaemonKind].phase == "updating"
	cliBusy := u.jobs["codex"].phase == "queued" || u.jobs["codex"].phase == "updating"
	known, at, cur := u.daemonKnown, u.daemonLooked, u.daemon
	u.mu.Unlock()
	need := force || !known || now.Sub(at) >= agentDaemonTTL || (fresh && now.Sub(at) >= 3*time.Second)
	if daemonBusy || cliBusy {
		need = false
	}
	if need {
		d, err := u.readCodexDaemon(ctx)
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			if cur != nil {
				copy := *cur
				return &copy, err
			}
			return nil, err
		}
		u.mu.Lock()
		u.daemon, u.daemonKnown, u.daemonLooked = d, true, now
		u.mu.Unlock()
		cur = d
	}
	if cur == nil {
		return nil, nil
	}
	copy := *cur
	return &copy, nil
}

// readCodexDaemon 调用当前 PATH 上的 Codex CLI 查询共享 daemon；不支持的旧版返回 nil。
func (u *AgentUpdates) readCodexDaemon(ctx context.Context) (*CodexDaemon, error) {
	env := u.o.Env(ctx)
	file := u.file(env, "codex")
	if file == "" {
		return nil, errCodexDaemonNotInstalled
	}
	cctx, cancel := context.WithTimeout(ctx, agentVersionTimeout)
	defer cancel()
	var mu sync.Mutex
	var b strings.Builder
	runErr := u.o.Run(cctx, env, file, []string{"app-server", "daemon", "version"}, func(s string) {
		mu.Lock()
		defer mu.Unlock()
		if b.Len() < 1<<16 {
			b.WriteString(s)
		}
	})
	mu.Lock()
	out := b.String()
	mu.Unlock()
	if d := parseCodexDaemonVersion(out); d != nil {
		return d, nil
	}
	if codexDaemonUnsupported(out) {
		return nil, nil
	}
	detail := LastMeaningfulLine(out)
	switch {
	case cctx.Err() == context.DeadlineExceeded:
		detail = "timed out"
	case detail == "":
		detail = "unrecognized daemon version output"
	}
	if runErr != nil {
		return nil, fmt.Errorf("%s: %w", detail, runErr)
	}
	return nil, errors.New(detail)
}

func codexDaemonUnsupported(out string) bool {
	low := strings.ToLower(out)
	return strings.Contains(low, "unrecognized subcommand") ||
		strings.Contains(low, "unknown subcommand") ||
		strings.Contains(low, "unrecognized command") ||
		strings.Contains(low, "unknown command")
}

// parseCodexDaemonVersion 解析 `codex app-server daemon version` 的输出；连接失败视为已支持但未运行，无法识别则视为不支持。
func parseCodexDaemonVersion(out string) *CodexDaemon {
	raw := strings.TrimSpace(out)
	if i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); i >= 0 && j > i {
		var v struct {
			Status              string `json:"status"`
			AppServerVersion    string `json:"appServerVersion"`
			ManagedCodexVersion string `json:"managedCodexVersion"`
		}
		if json.Unmarshal([]byte(raw[i:j+1]), &v) == nil &&
			(v.Status != "" || v.AppServerVersion != "" || v.ManagedCodexVersion != "") {
			d := &CodexDaemon{Running: v.Status == "running"}
			if d.Running {
				d.Version = v.AppServerVersion
				if d.Version == "" {
					d.Version = v.ManagedCodexVersion
				}
			}
			return d
		}
	}
	low := strings.ToLower(raw)
	if strings.Contains(low, "failed to connect") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "actively refused") ||
		strings.Contains(low, "os error 10061") {
		return &CodexDaemon{}
	}
	return nil
}

// CodexDaemonSessions 返回重启共享 daemon 会中断的打开会话数。
func (u *AgentUpdates) CodexDaemonSessions() int {
	if u == nil || u.o.ActiveCodex == nil {
		return 0
	}
	return u.o.ActiveCodex()
}

func (u *AgentUpdates) codexDaemonBusy() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	p := u.jobs[codexDaemonKind].phase
	return p == "queued" || p == "updating"
}

// StartCodexDaemon 把 Codex 共享 daemon 同步到当前 CLI 版本的任务排入更新队列。
func (u *AgentUpdates) StartCodexDaemon(ctx context.Context, force bool) error {
	if u == nil {
		return errCodexDaemonUnsupported
	}
	installed := u.o.Installed()
	if !containsString(installed, "codex") {
		return errCodexDaemonNotInstalled
	}
	u.mu.Lock()
	if p := u.jobs[codexDaemonKind].phase; p == "queued" || p == "updating" {
		u.mu.Unlock()
		return nil
	}
	if p := u.jobs["codex"].phase; p == "queued" || p == "updating" {
		u.mu.Unlock()
		return errCodexDaemonUpdateCodexFirst
	}
	u.mu.Unlock()

	u.lookup(ctx, installed, true)
	d, err := u.codexDaemonProbe(ctx, true, true)
	if err != nil {
		if errors.Is(err, errCodexDaemonNotInstalled) {
			return errCodexDaemonNotInstalled
		}
		return fmt.Errorf("%w: %v", errCodexDaemonProbeFailed, err)
	}
	if d == nil {
		u.mu.Lock()
		daemonBusy := u.jobs[codexDaemonKind].phase == "queued" || u.jobs[codexDaemonKind].phase == "updating"
		cliBusy := u.jobs["codex"].phase == "queued" || u.jobs["codex"].phase == "updating"
		u.mu.Unlock()
		if daemonBusy {
			return nil
		}
		if cliBusy {
			return errCodexDaemonUpdateCodexFirst
		}
		return errCodexDaemonUnsupported
	}
	env := u.o.Env(ctx)
	cliRaw := u.readVersion(ctx, env, "codex")
	if cliRaw == "" {
		return errCodexDaemonVersionUnknown
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if p := u.jobs[codexDaemonKind].phase; p == "queued" || p == "updating" {
		return nil
	}
	if p := u.jobs["codex"].phase; p == "queued" || p == "updating" {
		return errCodexDaemonUpdateCodexFirst
	}
	cliUpdate := u.hasUpdateLocked("codex", shownVersion(cliRaw), shownVersion(u.latest["codex"].version))
	state := codexDaemonWithCLI(*d, cliRaw, cliUpdate)
	failedJob := u.jobs[codexDaemonKind].phase == "failed"
	recovery := !state.Running && failedJob
	if !recovery && (!state.Running || !state.Outdated) {
		return nil
	}
	if !codexCLIReady(cliRaw, cliUpdate) {
		return errCodexDaemonUpdateCodexFirst
	}
	if !force {
		return errCodexDaemonConfirmRequired
	}
	u.jobs[codexDaemonKind] = agentJob{phase: "queued"}
	u.queue = append(u.queue, codexDaemonKind)
	if !u.running {
		u.running = true
		go u.drain()
	}
	return nil
}

func (u *AgentUpdates) lookup(ctx context.Context, installed []string, fresh bool) {
	u.look.Lock()
	defer u.look.Unlock()
	now := u.o.Now()
	u.mu.Lock()
	needVersions := u.versions == nil || now.Sub(u.looked) >= agentVersionsTTL
	for _, k := range installed {
		if _, ok := u.versions[k]; !ok {
			needVersions = true
		}
	}
	// Someone else asked a moment ago: that look is fresh enough.
	if fresh && now.Sub(u.looked) >= 3*time.Second {
		needVersions = true
	}
	if u.running {
		// A CLI that is being replaced may not answer; what is known stays.
		needVersions = u.versions == nil
	}
	var pages []*agentUpdate
	for _, k := range installed {
		up := agentUpdateOf(k)
		if up == nil {
			continue
		}
		seen, ok := u.latest[k]
		ttl := agentLatestTTL
		if ok && seen.version == "" {
			ttl = agentLatestRetry
		}
		if fresh {
			ttl = 3 * time.Second
		}
		if !ok || now.Sub(seen.at) >= ttl {
			pages = append(pages, up)
		}
	}
	u.mu.Unlock()

	var wg sync.WaitGroup
	if needVersions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := u.readVersions(ctx, installed)
			if ctx.Err() != nil {
				return
			}
			u.mu.Lock()
			u.versions, u.looked = v, u.o.Now()
			u.mu.Unlock()
		}()
	}
	for _, up := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			page := up.Latest
			if page == agyManifest {
				page = u.agyPage()
			}
			v := u.o.Latest(ctx, page)
			if ctx.Err() != nil {
				return
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			if v == "" {
				v = u.latest[up.Kind].version // an old answer beats none
			}
			u.latest[up.Kind] = latestSeen{v, u.o.Now()}
		}()
	}
	wg.Wait()
}

func (u *AgentUpdates) agyPage() string {
	arch := "amd64"
	if u.o.Arch == "arm64" {
		arch = "arm64"
	}
	return fmt.Sprintf(agyManifest, u.o.GOOS, arch)
}

func (u *AgentUpdates) readVersions(ctx context.Context, kinds []string) map[string]string {
	env := u.o.Env(ctx)
	out := make([]string, len(kinds))
	var wg sync.WaitGroup
	for i, k := range kinds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = u.readVersion(ctx, env, k)
		}()
	}
	wg.Wait()
	m := make(map[string]string, len(kinds))
	for i, k := range kinds {
		m[k] = out[i]
	}
	return m
}

func (u *AgentUpdates) readVersion(ctx context.Context, env []string, kind string) string {
	file := u.file(env, kind)
	if file == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, agentVersionTimeout)
	defer cancel()
	var mu sync.Mutex
	var b strings.Builder
	err := u.o.Run(ctx, env, file, []string{"--version"}, func(s string) {
		mu.Lock()
		defer mu.Unlock()
		if b.Len() < 1<<16 {
			b.WriteString(s)
		}
	})
	if err != nil {
		return "" // a crash's stack names versions too
	}
	mu.Lock()
	defer mu.Unlock()
	return parseVersion(b.String())
}

// file is the CLI's file on the login shell's PATH.
func (u *AgentUpdates) file(env []string, kind string) string {
	delim, exts := ":", []string{""}
	if u.o.GOOS == "windows" {
		delim, exts = ";", []string{".exe", ".cmd", ".bat"}
	}
	path := ""
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == "PATH" || u.o.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			path = v
		}
	}
	for _, d := range strings.Split(path, delim) {
		if d == "" {
			continue
		}
		for _, e := range exts {
			if f := filepath.Join(d, kind+e); executable(f, u.o.GOOS) {
				return f
			}
		}
	}
	if kind == "agy" && u.o.AgyPath != "" && executable(u.o.AgyPath, u.o.GOOS) {
		return u.o.AgyPath
	}
	return ""
}

// Start updates kinds in turn, and installs the ones that aren't here. It
// comes back at once; Lines says how it goes.
func (u *AgentUpdates) Start(kinds []string) {
	installed := u.o.Installed()
	var missing []string
	u.mu.Lock()
	daemonBusy := u.jobs[codexDaemonKind].phase == "queued" || u.jobs[codexDaemonKind].phase == "updating"
	for _, k := range kinds {
		if !containsString(installed, k) {
			if u.o.Setup != nil && u.o.Setup.Recipe(k) != nil {
				missing = append(missing, k)
			}
			continue
		}
		if k == "codex" && daemonBusy {
			continue
		}
		if agentUpdateOf(k) == nil || u.jobs[k].phase == "queued" || u.jobs[k].phase == "updating" {
			continue
		}
		u.jobs[k] = agentJob{phase: "queued"}
		u.queue = append(u.queue, k)
	}
	if !u.running && len(u.queue) > 0 {
		u.running = true
		go u.drain()
	}
	u.mu.Unlock()
	if len(missing) > 0 {
		u.o.Setup.Queue(missing)
		go func() {
			for _, k := range missing {
				u.o.Setup.Install(k)
			}
		}()
	}
}

func (u *AgentUpdates) drain() {
	for {
		u.mu.Lock()
		if len(u.queue) == 0 {
			u.running = false
			u.mu.Unlock()
			return
		}
		k := u.queue[0]
		u.queue = u.queue[1:]
		u.jobs[k] = agentJob{phase: "updating"}
		var before, want string
		if k != codexDaemonKind {
			before, want = u.versions[k], u.latest[k].version
		}
		u.mu.Unlock()

		if k == codexDaemonKind {
			job := u.updateCodexDaemon()
			u.mu.Lock()
			u.daemonKnown = false
			u.daemonLooked = time.Time{}
			if job.phase == "" {
				delete(u.jobs, codexDaemonKind)
			} else {
				u.jobs[codexDaemonKind] = job
			}
			u.mu.Unlock()
			u.o.Forget()
			continue
		}

		job, after := u.update(k)

		u.mu.Lock()
		if job.phase == "" {
			delete(u.jobs, k)
			if u.versions == nil {
				u.versions = map[string]string{}
			}
			if after != "" {
				u.versions[k] = after
			}
			delete(u.kept, k)
			if after == before && want != "" {
				u.kept[k] = want
			}
			if k == "codex" {
				// CLI 版本变了，下一次列表查询必须重新探测共享 daemon，才能提示版本错位。
				u.daemonKnown = false
				u.daemonLooked = time.Time{}
			}
		} else {
			u.jobs[k] = job
		}
		u.mu.Unlock()
		u.o.Forget()
	}
}

// update runs one CLI's own update command; the job left behind (none when
// it worked) and the version it has now.
func (u *AgentUpdates) update(kind string) (agentJob, string) {
	up := agentUpdateOf(kind)
	ctx, cancel := context.WithTimeout(context.Background(), agentUpdateTimeout)
	defer cancel()
	env := u.o.Env(ctx)
	log := NewLogTail(0)
	log.Push("$ " + kind + " " + strings.Join(up.Args, " "))
	failed := func(message string) (agentJob, string) {
		text := log.Text()
		return agentJob{phase: "failed", err: message, code: ClassifyFailure(text), log: text}, ""
	}
	file := u.file(env, kind)
	if file == "" {
		log.Push(kind + ": command not found")
		return failed("command not found")
	}
	// npm, curl and the updaters inside the CLIs read a proxy only here.
	page := up.Latest
	if page == agyManifest {
		page = u.agyPage()
	}
	env = withProxyEnv(env, installProxy(ctx, page))
	err := u.o.Run(ctx, env, file, up.Args, func(s string) { log.Write("out", s) })
	if err != nil {
		text := log.Text()
		message := LastMeaningfulLine(text)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			message = "timed out"
		case message == "":
			message = err.Error()
		}
		return failed(message)
	}
	return agentJob{}, u.readVersion(ctx, env, kind)
}

// updateCodexDaemon 用当前 CLI 包同步并重启共享 daemon，完成后重新查询版本确认结果。
func (u *AgentUpdates) updateCodexDaemon() agentJob {
	ctx, cancel := context.WithTimeout(context.Background(), agentUpdateTimeout)
	defer cancel()
	env := u.o.Env(ctx)
	log := NewLogTail(0)
	args := []string{"app-server", "daemon", "update", "--from-cli", "--yes"}
	log.Push("$ codex " + strings.Join(args, " "))
	failed := func(message string) agentJob {
		text := log.Text()
		return agentJob{phase: "failed", err: message, code: ClassifyFailure(text), log: text}
	}
	file := u.file(env, "codex")
	if file == "" {
		log.Push("codex: command not found")
		return failed("command not found")
	}
	if err := u.o.Run(ctx, env, file, args, func(s string) { log.Write("out", s) }); err != nil {
		text := log.Text()
		message := LastMeaningfulLine(text)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			message = "timed out"
		case message == "":
			message = err.Error()
		}
		return failed(message)
	}
	d, probeErr := u.readCodexDaemon(ctx)
	if probeErr != nil {
		log.Push("could not verify daemon: " + probeErr.Error())
		return agentJob{phase: "failed", err: "could not verify daemon", code: "verify", log: log.Text()}
	}
	if d == nil || !d.Running || d.Version == "" {
		log.Push("daemon did not answer after update")
		return agentJob{phase: "failed", err: "daemon did not start", code: "verify", log: log.Text()}
	}
	cli := u.readVersion(ctx, env, "codex")
	if cli == "" {
		log.Push("could not verify the Codex version")
		return agentJob{phase: "failed", err: "could not verify Codex version", code: "verify", log: log.Text()}
	}
	if codexVersionLess(d.Version, codexDaemonMinVersion) {
		message := fmt.Sprintf("daemon %s is older than required %s", d.Version, codexDaemonMinVersion)
		log.Push(message)
		return agentJob{phase: "failed", err: message, code: "verify", log: log.Text()}
	}
	if codexVersionLess(d.Version, cli) {
		message := fmt.Sprintf("daemon %s is still older than Codex %s", d.Version, cli)
		log.Push(message)
		return agentJob{phase: "failed", err: message, code: "verify", log: log.Text()}
	}
	return agentJob{}
}

const loginEnvMark = "__ALMA_LOGIN_ENV__"

// LoginEnv reads the environment of the user's login shell, where the
// coding agents are run: Alma started from Finder or a desktop file has
// none of ~/.zshrc's PATH. base is what the shell starts from, more are
// folders looked in after its PATH, and the answer is kept for ttl.
func LoginEnv(goos, home string, base func() []string, more func() string, ttl time.Duration) func(context.Context) []string {
	var mu sync.Mutex
	var kept []string
	var at time.Time
	return func(ctx context.Context) []string {
		mu.Lock()
		defer mu.Unlock()
		if kept != nil && time.Since(at) < ttl {
			return kept
		}
		env := base()
		if goos != "windows" {
			shell := envValue(env, "SHELL")
			if shell == "" {
				shell = "/bin/bash"
				if goos == "darwin" {
					shell = "/bin/zsh"
				}
			}
			sctx, cancel := context.WithTimeout(ctx, shellProbeTimeout)
			out := runProbe(sctx, shell, []string{"-ilc", "echo " + loginEnvMark + "; /usr/bin/env -0"}, home, envWith(env, "TERM", "dumb"))
			cancel()
			if got := parseLoginEnv(out); got != nil {
				env = got
			}
		}
		if p := more(); p != "" {
			sep := ":"
			if goos == "windows" {
				sep = ";"
			}
			key := "PATH"
			for _, kv := range env {
				if k, _, _ := strings.Cut(kv, "="); goos == "windows" && strings.EqualFold(k, "PATH") {
					key = k
				}
			}
			if have := envValue(env, key); have != "" {
				p = have + sep + p
			}
			env = envWith(env, key, p)
		}
		if ctx.Err() == nil {
			kept, at = env, time.Now()
		}
		return env
	}
}

func envValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, _ := strings.Cut(env[i], "="); k == key {
			return v
		}
	}
	return ""
}

// parseLoginEnv is the variables after the mark (what ~/.zshrc prints comes
// before it), nil when the shell gave none.
func parseLoginEnv(out string) []string {
	i := strings.LastIndex(out, loginEnvMark)
	if i < 0 {
		return nil
	}
	var env []string
	for _, kv := range strings.Split(strings.TrimLeft(out[i+len(loginEnvMark):], "\r\n"), "\x00") {
		if strings.IndexByte(kv, '=') > 0 {
			env = append(env, kv)
		}
	}
	if envValue(env, "PATH") == "" {
		return nil
	}
	return env
}

// Dismiss drops a failed update.
func (u *AgentUpdates) Dismiss(kind string) {
	u.mu.Lock()
	if u.jobs[kind].phase == "failed" {
		delete(u.jobs, kind)
	}
	u.mu.Unlock()
	if u.o.Setup != nil {
		u.o.Setup.Dismiss(kind)
	}
}

// runAgentCLI runs a CLI in a session of its own, with nothing to ask on:
// no terminal and an input that ended.
func runAgentCLI(ctx context.Context, env []string, file string, args []string, log func(string)) error {
	cmd := exec.Command(file, args...)
	env = envWith(envWithout(env, "TERM_PROGRAM"), "TERM", "dumb")
	env = envWith(env, "NO_COLOR", "1")
	cmd.Env = envWith(env, "NONINTERACTIVE", "1")
	w := &logWriter{log} // one writer, compared by address: one pipe, lines in order
	cmd.Stdout, cmd.Stderr = w, w
	cmd.WaitDelay = 2 * time.Second
	runAgentCLIProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killInstaller(cmd)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // it ended well; something it left running holds the output
	}
	return err
}

type logWriter struct{ log func(string) }

func (w *logWriter) Write(p []byte) (int, error) {
	w.log(string(p))
	return len(p), nil
}

// latestVersion reads the newest version off page: a releases/latest page
// leads to the tag, anything else is JSON with a "version".
func latestVersion(ctx context.Context, page string) string {
	if !strings.HasSuffix(page, "/releases/latest") {
		m, _ := FetchJSON(ctx, page, 0).(map[string]any)
		v, _ := m["version"].(string)
		return parseVersion(v)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return ""
	}
	c := *installClient(ctx, page)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	_, _ = io.CopyN(io.Discard, res.Body, 1<<16)
	to := res.Header.Get("Location")
	return parseVersion(to[strings.LastIndexByte(to, '/')+1:])
}
