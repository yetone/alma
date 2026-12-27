package herdr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Claude Code's own /model list. It has no command that prints it, but it
// answers it to the handshake its SDK opens a session with: the aliases
// with the version each runs, and the other versions the account is offered
// (X: @liukaybee, whose /model had Sonnet 5.6 while ours had "Sonnet").
// The handshake sends no prompt and leaves no session behind.

const (
	claudeListKey     = "claude initialize"
	claudeListRequest = `{"type":"control_request","request_id":"alma-models","request":{"subtype":"initialize"}}` + "\n"
	// Each ask starts Claude Code for a moment, and its list seldom changes.
	claudeListTTL = 30 * time.Minute
	// How long an answer waits for the first list; without it, it has the
	// aliases, as it always had.
	claudeListWait = 8 * time.Second
)

// claudeListArgs start Claude Code for the handshake alone. Its hooks and
// the scripts that fetch keys or sign in to a cloud are off: they are the
// user's, some open a browser or ask for a fingerprint, and the list doesn't
// need them. No MCP server starts.
var claudeListArgs = []string{
	"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
	"--no-session-persistence", "--strict-mcp-config",
	"--settings", `{"disableAllHooks":true,"apiKeyHelper":"","awsAuthRefresh":"","awsCredentialExport":"","gcpAuthRefresh":"","otelHeadersHelper":""}`,
}

// claudeVersionRE finds the version in a Claude model's id, whatever the
// provider writes around it: claude-sonnet-5-6, claude-haiku-4-5@20251001,
// us.anthropic.claude-opus-4-6-v1:0.
var claudeVersionRE = lazyre.New(`(?i)claude-([a-z]+)-(\d+)(?:-(\d{1,2})(?:\D|$))?`)

// claudeOwnIDRE is a model's id as Anthropic writes it; a gateway's
// ("kiro/claude-opus-5-6") is another model, whatever version is in it.
var claudeOwnIDRE = lazyre.New(`(?i)^claude-[a-z]+-\d+(?:-\d{1,2})?(?:-\d{8})?(?:\[1m\])?$`)

// claudeVersionName is a Claude model's id as a name ("Sonnet 5.6"), "" for
// any other.
func claudeVersionName(id string) string {
	m := claudeVersionRE.FindStringSubmatch(id)
	if m == nil {
		return ""
	}
	name := strings.ToUpper(m[1][:1]) + strings.ToLower(m[1][1:]) + " " + m[2]
	if m[3] != "" {
		name += "." + m[3]
	}
	if strings.HasSuffix(strings.ToLower(id), "[1m]") {
		name += " (1M context)"
	}
	return name
}

