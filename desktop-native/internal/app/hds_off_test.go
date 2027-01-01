package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// Use Herdr off leaves two tabs, Alma and Remote Desktop: the thumb moves
// between those two (Discord: OverStep).
func TestHdsThumbSpanTwoTabs(t *testing.T) {
	rects := [hdsSides]ui.Rect{{X: 0, W: 50}, {X: 52, W: 70}}
	if x, w := hdsThumbSpan(&rects, 2, 0); x != 0 || w != 50 {
		t.Errorf("at 0: %v %v", x, w)
	}
	if x, w := hdsThumbSpan(&rects, 2, 1); x != 52 || w != 70 {
		t.Errorf("at 1: %v %v", x, w)
	}
	if x, w := hdsThumbSpan(&rects, 2, 0.5); x != 26 || w != 60 {
		t.Errorf("at .5: %v %v", x, w)
	}
	three := [hdsSides]ui.Rect{{X: 0, W: 50}, {X: 52, W: 50}, {X: 104, W: 60}}
	if x, w := hdsThumbSpan(&three, 3, 2); x != 104 || w != 60 {
		t.Errorf("three at 2: %v %v", x, w)
	}
}

func TestHdsHerdrOnSetting(t *testing.T) {
	a := &App{}
	if !a.hdsHerdrOn() {
		t.Error("no settings: off")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"herdrEnabled": false}}
	if a.hdsHerdrOn() {
		t.Error("herdrEnabled false: on")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"herdrEnabled": true}}
	if !a.hdsHerdrOn() {
		t.Error("herdrEnabled true: off")
	}
}

// Use Herdr off keeps Boards: its page is one of Alma's side, Alma's
// sidebar beside it, and is not bounced back to Alma the moment it opens
// as the herdr pages are (Discord: tovelo).
func TestHdsOffKeepsBoards(t *testing.T) {
	a := New()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{"general": map[string]any{"herdrEnabled": false}}
	shortcuts := func() {
		tt := ui.NewTester(func(c *ui.Context) { a.hdsShortcuts(c) }, 200, 100)
		tt.Frame()
	}
	a.navigate(bdRoute)
	shortcuts()
	if a.cvRoute() != bdRoute {
		t.Fatalf("Boards bounced to %q with Herdr off", a.cvRoute())
	}
	if a.hdsOn() {
		t.Error("Boards with Herdr off shows the herdr side")
	}
	a.navigate("/agents")
	shortcuts()
	if a.cvRoute() == "/agents" {
		t.Error("the herdr page stayed with Herdr off")
	}
	a.settingsTree = map[string]any{}
	a.navigate(bdRoute)
	if !a.hdsOn() {
		t.Error("Boards with Herdr on is not beside the herdr sidebar")
	}
}

// Use: Herdr only (X: @MINGIEGIE1) is general.almaEnabled false. Alma is
// on by default, and kept when a settings file has both sides off.
func TestHdsAlmaOnSetting(t *testing.T) {
	a := &App{}
	if !a.hdsAlmaOn() {
		t.Error("no settings: Alma off")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": false}}
	if a.hdsAlmaOn() || !a.hdsHerdrOn() {
		t.Error("almaEnabled false: not Herdr only")
	}
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": false, "herdrEnabled": false}}
	if !a.hdsAlmaOn() {
		t.Error("both off: Alma off as well, nothing left to show")
	}
	if settingsDefaults["general.almaEnabled"] != true {
		t.Error("general.almaEnabled has no default of on")
	}
}

// The one choice in Settings sets the two switches, and reads back as
// itself; no choice turns both off.
func TestHdsModeChoice(t *testing.T) {
	for _, m := range []string{hdsModeBoth, hdsModeAlma, hdsModeHerdr} {
		almaOn, herdrOn := hdsModeSettings(m)
		if !almaOn && !herdrOn {
			t.Errorf("%s turns both off", m)
		}
		if got := hdsMode(almaOn, herdrOn); got != m {
			t.Errorf("%s reads back as %s", m, got)
		}
	}
	if hdsMode(false, false) != hdsModeAlma {
		t.Error("both off does not read as Alma only")
	}
}

// Herdr only: the toggle has no Alma tab. With Remote Desktop's side shown
// it is Herdr and Desktop; on Herdr's with only this computer there is the
// inbox beside it, and without that nothing to switch to, so no toggle.
func TestHdsHerdrOnlyToggle(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": false}}
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
	}, 280, 60)
	a.navigate(herdr.ScreenRoute(herdr.LocalHostID))
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Alma"); ok {
		t.Errorf("an Alma tab with Herdr only; texts %v", tt.Texts())
	}
	for _, s := range []string{"Herdr", "Desktop"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("no %s tab; texts %v", s, tt.Texts())
		}
	}
	a.navigate("/agents")
	for range 4 {
		tt.Frame()
	}
	for _, s := range []string{"Inbox", "Herdr"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("no %s tab; texts %v", s, tt.Texts())
		}
	}
	a.settingsTree["general"].(map[string]any)["hiddenFeatures"] = []any{featInbox}
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Herdr"); ok {
		t.Errorf("a toggle with Herdr alone; texts %v", tt.Texts())
	}
}

