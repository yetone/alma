package turns

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// appendSubagentWorkspaceContext attaches deterministic, timestamp-free
// workspace metadata (workspace name, root path, additional sibling paths,
// project_card brief/focus, and top-level AGENTS.md summary) to a subagent's
// system prompt so subagents spawned inside a workspace thread inherit project
// context without breaking provider prompt caching.
func (r *Runner) appendSubagentWorkspaceContext(ctx context.Context, threadID, basePrompt string) string {
	if threadID == "" || r == nil || r.DB == nil || strings.Contains(basePrompt, "<workspace_context>") {
		return basePrompt
	}
	db := r.DB()
	if db == nil {
		return basePrompt
	}
	var wsName, wsPath, addRaw, cardRaw string
	err := db.QueryRowContext(
		ctx,
		`SELECT COALESCE(w.name,''), COALESCE(w.path,''), COALESCE(w.additional_paths,''), COALESCE(w.project_card,'')
		 FROM chat_threads t JOIN workspaces w ON t.workspace_id = w.id
		 WHERE t.id = ? LIMIT 1`,
		threadID,
	).Scan(&wsName, &wsPath, &addRaw, &cardRaw)
	cleanPath := filepath.ToSlash(strings.TrimRight(wsPath, `/\`))
	if err != nil || cleanPath == "" || strings.HasSuffix(cleanPath, "/workspaces/default") {
		return basePrompt
	}

	var lines []string
	if strings.TrimSpace(wsName) != "" {
		lines = append(lines, "- Workspace: "+strings.TrimSpace(wsName)+" ("+wsPath+")")
	} else {
		lines = append(lines, "- Workspace Root: "+wsPath)
	}
	if addRaw != "" {
		var sibs []string
		if json.Unmarshal([]byte(addRaw), &sibs) == nil {
			var valid []string
			for _, s := range sibs {
				if s != "" {
					if st, err := os.Stat(s); err == nil && st.IsDir() {
						valid = append(valid, s)
					}
				}
			}
			if len(valid) > 0 {
				lines = append(lines, "- Additional Paths: "+strings.Join(valid, ", "))
			}
		}
	}
	if cardRaw != "" {
		var card map[string]any
		if json.Unmarshal([]byte(cardRaw), &card) == nil {
			if b, _ := card["brief"].(string); strings.TrimSpace(b) != "" {
				lines = append(lines, "- Project Brief: "+compactWorkspaceText(b, 240))
			}
			if f, _ := card["focus"].(string); strings.TrimSpace(f) != "" {
				lines = append(lines, "- Project Focus: "+compactWorkspaceText(f, 220))
			}
		}
	}
	agentsPath := filepath.Join(wsPath, "AGENTS.md")
	if raw, err := os.ReadFile(agentsPath); err == nil && len(raw) > 0 {
		if c := compactWorkspaceText(string(raw), 260); c != "" {
			lines = append(lines, "- Repo Guidelines (AGENTS.md): "+c)
		}
	}
	if len(lines) == 0 {
		return basePrompt
	}
	return strings.TrimRight(basePrompt, "\n") + "\n\n<workspace_context>\n" + strings.Join(lines, "\n") + "\n</workspace_context>"
}

func compactWorkspaceText(s string, maxRunes int) string {
	var parts []string
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ln), "-*# "))
		if t != "" {
			parts = append(parts, t)
		}
	}
	joined := strings.Join(parts, " | ")
	r := []rune(joined)
	if len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return joined
}
