package app

// Voice input in the Herdr chat's box: the same mic button as Alma's own
// composer (speech.go), its transcript landing in that pane's draft.

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdcSpeechApp is an App with speech input on, and a Herdr pane whose box
// the composer draws.
func hdcSpeechApp(t *testing.T) (*App, *hdcState, *hdcPaneSt) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/prefs.json")
	a := New()
	t.Cleanup(a.Close)
	a.settingsTree = map[string]any{"whisper": map[string]any{"enabled": true}}
	pane := herdr.ChatPane{ID: "p1", Agent: "claude", Cwd: "/w", AgentStatus: "idle"}
	s := a.hdcSt() // the composer's own state (hdcSync draws from it)
	ps := s.pane(&hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: pane})
	return a, s, ps
}

// TestHdcComposerHasVoiceInput: a Herdr chat's box has the mic Alma's own
// chat has, and only while speech input is on (spAction draws nothing
// otherwise). The Herdr composer never called it: the button was missing
// from that box alone.
func TestHdcComposerHasVoiceInput(t *testing.T) {
	fxWithLang(t, "en")
	a, s, ps := hdcSpeechApp(t)
	st := herdr.ChatState{}
	p := theme.Light()

	draw := func() *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
				a.hdcComposer(c, p, s, ps, st)
			})
		}, 672, 150)
		tt.Frame()
		tt.Frame()
		return tt
	}
	tt := draw()
	if !tt.HasText("Voice Input") {
		t.Fatalf("no mic in the Herdr box: %q", tt.Texts())
	}
	// Speech input off: the button is gone.
	a.settingsTree = map[string]any{"whisper": map[string]any{"enabled": false}}
	if tt := draw(); tt.HasText("Voice Input") {
		t.Fatalf("the mic shows with speech input off: %q", tt.Texts())
	}
}

// TestHdcSpeechLandsInThePanesDraft: the transcript goes into the Herdr
// box, after what is already typed, with the caret at the end. The thread
// draft of the same key stays empty: spInsert used to write only a.draft.
func TestHdcSpeechLandsInThePanesDraft(t *testing.T) {
	a, s, ps := hdcSpeechApp(t)
	d := s.draft(ps.key)
	d.text = "read this"

	a.spInsert(ps.key, "and this")

	if d.text != "read this and this" {
		t.Fatalf("draft %q", d.text)
	}
	if d.caret != utf8.RuneCountInString(d.text) {
		t.Fatalf("caret %d, want the end of %q", d.caret, d.text)
	}
	if got := a.draft[ps.key]; got != "" {
		t.Fatalf("the thread draft took it: %q", got)
	}
	// An empty box takes the transcript alone.
	d2 := s.draft("local:p2")
	a.spInsert("local:p2", "first words")
	if d2.text != "first words" || d2.caret != utf8.RuneCountInString("first words") {
		t.Fatalf("empty box: %q caret %d", d2.text, d2.caret)
	}
	// An Alma thread's own key is untouched by the pane path.
	a.draft["t1"] = "hello"
	a.spInsert("t1", "there")
	if a.draft["t1"] != "hello there" {
		t.Fatalf("thread draft %q", a.draft["t1"])
	}
	if got := s.drafts["t1"]; got != nil {
		t.Fatalf("the pane map took a thread key: %+v", got)
	}
}

// TestHdcSpeechOwnerTitle: while a pane records, another composer's mic
// offers to stop it and names that pane (spAway/spOwnerTitle), not "New
// Chat" as a herdr key did when only threads were looked up.
func TestHdcSpeechOwnerTitle(t *testing.T) {
	a, s, ps := hdcSpeechApp(t)
	s.panes[ps.key] = ps
	a.sp.key, a.sp.phase = ps.key, spRecording

	if !a.spAway("local:p2") || a.spAway(ps.key) {
		t.Fatalf("spAway: %v %v", a.spAway("local:p2"), a.spAway(ps.key))
	}
	if got := a.spOwnerTitle(); got != "Claude" {
		t.Fatalf("owner %q", got)
	}
	if !a.spRecordingIn(ps.key) || a.spRecordingIn("local:p2") {
		t.Fatal("spRecordingIn does not know the pane")
	}
}