// Herdr only: the window opens on Herdr, an Alma route goes to Herdr's
// side without leaving Back a way to it, Boards and Remote Desktop stay,
// and ⌘⇧A goes from Remote Desktop to Herdr and otherwise stays.
func TestHdsHerdrOnlyRoutes(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": false}}
	tt := ui.NewTester(func(c *ui.Context) { a.hdsShortcuts(c) }, 200, 100)
	tt.Frame()
	if a.cvRoute() != "/agents" {
		t.Fatalf("opened on %q, not Herdr", a.cvRoute())
	}
	if a.canGoBack() {
		t.Error("Back leads to Alma's new chat")
	}
	a.navigate(bdRoute)
	tt.Frame()
	if a.cvRoute() != bdRoute || !a.hdsOn() {
		t.Fatalf("Boards went to %q", a.cvRoute())
	}
	a.navigate("") // a menu's New Chat
	tt.Frame()
	if r := a.cvRoute(); r != bdRoute {
		t.Errorf("an Alma route went to %q, not Herdr's last page", r)
	}
	a.navigate("/agents")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if r := a.cvRoute(); r != "/agents" {
		t.Errorf("⌘⇧A with only this computer went to %q", r)
	}
	scr := herdr.ScreenRoute(herdr.LocalHostID)
	a.navigate(scr)
	tt.Frame()
	if a.cvRoute() != scr {
		t.Fatalf("Remote Desktop went to %q", a.cvRoute())
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if r := a.cvRoute(); r != "/agents" {
		t.Errorf("⌘⇧A on Remote Desktop went to %q, not Herdr", r)
	}
	a.settingsTree = map[string]any{}
	a.navigate("")
	tt.Frame()
	if a.cvRoute() != "" {
		t.Errorf("Alma and Herdr: the new chat went to %q", a.cvRoute())
	}
}

// Switch Sidebar reaches the window from a field with the caret in it (the
// field took ⌘⇧A as Select All), and it is set in Settings → Keybindings,
// the toggle's tooltip saying the keys it is set to (Discord: humorce).
func TestHdsSwitchKeysFromAField(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{}
	draft := "draft"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.TextArea(c.Key("f"), &draft).Label("Message").Size(180, 40)
		a.hdsShortcuts(c)
	}, 200, 100)
	tt.Frame()
	a.navigate("")
	tt.Frame()
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("Message") {
		t.Fatal("the field did not take the focus")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if r := a.cvRoute(); !herdr.IsAgentsPath(r) {
		t.Fatalf("⌘⇧A in a field went to %q, not Herdr", r)
	}
	binding := kbSFormat(ui.Cmd|ui.Shift, ui.KeyH)
	a.settingsTree = map[string]any{"keybindings": map[string]any{"switchSidebar": binding}}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if r := a.cvRoute(); !herdr.IsAgentsPath(r) {
		t.Errorf("⌘⇧A, bound elsewhere, still switched to %q", r)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyH)
	tt.Frame()
	if r := a.cvRoute(); herdr.IsAgentsPath(r) {
		t.Errorf("the new binding stayed on %q", r)
	}
	if tip, want := a.hdsToggleTip(), kbLabel(binding); !strings.Contains(tip, want) {
		t.Errorf("tooltip %q does not say %q", tip, want)
	}
	a.settingsTree = map[string]any{"keybindings": map[string]any{"switchSidebar": ""}}
	if tip := a.hdsToggleTip(); strings.Contains(tip, "(") {
		t.Errorf("cleared binding, tooltip %q", tip)
	}
	if draft != "draft" {
		t.Errorf("the field's text became %q", draft)
	}
}

