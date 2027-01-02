package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdFarNewChat is a new chat of agent on mac2, in rig's list.
func hdFarNewChat(rig *hdFarRig, sel *hdcSel, agent herdr.AgentKind) *hdsCreating {
	return &hdsCreating{
		id: "creating:" + string(agent), host: herdr.LocalHostID, agent: agent, cwd: hdFarTestDir, lazy: true,
		store: herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, rig.URL, "")),
		ws:    herdr.Workspace{ID: "hc:mac2/w1", Machine: "mac2"}, ps: &hdcPaneSt{sel: sel},
	}
}

// A new chat on another machine offers the models and the logins that
// machine's own Alma has, never this computer's.
func TestHdFarNewChatOffersWhatIsThere(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	rig := newHdFarRig(t)
	sel := &hdcSel{HostID: herdr.LocalHostID, Machine: "mac2", Pane: herdr.ChatPane{ID: "creating", Cwd: hdFarTestDir}}
	a, _, pump := hdFarApp(t, rig.URL, sel)
	here := herdr.NewChatBackend(herdr.LocalHostID, rig.URL)

	cr := hdFarNewChat(rig, sel, "codex")
	artConvWait(t, "the models there", func() bool {
		pump()
		l := a.hdsLaunchOf(cr, here)
		return l != nil && l.loaded && len(cr.accounts()) == 1
	})
	l := a.hdsLaunchOf(cr, here)
	if len(l.opts.Models) != 1 || l.opts.Models[0].ID != "mac2-model" || l.host != "local/mac2" {
		t.Fatalf("offers %+v of %q", l.opts.Models, l.host)
	}
	if x := cr.accounts()[0]; x.ID != "far-codex" || x.Name != "Mac2 codex" {
		t.Fatalf("logins %+v", cr.accounts())
	}
	for _, p := range []string{"/api/herdr/models", "/api/herdr/agents"} {
		if n := rig.got(p); n != 0 {
			t.Errorf("this computer was asked %s %d times", p, n)
		}
		if rig.got("mac2 "+p) == 0 {
			t.Errorf("mac2 was never asked %s", p)
		}
	}
	if _, ok := a.hdsLaunchCached(herdr.LocalHostID, "codex", hdFarTestDir, ""); ok {
		t.Error("mac2's models are kept as this computer's")
	}

	// The next one there has both from its first frame, and asks once.
	n := rig.got("mac2 /api/herdr/agents")
	next := hdFarNewChat(rig, sel, "claude")
	a.hdsLaunchOf(next, here)
	if x := next.accounts(); len(x) != 1 || x[0].ID != "far-claude" {
		t.Fatalf("the next chat's logins %+v", x)
	}
	for range 5 {
		a.hdsLaunchOf(next, here)
	}
	artConvWait(t, "them read again", func() bool { pump(); return rig.got("mac2 /api/herdr/agents") > n })
	if got := rig.got("mac2 /api/herdr/agents"); got != n+1 {
		t.Errorf("asked %d times for one chat", got-n)
	}

	// Its menu has them; Manage accounts… would be this computer's.
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Height(400).Padding(200, 20, 20, 20).Children(func() {
			a.hdsAccountChip(c, theme.Light(), next)
		})
	}, 600, 400)
	frames := func() {
		for range 4 {
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
	}
	frames()
	if err := tt.Click("Default account"); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	frames()
	if !tt.HasText("Mac2 claude") || tt.HasText("Manage accounts…") {
		t.Fatalf("menu: %v", tt.Texts())
	}
	if err := tt.Click("Mac2 claude"); err != nil {
		t.Fatal(err)
	}
	frames()
	if next.accountID() != "far-claude" {
		t.Fatalf("starts on %q", next.accountID())
	}
}

