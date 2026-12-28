package app

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// settingsPageShots are the pages TestSettingsPageShots draws, each
// with the settings it changes first.
var settingsPageShots = []struct {
	name, tab string
	set       map[string]any
}{
	{"ui", "ui", nil},
	{"chat", "chat", nil},
	{"reset", "ui", map[string]any{"ui.wordWrap": false, "ui.fontSize": 16.0, "ui.density": "compact"}},
	// New Chat in Default Project moved onto New Chat Thread's keys: Custom,
	// and a conflict.
	{"keys", "keybindings", map[string]any{"keybindings": shotKeybindings()}},
}

func shotKeybindings() map[string]any {
	kb := map[string]any{}
	for _, k := range kbSConfigs {
		kb[k.id] = k.def()
	}
	kb["newChatWithoutProject"] = map[bool]string{true: "Cmd+N", false: "Ctrl+N"}[runtime.GOOS == "darwin"]
	return kb
}

// TestSettingsPageShots writes the whole Settings window (section list
// included) on User Interface, Chat, a page with changed settings and
// Keybindings with a custom, conflicting binding, light and dark, into
// $ALMA_SETTINGS_SHOTS as <name>-<mode>.png.
func TestSettingsPageShots(t *testing.T) {
	dir := os.Getenv("ALMA_SETTINGS_SHOTS")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json")) // More closed
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, shot := range settingsPageShots {
		for _, mode := range []string{"light", "dark"} {
			a := New()
			a.client = api.NewClient(srv.URL)
			a.settingsTree = map[string]any{"general": map[string]any{"theme": "system"}}
			a.themeSetting = "system"
			a.showSettings(shot.tab, "")
			for k, v := range shot.set {
				a.sw.set(k, v)
			}
			tt := ui.NewTester(a.SettingsView, 980, 740)
			tt.SetScale(2)
			tt.SetDark(mode == "dark")
			for i := 0; i < 80; i++ {
				time.Sleep(2 * time.Millisecond)
				tt.Advance(8 * time.Millisecond)
				tt.Frame()
			}
			if dir == "" {
				continue
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, shot.name+"-"+mode+".png"), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestSettingsShots writes the Settings window's General page, a search
// for "dock" and Network with More open, light and dark, into $ALMA_SETTINGS_SHOTS (for
// design review); without it the test only draws them.
func TestSettingsShots(t *testing.T) {
	dir := os.Getenv("ALMA_SETTINGS_SHOTS")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json")) // More closed
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, mode := range []string{"light", "dark"} {
		a := New()
		a.client = api.NewClient(srv.URL)
		a.settingsTree = map[string]any{"general": map[string]any{"theme": mode}}
		a.themeSetting = mode
		a.showSettings("general", "")
		tt := ui.NewTester(a.SettingsView, 980, 740)
		tt.SetScale(2)
		tt.SetDark(mode == "dark")
		settle := func() {
			for i := 0; i < 60; i++ {
				time.Sleep(2 * time.Millisecond)
				tt.Advance(8 * time.Millisecond)
				tt.Frame()
			}
		}
		save := func(name string) {
			if dir == "" {
				return
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name+"-"+mode+".png"), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		settle()
		save("general")
		// The foot of General: jump to its last setting (inside Advanced,
		// which the jump opens), and wait out the highlight.
		for _, q := range []string{"title instructions", "start minimized"} {
			if hits := a.settingsSearch(q); len(hits) > 0 {
				a.settingsJump(hits[0])
				break
			}
		}
		for i := 0; i < 5; i++ {
			settle()
		}
		save("advanced")
		a.sw.search = "dock"
		settle()
		save("search")
		// A section under More (Network) opens it.
		a.sw.search = ""
		a.sw.tab, a.settingsTab = "network", "network"
		settle()
		save("more")
	}
}