// ClaudeListedModels reads the answer to the handshake: Claude Code's /model
// rows in its order, without "Default". An alias is named by the version it
// runs ("Sonnet 5.6"), or, pointed at another model, as claudeModels' are
// ("Sonnet · glm-4.6"). A row with a model's id keeps the id, also where it
// is only called "Sonnet": on Bedrock that row is Sonnet 5.5 while the alias
// runs 4.5.
func ClaudeListedModels(text string) []AgentModel {
	out := []AgentModel{}
	for line := range strings.Lines(text) {
		if !strings.Contains(line, `"control_response"`) {
			continue
		}
		var d struct {
			Type     string `json:"type"`
			Response struct {
				Response struct {
					Models []struct {
						Value         string `json:"value"`
						ResolvedModel string `json:"resolvedModel"`
						DisplayName   string `json:"displayName"`
						Disabled      bool   `json:"disabled"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &d) != nil || d.Type != "control_response" {
			continue
		}
		for _, m := range d.Response.Response.Models {
			id, name := strings.TrimSpace(m.Value), strings.TrimSpace(m.DisplayName)
			if id == "" || id == "default" || m.Disabled || strings.ContainsAny(id, " \t\r\n") {
				continue
			}
			runs := strings.TrimSpace(m.ResolvedModel)
			if runs == "" {
				runs = id
			}
			version := claudeVersionName(runs)
			if i := slices.IndexFunc(claudeModels, func(a AgentModel) bool { return a.ID == id }); i >= 0 {
				alias := claudeModels[i].Label
				family, _, _ := strings.Cut(alias, " ")
				switch {
				case strings.HasPrefix(version, family+" "):
					name = version
				case name == "" || name == alias:
					name = alias
				default:
					name = alias + " · " + name
				}
			} else if version != "" && (name == "" || slices.ContainsFunc(claudeModels, func(a AgentModel) bool { return a.Label == name })) {
				name = version
			}
			if name == id {
				name = ""
			}
			out = addClaudeModels(out, []AgentModel{{ID: id, Label: name}})
		}
	}
	return out
}

// claudeBuiltIns is Claude Code's list before the user's own settings: the
// one it gave (none: an old Claude Code, or none yet), then the aliases it
// takes and doesn't list.
func claudeBuiltIns(listed []AgentModel) []AgentModel {
	return addClaudeModels(slices.Clone(listed), claudeModels)
}

// claudeListCacheKey scopes Claude Code's initialize cache by custom config
// dir and ANTHROPIC_BASE_URL (from env, user, and managed settings, matching
// runListCommand and runWslAgent which run in home with no project settings;
// hashed so URLs or credentials are never stored in agent-models-cache.json),
// keeping claudeListKey unchanged when both are unset. Disconnecting from a
// gateway like Magpie then stops serving the gateway's stale model list when
// local claude fails to refresh.
func claudeListCacheKey(r AgentConfigRoots) string {
	home := rootsHome(r)
	defaultDir := filepath.Join(home, ".claude")
	customDir := jsonx.TrimJS(r.Env["CLAUDE_CONFIG_DIR"])
	dir := defaultDir
	if customDir != "" {
		dir = expandConfigHome(customDir, home)
	}
	managed := herdrtranscript.ManagedSettingsPath(runtime.GOOS)
	if r.Managed != nil {
		managed = *r.Managed
	}
	baseURL := strings.TrimRight(jsonx.TrimJS(r.Env["ANTHROPIC_BASE_URL"]), "/")
	for _, layer := range herdrtranscript.SettingsLayers(dir, "", managed) {
		if lo, ok := jsonx.AsObject(layer); ok {
			if e, ok := jsonx.AsObject(lo.Val("env")); ok {
				if v, ok := e.Val("ANTHROPIC_BASE_URL").(string); ok {
					baseURL = strings.TrimRight(jsonx.TrimJS(v), "/")
				}
			}
		}
	}
	if filepath.Clean(dir) == filepath.Clean(defaultDir) && baseURL == "" {
		return claudeListKey
	}
	sum := sha256.Sum256([]byte(dir + "\x00" + baseURL))
	return claudeListKey + " " + hex.EncodeToString(sum[:6])
}

// claudeListed is Claude Code's list, kept claudeListTTL and refreshed
// behind the last one, as listedModels; loading while there is none yet. A
// Claude Code that can't answer isn't asked again for piModelsTTL.
func (s *Service) claudeListed(r AgentConfigRoots, fast bool) ([]AgentModel, bool) {
	if r.Remote != "" {
		return nil, false
	}
	baseKey := claudeListCacheKey(r)
	m, key := &s.models, wslListKey(r.Wsl, baseKey)
	m.mu.Lock()
	s.loadModelsDiskCacheLocked()
	entry, now := m.cached[key], s.clock()
	failed, hasFailed := m.failed[key]
	if len(entry.models) > 0 && now.Sub(entry.at) < claudeListTTL || hasFailed && now.Sub(failed) < piModelsTTL {
		m.mu.Unlock()
		return entry.models, false
	}
	run := s.startModelsRefreshLocked(r.Wsl, baseKey, ClaudeListedModels, "claude", claudeListArgs)
	m.mu.Unlock()
	if len(entry.models) > 0 {
		return entry.models, false
	}
	if fast {
		return nil, true
	}
	select {
	case <-run.done:
		return run.models, false
	case <-time.After(claudeListWait):
		return nil, true
	}
}
