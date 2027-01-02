package herdr

// The models a coding agent can be started on (`--model`) on this computer,
// for a board's Model list and a new chat's model and thinking pickers
// (electron/herdr/agent-models.ts and GET /api/herdr/models):
//
//	claude  Claude Code's `/model` aliases
//	codex   the models Codex's own catalog lists ($CODEX_HOME/models_cache.json)
//	pi      `pi --list-models`: provider/model for every provider pi can use
//	omp     `omp models --json`
//	agy     `agy models`
//	grok    Grok Build's catalog (~/.grok/models_cache.json)
//
// Any other agent has no list, and the field stays free text.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/winpath"
)

// AgentModel is AgentModel: what `--model` takes, the model's own name
// where it is nicer than its id, the group it is listed under (pi's
// provider), what its catalog says of it, and the thinking levels it takes
// where they are its own (HasEfforts; none is a model that doesn't think)
// with the one it starts on. "" is undefined.
type AgentModel struct {
	ID, Label, Group, Description string
	Efforts                       []string
	HasEfforts                    bool
	DefaultEffort                 string
}

// JS is the model as the route answers it.
func (m AgentModel) JS() *jsonx.Object {
	o := obj("id", m.ID)
	if m.Label != "" {
		o.Set("label", m.Label)
	}
	if m.Group != "" {
		o.Set("group", m.Group)
	}
	if m.Description != "" {
		o.Set("description", m.Description)
	}
	if m.HasEfforts {
		o.Set("efforts", anyStrings(m.Efforts))
	}
	if m.DefaultEffort != "" {
		o.Set("defaultEffort", m.DefaultEffort)
	}
	return o
}

