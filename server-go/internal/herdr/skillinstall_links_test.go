package herdr

import (
	"os"
	"path/filepath"
	"testing"
)

// send-skill.test.ts' cases of an agent folder that is ~/.agents/skills
// through a link (X: @InkCoalW): Alma's swarm stays out of it whichever way.

type linkedHome struct {
	h, agentsSkills, agentsSwarm, claude, pi string
}

func newLinkedHome(t *testing.T) linkedHome {
	t.Helper()
	h := t.TempDir()
	for _, d := range []string{".claude", ".agents", filepath.Join(".pi", "agent")} {
		mustMkdir(t, filepath.Join(h, d))
	}
	as := filepath.Join(h, ".agents", "skills")
	return linkedHome{
		h:            h,
		agentsSkills: as,
		agentsSwarm:  filepath.Join(as, SwarmSkillName, "SKILL.md"),
		claude:       filepath.Join(h, ".claude", "skills", SwarmSkillName, "SKILL.md"),
		pi:           filepath.Join(h, ".pi", "agent", "skills", SwarmSkillName, "SKILL.md"),
	}
}

func mustMkdir(t *testing.T, d string) {
	t.Helper()
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, f, text string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(f))
	if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
}

func (l linkedHome) dirs() []string { return AgentSkillDirs(l.h, func(string) string { return "" }) }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isLink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

const swarmText = "swarm\n" + Marker + "\n"

func TestSwarmUsersOwnLinkStays(t *testing.T) {
	l := newLinkedHome(t)
	mustWrite(t, l.agentsSwarm, "my swarm\n")
	mustMkdir(t, filepath.Dir(filepath.Dir(l.claude)))
	mustLink(t, filepath.Dir(l.agentsSwarm), filepath.Dir(l.claude))
	InstallManagedSkill(SwarmSkillName, swarmText, l.dirs())
	if b, _ := os.ReadFile(l.agentsSwarm); string(b) != "my swarm\n" {
		t.Fatalf("the user's own copy changed: %q", b)
	}
	if !isLink(filepath.Dir(l.claude)) {
		t.Fatal("the user's link went")
	}
}

// agy's own skills folders (Discord: xiaoyumuxi): Alma's swarm comes in
// through a link to Claude Code's, or as the copy agy's migration made.
func TestSwarmStaysOutOfAgysOwnFolders(t *testing.T) {
	noEnv := func(string) string { return "" }
	l := newLinkedHome(t)
	shared := filepath.Join(l.h, ".gemini", "skills")
	cli := filepath.Join(l.h, ".gemini", "antigravity-cli", "skills")
	config := filepath.Join(l.h, ".gemini", "config", "skills")
	copied := filepath.Join(shared, SwarmSkillName, "SKILL.md")
	renamed := filepath.Join(cli, "swarm", "SKILL.md")
	own := filepath.Join(config, "swarm", "SKILL.md")
	mustWrite(t, copied, swarmText)
	mustWrite(t, renamed, swarmText)
	mustWrite(t, own, "the user's swarm\n")

	SyncAgentSkills(true, nil, BootSkillDirs(l.h, noEnv))
	for _, f := range []string{copied, renamed} {
		if exists(f) {
			t.Fatalf("Alma's swarm is still in agy's folder: %s", f)
		}
	}
	if !exists(own) || !exists(l.agentsSwarm) || !exists(l.claude) || exists(l.pi) {
		t.Fatalf("own %v, agents %v, Claude Code's %v, pi's %v", exists(own), exists(l.agentsSwarm), exists(l.claude), exists(l.pi))
	}
	if f := filepath.Join(shared, SendSkillName); exists(f) {
		t.Fatalf("a second copy of a skill agy has from ~/.agents/skills: %s", f)
	}
	if p := BootSkillsPending(l.h, noEnv, nil); len(p) != 0 {
		t.Fatalf("pending after the install: %v", p)
	}
}

func TestSwarmStaysOutOfAgyFolderLinkedToClaude(t *testing.T) {
	noEnv := func(string) string { return "" }
	l := newLinkedHome(t)
	claudeSkills := filepath.Join(l.h, ".claude", "skills")
	mustWrite(t, l.claude, swarmText)
	mustMkdir(t, filepath.Join(l.h, ".gemini"))
	mustLink(t, claudeSkills, filepath.Join(l.h, ".gemini", "skills"))
	for range 2 {
		SyncAgentSkills(true, nil, BootSkillDirs(l.h, noEnv))
		if exists(l.claude) {
			t.Fatal("agy still finds Alma's swarm through the link")
		}
		if !exists(filepath.Join(claudeSkills, SendSkillName, "SKILL.md")) || !exists(l.agentsSwarm) || exists(l.pi) {
			t.Fatal("the link took more than the swarm away")
		}
	}
	if p := BootSkillsPending(l.h, noEnv, nil); len(p) != 0 {
		t.Fatalf("pending after the install: %v", p)
	}
}
