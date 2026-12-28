package herdr

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/router"
)

func TestCodexSkillListForMentions(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", home)
	write(t, filepath.Join(home, "skills/folder/SKILL.md"), "---\nname: demo[one]\ndescription: Fallback\n---\n")
	write(t, filepath.Join(home, "skills/disabled/SKILL.md"), "Disabled")
	s := &Service{PaneCwd: func(_ context.Context, pane string) (string, bool, error) {
		if pane == "p1" {
			return cwd, true, nil
		}
		return "", true, nil
	}}
	reg := router.New("")
	s.Register(reg)
	const mentions = "/api/herdr/commands?agent=codex&kind=mentions"
	get := func(target string) string {
		t.Helper()
		return strings.TrimSpace(want(t, reg, "GET", target, "", "", 200).Body.String())
	}
	s.ReadCodexSkills = func(_ context.Context, h, dir string) ([]any, error) {
		if h != home || dir != cwd {
			t.Fatalf("requested home %q, cwd %q", h, dir)
		}
		return []any{
			obj("name", "demo[one]", "enabled", true, "description", "Project", "path", "private path"),
			obj("name", "disabled", "enabled", false),
			obj("name", "demo[one]", "enabled", true, "description", "Duplicate"),
			obj("name", "tools:review", "enabled", true, "description", "Plugin"),
			obj("name", "inner", "enabled", true, "description", "Nested"),
			obj("name", "bad\nname", "enabled", true),
		}, nil
	}
	for _, target := range []string{mentions + "&pane=p1&cwd=/ignored", mentions + "&cwd=" + url.QueryEscape(cwd)} {
		if got := get(target); got != `{"commands":[`+
			`{"name":"demo[one]","description":"Project","source":"skill"},`+
			`{"name":"tools:review","description":"Plugin","source":"skill"},`+
			`{"name":"inner","description":"Nested","source":"skill"}]}` {
			t.Fatalf("%s: %s", target, got)
		}
	}
	s.ReadCodexSkills = func(context.Context, string, string) ([]any, error) { return []any{}, nil }
	if got := get(mentions + "&pane=p1"); got != `{"commands":[]}` {
		t.Fatalf("empty list repopulated from disk: %s", got)
	}
	if got := get(mentions + "&pane=hc:box/t1&cwd=" + url.QueryEscape(cwd)); !strings.Contains(got, `"name":"demo[one]"`) {
		t.Fatalf("remote pane used local Codex: %s", got)
	}
	s.ReadCodexSkills = func(context.Context, string, string) ([]any, error) {
		return nil, errors.New("unsupported method")
	}
	if got := get(mentions + "&pane=p1"); !strings.Contains(got, `"name":"demo[one]"`) {
		t.Fatalf("lost fallback skill: %s", got)
	}
}