func anyStrings(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

func jsStrings(v any) []string {
	out := []string{}
	for _, x := range asAnyList(v) {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// agentLaunchSpec is LAUNCH: the levels an agent takes and the arguments
// that start it on a model and a level ({model}, {effort}).
type agentLaunchSpec struct {
	efforts, model, effort []string
}

var agentLaunches = map[string]agentLaunchSpec{
	"claude":    {[]string{"low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--effort", "{effort}"}},
	"codex":     {[]string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, []string{"-m", "{model}"}, []string{"-c", "model_reasoning_effort={effort}"}},
	"pi":        {[]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--thinking", "{effort}"}},
	"omp":       {[]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--thinking", "{effort}"}},
	"agy":       {[]string{"low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--effort", "{effort}"}},
	"grok":      {[]string{"low", "medium", "high", "xhigh"}, []string{"-m", "{model}"}, []string{"--reasoning-effort", "{effort}"}},
	"codebuddy": {[]string{"low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--effort", "{effort}"}},
	"dim":       {[]string{"none", "low", "medium", "high", "xhigh", "max"}, []string{"--model", "{model}"}, []string{"--effort", "{effort}"}}, // CallRouter.dimStart names the provider
}

// effortOrder is EFFORT_ORDER: thinking levels from least to most.
var effortOrder = []string{"off", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

// OrderEfforts is orderEfforts: levels as a picker lists them, least first
// (Grok's catalog lists them the other way).
func OrderEfforts(levels []string) []string {
	rank := func(l string) int {
		if i := slices.Index(effortOrder, l); i >= 0 {
			return i
		}
		return len(effortOrder)
	}
	out := slices.Clone(levels)
	slices.SortStableFunc(out, func(a, b string) int { return rank(a) - rank(b) })
	return out
}

var claudeModels = []AgentModel{
	{ID: "opus", Label: "Opus"},
	{ID: "sonnet", Label: "Sonnet"},
	{ID: "haiku", Label: "Haiku"},
	{ID: "fable", Label: "Fable"},
	{ID: "opusplan", Label: "Opus Plan Mode"},
	{ID: "opus[1m]", Label: "Opus (1M context)"},
	{ID: "sonnet[1m]", Label: "Sonnet (1M context)"},
}

// CodexCatalogModels is codexCatalogModels: the models Codex shows in its
// own picker, in its order.
func CodexCatalogModels(text []byte) []AgentModel {
	out := []AgentModel{}
	v, err := jsonx.Parse(text)
	if err != nil {
		return out
	}
	for _, m := range asAnyList(ccGet(v, "models")) {
		o := objOf(m)
		if o == nil {
			continue
		}
		slug, _ := o.Val("slug").(string)
		vis, hasVis := o.Get("visibility")
		if slug == "" || (hasVis && vis != "list") {
			continue
		}
		label := ""
		if name, ok := o.Val("display_name").(string); ok && name != slug {
			label = name
		}
		m := AgentModel{ID: slug, Label: label}
		m.Description, _ = o.Val("description").(string)
		if levels, ok := o.Val("supported_reasoning_levels").([]any); ok {
			m.HasEfforts, m.Efforts = true, []string{}
			for _, l := range levels {
				if e, ok := ccGet(l, "effort").(string); ok && e != "" {
					m.Efforts = append(m.Efforts, e)
				}
			}
		}
		m.DefaultEffort, _ = o.Val("default_reasoning_level").(string)
		out = append(out, m)
	}
	return out
}

// PiListedModels is piListedModels: `pi --list-models`' table, a header
// then `provider  model  context …` rows.
func PiListedModels(text string) []AgentModel {
	out := []AgentModel{}
	seen := map[string]bool{}
	// The header names the columns; "thinking" no is a model that takes no level.
	thinking := -1
	for _, line := range strings.Split(text, "\n") {
		f := strings.FieldsFunc(strings.TrimSuffix(line, "\r"), jsonx.IsJSSpace)
		if len(f) >= 2 && f[0] == "provider" && f[1] == "model" {
			thinking = slices.Index(f, "thinking")
			continue
		}
		if len(f) < 2 {
			continue
		}
		id := f[0] + "/" + f[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		m := AgentModel{ID: id, Label: f[1], Group: f[0]}
		if thinking > 1 && thinking < len(f) && f[thinking] == "no" {
			m.HasEfforts, m.Efforts = true, []string{}
		}
		out = append(out, m)
	}
	return out
}

var piExtendedThinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

type piEffortCacheEntry struct {
	mtime   int64
	size    int64
	efforts map[string][]string
}

var (
	piEffortCacheMu sync.Mutex
	piEffortCache   = map[string]piEffortCacheEntry{}
)

func piSupportedThinkingLevels(reasoning bool, tmap map[string]any, hasMap bool) []string {
	if !reasoning {
		return []string{}
	}
	out := make([]string, 0, len(piExtendedThinkingLevels))
	for _, lv := range piExtendedThinkingLevels {
		if hasMap {
			val, exists := tmap[lv]
			if exists && val == nil {
				continue
			}
			if (lv == "xhigh" || lv == "max") && (!exists || val == nil) {
				continue
			}
		} else if lv == "xhigh" || lv == "max" {
			continue
		}
		out = append(out, lv)
	}
	return out
}

func readPiEffortFile(file string, nestedProviders bool) map[string][]string {
	fi, err := os.Stat(file)
	if err != nil {
		return nil
	}
	mt, sz := fi.ModTime().UnixNano(), fi.Size()
	piEffortCacheMu.Lock()
	if hit, ok := piEffortCache[file]; ok && hit.mtime == mt && hit.size == sz {
		piEffortCacheMu.Unlock()
		return hit.efforts
	}
	piEffortCacheMu.Unlock()

	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil || root == nil {
		return nil
	}
	providers := root
	if nestedProviders {
		p, _ := root["providers"].(map[string]any)
		providers = p
	}
	out := map[string][]string{}
	for prov, raw := range providers {
		pObj, _ := raw.(map[string]any)
		if pObj == nil {
			continue
		}
		list, _ := pObj["models"].([]any)
		for _, item := range list {
			mObj, _ := item.(map[string]any)
			if mObj == nil {
				continue
			}
			id, _ := mObj["id"].(string)
			reasoning, hasReasoning := mObj["reasoning"].(bool)
			if id == "" || !hasReasoning {
				continue
			}
			tmap, hasMap := mObj["thinkingLevelMap"].(map[string]any)
			out[strings.ToLower(prov+"/"+id)] = piSupportedThinkingLevels(reasoning, tmap, hasMap)
		}
		if overrides, _ := pObj["modelOverrides"].(map[string]any); overrides != nil {
			for id, ovRaw := range overrides {
				ov, _ := ovRaw.(map[string]any)
				if id == "" || ov == nil {
					continue
				}
				tmap, hasMap := ov["thinkingLevelMap"].(map[string]any)
				reasoning, hasReasoning := ov["reasoning"].(bool)
				if !hasReasoning && !hasMap {
					continue
				}
				if !hasReasoning {
					reasoning = true
				}
				out[strings.ToLower(prov+"/"+id)] = piSupportedThinkingLevels(reasoning, tmap, hasMap)
			}
		}
	}
	piEffortCacheMu.Lock()
	if len(piEffortCache) > 32 {
		clear(piEffortCache)
	}
	piEffortCache[file] = piEffortCacheEntry{mtime: mt, size: sz, efforts: out}
	piEffortCacheMu.Unlock()
	return out
}

// EnrichPiModelEfforts overlays per-model supported thinking levels from pi's
// models-store.json and models.json (honoring thinkingLevelMap null exclusions,
// Discord: Taichi94) onto models listed by `pi --list-models`.
func EnrichPiModelEfforts(models []AgentModel, roots AgentConfigRoots) []AgentModel {
	if len(models) == 0 {
		return models
	}
	home := roots.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	agentDir := jsonx.TrimJS(roots.Env["PI_CODING_AGENT_DIR"])
	if agentDir != "" {
		agentDir = expandConfigHome(agentDir, home)
	} else if home != "" {
		agentDir = filepath.Join(home, ".pi", "agent")
	}
	if agentDir == "" {
		return models
	}
	storeMap := readPiEffortFile(filepath.Join(agentDir, "models-store.json"), false)
	customMap := readPiEffortFile(filepath.Join(agentDir, "models.json"), true)
	if len(storeMap) == 0 && len(customMap) == 0 {
		return models
	}
	var out []AgentModel
	for i, m := range models {
		key := strings.ToLower(m.ID)
		eff, ok := customMap[key]
		if !ok {
			eff, ok = storeMap[key]
		}
		if !ok {
			continue
		}
		if out == nil {
			out = make([]AgentModel, len(models))
			copy(out, models)
		}
		out[i].HasEfforts = true
		out[i].Efforts = eff
	}
	if out == nil {
		return models
	}
	return out
}

// OmpListedModels is ompListedModels: `omp models --json`, each chat model
// by the selector `--model` takes.
func OmpListedModels(text string) []AgentModel {
	out := []AgentModel{}
	if i := strings.IndexByte(text, '{'); i > 0 {
		text = text[i:]
	}
	v, err := jsonx.Parse([]byte(text))
	if err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, m := range asAnyList(ccGet(v, "models")) {
		o := objOf(m)
		if o == nil {
			continue
		}
		if k, has := o.Get("kind"); has && k != "chat" {
			continue
		}
		id, _ := o.Val("selector").(string)
		if id == "" {
			id, _ = o.Val("id").(string)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		am := AgentModel{ID: id}
		if name, _ := o.Val("name").(string); name != id {
			am.Label = name
		}
		am.Group, _ = o.Val("provider").(string)
		if o.Val("reasoning") == false {
			am.HasEfforts, am.Efforts = true, []string{}
		} else if l, ok := o.Val("thinking").([]any); ok {
			am.HasEfforts, am.Efforts = true, jsStrings(l)
		}
		out = append(out, am)
	}
	return out
}

// AgyListedModels is agyListedModels: `agy models`, "Fetching…" then an
// `id<TAB>name` line each.
func AgyListedModels(text string) []AgentModel {
	out := []AgentModel{}
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		tab := strings.IndexByte(line, '\t')
		if tab <= 0 {
			continue
		}
		id := strings.TrimFunc(line[:tab], jsonx.IsJSSpace)
		label := strings.TrimFunc(line[tab+1:], jsonx.IsJSSpace)
		if id == "" || strings.IndexFunc(id, jsonx.IsJSSpace) >= 0 || seen[id] {
			continue
		}
		seen[id] = true
		m := AgentModel{ID: id}
		if label != id {
			m.Label = label
		}
		out = append(out, m)
	}
	return out
}

// codeBuddyModelsRe is where CodeBuddy Code's help names the models this
// login (or its models.json) has: `--model <model>  Model for the current
// session. Please provide the model ID. Currently supported: (a, b)`.
var codeBuddyModelsRe = lazyre.New(`(?s)\s--model <[^>]*>.*?Currently supported:\s*\(([^)]*)\)`)

// CodeBuddyListedModels are the models `codebuddy --help` names; none when
// nobody is signed in.
func CodeBuddyListedModels(text string) []AgentModel {
	out := []AgentModel{}
	m := codeBuddyModelsRe.FindStringSubmatch(text)
	if m == nil || strings.Contains(m[0][:len(m[0])-len(m[1])], "\n  -") {
		return out
	}
	seen := map[string]bool{}
	for _, id := range strings.Split(m[1], ",") {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, " \t\r\n") || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, AgentModel{ID: id})
	}
	return out
}

// GrokCatalogModels is grokCatalogModels: Grok Build's catalog, its models
// (not the hidden ones) with their own reasoning levels.
func GrokCatalogModels(text []byte) []AgentModel {
	out := []AgentModel{}
	v, err := jsonx.Parse(text)
	if err != nil {
		return out
	}
	models := objOf(ccGet(v, "models"))
	if models == nil {
		return out
	}
	for _, key := range models.Keys() {
		info := objOf(ccGet(models.Val(key), "info"))
		if info == nil || info.Val("hidden") == true {
			continue
		}
		id, _ := info.Val("id").(string)
		if id == "" {
			id = key
		}
		m := AgentModel{ID: id}
		if name, _ := info.Val("name").(string); name != id {
			m.Label = name
		}
		m.Description, _ = info.Val("description").(string)
		levels := asAnyList(info.Val("reasoning_efforts"))
		switch {
		case info.Val("supports_reasoning_effort") == false:
			m.HasEfforts, m.Efforts = true, []string{}
		case len(levels) > 0:
			m.HasEfforts, m.Efforts = true, []string{}
			for _, l := range levels {
				e, _ := ccGet(l, "value").(string)
				if e == "" {
					e, _ = ccGet(l, "id").(string)
				}
				if e != "" {
					m.Efforts = append(m.Efforts, e)
				}
				if ccGet(l, "default") == true && m.DefaultEffort == "" {
					m.DefaultEffort, _ = ccGet(l, "value").(string)
				}
			}
			m.Efforts = OrderEfforts(m.Efforts)
		}
		if m.DefaultEffort == "" {
			m.DefaultEffort, _ = info.Val("reasoning_effort").(string)
		}
		if len(m.Efforts) == 0 {
			m.DefaultEffort = ""
		}
		out = append(out, m)
	}
	return out
}

// grokHomeDir is grokHomeDir(): $GROK_HOME, else ~/.grok.
func grokHomeDir(env map[string]string, home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if raw := jsonx.TrimJS(env["GROK_HOME"]); raw != "" {
		return expandConfigHome(raw, home)
	}
	return filepath.Join(home, ".grok")
}

// grokCatalogPath is grokCatalogPath(): $GROK_HOME/models_cache.json, else ~/.grok/models_cache.json.
func grokCatalogPath(r AgentConfigRoots) string {
	return filepath.Join(grokHomeDir(r.Env, rootsHome(r)), "models_cache.json")
}

// grokConfigPath is grokConfigPath(): $GROK_HOME/config.toml, else ~/.grok/config.toml.
func grokConfigPath(r AgentConfigRoots) string {
	return filepath.Join(grokHomeDir(r.Env, rootsHome(r)), "config.toml")
}

const (
	piModelsTTL             = 5 * time.Minute
	agyAccountModelsTTL     = time.Hour
	maxSlottedModelsPerBase = 8
	agyTokenMaxReadBytes    = 64 * 1024
)

func isStableAccountFingerprint(fp string) bool {
	return strings.Contains(fp, ":acct:")
}

func listCacheKey(fullKey, fingerprint string) string {
	if isStableAccountFingerprint(fingerprint) {
		return fullKey + "@" + fingerprint
	}
	return fullKey
}

func pruneSlottedModelsLocked(m *modelsState, baseKey, keepKey string) {
	prefix := baseKey + "@"
	type candidate struct {
		key string
		at  time.Time
	}
	var others []candidate
	for k, v := range m.cached {
		if k != keepKey && strings.HasPrefix(k, prefix) {
			others = append(others, candidate{key: k, at: v.at})
		}
	}
	if len(others) < maxSlottedModelsPerBase {
		return
	}
	slices.SortFunc(others, func(a, b candidate) int {
		if a.at.Before(b.at) {
			return -1
		}
		if a.at.After(b.at) {
			return 1
		}
		return strings.Compare(a.key, b.key)
	})
	drop := len(others) - (maxSlottedModelsPerBase - 1)
	for i := range drop {
		k := others[i].key
		delete(m.cached, k)
		delete(m.failed, k)
		delete(m.problems, k)
	}
}

type cachedModels struct {
	at          time.Time
	models      []AgentModel
	fingerprint string
}

type piModelsRun struct {
	done        chan struct{}
	models      []AgentModel
	gen         uint64
	fingerprint string
	forced      bool
}

type listModelsOpts struct {
	fast        bool
	refresh     bool
	fingerprint string
}

// How long an agent's own list may take, and how long an answer waits for
// the first one: the clients give up at 30 s and ask again while it loads.
// Explicit refreshes wait past listTimeout so a slow CLI (25-45s) completes
// in a single round trip without losing its result to a loading fallback.
const listTimeout = 45 * time.Second

var (
	listWait        = 25 * time.Second
	listRefreshWait = listTimeout + 5*time.Second
)

// modelsState is GET /api/herdr/models' cache of what the agents' own
// commands list and, for tests, what it runs and reads.
type modelsState struct {
	mu         sync.Mutex
	saveMu     sync.Mutex
	cached     map[string]cachedModels
	inflight   map[string]*piModelsRun
	nextGen    uint64
	latestGen  map[string]uint64
	failed     map[string]time.Time    // when a list last came back empty
	problems   map[string]*listProblem // and why
	diskLoaded bool
	// cachePath overrides <DataDir>/herdr/agent-models-cache.json in tests.
	cachePath func() string
	// listPi runs `pi --list-models` and list any other command (nil: the
	// real ones); codexCatalog is codexCatalogPath() and grokCatalog
	// grokCatalogPath() (nil: the real ones).
	listPi       func() (string, error)
	list         func(name string, args ...string) (string, error)
	codexCatalog func() string
	grokCatalog  func() string
	grokConfig   func() string
	// roots is where agents' configs are read for `current` (nil: this
	// server's environment and home).
	roots func(cwd string) AgentConfigRoots

	// wslFolder is workspaces.WslFolderHere and listWsl runWslListCommand
	// (nil: the real ones).
	wslFolder func(posix string) string
	listWsl   func(distro, name string, args ...string) (string, error)
}

type modelsDiskModel struct {
	ID            string    `json:"id"`
	Label         string    `json:"label,omitempty"`
	Group         string    `json:"group,omitempty"`
	Description   string    `json:"description,omitempty"`
	Efforts       *[]string `json:"efforts,omitempty"`
	DefaultEffort string    `json:"defaultEffort,omitempty"`
}

type modelsDiskEntry struct {
	At          int64             `json:"at"`
	Models      []modelsDiskModel `json:"models"`
	Fingerprint string            `json:"fingerprint,omitempty"`
}

type modelsDiskFile struct {
	Version int                        `json:"version"`
	Entries map[string]modelsDiskEntry `json:"entries"`
}

func withEnvVar(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && (k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key))) {
			if !replaced {
				out = append(out, key+"="+value)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, key+"="+value)
	}
	return out
}

func resolveOnPath(name, pathVal string) string {
	if filepath.IsAbs(name) {
		return name
	}
	for _, dir := range filepath.SplitList(pathVal) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			for _, ext := range []string{".cmd", ".exe", ".bat", ""} {
				if fi, err := os.Stat(cand + ext); err == nil && !fi.IsDir() {
					return cand + ext
				}
			}
		} else if fi, err := os.Stat(cand); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return cand
		}
	}
	return name
}

