package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Two phones of one model both say "iPhone" in Your phones: each can be
// given a name there, and its own back (GitHub: alma-releases#1165).
// $ALMA_SETTINGS_SHOTS keeps pictures of it.
func TestRenameAPairedPhone(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) { testRenameAPairedPhone(t, mode) })
	}
}

func testRenameAPairedPhone(t *testing.T, mode string) {
	seen := time.Now().Add(-2 * time.Hour).UnixMilli()
	var mu sync.Mutex
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/mobile-relay/status":
			json.NewEncoder(w).Encode(map[string]any{
				"enabled": true, "serverUrl": mobileRelayDefaultURL, "hasToken": true, "state": "connected", "pairingLink": "https://alma.now/pair#example",
				"phones": map[string]any{"connectedNow": true, "lastSeenAt": seen, "devices": []map[string]any{
					{"id": "ph-1", "name": "iPhone", "appVersion": "1.69", "platform": "ios", "lastSeenAt": seen, "revocable": true},
					{"id": "ph-2", "name": "iPhone", "appVersion": "1.68", "platform": "ios", "lastSeenAt": seen - 86400000, "revocable": true},
				}},
			})
		case r.URL.Path == "/api/settings" && r.Method == http.MethodPut:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, body)
			mu.Unlock()
			w.Write([]byte(`{}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	a := New()
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{"general": map[string]any{"theme": mode},
		"mobileRelay": map[string]any{"enabled": true, "serverUrl": mobileRelayDefaultURL, "connectCode": "test"}}
	a.themeSetting = mode
	a.showSettings("mobileRelay", "")
	tt := ui.NewTester(a.SettingsView, 980, 740)
	tt.SetScale(2)
	tt.SetDark(mode == "dark")
	settle := func() {
		for i := 0; i < 40; i++ {
			time.Sleep(2 * time.Millisecond)
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 400; i++ {
			time.Sleep(5 * time.Millisecond)
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if ok() {
				return
			}
		}
		t.Fatalf("%s: %s", what, strings.Join(tt.Texts(), " | "))
	}
	shot := func(name string) {
		dir := os.Getenv("ALMA_SETTINGS_SHOTS")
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
	rows := func(s string) []ui.Rect { return phoneRows(tt, s) }
	lastSent := func() any {
		mu.Lock()
		defer mu.Unlock()
		if len(sent) == 0 {
			return nil
		}
		names, _ := sent[len(sent)-1]["phoneNames"].(map[string]any)
		return names["ph-2"]
	}
	// rename types over the name of the phone in the row under the pointer.
	rename := func(at ui.Rect, old, name string) {
		t.Helper()
		tt.Move(at.X+4, at.Y+at.H/2)
		settle()
		b := rows("Rename phone")
		if len(b) < 2 {
			t.Fatalf("rename buttons: %v", b)
		}
		under := rows("Connection")[0].Y
		tt.ClickAt(b[1].X+b[1].W/2, b[1].Y+b[1].H/2)
		settle()
		if got := rows("Connection")[0].Y; got != under {
			t.Errorf("what is under the phones moved from %v to %v", under, got)
		}
		shot("phone-rename")
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(name)
		settle()
		tt.Key(0, ui.KeyEnter)
		settle()
	}

	until("two phones", func() bool { return len(rows("iPhone")) == 2 })
	rename(rows("iPhone")[1], "iPhone", "Kitchen phone")
	until("the name", func() bool { return tt.HasText("Kitchen phone") && tt.HasText("iPhone · Alma 1.68") })
	if got := lastSent(); got != "Kitchen phone" {
		t.Fatalf("saved %v", got)
	}
	if n := len(rows("iPhone")); n != 1 {
		t.Fatalf("%d rows still named iPhone", n)
	}
	tt.Move(rows("Kitchen phone")[0].X+4, rows("Kitchen phone")[0].Y+4)
	settle()
	shot("phone-named")

	// No name: its own again.
	rename(rows("Kitchen phone")[0], "Kitchen phone", " ")
	until("its own name", func() bool { return len(rows("iPhone")) == 2 && !tt.HasText("Kitchen phone") })
	if got := lastSent(); got != "" {
		t.Fatalf("saved %v", got)
	}
}

func phoneRows(tt *ui.Tester, s string) []ui.Rect {
	var out []ui.Rect
	for _, r := range tt.FindAll(s) {
		if r.H > 0 {
			out = append(out, r)
		}
	}
	return out
}