// TestSpShortcutUsesTheHerdrPane: ⌘⇧V on the Herdr page starts the
// recording for the selected pane, whose box is filed under "host:pane" —
// it used to start one under a.current, which is "" there.
func TestSpShortcutUsesTheHerdrPane(t *testing.T) {
	a, s, ps := hdcSpeechApp(t)
	s.panes[ps.key] = ps
	old := hdcTestSelect
	hdcTestSelect = func(*App) *hdcSel { return ps.sel }
	defer func() { hdcTestSelect = old }()
	a.sideHd = "x" // artHdMode
	a.current = ""
	if key, hd := a.spCurrentKey(); key != ps.key || !hd {
		t.Fatalf("current key %q (herdr %v), want %q", key, hd, ps.key)
	}
	// Nothing on screen: no key, so the shortcut does nothing rather than
	// starting a recording under "".
	hdcTestSelect = func(*App) *hdcSel { return nil }
	if key, hd := a.spCurrentKey(); key != "" || !hd {
		t.Fatalf("current key %q (herdr %v), want none", key, hd)
	}
	// An Alma thread keeps its own id; the home box keeps "" (not herdr).
	hdcTestSelect = func(*App) *hdcSel { return ps.sel }
	a.sideHd, a.current = "", "t1"
	if key, hd := a.spCurrentKey(); key != "t1" || hd {
		t.Fatalf("thread key %q (herdr %v)", key, hd)
	}
	a.current = ""
	a.sideHd = ""
	if key, hd := a.spCurrentKey(); key != "" || hd {
		t.Fatalf("home key %q (herdr %v)", key, hd)
	}
}

// TestHdcComposerVoiceInputNextToSend: the mic stands before Send, as in
// Alma's composer (poAction, then spAction, then send).
func TestHdcComposerVoiceInputNextToSend(t *testing.T) {
	fxWithLang(t, "en")
	a, s, ps := hdcSpeechApp(t)
	a.settingsTree = map[string]any{"whisper": map[string]any{"enabled": true}, "promptOptimize": map[string]any{"enabled": true}}
	p := theme.Light()
	st := herdr.ChatState{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps, st)
		})
	}, 672, 150)
	tt.Frame()
	tt.Frame()
	sp, ok1 := tt.Find("Voice Input")
	send, ok2 := tt.Find("Send")
	if !ok1 || !ok2 {
		t.Fatalf("features: voice %v send %v (%q)", ok1, ok2, tt.Texts())
	}
	if sp.X >= send.X {
		t.Fatalf("the mic (%v) is not left of Send (%v)", sp.X, send.X)
	}
}

// TestHdcVoiceInputStartsRecordingForThePane: clicking the mic in the
// Herdr box starts the recording filed under that pane's key, so the
// transcript has a box to land in (spInsert) and another composer's mic
// can say which chat is recording (spOwnerTitle).
func TestHdcVoiceInputStartsRecordingForThePane(t *testing.T) {
	fxWithLang(t, "en")
	a, s, ps := hdcSpeechApp(t)
	s.panes[ps.key] = ps
	a.client = api.NewClient("https://example.invalid")
	a.settingsTree = map[string]any{
		"whisper":         map[string]any{"enabled": true, "provider": "openai-compatible"},
		"speechProviders": map[string]any{"openai-compatible": map[string]any{"baseUrl": "https://example.invalid"}},
	}
	posted := make(chan func(), 256)
	a.post = func(fn func()) { posted <- fn }
	oldAccess, oldOpen := spMicAccess, spOpenSource
	spMicAccess = func() string { return "granted" }
	spOpenSource = func(func([]float32)) (spSource, error) { return &spFakeInput{}, nil }
	t.Cleanup(func() { spMicAccess, spOpenSource = oldAccess, oldOpen })

	p := theme.Light()
	st := herdr.ChatState{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(640).Padding(16).Background(p.Background).Children(func() {
			a.hdcComposer(c, p, s, ps, st)
		})
	}, 672, 150)
	frames := func(n int) {
		for i := 0; i < n; i++ {
			for {
				select {
				case fn := <-posted:
					fn()
					continue
				default:
				}
				break
			}
			tt.Frame()
		}
	}
	frames(2)
	if err := tt.Click("Voice Input"); err != nil {
		t.Fatalf("no mic: %v (%q)", err, tt.Texts())
	}
	frames(2)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && a.sp.phase != spRecording; {
		frames(1)
	}
	if a.sp.phase != spRecording {
		t.Fatalf("phase %d (%s), want recording", a.sp.phase, a.sp.err)
	}
	if a.sp.key != ps.key {
		t.Fatalf("recording filed under %q, want the pane %q", a.sp.key, ps.key)
	}
	if got := a.spOwnerTitle(); got != "Claude" {
		t.Fatalf("owner %q", got)
	}
	// Clicking again stops it, as in Alma's composer.
	if err := tt.Click("Voice Input"); err != nil {
		t.Fatalf("no mic to stop: %v", err)
	}
	frames(2)
	if a.sp.phase == spRecording {
		t.Fatal("the second click did not stop the recording")
	}
}
