package subagentprompt

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/settings"
)

// tsLiteral cuts the object literal after head out of the TS source.
func tsLiteral(t *testing.T, src, head string) string {
	t.Helper()
	i := strings.Index(src, head)
	if i < 0 {
		t.Fatalf("%s not found in agentExecutor.ts", head)
	}
	body := src[i+len(head):]
	end := strings.Index(body, "\n};\n")
	if end < 0 {
		t.Fatalf("%s: no end", head)
	}
	return strings.TrimSpace(body[:end+2])
}

// tsKey reads `'a-b':` or `Ident:` at s.
func tsKey(t *testing.T, s string) (string, string) {
	t.Helper()
	s = strings.TrimLeft(s, " \t\n,")
	var key string
	if strings.HasPrefix(s, "'") {
		j := strings.Index(s[1:], "'")
		key, s = s[1:1+j], s[2+j:]
	} else {
		j := strings.Index(s, ":")
		key, s = strings.TrimSpace(s[:j]), s[j:]
	}
	s = strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(s, ":") {
		t.Fatalf("key %q: no colon", key)
	}
	return key, strings.TrimLeft(s[1:], " \t\n")
}

// TestPromptsMatchTS: subagent_prompts.json is SUBAGENT_SYSTEM_PROMPTS and
// SUBAGENT_TOOL_SETS as agentExecutor.ts has them (regenerate with
// scripts/gen-subagent-prompts.sh).
func TestPromptsMatchTS(t *testing.T) {
	raw, err := os.ReadFile("../../../electron/tools/agentExecutor.ts")
	if err != nil {
		t.Skipf("no TS source: %v", err)
	}
	src := string(raw)

	prompts := map[string]string{}
	s := tsLiteral(t, src, "const SUBAGENT_SYSTEM_PROMPTS: Record<SubagentType, string> = ")
	s = strings.TrimPrefix(s, "{")
	for {
		s = strings.TrimLeft(s, " \t\n,")
		if strings.HasPrefix(s, "}") {
			break
		}
		var key string
		key, s = tsKey(t, s)
		if !strings.HasPrefix(s, "`") {
			t.Fatalf("%s: not a template literal", key)
		}
		var b strings.Builder
		i := 1
		for ; i < len(s); i++ {
			c := s[i]
			if c == '`' {
				break
			}
			if c == '$' && i+1 < len(s) && s[i+1] == '{' {
				t.Fatalf("%s: a ${} substitution (extend the generator and this test)", key)
			}
			if c == '\\' {
				i++
				switch s[i] {
				case '`', '\\', '$':
					b.WriteByte(s[i])
				case 'n':
					b.WriteByte('\n')
				default:
					t.Fatalf("%s: escape \\%c", key, s[i])
				}
				continue
			}
			b.WriteByte(c)
		}
		prompts[key] = b.String()
		s = s[i+1:]
	}
	if !reflect.DeepEqual(prompts, table.Prompts) {
		for k, v := range prompts {
			if table.Prompts[k] != v {
				t.Errorf("%s differs from agentExecutor.ts", k)
			}
		}
		t.Fatalf("subagent_prompts.json is stale (%d TS prompts, %d embedded): run sh server-go/scripts/gen-subagent-prompts.sh", len(prompts), len(table.Prompts))
	}

	sets := map[string][]string{}
	s = tsLiteral(t, src, "const SUBAGENT_TOOL_SETS: Record<SubagentType, (keyof typeof builtInTools)[]> = ")
	s = strings.TrimPrefix(s, "{")
	for {
		s = strings.TrimLeft(s, " \t\n,")
		if strings.HasPrefix(s, "}") {
			break
		}
		var key string
		key, s = tsKey(t, s)
		end := strings.Index(s, "]")
		list := []string{} // the advisor's is empty
		for _, e := range strings.Split(strings.Trim(s[:end], "[ "), ",") {
			if e = strings.Trim(strings.TrimSpace(e), "'"); e != "" {
				list = append(list, e)
			}
		}
		sets[key] = list
		s = s[end+1:]
	}
	if !reflect.DeepEqual(sets, table.ToolSets) {
		t.Fatalf("tool sets are stale:\n ts %v\ngot %v", sets, table.ToolSets)
	}
	if len(prompts) != 8 || len(sets) != 8 {
		t.Fatalf("%d prompts, %d tool sets", len(prompts), len(sets))
	}
}

const schema = `CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE workspaces (id TEXT PRIMARY KEY, path TEXT NOT NULL, remote_host_id TEXT)`

type fixture struct {
	db       *sql.DB
	b        *Builder
	skillsIn [][]string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{db: routetest.DB(t, schema)}
	st := &settings.Service{DB: func() *sql.DB { return f.db }}
	f.b = &Builder{DB: func() *sql.DB { return f.db }, Agents: st.ManagedAgents, GOOS: "darwin",
		Skills: func(_ context.Context, ws string, enabled, unoffered []string) (string, error) {
			f.skillsIn = append(f.skillsIn, append([]string{ws}, append(enabled, unoffered...)...))
			if len(enabled) > 0 && enabled[0] == "unknown" {
				return "", errors.New("cache differs")
			}
			return "- \"alpha\": Does alpha\n- \"beta\": Does beta", nil
		}}
	return f
}