func runListCommand(name string, args ...string) (string, error) {
	if name == "opencode" { // models [folder]
		dir, _ := os.UserHomeDir()
		if len(args) > 1 {
			dir = args[1]
		}
		return opencodeList(func(a ...string) (string, error) { return runAgentCommand(dir, name, a...) }, dir)
	}
	return runAgentCommand("", name, args...)
}

// agentLoginEnv is the login shell's environment (SetAgentLoginEnv).
var agentLoginEnv atomic.Pointer[func(context.Context) []string]

// SetAgentLoginEnv gives the agents' own lists the environment of the user's
// login shell (LoginEnv), for an agent whose folder only that knows.
func SetAgentLoginEnv(env func(context.Context) []string) { agentLoginEnv.Store(&env) }

// runAgentCommand runs an agent's own command as this user's terminal would,
// in dir ("": this server's folder). One that isn't in the folders every
// server looks in, or whose interpreter isn't, is looked for on the login
// shell's PATH: a server started by systemd or launchd has none of
// ~/.zshrc's (Discord: jym).
//
// OpenCode is looked for on the login shell's PATH first. A computer can have
// two of it (npm's latest is still 1.x, its own installer's is 2.x and only
// ~/.bashrc puts that in front), and 1.x can't open the database 2.x keeps:
// the terminal's sessions had no models to choose (X: @elespitter).
func runAgentCommand(dir, name string, args ...string) (string, error) {
	loginPath := func() string {
		env := agentLoginEnv.Load()
		if env == nil || runtime.GOOS == "windows" {
			return ""
		}
		return envValue((*env)(context.Background()), "PATH")
	}
	if name == "opencode" {
		return runAgentOnPath(loginPath(), "", dir, name, args...)
	}
	out, err := runAgentOnPath("", "", dir, name, args...)
	var exit *exec.ExitError
	missing := errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) ||
		errors.As(err, &exit) && exit.ExitCode() == 127
	if !missing {
		return out, err
	}
	more := loginPath()
	if more == "" {
		return out, err
	}
	return runAgentOnPath("", more, dir, name, args...)
}

