package herdr

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/projecticon"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type iconFiles struct{}

func (iconFiles) Root(cwd string) (string, bool)  { return cwd, true }
func (iconFiles) Images(string) ([]string, error) { return nil, nil }
func (iconFiles) Read(string, string) []byte      { return nil }

func TestWorkspaceIconsRoute(t *testing.T) {
	defer func(h func(string) string) { hostDir = h }(hostDir)
	hostDir = func(string) string { return "" }
	dir, home := t.TempDir(), t.TempDir()
	snap := jobj(t, `{"workspaces":[{"workspace_id":"w1","label":"app"},{"workspace_id":"w2","label":"none"}],
		"tabs":[{"tab_id":"w1:t1","workspace_id":"w1"}],
		"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1","cwd":"/code/app"},
			{"pane_id":"w1:p2","tab_id":"w1:t1","workspace_id":"w1","cwd":"/code/app"},
			{"pane_id":"w2:p1","tab_id":"w2:t1","workspace_id":"w2","cwd":"/code/none"},
			{"pane_id":"w3:p1","tab_id":"w3:t1","workspace_id":"w3"},
			{"pane_id":"w4:p1","tab_id":"w4:t1","cwd":"/code/x"}]}`)
	r, _ := routeRuntime(t, dir, home, snap, func(int) {})
	spaces := r.PaneSpaces()
	if len(spaces) != 3 || spaces[0] != (projecticon.PaneSpace{Workspace: "w1", Cwd: "/code/app"}) || spaces[2].Workspace != "w2" {
		t.Fatal(spaces)
	}
	reg := router.New("")
	s := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	var machines []string
	s.icons.icons = &projecticon.Icons{
		Find: func(root string, _ projecticon.Files) *projecticon.Icon {
			if root == "/code/app" {
				return &projecticon.Icon{PNG: []byte("png"), File: "icon.png"}
			}
			return nil
		},
		FilesOn: func(m string) projecticon.Files { machines = append(machines, m); return iconFiles{} },
	}
	s.Register(reg)
	wantJSON(t, routetest.Obj(t, reg, "GET", "/api/herdr/workspace-icons", "", 200),
		`{"icons":{"w1":"data:image/png;base64,`+base64.StdEncoding.EncodeToString([]byte("png"))+`"},"custom":[]}`)
	if len(machines) != 1 || machines[0] != "" {
		t.Fatal(machines)
	}
	// The default: this machine read from its disk, none without hc.
	s2 := &Service{DataDir: dir, Hub: newHub().hub, Runtime: r}
	icons := s2.projectIcons()
	if _, ok := icons.FilesOn("").(projecticon.Local); !ok || icons.FilesOn("box") != nil {
		t.Fatal("filesOn")
	}
	// "all" is the desktop's All card: no workspace, kept and served the same, after a restart too.
	const dot = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	routetest.Obj(t, reg, "PUT", "/api/herdr/workspace-icons", `{"workspace":"all","image":"`+dot+`"}`, 200)
	if u, _ := (&Service{DataDir: dir}).customIconsAll().Val("all").(string); !strings.HasPrefix(u, "data:image/png;base64,") {
		t.Fatalf("all's icon after a restart: %q", u)
	}
	if got := routetest.Obj(t, reg, "GET", "/api/herdr/workspace-icons", "", 200).Val("custom").([]any); len(got) != 1 || got[0] != "all" {
		t.Fatalf("custom: %v", got)
	}
	routetest.Obj(t, reg, "PUT", "/api/herdr/workspace-icons", `{"workspace":"all","image":null}`, 200)
	if got := s.customIconsAll().Keys(); len(got) != 0 {
		t.Fatalf("after the reset: %v", got)
	}
	// Configured workspace folder wins over a pane's transient child cwd (Discord: humorce).
	snapAnchored := jobj(t, `{"workspaces":[{"workspace_id":"hc:sp1","label":"project","folder":"/code/project"}],
		"tabs":[{"tab_id":"hc:tb1","workspace_id":"hc:sp1"}],
		"panes":[{"pane_id":"hc:t1","tab_id":"hc:tb1","workspace_id":"hc:sp1","cwd":"/code/project/output"}]}`)
	rAnchored, _ := routeRuntime(t, t.TempDir(), home, snapAnchored, func(int) {})
	gotSpaces := rAnchored.PaneSpaces()
	if len(gotSpaces) != 1 || gotSpaces[0] != (projecticon.PaneSpace{Workspace: "hc:sp1", Cwd: "/code/project"}) {
		t.Fatalf("configured workspace folder: %+v", gotSpaces)
	}
	src := readNodeSource(t, "index.ts")
	for _, line := range []string{
		"app.get('/api/herdr/workspace-icons', async (_req: Request, res: Response) => {",
		"res.json({ icons: { ...(await projectIcons.forPanes(svc.paneSpaces())), ...custom }, custom: Object.keys(custom) });",
		"app.put('/api/herdr/workspace-icons', async (req: Request, res: Response) => {",
	} {
		if !strings.Contains(src, line) {
			t.Errorf("index.ts no longer has %q", line)
		}
	}
}
