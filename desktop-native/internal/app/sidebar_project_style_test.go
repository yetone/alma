package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestProjectHighlightAndIconOverride(t *testing.T) {
	a := &App{}
	ws := &api.Workspace{ID: "ws-game-1", Name: "MyRPG"}

	// Project highlight set & clear
	a.sbSetProjectHighlight(ws.ID, "emerald")
	id, _, ok := a.sbProjectHighlight(ws.ID)
	if !ok || id != "emerald" {
		t.Fatalf("expected emerald highlight, got (%q, %v)", id, ok)
	}
	a.sbSetProjectHighlight(ws.ID, "")
	if _, _, ok := a.sbProjectHighlight(ws.ID); ok {
		t.Fatalf("expected highlight cleared")
	}

	// Auto-detect game from name / files, then manual override, then back to Auto
	unityDir := t.TempDir()
	_ = os.Mkdir(filepath.Join(unityDir, "Assets"), 0o755)
	_ = os.Mkdir(filepath.Join(unityDir, "ProjectSettings"), 0o755)
	ws.Path = unityDir

	_, iconID, manual := a.sbProjectIconSVG(ws)
	if iconID != "game" || manual {
		t.Fatalf("expected auto-detected game icon, got (%q, manual=%v)", iconID, manual)
	}

	a.sbSetProjectIcon(ws.ID, "rocket")
	_, iconID, manual = a.sbProjectIconSVG(ws)
	if iconID != "rocket" || !manual {
		t.Fatalf("expected manual rocket icon, got (%q, manual=%v)", iconID, manual)
	}

	// Clear override -> returns to auto-detected game icon
	a.sbSetProjectIcon(ws.ID, "")
	_, iconID, manual = a.sbProjectIconSVG(ws)
	if iconID != "game" || manual {
		t.Fatalf("expected auto-detected game icon after clear, got (%q, manual=%v)", iconID, manual)
	}
}

func TestDetectProjectIconTypes(t *testing.T) {
	mk := func(files ...string) string {
		dir := t.TempDir()
		for _, f := range files {
			full := filepath.Join(dir, f)
			if f[len(f)-1] == '/' {
				_ = os.MkdirAll(full, 0o755)
			} else {
				_ = os.MkdirAll(filepath.Dir(full), 0o755)
				_ = os.WriteFile(full, []byte("x"), 0o644)
			}
		}
		return dir
	}

	cases := []struct {
		name  string
		dir   string
		ws    string
		want  string
	}{
		{"unity", mk("Assets/", "ProjectSettings/"), "Prototype", "game"},
		{"godot", mk("project.godot"), "Platformer", "game"},
		{"unreal", mk("Shooter.uproject"), "Shooter", "game"},
		{"game-name", mk(), "Sanam Game", "game"},
		{"web-vite", mk("vite.config.ts", "package.json"), "Portal", "web"},
		{"mobile-flutter", mk("pubspec.yaml", "lib/main.dart"), "Tracker", "mobile"},
		{"docs-obsidian", mk(".obsidian/"), "Personal", "docs"},
		{"data-prisma", mk("prisma/schema.prisma"), "Core", "data"},
		{"code-go", mk("go.mod"), "Worker", "code"},
		{"ai-name", mk("go.mod"), "alma-fork", "ai"},
		{"plain-folder", mk(), "Scratchpad", "folder"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectProjectIconUncached(tc.dir, tc.ws)
			if got != tc.want {
				t.Errorf("detectProjectIconUncached(%q, %q) = %q, want %q", tc.dir, tc.ws, got, tc.want)
			}
		})
	}
}

func TestSidebarColorFilterAndCompactToggle(t *testing.T) {
	a := &App{}
	wsID := "ws-rose"
	thDirect := &api.Thread{ID: "t-1", Title: "Direct highlight"}
	thProject := &api.Thread{ID: "t-2", Title: "Project highlight", WorkspaceID: &wsID}
	thOther := &api.Thread{ID: "t-3", Title: "Plain chat"}

	a.sbSetThreadHighlight([]string{thDirect.ID}, "rose")
	a.sbSetProjectHighlight(wsID, "rose")

	a.sb.qfColor = "rose"
	if !a.sbQuickFilterMatch(thDirect) {
		t.Fatalf("expected direct rose thread to match qfColor=rose")
	}
	if !a.sbQuickFilterMatch(thProject) {
		t.Fatalf("expected thread in rose project to match qfColor=rose")
	}
	if a.sbQuickFilterMatch(thOther) {
		t.Fatalf("expected unhighlighted thread not to match qfColor=rose")
	}

	used := a.sbUsedHighlightColors()
	if len(used) != 1 || used[0].ID != "rose" {
		t.Fatalf("expected [rose] in used highlight colors, got %+v", used)
	}

	// Compact density toggle
	was := a.sbCompact()
	a.sbToggleCompact()
	if a.sbCompact() == was {
		t.Fatalf("expected sbToggleCompact to flip compact state")
	}
	a.sbToggleCompact()
	if a.sbCompact() != was {
		t.Fatalf("expected second sbToggleCompact to restore compact state")
	}
}

