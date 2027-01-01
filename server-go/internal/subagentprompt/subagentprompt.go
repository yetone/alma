// Package subagentprompt builds a Task subagent's system prompt in Go
// (electron/tools/agentExecutor.ts executeAgent): the subagent type's
// prompt, the <environment> note, the managed agent profile and catalog
// blocks, and <available_skills> for a skill-capable type.
//
// go-bridge(subagent prompt): Node still builds its own string and sends it
// as the run's systemPrompt, with the inputs (systemPromptInput). Go builds
// the same text from them and its own state (settings `agents`, the skills
// cache); a case it does not reproduce exactly (a Windows shell Go cannot
// tell, a remote or
// unregistered-host workspace, a skills cache that differs from Node's, a
// value the TS code would print oddly) returns ErrNode and Node's string is
// used. ALMA_NODE_SUBAGENT_PROMPT=1 keeps Node's string.
package subagentprompt

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/yetone/alma/server-go/internal/fileagents"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/winshell"
)

// KillEnv set to 1 keeps Node's string.
const KillEnv = "ALMA_NODE_SUBAGENT_PROMPT"

// Enabled reports whether Go builds the prompt (the kill switch is off).
func Enabled() bool { return os.Getenv(KillEnv) != "1" }

// ErrNode: Node's string is the one to use.
var ErrNode = errors.New("subagentprompt: node")

// subagent_prompts.json is generated from agentExecutor.ts by
// scripts/gen-subagent-prompts.sh (TestPromptsMatchTS checks it).
//
//go:embed subagent_prompts.json
var promptsJSON []byte

var table = func() struct {
	Prompts  map[string]string   `json:"prompts"`
	ToolSets map[string][]string `json:"toolSets"`
} {
	var t struct {
		Prompts  map[string]string   `json:"prompts"`
		ToolSets map[string][]string `json:"toolSets"`
	}
	if err := json.Unmarshal(promptsJSON, &t); err != nil {
		panic("subagentprompt: subagent_prompts.json: " + err.Error())
	}
	return t
}()

// TypePrompt is SUBAGENT_SYSTEM_PROMPTS[subagentType] for a known type.
// ToolSet is SUBAGENT_TOOL_SETS[subagentType] (agentExecutor.ts).
func ToolSet(subagentType string) ([]string, bool) {
	t, ok := table.ToolSets[subagentType]
	return t, ok
}

