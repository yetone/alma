package app

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// obRig draws the setup card for one host, with what its Alma was asked.
type obRig struct {
	a     *App
	tt    *ui.Tester
	st    herdr.State
	asked chan map[string]any
	posts chan func()
}

func newObRig(t *testing.T, st herdr.State) *obRig {
	t.Helper()
	r := &obRig{st: st, asked: make(chan map[string]any, 8), posts: make(chan func(), 64)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(q.Body).Decode(&body)
			body["path"] = q.URL.Path
			r.asked <- body
			<-q.Context().Done() // under way until the test is over
			return
		}
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	r.a = &App{}
	r.a.post = func(f func()) { r.posts <- f }
	store := herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, srv.URL, ""))
	p := theme.Light()
	r.tt = ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().FillHeight().Background(p.Background).Children(func() {
			r.a.hdsOnboardCard(c, p, hdsSel{Store: store, Host: &herdr.Host{ID: herdr.LocalHostID}, State: r.st})
		})
	}, 280, 420)
	r.tt.Frame()
	r.tt.Frame()
	return r
}

func (r *obRig) request(t *testing.T) map[string]any {
	t.Helper()
	select {
	case b := <-r.asked:
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("the button asked for nothing")
		return nil
	}
}

func obMissing(installed ...herdr.AgentKind) herdr.State {
	return herdr.State{Setup: herdr.Setup{Phase: herdr.SetupMissing}, Installed: installed,
		Installable: []herdr.AgentKind{"claude", "codex", "opencode"}}
}

// Opening the agents installs nothing: the card lists what it takes, and
// the button installs that (postmortem 865: a click on the Herdr tab
// installed Herdr Core and Claude Code without a word).
func TestHdsOnboardWaitsForTheClick(t *testing.T) {
	for _, c := range []struct {
		name   string
		st     herdr.State
		button string
		core   bool
		agents []any
	}{
		{"nothing here yet", obMissing(), "Install", true, []any{"claude"}},
		{"has a coding agent", obMissing("codex"), "Install", true, []any{}},
		{"an older Alma", herdr.State{Setup: herdr.Setup{Phase: herdr.SetupMissing}}, "Install", true, []any{}},
		// "Start herdr" starts herdr; it used to bring Claude Code along.
		{"installed, not running", herdr.State{Setup: herdr.Setup{Phase: herdr.SetupStopped}, Installable: []herdr.AgentKind{"claude"}}, "Start herdr", false, []any{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newObRig(t, c.st)
			r.tt.Advance(3 * time.Second)
			select {
			case b := <-r.asked:
				t.Fatalf("asked for %v before any click", b)
			case <-time.After(300 * time.Millisecond):
			}
			claude := len(c.agents) > 0
			if r.tt.HasText("Herdr Core") != c.core || r.tt.HasText("Claude Code") != claude {
				t.Fatalf("the card lists %q", r.tt.Texts())
			}
			if err := r.tt.Click(c.button); err != nil {
				t.Fatal(err)
			}
			b := r.request(t)
			if b["path"] != "/api/herdr/setup/onboard" || !reflect.DeepEqual(b["agents"], c.agents) {
				t.Fatalf("asked for %v, want agents %v", b, c.agents)
			}
			// Before the host says how it goes, the list stays as it was.
			r.tt.Frame()
			if r.tt.HasText(c.button) || r.tt.HasText("Claude Code") != claude || !r.tt.HasText("Herdr Core") {
				t.Fatalf("after the click: %q", r.tt.Texts())
			}
		})
	}
}

// herdr starting by itself (Alma's launch) names no agent: none was asked for.
func TestHdsOnboardStartingListsNoAgent(t *testing.T) {
	st := obMissing()
	st.Setup.Phase = herdr.SetupStarting
	r := newObRig(t, st)
	if !r.tt.HasText("Herdr Core") || r.tt.HasText("Claude Code") {
		t.Fatalf("%q", r.tt.Texts())
	}
}

// After a failure the card lists what Try again installs, an agent whose
// own install failed among it.
func TestHdsOnboardRetryInstallsTheList(t *testing.T) {
	st := obMissing()
	st.Setup.Error, st.Setup.Code = "ENOTFOUND", "network"
	r := newObRig(t, st)
	if !r.tt.HasText("Claude Code") {
		t.Fatalf("%q", r.tt.Texts())
	}
	if err := r.tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	if b := r.request(t); !reflect.DeepEqual(b["agents"], []any{"claude"}) {
		t.Fatalf("asked for %v", b)
	}
	st = obMissing()
	st.Setup.Agents = []herdr.AgentInstall{{Kind: "codex", Name: "Codex", Phase: "failed", Code: "network"}}
	if r = newObRig(t, st); !r.tt.HasText("Codex") || !r.tt.HasText("Claude Code") || !r.tt.HasText("Install") {
		t.Fatalf("beside a failed Codex: %q", r.tt.Texts())
	}
}

// obAdmin: the core an administrator started, which Alma can't reach.
func obAdmin() herdr.State {
	st := obMissing("codex")
	st.Setup = herdr.Setup{Phase: herdr.SetupStopped, Code: "admin",
		Error: "the Windows core exists but this process cannot access its pipe: Access is denied. (os error 5)"}
	return st
}

// It says what helps: trying again alone never does (GitHub:
// alma-releases#1187).
func TestHdsOnboardCoreOfAnAdministrator(t *testing.T) {
	r := newObRig(t, obAdmin())
	for _, s := range []string{"Herdr Core is running as administrator", "hc server stop"} {
		if !r.tt.HasText(s) {
			t.Errorf("card lacks %q: %q", s, r.tt.Texts())
		}
	}
}

// TestHdsOnboardShot renders the card in every language into $HDS_SHOTS
// (skipped without it).
func TestHdsOnboardShot(t *testing.T) {
	dir := os.Getenv("HDS_SHOTS")
	if dir == "" {
		t.Skip("HDS_SHOTS unset")
	}
	defer i18n.SetLanguage("en")
	for _, l := range []string{"en", "zh", "zh-TW", "ja", "ko", "ru", "tr", "vi"} {
		i18n.SetLanguage(l)
		for name, st := range map[string]herdr.State{"none": obMissing(), "has": obMissing("codex"), "admin": obAdmin()} {
			r := newObRig(t, st)
			r.tt.SetScale(2)
			r.tt.Advance(time.Second)
			f, err := os.Create(filepath.Join(dir, "onboard-"+l+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, r.tt.Image())
			_ = f.Close()
		}
	}
}
