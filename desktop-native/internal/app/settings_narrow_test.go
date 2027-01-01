package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// newNarrowSettings is a Settings window as wide as a phone.
func newNarrowSettings(t *testing.T, tab string) *settingsHarness {
	t.Helper()
	sh := newSettingsHarness(t, tab, 844)
	sh.tt.SetSize(390, 844)
	sh.frames(10)
	return sh
}

// shown is the widest box laid out showing or labeled text; what is in a
// hidden column has none.
func (sh *settingsHarness) shown(text string) (ui.Rect, bool) {
	var out ui.Rect
	for _, r := range sh.tt.FindAll(text) {
		if r.W > out.W && r.H > 0 {
			out = r
		}
	}
	return out, out.W > 0
}

func (sh *settingsHarness) clickShown(t *testing.T, text string) {
	t.Helper()
	r, ok := sh.shown(text)
	if !ok {
		t.Fatalf("%q is not shown: %q", text, sh.tt.Texts())
	}
	sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	sh.frames(5)
}

// wantPane checks which column a narrow window shows: the section list, or
// General's page.
func (sh *settingsHarness) wantPane(t *testing.T, list bool) {
	t.Helper()
	if sh.a.sw.navOpen != list {
		t.Fatalf("navOpen = %v, want %v", sh.a.sw.navOpen, list)
	}
	if _, ok := sh.shown("MCP servers"); ok != list {
		t.Fatalf("section list shown = %v, want %v", ok, list)
	}
}

// A narrow window opens on the page alone; its button goes to the list,
// as wide as the window, and a row there goes to its page.
func TestSettingsNarrowOneColumn(t *testing.T) {
	sh := newNarrowSettings(t, "general")
	sh.wantPane(t, false)
	r, ok := sh.shown("Tool model")
	if !ok || r.X >= swSidebarW {
		t.Fatalf("General's page starts at %v (shown %v), beside a list", r.X, ok)
	}

	sh.clickShown(t, "Settings")
	sh.wantPane(t, true)
	if _, ok := sh.shown("Tool model"); ok {
		t.Fatal("the page shows beside the list")
	}
	if r, _ := sh.shown("Providers"); r.W <= swSidebarW || r.X+r.W > 390 {
		t.Fatalf("a row of the list is %v wide at %v, want the window's width", r.W, r.X)
	}

	sh.clickShown(t, "Chat")
	sh.wantPane(t, false)
	if sh.a.sw.tab != "chat" {
		t.Fatalf("tab = %q, want chat", sh.a.sw.tab)
	}

	// The section already open goes back to its page too.
	sh.clickShown(t, "Settings")
	sh.wantPane(t, true)
	sh.clickShown(t, "Chat")
	sh.wantPane(t, false)
}

// / and ⌘F bring the list back with the search box focused; a hit opens
// its page, and the results are there on the way back.
func TestSettingsNarrowSearch(t *testing.T) {
	sh := newNarrowSettings(t, "general")
	sh.tt.Key(0, ui.KeySlash)
	sh.frames(2)
	sh.wantPane(t, true)
	sh.tt.Type("proxy")
	sh.frames(10)
	if sh.a.sw.search != "proxy" {
		t.Fatalf("search = %q after / and typing", sh.a.sw.search)
	}
	sh.tt.Key(0, ui.KeyEnter)
	sh.frames(5)
	if sh.a.sw.tab != "network" || sh.a.sw.navOpen {
		t.Fatalf("tab %q, navOpen %v after opening a hit", sh.a.sw.tab, sh.a.sw.navOpen)
	}

	sh.tt.Key(ui.Cmd, ui.KeyF)
	sh.frames(5)
	if _, ok := sh.shown("Proxy Settings"); !ok || !sh.a.sw.navOpen || sh.a.sw.search != "proxy" {
		t.Fatalf("results shown %v, navOpen %v, search %q after ⌘F", ok, sh.a.sw.navOpen, sh.a.sw.search)
	}
	sh.clickShown(t, "Proxy Settings")
	if sh.a.sw.navOpen {
		t.Fatal("a click on a hit stayed on the list")
	}

	// The search is out of sight here: Esc closes the window at once.
	sh.tt.Key(0, ui.KeyEscape)
	if sh.a.settingsOpen {
		t.Fatal("Esc on the page did not close Settings")
	}
}

// A section asked for by name shows its page, and its row under More is in
// view on the way back.
func TestSettingsNarrowDeepLink(t *testing.T) {
	sh := newNarrowSettings(t, "general")
	sh.clickShown(t, "Settings")
	sh.wantPane(t, true)
	sh.a.showSettings("network", "")
	sh.frames(5)
	sh.wantPane(t, false)
	if sh.a.sw.tab != "network" {
		t.Fatalf("tab = %q, want network", sh.a.sw.tab)
	}
	sh.clickShown(t, "Settings")
	// Opening More scrolls the first sections out of view. Check the selected row.
	if r, ok := sh.shown("Network"); !sh.a.sw.navOpen || !ok || r.W <= swSidebarW || r.Y < 0 || r.Y+r.H > 844 {
		t.Fatalf("Network's row is at %v (shown %v), out of view", r, ok)
	}
}

// Widened, both columns show as they did; narrowed again, the page does.
// Closing forgets the list.
func TestSettingsNarrowWidenAndClose(t *testing.T) {
	sh := newNarrowSettings(t, "general")
	sh.clickShown(t, "Settings")
	sh.wantPane(t, true)

	sh.tt.SetSize(980, 844)
	sh.frames(5)
	if r, ok := sh.shown("MCP servers"); !ok || r.X+r.W > swSidebarW {
		t.Fatalf("the wide list's row is %v (shown %v)", r, ok)
	}
	if r, ok := sh.shown("Tool model"); !ok || r.X < swSidebarW {
		t.Fatalf("the wide page is at %v (shown %v)", r, ok)
	}
	if !sh.tt.HasText("/") {
		t.Fatal("the wide header lost its crumb")
	}

	sh.tt.SetSize(390, 844)
	sh.frames(5)
	sh.wantPane(t, false)

	sh.clickShown(t, "Settings")
	sh.wantPane(t, true)
	sh.a.closeSettings()
	if sh.a.settingsOpen || sh.a.sw.navOpen {
		t.Fatalf("after closing: open %v, navOpen %v", sh.a.settingsOpen, sh.a.sw.navOpen)
	}
}
