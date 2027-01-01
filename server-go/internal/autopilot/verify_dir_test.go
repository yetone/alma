package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerVerifiesWorktreeProject(t *testing.T) {
	for _, tc := range []struct {
		name, project, cwd string
		change             string
	}{
		{"nested project", "client apps/qipage", "", ""},
		{"explicit verify cwd", "client apps/qipage", "suite", ""},
		{"repository root", "", "", ""},
		{"missing project", "client apps/qipage", "", "missing"},
		{"missing verify cwd", "client apps/qipage", "suite", "missing"},
		{"verify cwd links to original", "client apps/qipage", "suite", "original"},
		{"verify cwd links inside project", "client apps/qipage", "suite", "local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := initTestRepo(t)
			project := filepath.Join(repo, tc.project)
			writeManifest := func(dir, body string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeManifest(filepath.Join(project, tc.cwd), `{"name":"original"}`)
			if _, err := gitRun(ctx, repo, "add", "."); err != nil {
				t.Fatal(err)
			}
			if _, err := gitRun(ctx, repo, "commit", "-m", "add project"); err != nil {
				t.Fatal(err)
			}

			mgr := NewManager(t.TempDir(), &fakeRunner{repo: repo}, nil)
			_, err := mgr.StartRun(ctx, StartInput{
				BoardID: "b", CardID: "c", RepoRoot: project,
				Verify: VerifySpec{Command: "git rev-parse --show-prefix && git grep -h . -- package.json", Cwd: tc.cwd},
			})
			if err != nil {
				t.Fatal(err)
			}
			mgr.Wait()
			detail, err := mgr.GetRun("c", "", 1)
			if err != nil || detail == nil || detail.Run.Tracks[0].WorktreePath == "" {
				t.Fatalf("provision track: %+v, %v", detail, err)
			}
			wt := detail.Run.Tracks[0].WorktreePath
			workDir := filepath.Join(wt, tc.project, tc.cwd)
			wantDir := filepath.Join(tc.project, tc.cwd)
			if tc.change != "" {
				if err := os.Rename(workDir, filepath.Join(wt, "moved")); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.change {
			case "missing":
				// A successful command here would silently accept the wrong project.
				writeManifest(wt, `{"name":"wrong-root"}`)
			case "original", "local":
				target := filepath.Join(project, tc.cwd)
				if tc.change == "local" {
					wantDir = filepath.Join(tc.project, "tests")
					target = filepath.Join(wt, wantDir)
					writeManifest(target, `{"name":"track"}`)
				}
				if err := os.Symlink(target, workDir); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			default:
				writeManifest(workDir, `{"name":"track"}`)
			}

			att, err := mgr.CheckNow(ctx, "c", "t1", "", "")
			if err != nil || att == nil || att.ArchiveRef == "" {
				t.Fatalf("checkpoint: %+v, %v", att, err)
			}
			if tc.change == "missing" || tc.change == "original" {
				if att.Status != "crash" || !strings.Contains(att.Reason, filepath.Base(workDir)) {
					t.Fatalf("expected invalid verify directory to prevent launch: %+v", att)
				}
				return
			}
			want := `{"name":"track"}`
			if wantDir != "" {
				want = filepath.ToSlash(wantDir) + "/\n" + want
			}
			if att.Status != "kept" || att.LogTail != want {
				t.Fatalf("want kept with %q, got %+v", want, att)
			}
		})
	}
}

func TestCheckNowWithoutWorktree(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	project := filepath.Join(repo, "app")
	suite := filepath.Join(project, "suite")
	if err := os.MkdirAll(suite, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suite, "score.txt"), []byte("42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, err := HeadCommit(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(t.TempDir(), nil, nil)
	mgr.runs["c"] = &RunState{
		BoardID: "b", CardID: "c", RepoRoot: project, BaselineCommit: base,
		Verify: VerifySpec{Command: "git grep -h . -- score.txt", Cwd: "suite"},
		Tracks: []*TrackState{{ID: "t1"}},
	}
	att, err := mgr.CheckNow(ctx, "c", "t1", "", "")
	if err != nil || att == nil || att.Status != "kept" || att.LogTail != "42" {
		t.Fatalf("expected original project score 42: %+v, %v", att, err)
	}
}

func TestResolveTrackProjectDir(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wt, err := CreateTrackWorktree(ctx, repo, filepath.Join(t.TempDir(), "track"), "track", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(repo, "app")
	selected := filepath.Join(wt, "app")
	other := filepath.Join(wt, "other")
	for _, dir := range []string{project, selected, other} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{project, selected} {
		if got, err := resolveTrackProjectDir(ctx, project, dir); err != nil || got != dir {
			t.Errorf("expected to keep selected folder %q, got %q, %v", dir, got, err)
		}
	}
	if got, err := resolveTrackProjectDir(ctx, project, other); err == nil {
		t.Errorf("accepted a different track project: %q", got)
	}
	if got, err := resolveTrackProjectDir(ctx, filepath.Join(repo, "gone"), wt); err == nil {
		t.Errorf("used %q after losing the original project", got)
	}
	t.Run("project replaced by link to original", func(t *testing.T) {
		if err := os.Remove(selected); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(project, selected); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		for _, dir := range []string{wt, selected} {
			if got, err := resolveTrackProjectDir(ctx, project, dir); err == nil {
				t.Errorf("followed a replacement link to the original: %q", got)
			}
		}
	})
}