// ToolSetTypes is Object.keys(SUBAGENT_TOOL_SETS), sorted.
func ToolSetTypes() []string {
	out := make([]string, 0, len(table.ToolSets))
	for k := range table.ToolSets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TypePrompt(subagentType string) (string, bool) {
	p, ok := table.Prompts[subagentType]
	return p, ok
}

// Input is what Node sends (GoSubagentRequest.systemPromptInput).
type Input struct {
	SubagentType   string `json:"subagentType"`
	AgentProfileID string `json:"agentProfileId"`
	WorkspacePath  string `json:"workspacePath"`
	// Skills is Node's skills cache at the build (skillsManager.offerSplit()).
	Skills *struct {
		Enabled   []string `json:"enabled"`
		Unoffered []string `json:"unoffered"`
	} `json:"skills"`
}

// Builder holds the Go state the prompt reads.
type Builder struct {
	DB func() *sql.DB
	// Agents is getManagedAgentsSettings() (settings.Service.ManagedAgents).
	Agents func(ctx context.Context) (*jsonx.Object, error)
	// Skills is buildSkillsContext() for Node's cache
	// (skills.Service.SubagentContext).
	Skills func(ctx context.Context, workspacePath string, enabledIDs, unofferedIDs []string) (string, error)
	// GOOS defaults to runtime.GOOS (Node's process.platform on this host).
	GOOS string
	// WinShell is getShellInfo() on Windows (G298); nil or not ok leaves
	// the prompt to Node.
	WinShell func(ctx context.Context) (winshell.Info, bool)
}

const (
	delegationNote = "\n\nWhen delegating to another managed specialist, call the Task tool with agent_id instead of only relying on a generic subagent_type."
	skillsNote     = "\n\nWhen you need extended capabilities (web search, web fetch, etc.), use the Skill tool to invoke the appropriate skill from <available_skills>. Follow skill instructions exactly."
)

// local reports whether resolveHostIdForPath(p) is null: no workspace row
// for the path, or one whose remote_host_id is NULL. More than one row (the
// first one drizzle's .get() returns is not pinned) or a failed read is
// left to Node.
func (b *Builder) local(ctx context.Context, p string) (bool, error) {
	if b.DB == nil {
		return false, ErrNode
	}
	db := b.DB()
	if db == nil {
		return false, ErrNode
	}
	rows, err := db.QueryContext(ctx, `SELECT "remote_host_id" FROM "workspaces" WHERE "path" = ?`, p)
	if err != nil {
		return false, ErrNode
	}
	defer rows.Close()
	n, remote := 0, false
	for rows.Next() {
		var h any
		if err := rows.Scan(&h); err != nil {
			return false, ErrNode
		}
		n++
		if h != nil {
			remote = true
		}
	}
	if rows.Err() != nil || n > 1 {
		return false, ErrNode
	}
	return !remote, nil
}

// environment is buildSubagentEnvironmentNote for a local workspace.
func (b *Builder) environment(ctx context.Context, workspacePath string) (string, error) {
	goos := b.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if workspacePath == "" {
		// getWorkspaceRoot()/getWorkspaceHostId() read executeAgent's
		// async context.
		return "", ErrNode
	}
	ok, err := b.local(ctx, workspacePath)
	if err != nil || !ok {
		return "", ErrNode
	}
	line := "Platform: Linux."
	switch goos {
	case "darwin":
		line = "Platform: macOS."
	case "windows":
		if b.WinShell == nil {
			return "", ErrNode
		}
		sh, ok := b.WinShell(ctx)
		if !ok {
			return "", ErrNode
		}
		line = winShellLine(sh)
	}
	return "\n\n<environment>\nWorking directory: " + workspacePath + "\n" + line + "\n</environment>", nil
}

// winShellLine is the note's win32 line for the shell Bash runs through.
func winShellLine(sh winshell.Info) string {
	if note := winshell.CustomNote(sh.Custom, sh.Type, sh.Path); note != "" {
		return "Platform: " + note
	}
	if sh.Type == "bash" {
		return "Platform: Windows. Bash runs through Git Bash (" + sh.Path + "); use POSIX syntax there. Git Bash prints drives as /c/Users/... — " +
			`file tools (Read/Edit/Write/Glob/Grep) accept that spelling as well as C:\Users\...; relative paths resolve against the working directory.`
	}
	ps := "Windows PowerShell 5.1"
	if winshell.IsPwsh(sh.Path) {
		ps = "PowerShell 7"
	}
	return "Platform: Windows. Bash runs through " + ps + " (" + sh.Path + "); use PowerShell syntax there."
}

// Build returns the system prompt executeAgent builds for in, or ErrNode.
func (b *Builder) Build(ctx context.Context, in *Input) (string, error) {
	if in == nil {
		return "", ErrNode
	}
	// An unknown type reads SUBAGENT_SYSTEM_PROMPTS[type] (Object.prototype
	// members included) before falling back: left to Node.
	base, ok := TypePrompt(in.SubagentType)
	if !ok {
		return "", ErrNode
	}
	env, err := b.environment(ctx, in.WorkspacePath)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString(base)
	sb.WriteString(env)

	if b.Agents == nil {
		return "", ErrNode
	}
	agents, err := b.Agents(ctx)
	if err != nil || agents == nil {
		return "", ErrNode
	}
	profile, catalog, err := settings.SubagentManagedPrompts(agents, in.AgentProfileID)
	if err != nil {
		return "", ErrNode
	}
	if profile == "" && in.AgentProfileID != "" {
		if custom := fileagents.Find(in.AgentProfileID, fileagents.Roots{WorkspacePath: in.WorkspacePath}); custom != nil {
			profile = fileagents.SystemPrompt(custom)
		}
	}
	if profile != "" {
		sb.WriteString("\n\n<managed_agent_profile>\n" + profile + "\n</managed_agent_profile>")
		sb.WriteString(delegationNote)
	}
	if catalog != "" {
		sb.WriteString("\n\n<managed_agent_catalog>\n" + catalog + "\n</managed_agent_catalog>")
	}

	if hasSkill(table.ToolSets[in.SubagentType]) {
		if in.Skills == nil {
			return "", ErrNode
		}
		if len(in.Skills.Enabled) > 0 {
			if b.Skills == nil {
				return "", ErrNode
			}
			ctxText, err := b.Skills(ctx, in.WorkspacePath, in.Skills.Enabled, in.Skills.Unoffered)
			if err != nil {
				return "", ErrNode
			}
			if ctxText != "" {
				sb.WriteString("\n\n<available_skills>\n" + ctxText + "\n</available_skills>")
				sb.WriteString(skillsNote)
			}
		}
	}
	return sb.String(), nil
}

func hasSkill(tools []string) bool {
	for _, t := range tools {
		if t == "Skill" {
			return true
		}
	}
	return false
}
