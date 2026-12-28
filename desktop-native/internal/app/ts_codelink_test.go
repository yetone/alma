package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestTsPreviewLinkFollowsSettingAndModifiers(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	opened, _ := brLinkHooks(t)
	a := New()
	const u = "http://127.0.0.1:8788"

	// Default (chat.openLinksInApp unset/false): opens in the system browser.
	if !a.tsPreviewOpensExternal(0) {
		t.Fatal("default should open preview chip in system browser")
	}
	a.tsOpenPreviewLink(u, 0)
	if !slices.Equal(*opened, []string{u}) || a.artS().open {
		t.Fatalf("default click: opened=%q dockOpen=%v", *opened, a.artS().open)
	}

	// chat.openLinksInApp enabled: opens the dock's Preview tab.
	*opened = nil
	a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
	if a.tsPreviewOpensExternal(0) {
		t.Fatal("openLinksInApp=true should open preview chip in dock preview")
	}
	a.tsOpenPreviewLink(u, 0)
	if len(*opened) != 0 || !a.artS().open || a.artS().tab != artTabPreview {
		t.Fatalf("in-app click: opened=%q dockOpen=%v tab=%q", *opened, a.artS().open, a.artS().tab)
	}

	// Cmd/Ctrl+click always forces the system browser.
	for _, mod := range []ui.Modifiers{ui.Super, ui.Ctrl} {
		*opened = nil
		a.artSetOpen(false)
		if !a.tsPreviewOpensExternal(mod) {
			t.Fatalf("mod %v should force system browser", mod)
		}
		a.tsOpenPreviewLink(u, mod)
		if !slices.Equal(*opened, []string{u}) || a.artS().open {
			t.Fatalf("mod %v click: opened=%q dockOpen=%v", mod, *opened, a.artS().open)
		}
	}
}

func TestTsPreviewLinkKeepsRemoteWorkspaceInDock(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	opened, _ := brLinkHooks(t)
	const u = "http://localhost:5173/"

	// Remote chat host (rcSide).
	a := New()
	a.rc.parent = New()
	if a.tsPreviewOpensExternal(0) {
		t.Fatal("remote chat host should default to dock preview")
	}
	a.tsOpenPreviewLink(u, 0)
	if len(*opened) != 0 {
		t.Fatalf("remote chat click opened external: %q", *opened)
	}

	// Cmd+click still forces the system browser even on a remote workspace.
	a.tsOpenPreviewLink(u, ui.Super)
	if !slices.Equal(*opened, []string{u}) {
		t.Fatalf("remote Cmd+click: opened=%q", *opened)
	}

	// Remote API client (client.Remote).
	*opened = nil
	b := New()
	b.client = api.NewClient("http://remote.test")
	b.client.Remote = true
	if b.tsPreviewOpensExternal(0) {
		t.Fatal("remote client should default to dock preview")
	}
	b.tsOpenPreviewLink(u, 0)
	if len(*opened) != 0 || !b.artS().open || b.artS().tab != artTabPreview {
		t.Fatalf("remote client click: opened=%q dockOpen=%v tab=%q", *opened, b.artS().open, b.artS().tab)
	}

	// Remote herdr pane (artSide).
	*opened = nil
	c := New()
	s := c.artS()
	s.hd = true
	s.client = api.NewClient("http://remote.test")
	if c.tsPreviewOpensExternal(0) {
		t.Fatal("remote herdr pane should default to dock preview")
	}
	c.tsOpenPreviewLink(u, 0)
	if len(*opened) != 0 {
		t.Fatalf("remote herdr click opened external: %q", *opened)
	}
}

