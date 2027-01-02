package app

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// TestHdsRowHoverActions: a hovered chat row offers Archive and Delete in
// its time's place, as Alma's thread rows do (Discord: xiaoyumuxi); Delete
// asks first and does not open the chat. A working row keeps its spinner,
// and a herdr too old to archive shows neither. Shots go to $HDS_SHOTS.
func TestHdsRowHoverActions(t *testing.T) {
	p := theme.Light()
	now := time.Now().UnixMilli()
	tab := herdr.Tab{ID: "t1", WorkspaceID: "w", Number: 1, Label: "提交这个优化"}
	pane := herdr.Pane{ID: "p1", TabID: "t1", Agent: "claude", SessionID: "s1", AgentStatus: herdr.StatusIdle}
	cv := herdr.Conversation{Tab: tab, Pane: pane, Title: "提交这个优化", Key: "t1", Time: now - 5*60*1000}
	sel := hdsSel{Host: &herdr.Host{ID: "h"}, State: herdr.State{CanArchive: true, Snapshot: herdr.Snapshot{Tabs: []herdr.Tab{tab}, Panes: []herdr.Pane{pane}}}}

	run := func(sel hdsSel, cv herdr.Conversation, shot string) (*App, *ui.Tester) {
		a := &App{ctx: context.Background()}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().FillHeight().Padding(8, 8).Background(p.Background).Children(func() {
				a.hdsRow(c, p, sel, cv, "", false, false, false, now)
			})
		}, 280, 60)
		tt.Frame()
		tt.Move(120, 24)
		for i := 0; i < 20; i++ {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
		}
		if dir := os.Getenv("HDS_SHOTS"); dir != "" {
			var buf bytes.Buffer
			_ = png.Encode(&buf, tt.Image())
			_ = os.WriteFile(dir+"/"+shot+".png", buf.Bytes(), 0o644)
		}
		return a, tt
	}

	a, tt := run(sel, cv, "row-hover")
	if _, ok := tt.Find("Archive"); !ok {
		t.Fatal("a hovered row offers Archive")
	}
	if err := tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.hds.pending == nil || a.hds.pending.kind != "deleteChat" || a.hds.pending.pane.ID != "p1" {
		t.Fatalf("Delete asks first, got %+v", a.hds.pending)
	}
	if a.hds.shownPane != "" {
		t.Fatal("Delete opened the chat under it")
	}

	working := cv
	working.Pane.AgentStatus = herdr.StatusWorking
	if _, tt := run(sel, working, "row-hover-working"); tt.FindAll("Delete") != nil {
		t.Fatal("a working row keeps its spinner")
	}

	old := sel
	old.State.CanArchive = false
	if _, tt := run(old, cv, "row-hover-old"); tt.FindAll("Delete") != nil || tt.FindAll("Archive") != nil {
		t.Fatal("a herdr that can't archive shows no buttons")
	}
}