// Herdr only: Alma's sidebar, whose ··· menu holds Settings, never shows,
// so the herdr side's foot has a Settings button (Discord: edc: "选成 only
// herdr 之后，首页设置入口消失了"). With Alma on too: switching to herdr
// took the button away with Alma's sidebar (Discord: Ray).
func TestHdsHerdrOnlySettingsButton(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.sidebarShown = true
	a.sb.width = 260
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": false}}
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Box(c).Fill().Background(pl.Background).Children(func() { a.hdsSidebar(c, pl, 1) })
	}, 900, 640)
	a.navigate("/agents")
	for range 4 {
		tt.Frame()
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("no Settings button with Herdr only: %v; texts %v", err, tt.Texts())
	}
	for range 2 {
		tt.Frame()
	}
	if !a.settingsOpen {
		t.Error("the Settings button did not open Settings")
	}
	a.settingsOpen = false
	a.settingsTree = map[string]any{"general": map[string]any{"almaEnabled": true}}
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Settings"); !ok {
		t.Error("no Settings button on herdr's side with Alma on")
	}
}

// Alma only, with the capsule background on, only this computer and the
// inbox left out: no tab to switch to, so nothing is drawn — the capsule
// around no tabs was a bare line under the drag strip (Discord: Wakkana).
func TestHdsAlmaOnlyDrawsNoEmptyCapsule(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.settingsTree = map[string]any{
		"general": map[string]any{"herdrEnabled": false, "hiddenFeatures": []any{featInbox}},
		"ui":      map[string]any{"sidebarSwitcherTrack": true},
	}
	if !a.hdsTrackOn() {
		t.Fatal("capsule setting not read")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		ui.Column(c).Fill().Background(pl.Background).Children(func() { a.hdsToggle(c, pl, 8) })
	}, 280, 60)
	a.navigate("")
	for range 4 {
		tt.Frame()
	}
	img := tt.Image()
	b := img.Bounds()
	bg := img.RGBAAt(b.Min.X, b.Min.Y)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				t.Fatalf("something drawn at %d,%d (%v on %v) with no tab to show", x, y, img.RGBAAt(x, y), bg)
			}
		}
	}
	// Herdr back on: two tabs, and the capsule with them.
	a.settingsTree = map[string]any{"ui": map[string]any{"sidebarSwitcherTrack": true}}
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("Herdr"); !ok {
		t.Errorf("no Herdr tab; texts %v", tt.Texts())
	}
}

// In "Alma only" mode (general.herdrEnabled = false), Herdr desktop alerts
// must stay silent even if general.herdrNotifications is still on (Discord: royce).
func TestHdsAlertSuppressedInAlmaOnlyMode(t *testing.T) {
	al := herdr.Alert{Key: "h:p1:done", Title: "codex · app", Body: "Finished", Path: "/agents/local/p1"}
	a := &App{
		settingsTree: map[string]any{
			"general": map[string]any{
				"herdrEnabled":       false,
				"herdrNotifications": true,
			},
		},
	}
	a.hdsAlert(al)
	// Dropped before the dedupe gate, so the key is not recorded.
	if !a.hds.gate.Allow(al, "") {
		t.Fatal("Herdr alert reached the gate in Alma-only mode")
	}
	// Turning Herdr back on lets alerts through to the gate.
	al2 := herdr.Alert{Key: "h:p2:done", Title: "codex · app", Body: "Finished", Path: "/agents/local/p2"}
	a.settingsTree = map[string]any{
		"general": map[string]any{
			"herdrEnabled":       true,
			"herdrNotifications": true,
		},
	}
	a.hdsAlert(al2)
	if a.hds.gate.Allow(al2, "") {
		t.Fatal("Herdr alert did not pass through the gate with Herdr enabled")
	}
}