// Without an Alma there nothing is offered, least of all this computer's,
// and the logins are asked for again when it couldn't be reached.
func TestHdFarNewChatWithoutAnAlma(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	was := hdsFarNewAgain
	hdsFarNewAgain = 10 * time.Millisecond
	t.Cleanup(func() { hdsFarNewAgain = was })
	rig := newHdFarRig(t)
	rig.setNone(true)
	sel := &hdcSel{HostID: herdr.LocalHostID, Machine: "mac2", Pane: herdr.ChatPane{ID: "creating", Cwd: hdFarTestDir}}
	a, s, pump := hdFarApp(t, rig.URL, sel)
	here := herdr.NewChatBackend(herdr.LocalHostID, rig.URL)
	cr := hdFarNewChat(rig, sel, "claude")
	a.hdsLaunchOf(cr, here)
	artConvWait(t, "the answer that there is none", func() bool { pump(); return s.hdFarNone(sel) })
	if l := a.hdsLaunchOf(cr, here); l != nil || len(cr.accounts()) != 0 || cr.farAsked {
		t.Fatalf("offers %+v, logins %+v", l, cr.accounts())
	}

	// It went away after saying it was there: asked again, until it answers.
	s.hdFarOf(sel).has = true
	b := a.hdsFarNew(cr)
	if b == nil || !cr.farAsked {
		t.Fatalf("not asked: %+v", b)
	}
	artConvWait(t, "it may be asked again", func() bool { pump(); return !cr.farAsked })
	rig.setNone(false)
	a.hdsFarLogins(cr, b)
	artConvWait(t, "the logins", func() bool { pump(); return len(cr.accounts()) == 1 })
}

// The agents a workspace's worktree is opened with are its computer's.
func TestHdsInstalledForAMachine(t *testing.T) {
	a := New()
	defer a.Close()
	st := herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, "http://127.0.0.1:1", ""))
	sel := hdsSel{Store: st, State: herdr.State{Installed: []herdr.AgentKind{"claude"}}}
	a.hds.ssh.kinds = map[string][]herdr.AgentKind{hdsMachineKey(st, "box"): {"codex"}}
	for machine, want := range map[string]herdr.AgentKind{"": "claude", "box": "codex"} {
		if got := a.hdsInstalledFor(sel, herdr.Workspace{Machine: machine}); len(got) != 1 || got[0] != want {
			t.Errorf("on %q: %v", machine, got)
		}
	}
	if got := a.hdsInstalledFor(sel, herdr.Workspace{Machine: "other"}); got != nil {
		t.Errorf("a machine not asked yet: %v", got)
	}
}

// Settings from a machine's side chat are that machine's, named so, and the
// menu goes on to this computer's and the paired ones'.
func TestSettingsOfAMachinesDock(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	r := New()
	r.post = func(func()) {}
	r.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", rcFakeRemote{[]herdr.RemoteHost{{ID: "pc", Label: "hq"}}}, hdsPrefs{})
	r.hds.reg.Refresh()
	r.rc.loaded = true
	r.settingsTree = map[string]any{}
	app := func(host, machine string) *App {
		k := New()
		k.rc.parent, k.rc.host, k.rc.machine, k.rc.dock = r, host, machine, machine != ""
		k.client = api.NewClient("http://127.0.0.1:1")
		return k
	}
	pc := app("pc", "")
	r.rc.kids = map[string]*App{"pc": pc}

	for _, host := range []string{herdr.LocalHostID, "pc"} {
		d := app(host, "box")
		d.showSettings("providers", "")
		if !d.settingsOpen || d.sw.tab != "providers" || r.settingsOpen || pc.settingsOpen {
			t.Fatalf("on %s: open=%v tab=%q; this computer's %v, hq's %v", host, d.settingsOpen, d.sw.tab, r.settingsOpen, pc.settingsOpen)
		}
		if d.rcHostName() != "box" || !d.swHostShown() {
			t.Fatalf("on %s named %q", host, d.rcHostName())
		}
		if sd := d.rcSide(); sd.host != host+"/box" || sd.name != "box" {
			t.Errorf("its files are %+v", sd)
		}
		d.swSwitchHost(host) // the computer that has it in its mesh, not itself
		open := map[string]*App{herdr.LocalHostID: r, "pc": pc}[host]
		if !open.settingsOpen || open.sw.tab != "providers" {
			t.Fatalf("on to %s: open=%v tab=%q", host, open.settingsOpen, open.sw.tab)
		}
		r.settingsOpen, pc.settingsOpen = false, false
	}

	// A paired computer's dock still opens that computer's.
	d := app("pc", "")
	d.rc.dock = true
	d.showSettings("providers", "")
	if d.settingsOpen || !pc.settingsOpen {
		t.Fatalf("hq's dock: its own %v, hq's %v", d.settingsOpen, pc.settingsOpen)
	}
}
