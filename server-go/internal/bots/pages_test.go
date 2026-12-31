package bots

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBotPagesMetaAndWorkspaceFiles(t *testing.T) {
	dir := t.TempDir()
	reg := &Registry{configDir: dir}
	bot := &BotProfile{ID: "bot_1", IsDefault: false}
	pagesDir := reg.pagesDir(bot)
	if err := os.MkdirAll(pagesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "<!-- routine: job-42 -->\n# Weekly Report\n\nAll metrics are green this week.\n"
	if err := os.WriteFile(filepath.Join(pagesDir, "weekly-report.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pagesDir, "bad..slug.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pages := reg.ListPages(bot)
	if len(pages) != 1 || pages[0].Title != "Weekly Report" || pages[0].RoutineID != "job-42" || pages[0].Excerpt != "All metrics are green this week." {
		t.Fatalf("unexpected pages: %+v", pages)
	}

	wsDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(wsDir, "summary.csv"), []byte("a,b\n1,2\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(wsDir, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(wsDir, ".git", "config"), []byte("ignored"), 0o644)
	files := listBotWorkspaceFiles(wsDir)
	if len(files) != 1 || files[0].RelPath != "summary.csv" {
		t.Fatalf("unexpected workspace files: %+v", files)
	}
}
