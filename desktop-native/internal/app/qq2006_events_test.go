package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func qq2006EventsApp(t *testing.T) (*App, func(step string, want ...string)) {
	var played []string
	play, owner, dark := qq2006SoundPlay, qwNt.owner, gwmDark
	gwmDark = false // another test's window may have left it dark
	qq2006SoundPlay = func(name string) { played = append(played, name) }
	t.Cleanup(func() { qq2006SoundPlay, qwNt.owner, gwmDark = play, owner, dark })
	a, _ := liveApp()
	qwNt.owner = a
	a.themeSetting = "light"
	a.settingsTree = map[string]any{
		"general":     map[string]any{"theme": "light"},
		"themeConfig": map[string]any{"lightTheme": "qq2006"},
	}
	a.threads = []api.Thread{{ID: "t1", Title: "one"}, {ID: "t2", Title: "two"}}
	return a, func(step string, want ...string) {
		t.Helper()
		if !slices.Equal(played, want) {
			t.Fatalf("%s: heard %q, want %q", step, played, want)
		}
		played = nil
		a.qq2006St().rang = time.Time{}
	}
}

func TestQQ2006EventSounds(t *testing.T) {
	a, heard := qq2006EventsApp(t)
	if !a.qq2006ThemeActive(gwmDark) {
		t.Fatal("the theme is not on")
	}
	moved := func(pane string, now herdr.AgentStatus) {
		a.qq2006AgentMoved(herdr.Move{HostID: herdr.LocalHostID, PaneID: pane, Now: now})
	}
	tc := a.settingsTree["themeConfig"].(map[string]any)

	for preset, want := range map[string][3][]string{
		"":      {{"knock"}, {"msg"}, {"cough"}},
		"knock": {{"input"}, {"knock"}, {"cough"}},
		"quiet": {nil, nil, {"cough"}},
	} {
		tc["qq2006Preset"] = preset
		for i, st := range []herdr.AgentStatus{herdr.StatusWorking, herdr.StatusDone, herdr.StatusBlocked} {
			moved("p1", st)
			heard(preset+" "+string(st), want[i]...)
		}
	}
	delete(tc, "qq2006Preset")

	// A crowd that moves at once is one sound, but a question is heard.
	moved("p1", herdr.StatusWorking)
	moved("p2", herdr.StatusWorking)
	moved("p3", herdr.StatusBlocked)
	heard("a crowd", "knock", "cough")

	// The card of a change that was heard is silent, another one is not.
	moved("p4", herdr.StatusDone)
	a.qq2006CardRing(herdr.PaneRoute(herdr.LocalHostID, "p4"))
	heard("a change and its card", "msg")
	a.qq2006CardRing("")
	heard("some other card", "global")
	if !a.qq2006CardChime("") {
		t.Fatal("the card's own chime rang too")
	}
	heard("some other card, through the panel", "global")

	// The speaker silences all of it, the card's chime included.
	a.qq2006St().busy = true
	moved("p1", herdr.StatusBlocked)
	if !a.qq2006CardChime("") {
		t.Fatal("a card rang with the speaker off")
	}
	heard("the speaker off")
	a.qq2006St().busy = false

	// The switch off is Alma's own chime again; so is another theme.
	tc["qq2006Sounds"] = false
	moved("p1", herdr.StatusBlocked)
	if a.qq2006CardChime("") {
		t.Fatal("the switch is off and the card's own chime is gone")
	}
	delete(tc, "qq2006Sounds")
	tc["lightTheme"] = "paper"
	moved("p1", herdr.StatusBlocked)
	if a.qq2006CardChime("") {
		t.Fatal("another theme lost its chime")
	}
	heard("no QQ sounds")
	tc["lightTheme"] = "qq2006"

	// Settings > General turns off every sound of a change.
	a.settingsTree["general"].(map[string]any)["notificationSound"] = false
	moved("p1", herdr.StatusBlocked)
	heard("notification sounds off")
}

// An Alma chat knocks when it gets to work, once a turn.
func TestQQ2006ChatSounds(t *testing.T) {
	a, heard := qq2006EventsApp(t)
	gen := func(id string, on bool, reason string) {
		data, _ := json.Marshal(map[string]any{"id": id, "isGenerating": on, "reason": reason})
		a.qq2006OnThreadEvent(api.Event{Type: "thread_generating", Data: data})
	}
	gen("t1", true, "")
	heard("a start", "knock")
	gen("t1", true, "")
	gen("t1", false, "")
	gen("t1", true, "")
	heard("the same turn")
	gen("t1", false, "")
	a.qq2006St().typing["t1"] = time.Now().Add(-time.Minute)
	gen("t1", true, "")
	heard("the next turn", "knock")
	gen("t2", true, "reset")
	gen("not listed", true, "")
	heard("a sync and a hidden chat")
	a.qq2006Asked("t2")
	a.qq2006CardRing("t2")
	heard("a question and its card", "cough")
}

func TestQQ2006SoundPicked(t *testing.T) {
	a, heard := qq2006EventsApp(t)
	a.qq2006Picked("lightTheme", "paper", "qq2006")
	heard("the theme put on", "knock")
	a.qq2006Picked("lightTheme", "qq2006", "qq2006")
	a.qq2006Picked("lightTheme", "qq2006", nil)
	a.qq2006Picked("qq2006Preset", nil, "quiet")
	heard("other picks")
}

// The user's own files are played instead of Alma's, but not a broken one.
func TestQQ2006SoundFiles(t *testing.T) {
	mine, skin := t.TempDir(), t.TempDir()
	dirs := []string{filepath.Join(mine, "none"), mine, skin}
	if qq2006SoundFile(dirs, "msg") != nil {
		t.Fatal("a sound out of nowhere")
	}
	if err := os.WriteFile(filepath.Join(mine, "msg.mp3"), []byte("ID3 but no sound"), 0o600); err != nil {
		t.Fatal(err)
	}
	if qq2006SoundFile(dirs, "msg") != nil {
		t.Fatal("a broken file was taken")
	}
	if err := os.WriteFile(filepath.Join(skin, "msg.wav"), qwNtChimeWAV, 0o600); err != nil {
		t.Fatal(err)
	}
	if snd := qq2006SoundFile(dirs, "msg"); snd == nil || snd.Duration() <= 0 {
		t.Fatal("the next folder's file was not played")
	}
}