func TestTsPreviewLinkMenu(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	opened, copied := brLinkHooks(t)
	prevMenusApp := menusApp
	t.Cleanup(func() { menusApp = prevMenusApp })
	a := New()
	menusApp = a

	const u = "http://127.0.0.1:8788"
	const dest = tsPreviewScheme + u

	if _, ok := a.tsPreviewLinkMenu("https://example.com"); ok {
		t.Fatal("non-preview link matched tsPreviewLinkMenu")
	}
	if _, ok := a.tsPreviewLinkMenu(tsPreviewScheme); ok {
		t.Fatal("empty preview link matched tsPreviewLinkMenu")
	}

	// Menu always offers all three items whether openLinksInApp is false or true.
	for _, inApp := range []bool{false, true} {
		*opened, *copied = nil, nil
		a.artSetOpen(false)
		a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": inApp}}
		items := ui.LinkMenu(dest)
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		want := []string{"Open in System Browser", "Open in Built-in Browser", "Copy Link"}
		if !slices.Equal(labels, want) {
			t.Fatalf("inApp=%v labels=%q, want %q", inApp, labels, want)
		}
		items[0].Run()
		if !slices.Equal(*opened, []string{u}) {
			t.Fatalf("inApp=%v openExternal opened=%q, want %q", inApp, *opened, []string{u})
		}
		items[2].Run()
		if !slices.Equal(*copied, []string{u}) {
			t.Fatalf("inApp=%v copy copied=%q, want %q", inApp, *copied, []string{u})
		}
		items[1].Run()
		if !a.artS().open || a.artS().tab != artTabPreview {
			t.Fatalf("inApp=%v openInApp: dockOpen=%v tab=%q", inApp, a.artS().open, a.artS().tab)
		}
	}

	// Remote herdr conversation adds "Open on <host>".
	prevSel := hdcTestSelect
	t.Cleanup(func() { hdcTestSelect = prevSel })
	hdcTestSelect = func(*App) *hdcSel {
		return &hdcSel{HostID: "mini", HostName: "Studio Mac", Remote: true, Store: &herdr.Store{Backend: &herdr.Backend{HostID: "mini"}}}
	}
	items := ui.LinkMenu(dest)
	var labels []string
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	want := []string{"Open in System Browser", "Open in Built-in Browser", "Open on Studio Mac", "Copy Link"}
	if !slices.Equal(labels, want) {
		t.Fatalf("remote labels=%q, want %q", labels, want)
	}
}

func TestTsPreviewElementMenuAndClick(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	opened, copied := brLinkHooks(t)
	prevMenusApp := menusApp
	t.Cleanup(func() { menusApp = prevMenusApp })
	a := New()
	menusApp = a

	const u = "http://127.0.0.1:8788"
	const dest = tsPreviewScheme + u

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			l := ui.Link(c, "127.0.0.1:8788", "")
			a.tsPreviewElement(dest, u, l)
		})
	}, 400, 200)
	tt.Frame()

	// Right-click menu works on the rendered preview element.
	if err := tt.RightClick("127.0.0.1:8788"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []string{"Open in System Browser", "Open in Built-in Browser", "Copy Link"}
	if got := tt.Menu(); !slices.Equal(got, want) {
		t.Fatalf("menu = %q, want %q", got, want)
	}
	if err := tt.ChooseMenuItem("Copy Link"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*copied, []string{u}) {
		t.Fatalf("copied = %q, want %q", *copied, []string{u})
	}

	// Default left-click opens in system browser.
	if err := tt.Click("127.0.0.1:8788"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*opened, []string{u}) || a.artS().open {
		t.Fatalf("default click: opened=%q dockOpen=%v", *opened, a.artS().open)
	}

	// Enabling openLinksInApp makes left-click open the dock Preview tab.
	*opened = nil
	a.settingsTree = map[string]any{"chat": map[string]any{"openLinksInApp": true}}
	if err := tt.Click("127.0.0.1:8788"); err != nil {
		t.Fatal(err)
	}
	if len(*opened) != 0 || !a.artS().open || a.artS().tab != artTabPreview {
		t.Fatalf("in-app click: opened=%q dockOpen=%v tab=%q", *opened, a.artS().open, a.artS().tab)
	}
}