func TestCodexMentionsUsePaneAccount(t *testing.T) {
	home := t.TempDir()
	const id = "33333333-3333-4333-8333-333333333333"
	snap := jobj(t, `{"panes":[{"pane_id":"w1:p1","agent":"codex","agent_session":{"kind":"id","value":"`+id+`"}}]}`)
	r, _ := routeRuntime(t, t.TempDir(), home, snap, func(int) {})
	r.Accounts = accountsIn(t, home)
	work, err := r.Accounts.Add("codex", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	writeAt(t, "{}\n", work.Dir, "sessions", "2026", "12", "26", "rollout-2026-12-26T10-00-00-"+id+".jsonl")
	var requested string
	s := &Service{Runtime: r, ReadCodexSkills: func(_ context.Context, h, cwd string) ([]any, error) {
		requested = h
		return nil, nil
	}}
	roots := commandRoots{home: home, cwd: t.TempDir()}
	for _, tc := range []struct{ pane, account, want string }{
		{"w1:p1", "ignored", work.Dir},
		{"", work.ID, work.Dir},
		{"", work.Dir, filepath.Join(home, ".codex")},
	} {
		requested = ""
		s.codexMentions(context.Background(), tc.pane, tc.account, roots)
		if requested != tc.want {
			t.Fatalf("pane %q, account %q: got CODEX_HOME %q, want %q", tc.pane, tc.account, requested, tc.want)
		}
	}
}

// G314: kind=mentions, codex's "$" skills (listCodexSkills), in codex's
// order with the first of a name kept; a temp home, CODEX_HOME and project.
func TestG314CodexMentions(t *testing.T) {
	home, codexHome, top := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", codexHome)
	etc := t.TempDir()
	old := etcCodexSkills
	etcCodexSkills = etc
	t.Cleanup(func() { etcCodexSkills = old })

	if err := os.MkdirAll(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(top, "pkg", "app")
	write(t, filepath.Join(proj, ".codex/skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: Ship it\n---\n")
	write(t, filepath.Join(proj, ".agents/skills/lint/SKILL.md"), "---\ndescription: Lint the code\n---\n")
	write(t, filepath.Join(proj, ".codex/skills/.hidden/SKILL.md"), "Hidden")
	write(t, filepath.Join(proj, ".codex/skills/nofile/README.md"), "No SKILL.md")
	write(t, filepath.Join(top, ".codex/skills/top/SKILL.md"), "---\nname: top-skill\ndescription: From the top\n---\n")
	write(t, filepath.Join(top, ".agents/skills/odd/SKILL.md"), "---\nname: odd name\ndescription: Odd\n---\n")
	write(t, filepath.Join(filepath.Dir(top), ".codex/skills/above/SKILL.md"), "Above the repository")
	write(t, filepath.Join(codexHome, "skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: User deploy\n---\n")
	write(t, filepath.Join(codexHome, "skills/mine/SKILL.md"), "Mine")
	write(t, filepath.Join(home, ".codex/skills/ignored/SKILL.md"), "CODEX_HOME wins")
	write(t, filepath.Join(home, ".agents/skills/shared/SKILL.md"), "Shared")
	write(t, filepath.Join(codexHome, "skills/.system/plan/SKILL.md"), "---\nname: plan\ndescription: Bundled\n---\n")
	write(t, filepath.Join(etc, "machine/SKILL.md"), "Machine")
	write(t, filepath.Join(home, ".codex/prompts/p.md"), "a prompt is no mention")

	s := &Service{PaneCwd: func(_ context.Context, pane string) (string, bool, error) {
		if pane == "p1" {
			return proj, true, nil
		}
		return "", true, nil
	}}
	reg := router.New("")
	s.Register(reg)
	get := func(target string) string {
		t.Helper()
		w := want(t, reg, "GET", target, "", "", 200)
		return strings.TrimSpace(w.Body.String())
	}
	machine := `,{"name":"machine","description":"Machine","source":"skill"}`
	if filepath.Separator == '\\' {
		machine = ""
	}
	if got := get("/api/herdr/commands?agent=codex&pane=p1&kind=mentions"); got != `{"commands":[`+
		`{"name":"deploy","description":"Ship it","source":"skill"},`+
		`{"name":"lint","description":"Lint the code","source":"skill"},`+
		`{"name":"top-skill","description":"From the top","source":"skill"},`+
		`{"name":"odd","description":"Odd","source":"skill"},`+
		`{"name":"mine","description":"Mine","source":"skill"},`+
		`{"name":"shared","description":"Shared","source":"skill"},`+
		`{"name":"plan","description":"Bundled","source":"skill"}`+machine+`]}` {
		t.Fatal(got)
	}
	// No pane: no project, the user's and the machine's only.
	if got := get("/api/herdr/commands?agent=codex&kind=mentions"); got != `{"commands":[`+
		`{"name":"deploy","description":"User deploy","source":"skill"},`+
		`{"name":"mine","description":"Mine","source":"skill"},`+
		`{"name":"shared","description":"Shared","source":"skill"},`+
		`{"name":"plan","description":"Bundled","source":"skill"}`+machine+`]}` {
		t.Fatal(got)
	}
	// Another agent's mentions: none (Claude Code's are its subagents,
	// G_ATAGENT); an unknown agent's: none.
	for _, target := range []string{"/api/herdr/commands?agent=pi&pane=p1&kind=mentions", "/api/herdr/commands?agent=x&kind=mentions"} {
		if got := get(target); got != `{"commands":[]}` {
			t.Fatalf("%s: %s", target, got)
		}
	}
	// Any other kind is the "/" list: CODEX_HOME's prompts, none.
	if got := get("/api/herdr/commands?agent=codex&kind=other"); got != `{"commands":[]}` {
		t.Fatal(got)
	}
	t.Setenv("CODEX_HOME", "")
	if got := get("/api/herdr/commands?agent=codex&kind=other"); got != `{"commands":[{"name":"prompts:p","description":"a prompt is no mention","source":"prompt"}]}` {
		t.Fatal(got)
	}
	// Without CODEX_HOME, ~/.codex is codex's home.
	if got := get("/api/herdr/commands?agent=codex&kind=mentions"); !strings.HasPrefix(got, `{"commands":[{"name":"ignored","description":"CODEX_HOME wins","source":"skill"},`) {
		t.Fatal(got)
	}
	// An array kind is Node's to word: left to it.
	if _, err := do(t, reg, "GET", "/api/herdr/commands?agent=codex&kind[a]=1", "", ""); err == nil {
		t.Fatal("kind[a] answered")
	}
}