func input(typ, agent, ws string, enabled ...string) *Input {
	in := &Input{SubagentType: typ, AgentProfileID: agent, WorkspacePath: ws}
	in.Skills = &struct {
		Enabled   []string `json:"enabled"`
		Unoffered []string `json:"unoffered"`
	}{Enabled: enabled, Unoffered: []string{}}
	return in
}

func managed(t *testing.T, f *fixture, agent string) (string, string) {
	t.Helper()
	n, err := f.b.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p, c, err := settings.SubagentManagedPrompts(n, agent)
	if err != nil {
		t.Fatal(err)
	}
	return p, c
}

func TestBuild(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, catalog := managed(t, f, "")
	env := "\n\n<environment>\nWorking directory: /work/proj\nPlatform: macOS.\n</environment>"
	skills := "\n\n<available_skills>\n- \"alpha\": Does alpha\n- \"beta\": Does beta\n</available_skills>" +
		"\n\nWhen you need extended capabilities (web search, web fetch, etc.), use the Skill tool to invoke the appropriate skill from <available_skills>. Follow skill instructions exactly."

	got, err := f.b.Build(ctx, input("general-purpose", "", "/work/proj", "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	want := table.Prompts["general-purpose"] + env + "\n\n<managed_agent_catalog>\n" + catalog + "\n</managed_agent_catalog>" + skills
	if got != want {
		t.Fatalf("general-purpose:\n got %q\nwant %q", got, want)
	}
	if !strings.HasPrefix(got, "You are a general-purpose agent for researching complex questions") {
		t.Fatalf("type prompt: %q", got[:80])
	}

	// A managed agent: its profile, the delegation sentence, the catalog
	// marking it; alma-operator has no Skill tool, so no skills block.
	profile, catalog := managed(t, f, "operator")
	got, err = f.b.Build(ctx, input("alma-operator", "operator", "/work/proj", "a"))
	if err != nil {
		t.Fatal(err)
	}
	want = table.Prompts["alma-operator"] + env +
		"\n\n<managed_agent_profile>\n" + profile + "\n</managed_agent_profile>" +
		"\n\nWhen delegating to another managed specialist, call the Task tool with agent_id instead of only relying on a generic subagent_type." +
		"\n\n<managed_agent_catalog>\n" + catalog + "\n</managed_agent_catalog>"
	if got != want || !strings.Contains(catalog, "- operator: Operator (this is you)") {
		t.Fatalf("operator:\n got %q\nwant %q", got, want)
	}

	// Agents off, Linux, Node's skills cache empty: the bare prompt.
	f.db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', '{"agents":{"enabled":false}}')`)
	f.b.GOOS = "linux"
	got, err = f.b.Build(ctx, input("Explore", "developer", "/work/proj"))
	want = table.Prompts["Explore"] + "\n\n<environment>\nWorking directory: /work/proj\nPlatform: Linux.\n</environment>"
	if err != nil || got != want {
		t.Fatalf("agents off: %v\n got %q\nwant %q", err, got, want)
	}
	if len(f.skillsIn) != 1 || strings.Join(f.skillsIn[0], ",") != "/work/proj,a,b" {
		t.Fatalf("skills calls %v", f.skillsIn)
	}

	// A local workspace row (remote_host_id NULL) is local.
	f.db.Exec(`INSERT INTO workspaces VALUES ('w1', '/work/proj', NULL)`)
	if _, err := f.b.Build(ctx, input("Plan", "", "/work/proj")); err != nil {
		t.Fatalf("local row: %v", err)
	}
}

func TestBuildNode(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.db.Exec(`INSERT INTO workspaces VALUES ('w1', '/remote/proj', 'host-1'), ('w2', '/twice', NULL), ('w3', '/twice', NULL), ('w4', '/blank-host', '')`)
	cases := map[string]*Input{
		"unknown type":      input("constructor", "", "/work/proj"),
		"no workspace":      input("general-purpose", "", ""),
		"remote workspace":  input("general-purpose", "", "/remote/proj"),
		"empty host id":     input("general-purpose", "", "/blank-host"),
		"two rows":          input("general-purpose", "", "/twice"),
		"skills mismatch":   input("general-purpose", "", "/work/proj", "unknown"),
		"no skills input":   {SubagentType: "coder", WorkspacePath: "/work/proj"},
		"nil input":         nil,
		"stored not object": input("Plan", "", "/work/proj"),
	}
	for name, in := range cases {
		if name == "stored not object" {
			continue
		}
		if _, err := f.b.Build(ctx, in); err != ErrNode {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A settings row that does not parse (Node: defaults after a warning).
	f.db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', '{')`)
	if _, err := f.b.Build(ctx, cases["stored not object"]); err != ErrNode {
		t.Errorf("bad settings row: %v", err)
	}
	f.db.Exec(`DELETE FROM app_settings`)
	f.b.GOOS = "windows"
	if _, err := f.b.Build(ctx, input("Plan", "", "/work/proj")); err != ErrNode {
		t.Errorf("windows: %v", err)
	}
}

func TestBuildFileSubagentPrompt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".alma", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".alma", "agents", "auditor.md"),
		[]byte("---\nname: sec-auditor\ndescription: Audits auth\n---\nCheck every token carefully.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := setup(t)
	got, err := f.b.Build(context.Background(), input("general-purpose", "sec-auditor", ws))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<managed_agent_profile>`,
		`You are operating as custom subagent "sec-auditor".`,
		`Summary: Audits auth`,
		`Check every token carefully.`,
		`</managed_agent_profile>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Build missing %q in:\n%s", want, got)
		}
	}
}