// runAgentOnPath is runAgentCommand with the folders of first before PATH's
// and those of more behind them.
func runAgentOnPath(first, more, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	defer cancel()
	home, _ := os.UserHomeDir()
	host := acpsession.Host{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv, Environ: os.Environ, FreshPath: winpath.Now}
	pathKey, pathVal := host.AugmentedAcpPath()
	if first != "" {
		pathVal = first + string(os.PathListSeparator) + pathVal
	}
	if more != "" {
		pathVal += string(os.PathListSeparator) + more
	}
	bin := name
	env := withEnvVar(os.Environ(), pathKey, pathVal)
	stdin := ""
	switch name {
	case "agy":
		if resolved := host.ResolveAgyCliPath(pathVal, map[string]string{"AGY_BIN": os.Getenv("AGY_BIN")}); resolved != "" {
			bin = resolved
		}
		// Avoid spawning agy's background auto-updater (and console flash on Windows).
		env = withEnvVar(env, "AGY_CLI_DISABLE_AUTO_UPDATE", "true")
	case "claude":
		if bin = host.FindUserClaudeCli(pathVal); bin == "" {
			return "", exec.ErrNotFound
		}
		if ext := strings.ToLower(filepath.Ext(bin)); ext == ".js" || ext == ".mjs" || ext == ".cjs" {
			bin, args = resolveOnPath("node", pathVal), append([]string{bin}, args...)
		}
		env = withEnvVar(env, "DISABLE_AUTOUPDATER", "1")
		stdin = claudeListRequest
	default:
		bin = resolveOnPath(name, pathVal)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Dir = home // no project's settings
	}
	cmd.WaitDelay = 2 * time.Second
	worktreeProcAttr(cmd)
	out, err := cmd.Output()
	if len(out) > 8<<20 {
		out = out[:8<<20]
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(out), err
}

// codexCatalogPath is codexCatalogPath(): model_catalog_json from Codex config.toml
// when configured, else $CODEX_HOME/models_cache.json.
func codexCatalogPath() string {
	paths := CodexCatalogPaths(liveConfigRoots(""))
	if len(paths) > 1 {
		if _, err := os.Stat(paths[0]); err == nil {
			return paths[0]
		}
		if _, err := os.Stat(paths[1]); err == nil {
			return paths[1]
		}
	}
	return paths[0]
}

func (s *Service) modelsCachePathLocked() string {
	if s.models.cachePath != nil {
		return s.models.cachePath()
	}
	if s.DataDir == "" {
		return ""
	}
	return filepath.Join(s.DataDir, "herdr", "agent-models-cache.json")
}

var agyTokenFileNames = []string{"antigravity-oauth-token-unified", "antigravity-oauth-token"}

// agyTokenAccountTag extracts a stable, secret-free account identity tag from
// a JSON OAuth token file (email + refresh_token), so hourly access_token
// refreshes stay warm and switching back and forth between accounts hits each
// account's own cached catalog without re-running `agy models`.
func agyTokenAccountTag(path string, size int64) string {
	if size <= 0 || size > agyTokenMaxReadBytes {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil || obj == nil {
		return ""
	}
	email := strings.ToLower(strings.TrimSpace(strOf(obj["id_token_email"])))
	if email == "" {
		email = strings.ToLower(strings.TrimSpace(strOf(obj["email"])))
	}
	refresh := ""
	if tok, ok := obj["token"].(map[string]any); ok && tok != nil {
		refresh = strings.TrimSpace(strOf(tok["refresh_token"]))
	}
	if refresh == "" {
		refresh = strings.TrimSpace(strOf(obj["refresh_token"]))
	}
	if email == "" && refresh == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(email + "\x00" + refresh))
	return hex.EncodeToString(sum[:8])
}

// agyTokenFingerprint returns a stable per-account identity fingerprint
// (`dirHash:acct:acctHash`) for JSON OAuth token files
// (`antigravity-oauth-token-unified` or `antigravity-oauth-token`, preferring
// the newest when both exist), falling back to `dirHash:mtimeNs:size` for
// opaque/non-JSON token files. Neither raw paths nor secrets/emails are
// persisted. Keyring-only hosts (no token file) return "" without error.
func agyTokenFingerprint(r AgentConfigRoots) string {
	for _, d := range agyAppDataDirs(r) {
		var bestPath string
		var bestInfo os.FileInfo
		for _, name := range agyTokenFileNames {
			p := filepath.Join(d, name)
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() {
				continue
			}
			if bestInfo == nil || fi.ModTime().UnixNano() > bestInfo.ModTime().UnixNano() {
				bestPath = p
				bestInfo = fi
			}
		}
		if bestInfo == nil {
			continue
		}
		cleanDir := filepath.Clean(d)
		if abs, err := filepath.Abs(cleanDir); err == nil {
			cleanDir = abs
		}
		sum := sha256.Sum256([]byte(cleanDir))
		dirTag := hex.EncodeToString(sum[:6])
		if acctTag := agyTokenAccountTag(bestPath, bestInfo.Size()); acctTag != "" {
			return dirTag + ":acct:" + acctTag
		}
		return dirTag + ":" + strconv.FormatInt(bestInfo.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(bestInfo.Size(), 10)
	}
	return ""
}

func (s *Service) loadModelsDiskCacheLocked() {
	m := &s.models
	if m.diskLoaded {
		return
	}
	m.diskLoaded = true
	p := s.modelsCachePathLocked()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var f modelsDiskFile
	if err := json.Unmarshal(b, &f); err != nil || len(f.Entries) == 0 {
		return
	}
	if m.cached == nil {
		m.cached = map[string]cachedModels{}
	}
	for k, e := range f.Entries {
		if len(e.Models) == 0 {
			continue
		}
		if _, exists := m.cached[k]; exists {
			continue
		}
		list := make([]AgentModel, 0, len(e.Models))
		for _, dm := range e.Models {
			if dm.ID == "" {
				continue
			}
			am := AgentModel{
				ID:            dm.ID,
				Label:         dm.Label,
				Group:         dm.Group,
				Description:   dm.Description,
				DefaultEffort: dm.DefaultEffort,
			}
			if dm.Efforts != nil {
				am.HasEfforts = true
				am.Efforts = append([]string{}, (*dm.Efforts)...)
			}
			list = append(list, am)
		}
		if len(list) > 0 {
			m.cached[k] = cachedModels{at: time.UnixMilli(e.At), models: list, fingerprint: e.Fingerprint}
		}
	}
}

func saveModelsDiskCache(p string, entries map[string]cachedModels) {
	if p == "" || len(entries) == 0 {
		return
	}
	f := modelsDiskFile{Version: 1, Entries: make(map[string]modelsDiskEntry, len(entries))}
	for k, v := range entries {
		if len(v.models) == 0 {
			continue
		}
		list := make([]modelsDiskModel, 0, len(v.models))
		for _, am := range v.models {
			dm := modelsDiskModel{
				ID:            am.ID,
				Label:         am.Label,
				Group:         am.Group,
				Description:   am.Description,
				DefaultEffort: am.DefaultEffort,
			}
			if am.HasEfforts {
				eff := make([]string, len(am.Efforts))
				copy(eff, am.Efforts)
				dm.Efforts = &eff
			}
			list = append(list, dm)
		}
		f.Entries[k] = modelsDiskEntry{At: v.at.UnixMilli(), Models: list, Fingerprint: v.fingerprint}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "agent-models-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	for i := range 4 {
		if err := os.Rename(tmpPath, p); err == nil {
			return
		}
		if runtime.GOOS != "windows" {
			break
		}
		time.Sleep(time.Duration(i+1) * 10 * time.Millisecond)
	}
	_ = os.Remove(tmpPath)
	_ = os.WriteFile(p, b, 0o644)
}

func (s *Service) saveModelsDiskCacheNow() {
	m := &s.models
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	cachePath := s.modelsCachePathLocked()
	var toSave map[string]cachedModels
	if cachePath != "" && len(m.cached) > 0 {
		toSave = make(map[string]cachedModels, len(m.cached))
		for k, v := range m.cached {
			if !opencodeProjectList(k) {
				toSave[k] = v
			}
		}
	}
	m.mu.Unlock()
	if len(toSave) > 0 {
		saveModelsDiskCache(cachePath, toSave)
	}
}

type listRefreshMode uint8

const (
	listRefreshSWR       listRefreshMode = iota // ordinary miss/SWR refresh: coalesces onto any same-fingerprint inflight run
	listRefreshForced                           // explicit user ?refresh=1: supersedes ordinary SWR once, coalesces concurrent forced runs
	listRefreshSupersede                        // internal unconditional supersession (e.g. opencode again=true): always starts a new run
)

func (s *Service) startModelsRefreshLocked(wsl, key string, parse func(string) []AgentModel, name string, args []string, fingerprint string, mode listRefreshMode) *piModelsRun {
	m := &s.models
	baseKey := wslListKey(wsl, key)
	slotKey := listCacheKey(baseKey, fingerprint)
	if mode != listRefreshSupersede {
		if run := m.inflight[slotKey]; run != nil && run.fingerprint == fingerprint && (mode == listRefreshSWR || run.forced || isStableAccountFingerprint(fingerprint)) {
			return run
		}
	}
	m.nextGen++
	gen := m.nextGen
	if m.latestGen == nil {
		m.latestGen = map[string]uint64{}
	}
	m.latestGen[slotKey] = gen
	run := &piModelsRun{done: make(chan struct{}), gen: gen, fingerprint: fingerprint, forced: mode != listRefreshSWR}
	if m.inflight == nil {
		m.inflight = map[string]*piModelsRun{}
	}
	m.inflight[slotKey] = run
	listFn := m.list
	listPiFn := m.listPi
	listWslFn := m.listWsl
	if listWslFn == nil {
		listWslFn = runWslListCommand
	}
	argsCopy := append([]string{}, args...)
	go func() {
		var out string
		var err error
		if wsl != "" {
			out, err = listWslFn(wsl, name, argsCopy...)
		} else if name == "pi" && listPiFn != nil {
			out, err = listPiFn()
		} else if listFn != nil {
			out, err = listFn(name, argsCopy...)
		} else {
			out, err = runListCommand(name, argsCopy...)
		}
		var parsed []AgentModel
		if err != nil && out == "" {
			parsed = []AgentModel{}
		} else {
			parsed = parse(out)
		}
		run.models = parsed
		shouldSave := false
		m.mu.Lock()
		if m.latestGen[slotKey] == run.gen {
			if len(parsed) > 0 {
				if m.cached == nil {
					m.cached = map[string]cachedModels{}
				}
				for k, v := range m.cached {
					if opencodeProjectList(k) && s.clock().Sub(v.at) >= piModelsTTL {
						delete(m.cached, k)
					}
				}
				m.cached[slotKey] = cachedModels{at: s.clock(), models: parsed, fingerprint: run.fingerprint}
				if isStableAccountFingerprint(run.fingerprint) {
					pruneSlottedModelsLocked(m, baseKey, slotKey)
				}
				delete(m.failed, slotKey)
				delete(m.problems, slotKey)
				if s.modelsCachePathLocked() != "" && !opencodeProjectList(slotKey) {
					shouldSave = true
				}
			} else {
				if m.failed == nil {
					m.failed = map[string]time.Time{}
				}
				m.failed[slotKey] = s.clock()
				if m.problems == nil {
					m.problems = map[string]*listProblem{}
				}
				m.problems[slotKey] = listProblemOf(name, argsCopy, out, err)
			}
		}
		if !shouldSave && m.inflight[slotKey] == run {
			delete(m.inflight, slotKey)
		}
		m.mu.Unlock()
		if shouldSave {
			s.saveModelsDiskCacheNow()
			m.mu.Lock()
			if m.inflight[slotKey] == run {
				delete(m.inflight, slotKey)
			}
			m.mu.Unlock()
		}
		close(run.done)
	}()
	return run
}

// listedModels is listedModels(): what an agent's own command lists, kept
// 5 minutes in memory (1 hour per account for stable agy account slots) and
// persisted on disk across restarts. Stale entries return immediately while
// refreshing in the background (stale-while-revalidate), and failed refreshes
// keep the last good list. When fast is true on a cold miss (nothing in memory
// or on disk yet), the fetch starts in the background and loading=true is
// returned immediately so callers can render `current` without blocking on slow
// CLIs like `agy models`; one that takes longer than listWait is still loading
// too. When refresh is true, TTL/SWR and fast are bypassed and a fresh
// synchronous fetch runs. When a cached entry's token fingerprint no longer
// matches, it is treated as a cache miss (not SWR); stable per-account
// fingerprints keep separate slots so switching back to a previously seen
// account hits cache immediately. wsl is the distro whose agent is asked, ""
// for this computer's.
func (s *Service) listedModels(wsl string, parse func(string) []AgentModel, opts listModelsOpts, name string, args ...string) ([]AgentModel, bool) {
	m := &s.models
	key := strings.Join(append([]string{name}, args...), " ")
	baseKey := wslListKey(wsl, key)
	slotKey := listCacheKey(baseKey, opts.fingerprint)
	ttl := piModelsTTL
	if isStableAccountFingerprint(opts.fingerprint) {
		ttl = agyAccountModelsTTL
	}
	m.mu.Lock()
	s.loadModelsDiskCacheLocked()
	if entry, ok := m.cached[slotKey]; ok && entry.fingerprint != opts.fingerprint {
		delete(m.cached, slotKey)
	}
	if !opts.refresh {
		if entry, ok := m.cached[slotKey]; ok && len(entry.models) > 0 {
			if s.clock().Sub(entry.at) >= ttl {
				s.startModelsRefreshLocked(wsl, key, parse, name, args, opts.fingerprint, listRefreshSWR)
			}
			models := entry.models
			m.mu.Unlock()
			return models, false
		}
	}
	mode := listRefreshSWR
	if opts.refresh {
		mode = listRefreshForced
	}
	run := s.startModelsRefreshLocked(wsl, key, parse, name, args, opts.fingerprint, mode)
	m.mu.Unlock()
	if opts.fast && !opts.refresh {
		return []AgentModel{}, true
	}
	wait := listWait
	if opts.refresh {
		wait = listRefreshWait
	}
	models, loading := s.waitListedRun(slotKey, run, opts.fingerprint, wait)
	if loading {
		return []AgentModel{}, true
	}
	return models, false
}

// waitListedRun waits up to wait for run to finish. If run was superseded by a
// newer generation for the same key and fingerprint, it follows the newer
// in-flight run or returns the newer committed cache entry so an earlier
// waiter never surfaces stale models (and never crosses fingerprints).
func (s *Service) waitListedRun(fullKey string, run *piModelsRun, fingerprint string, wait time.Duration) ([]AgentModel, bool) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	m := &s.models
	for {
		select {
		case <-run.done:
			m.mu.Lock()
			if m.latestGen[fullKey] == run.gen {
				m.mu.Unlock()
				return run.models, false
			}
			if newer := m.inflight[fullKey]; newer != nil && newer != run && newer.fingerprint == fingerprint {
				m.mu.Unlock()
				run = newer
				continue
			}
			if entry, ok := m.cached[fullKey]; ok && len(entry.models) > 0 && entry.fingerprint == fingerprint {
				models := entry.models
				m.mu.Unlock()
				return models, false
			}
			m.mu.Unlock()
			return run.models, false
		case <-timer.C:
			return nil, true
		}
	}
}

// piModels is piModels(): pi's list, kept 5 minutes.
func (s *Service) piModels() []AgentModel {
	models, _ := s.listedModels("", PiListedModels, listModelsOpts{}, "pi", "--list-models")
	return models
}

// WarmAgentModels starts non-blocking background refreshes for installed
// CLI-listed agents (claude, agy, omp, pi) whose catalog cache is missing or stale.
func (s *Service) WarmAgentModels(installed []string) {
	for _, agent := range installed {
		switch agent {
		case "claude":
			_, _ = s.claudeListed("", true, false)
		case "agy":
			_, _ = s.listedModels("", AgyListedModels, listModelsOpts{fast: true, fingerprint: agyTokenFingerprint(s.modelRoots(""))}, "agy", "models")
		case "omp":
			_, _ = s.listedModels("", OmpListedModels, listModelsOpts{fast: true}, "omp", "models", "--json")
		case "pi":
			_, _ = s.listedModels("", PiListedModels, listModelsOpts{fast: true}, "pi", "--list-models")
		}
	}
}

// agentModels is AgentModels with optional non-blocking cold fast path,
// forced synchronous refresh, and config roots (so Codex honors project/user
// model_catalog_json and agy invalidates cache when its OAuth token changes).
func (s *Service) agentModels(agent string, roots AgentConfigRoots, fast, refresh bool) ([]AgentModel, bool) {
	opts := listModelsOpts{fast: fast, refresh: refresh}
	switch agent {
	case "claude":
		listed, loading := s.claudeListed(roots.Wsl, fast, refresh)
		return ClaudeModels(roots, listed), loading
	case "codex":
		if s.models.codexCatalog != nil {
			b, err := os.ReadFile(s.models.codexCatalog())
			if err != nil {
				return []AgentModel{}, false
			}
			return CodexCatalogModels(b), false
		}
		for _, path := range CodexCatalogPaths(roots) {
			if b, err := os.ReadFile(path); err == nil {
				return CodexCatalogModels(b), false
			}
		}
		return []AgentModel{}, false
	case "pi":
		models, loading := s.listedModels(roots.Wsl, PiListedModels, opts, "pi", "--list-models")
		return EnrichPiModelEfforts(models, roots), loading
	case "omp":
		return s.listedModels(roots.Wsl, OmpListedModels, opts, "omp", "models", "--json")
	case "agy":
		opts.fingerprint = agyTokenFingerprint(roots)
		return s.listedModels(roots.Wsl, AgyListedModels, opts, "agy", "models")
	case "opencode": // not warmed: asking starts OpenCode's service
		return s.listedModels(roots.Wsl, OpencodeListedModels, opts, "opencode", opencodeListArgs(roots)...)
	case "codebuddy": // no list of its own but the one in its help
		return s.listedModels(roots.Wsl, CodeBuddyListedModels, opts, "codebuddy", "--help")
	case "dim":
		return dimModelsOf(roots), false
	case "grok":
		catPath := grokCatalogPath(roots)
		cfgPath := grokConfigPath(roots)
		if s.models.grokCatalog != nil {
			catPath = s.models.grokCatalog()
			cfgPath = filepath.Join(filepath.Dir(catPath), "config.toml")
		}
		if s.models.grokConfig != nil {
			cfgPath = s.models.grokConfig()
		}
		var catalog []AgentModel
		if b, err := os.ReadFile(catPath); err == nil {
			catalog = GrokCatalogModels(b)
		}
		if b, err := os.ReadFile(cfgPath); err == nil {
			return GrokConfigModels(catalog, string(b)), false
		}
		if catalog == nil {
			return []AgentModel{}, false
		}
		return catalog, false
	}
	return []AgentModel{}, false
}

// AgentModels is agentModels: the models agent can start on here, empty
// when it has no list.
func (s *Service) AgentModels(agent string) []AgentModel {
	roots := liveConfigRoots("")
	if s.models.roots != nil {
		roots = s.models.roots("")
	}
	models, _ := s.agentModels(agent, roots, false, false)
	return models
}

func (s *Service) cachedListedModels(wsl, fingerprint, name string, args ...string) []AgentModel {
	if s == nil {
		return nil
	}
	key := listCacheKey(wslListKey(wsl, strings.Join(append([]string{name}, args...), " ")), fingerprint)
	m := &s.models
	m.mu.Lock()
	s.loadModelsDiskCacheLocked()
	entry := m.cached[key]
	m.mu.Unlock()
	if entry.fingerprint != fingerprint {
		return nil
	}
	return entry.models
}

func (s *Service) effortModels(agent string, roots AgentConfigRoots) []AgentModel {
	switch agent {
	case "claude":
		return ClaudeModels(roots, nil)
	case "codex":
		if s != nil && s.models.codexCatalog != nil {
			if b, err := os.ReadFile(s.models.codexCatalog()); err == nil {
				return CodexCatalogModels(b)
			}
			return nil
		}
		for _, path := range CodexCatalogPaths(roots) {
			if b, err := os.ReadFile(path); err == nil {
				return CodexCatalogModels(b)
			}
		}
		return nil
	case "pi":
		return EnrichPiModelEfforts(s.cachedListedModels(roots.Wsl, "", "pi", "--list-models"), roots)
	case "omp":
		return s.cachedListedModels(roots.Wsl, "", "omp", "models", "--json")
	case "agy":
		return s.cachedListedModels(roots.Wsl, agyTokenFingerprint(roots), "agy", "models")
	case "opencode":
		return s.cachedListedModels(roots.Wsl, "", "opencode", opencodeListArgs(roots)...)
	case "codebuddy":
		return s.cachedListedModels(roots.Wsl, "", "codebuddy", "--help")
	case "dim":
		return dimModelsOf(roots)
	case "grok":
		catPath := grokCatalogPath(roots)
		cfgPath := grokConfigPath(roots)
		if s != nil && s.models.grokCatalog != nil {
			catPath = s.models.grokCatalog()
			cfgPath = filepath.Join(filepath.Dir(catPath), "config.toml")
		}
		if s != nil && s.models.grokConfig != nil {
			cfgPath = s.models.grokConfig()
		}
		var catalog []AgentModel
		if b, err := os.ReadFile(catPath); err == nil {
			catalog = GrokCatalogModels(b)
		}
		if b, err := os.ReadFile(cfgPath); err == nil {
			return GrokConfigModels(catalog, string(b))
		}
		return catalog
	}
	return nil
}

func findAgentModel(list []AgentModel, id string) *AgentModel {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	for i := range list {
		if strings.EqualFold(list[i].ID, id) {
			return &list[i]
		}
	}
	return nil
}

func modelFromArgs(args []string) string {
	for i, a := range args {
		if (a == "--model" || a == "-m") && i+1 < len(args) {
			return strings.TrimSpace(args[i+1])
		}
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			return strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(a, "-m="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func hasEffortArg(args []string) bool {
	for i, a := range args {
		if a == "--effort" || strings.HasPrefix(a, "--effort=") ||
			a == "--thinking" || strings.HasPrefix(a, "--thinking=") ||
			a == "--reasoning-effort" || strings.HasPrefix(a, "--reasoning-effort=") ||
			strings.HasPrefix(a, "model_reasoning_effort=") {
			return true
		}
		if a == "-c" && i+1 < len(args) && strings.HasPrefix(args[i+1], "model_reasoning_effort=") {
			return true
		}
	}
	return false
}

// ModelEfforts is the levels agent's catalog gives model, or the model agent
// starts on in cwd when model is "": nil when the catalog doesn't say.
func (s *Service) ModelEfforts(agent, cwd, model string) []string {
	roots := s.modelRoots(cwd)
	list := s.effortModels(agent, roots)
	if model == "" {
		model = AgentCurrentWithModels(agent, roots, list).Model
	}
	if m := findAgentModel(list, model); m != nil && m.HasEfforts {
		return m.Efforts
	}
	return nil
}

// effortLaunchArgs resolves CLI flags for reasoningEffort on agent (with
// optional model from args and cwd), validating against the resolved agent's
// and known model's supported effort levels so an unsupported level is omitted.
func (s *Service) effortLaunchArgs(agent, cwd, effort string, args []string) []string {
	if agent == "" {
		agent = "claude"
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" || hasEffortArg(args) {
		return nil
	}
	spec, ok := agentLaunches[agent]
	if agent != "opencode" && (!ok || len(spec.effort) == 0) {
		return nil
	}
	roots := s.modelRoots(cwd)
	list := s.effortModels(agent, roots)
	if agent == "opencode" {
		if spec, ok = opencodeLaunch(list); !ok || len(spec.effort) == 0 {
			return nil
		}
	}
	targetModel := modelFromArgs(args)
	if targetModel == "" {
		targetModel = AgentCurrentWithModels(agent, roots, list).Model
	}
	allowed := spec.efforts
	if targetModel != "" {
		if m := findAgentModel(list, targetModel); m != nil && m.HasEfforts {
			allowed = m.Efforts
		} else if agent == "pi" {
			enriched := EnrichPiModelEfforts([]AgentModel{{ID: targetModel}}, roots)
			if len(enriched) == 1 && enriched[0].HasEfforts {
				allowed = enriched[0].Efforts
			}
		}
	}
	if !slices.Contains(allowed, effort) {
		return nil
	}
	out := make([]string, len(spec.effort))
	for i, tpl := range spec.effort {
		out[i] = strings.ReplaceAll(tpl, "{effort}", effort)
	}
	return out
}

// agentLaunchJS is agentLaunch(): the route's answer, the models with the
// levels the agent takes and the arguments that start it on them; an agent
// with no launch can't be started on a pick.
func (s *Service) agentLaunchJS(agent, cwd, account string, fast, refresh bool) *jsonx.Object {
	roots := s.modelRoots(cwd)
	// Resolve only registered IDs on this host. A WSL workspace uses the
	// distro's own configuration, never a host-side account directory.
	if agent == "codex" && account != "" && roots.Wsl == "" && s.Runtime != nil {
		if x, ok := s.Runtime.Accounts.Get(account); ok && x.Agent == agent && x.Dir != "" {
			env := map[string]string{}
			maps.Copy(env, roots.Env)
			env["CODEX_HOME"] = x.Dir
			roots.Env = env
		}
	}
	list, loading := s.agentModels(agent, roots, fast, refresh)
	var problem *jsonx.Object
	if len(list) == 0 && !loading {
		problem = s.listProblem(agent, roots).JS()
	}
	models := make([]any, 0, len(list))
	for _, m := range list {
		models = append(models, m.JS())
	}
	cur := AgentCurrentWithModels(agent, roots, list).JS()
	l, ok := agentLaunches[agent]
	if agent == "opencode" {
		l, ok = opencodeLaunch(list)
	}
	if !ok {
		out := obj("models", models, "efforts", []any{})
		if cur != nil {
			out.Set("current", cur)
		}
		if loading {
			out.Set("loading", true)
		}
		if problem != nil {
			out.Set("problem", problem)
		}
		return out
	}
	launch := jsonx.NewObject()
	if l.model != nil {
		launch.Set("model", anyStrings(l.model))
	}
	if l.effort != nil {
		launch.Set("effort", anyStrings(l.effort))
	}
	out := obj("models", models, "efforts", anyStrings(l.efforts), "launch", launch)
	if agent == "opencode" && roots.Wsl == "" && opencodeSwitches(list) {
		out.Set("switch", true) // a running chat's can be changed too; older servers can't, nor can one inside WSL
	}
	if agent == "dim" && len(list) > 0 {
		out.Set("switch", true) // dimPrompt
	}
	if cur != nil {
		out.Set("current", cur)
	}
	if loading {
		out.Set("loading", true)
	}
	if problem != nil {
		out.Set("problem", problem)
	}
	return out
}

// agentModelsRoute is GET /api/herdr/models?agent=: the models an agent
// can start on here (the default agent's without one).
func (s *Service) agentModelsRoute(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, ok := paneQuery(r)
	if !ok {
		return httpx.ErrDefer
	}
	agent := q["agent"]
	if agent == "" {
		agent = s.defaultAgent(r.Context())
	}
	// `current` reads the chat's folder (cwd=, absolute) for its project
	// settings; one inside WSL has the distro's agent.
	fast := q["fast"] == "1" || q["fast"] == "true"
	refresh := q["refresh"] == "1" || q["refresh"] == "true"
	out := s.agentLaunchJS(agent, q["cwd"], q["account"], fast, refresh)
	if s.DB != nil && SupportsPermissionMode(agent) {
		if s.skipPermissions(r.Context()) {
			out.Set("defaultPermissionMode", PermissionModeBypass)
		} else {
			out.Set("defaultPermissionMode", PermissionModeAsk)
		}
	}
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}
