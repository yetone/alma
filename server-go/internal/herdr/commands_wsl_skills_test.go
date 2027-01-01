package herdr

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWslSkillTarget(t *testing.T) {
	for _, share := range []string{`\\wsl.localhost\Ubuntu-22.04`, `\\wsl$\Ubuntu-22.04`} {
		got := wslSkillTarget(share+`\home\u\a & b\.claude\skills`, func(ctx context.Context, args ...string) ([]byte, error) {
			if _, bounded := ctx.Deadline(); !bounded || !reflect.DeepEqual(args, []string{"-d", "Ubuntu-22.04", "-e", "readlink", "-en", "--", "/home/u/a & b/.claude/skills"}) {
				t.Fatal(args)
			}
			return []byte("/home/u/a & b/.agents/skills"), nil
		})
		if got != share+`\home\u\a & b\.agents\skills` {
			t.Fatal(got)
		}
	}
	for _, dir := range []string{`C:\repo`, `\\server\share`, `\\wsl$\--help\folder`} {
		if got := wslSkillTarget(dir, nil); got != "" {
			t.Fatal(got)
		}
	}
}

func TestProjectSkillsUnreadableLink(t *testing.T) {
	project := t.TempDir()
	link := filepath.Join(project, ".claude", "skills")
	target := filepath.Join(project, ".agents", "skills")
	file := filepath.Join(target, "build", "SKILL.md")
	write(t, file, "# Build")
	if got, _ := skillDirs(link); len(got) != 0 {
		t.Fatal(got)
	}
	got, ok := skillsIn(link, func(dir string) string {
		if dir != link {
			t.Fatal(dir)
		}
		return target
	})
	if !ok || !reflect.DeepEqual(got, []namedFile{{"build", file}}) {
		t.Fatal(got)
	}
	if direct, _ := skillsIn(target, func(string) string { t.Fatal("resolved readable folder"); return "" }); !reflect.DeepEqual(direct, got) {
		t.Fatal(direct)
	}
}
