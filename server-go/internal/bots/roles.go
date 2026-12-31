package bots

import (
	"strings"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/fileagents"
)

// A role file is a custom subagent written as markdown (a name, a
// description, then who it is), the kind people collect in ~/.claude/agents.
// A new bot can start from one: its name, its role and its personality.

// Role is a role file a new bot can start from.
type Role struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"` // "user" | "plugin"
}

// maxRoleSoul is how much of a role file becomes the bot's personality.
const maxRoleSoul = 48 << 10

// roleRoots is where role files are looked for: the user's own folders and
// their plugins', no project's.
var roleRoots fileagents.Roots

// ListRoles is every role file a new bot can start from.
func ListRoles() []Role {
	found := fileagents.Discover(roleRoots)
	out := make([]Role, 0, len(found))
	for _, f := range found {
		out = append(out, Role{Name: f.Name, Description: f.Description, Source: f.Source})
	}
	return out
}

// fromRole fills what the caller left open from the role file it names.
func (in *CreateBotInput) fromRole() error {
	id := strings.TrimSpace(in.Role)
	if id == "" {
		return nil
	}
	f := fileagents.Find(id, roleRoots)
	if f == nil {
		return berr(404, "Role file not found: "+id)
	}
	name := f.Name
	if f.Source == "plugin" {
		if i := strings.IndexByte(name, ':'); i >= 0 {
			name = name[i+1:]
		}
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = name
	}
	if strings.TrimSpace(in.Description) == "" {
		in.Description = f.Description
	}
	if strings.TrimSpace(in.Soul) == "" {
		in.Soul = roleSoul(strings.TrimSpace(in.Name), f)
	}
	return nil
}

// roleSoul is the role file as a bot's personality: its own words under the
// bot's name, then what every bot's says about talking with people, and the
// part it grows itself.
func roleSoul(name string, f *fileagents.Def) string {
	body := clipBytes(f.Body, maxRoleSoul)
	if body == "" {
		return ""
	}
	head := ""
	if !strings.HasPrefix(body, "# ") {
		head = "# " + name + "\n\n"
	}
	return head + body + "\n\n" + strings.Join([]string{
		"## In Conversation",
		"- Match the user's language.",
		soulGroupChat,
		"",
		"## Evolved Traits",
		"",
	}, "\n")
}

// clipBytes is the start of s in at most n bytes, no character cut in half.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n])
}