// A waiting chat offers Later and Done under the pointer, so one the user
// has decided against needn't be answered to leave the list (GitHub #1230).
// A chat under another keeps its mark, and a Done one goes back.
func TestHdsWaitingRowHoverActions(t *testing.T) {
	now := time.Now().UnixMilli()
	tab := herdr.Tab{ID: "t1", WorkspaceID: "w", Number: 1, Label: "提交这个优化"}
	pane := herdr.Pane{ID: "p1", TabID: "t1", Agent: "agy", SessionID: "s1", AgentStatus: herdr.StatusBlocked}
	cv := herdr.Conversation{Tab: tab, Pane: pane, Title: tab.Label, Key: "t1", Time: now - 5*60*1000}
	under := cv
	under.Under = "t9"
	for _, tc := range []struct {
		name string
		cv   herdr.Conversation
		done bool // drawn in the Done section
		want []string
	}{
		{"waiting", cv, false, []string{"Later", "Done"}},
		{"under", under, false, nil},
		{"put-away", cv, true, []string{"Back to list"}},
	} {
		for _, dark := range []bool{false, true} {
			p, look := theme.Light(), "light"
			if dark {
				p, look = theme.Dark(), "dark"
			}
			sel := hdsSel{Host: &herdr.Host{ID: "h"}, State: herdr.State{CanArchive: true, DoneTabs: map[string]int64{}, Snapshot: herdr.Snapshot{Tabs: []herdr.Tab{tab}, Panes: []herdr.Pane{pane}}}}
			if tc.done {
				sel.State.DoneTabs["t1"] = now
			}
			a := &App{ctx: context.Background()}
			tt := ui.NewTester(func(c *ui.Context) {
				a.hds.doneRows = tc.done
				ui.Column(c).FillWidth().FillHeight().Padding(8, 8).Background(p.Background).Children(func() {
					a.hdsRow(c, p, sel, tc.cv, "", false, false, false, now)
				})
			}, 280, 60)
			tt.SetDark(dark)
			tt.Frame()
			tt.Move(120, 24)
			for i := 0; i < 20; i++ {
				tt.Frame()
				tt.Advance(16 * time.Millisecond)
			}
			if dir := os.Getenv("HDS_SHOTS"); dir != "" {
				var buf bytes.Buffer
				_ = png.Encode(&buf, tt.Image())
				_ = os.WriteFile(dir+"/waiting-row-"+tc.name+"-"+look+".png", buf.Bytes(), 0o644)
			}
			var got []string
			for _, l := range []string{"Later", "Done", "Back to list", "Archive", "Delete"} {
				if _, ok := tt.Find(l); ok {
					got = append(got, l)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: buttons %v, want %v", tc.name, got, tc.want)
			}
		}
	}
}

// A chat on a computer added over SSH is archived and deleted, the agent's
// own record with it, by that computer's Alma, so its row and the question
// offer what a chat here does. Without an Alma there it can only be closed
// (X: @4swYgvF1v935664): Delete alone, and no box for the record. Shots go
// to $HDS_SHOTS.
func TestHdsRemoteChatActions(t *testing.T) {
	p := theme.Light()
	now := time.Now().UnixMilli()
	tab := herdr.Tab{ID: "hc:tb1", WorkspaceID: "hc:sp1", Number: 1, Label: "Fix the login"}
	pane := herdr.Pane{ID: "hc:mini/t1", WorkspaceID: "hc:sp1", TabID: "hc:tb1", Agent: "claude", SessionID: "s1", AgentStatus: herdr.StatusIdle}
	cv := herdr.Conversation{Tab: tab, Pane: pane, Title: tab.Label, Key: tab.ID, Time: now - 5*60*1000}
	for _, tc := range []struct {
		name, machine string
		none          bool
	}{{"here", "", false}, {"mini", "mini", false}, {"mini, no Alma", "mini", true}} {
		machine, want := tc.name, !tc.none
		sel := hdsSel{Host: &herdr.Host{ID: "h"}, State: herdr.State{CanArchive: true, Snapshot: herdr.Snapshot{
			Workspaces: []herdr.Workspace{{ID: "hc:sp1", Label: "api", Machine: tc.machine}}, Tabs: []herdr.Tab{tab}, Panes: []herdr.Pane{pane}}}}
		a := &App{ctx: context.Background()}
		t.Cleanup(func() { artStatesMu.Lock(); delete(artHdStates, a); artStatesMu.Unlock() })
		if tc.none {
			a.artSFor(true).hdAlmas = map[string]*hdFarSeen{"h/mini": {none: true, at: time.Now()}}
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().FillHeight().Padding(8, 8).Background(p.Background).Children(func() {
				ui.Column(c).Width(264).Children(func() { a.hdsRow(c, p, sel, cv, "", false, false, false, now) })
			})
			a.hdsDialogs(c, p, sel)
		}, 640, 420)
		frames := func() {
			for range 30 {
				tt.Frame()
				tt.Advance(16 * time.Millisecond)
			}
		}
		frames()
		tt.Move(120, 24)
		frames()
		if got := tt.FindAll("Archive") != nil; got != want {
			t.Errorf("%s: the row offers Archive: %v, want %v", machine, got, want)
		}
		if err := tt.Click("Delete"); err != nil {
			t.Fatal(err)
		}
		frames()
		if !tt.HasText("Delete Fix the login?") {
			t.Fatalf("%s: Delete asks first; texts=%v", machine, tt.Texts())
		}
		if got := tt.HasText("Also delete"); got != want {
			t.Errorf("%s: the question offers the agent's record: %v, want %v", machine, got, want)
		}
		if dir := os.Getenv("HDS_SHOTS"); dir != "" {
			var buf bytes.Buffer
			_ = png.Encode(&buf, tt.Image())
			_ = os.WriteFile(filepath.Join(dir, "delete-remote-"+machine+".png"), buf.Bytes(), 0o644)
		}
	}
}
