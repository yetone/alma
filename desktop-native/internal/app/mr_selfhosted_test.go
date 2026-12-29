package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A self-hosted relay's page (Discord: ianjoyce_): no Alma account on it,
// its own key can be removed, and Check connection says what it can't do.
func TestSelfHostedRelayPage(t *testing.T) {
	status := map[string]any{"enabled": true, "serverUrl": "https://relay.example.com", "hasToken": true, "state": "connected", "e2eEncryption": true, "autoDeviceName": "Desk",
		"pairingLink": "alma://connect?u=https%3A%2F%2Frelay.example.com&k=4hkhciVxqZqxvLkhouES9u8abcdefghijklmnopqrstu&e2e=1"}
	var mu sync.Mutex
	posted := make(chan map[string]any, 4)
	sh := newSettingsHarnessWith(t, "mobileRelay", 1500, func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/mobile-relay/status":
			_ = json.NewEncoder(w).Encode(status)
		case "/api/mobile-relay/token":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			posted <- b
			status["hasToken"] = false
			_ = json.NewEncoder(w).Encode(status)
		case "/api/mobile-relay/probe":
			_, _ = w.Write([]byte(`{"relay":{"host":"relay.example.com","ok":true,"version":"1.9.0","connectMs":12,"firstByteMs":20},"tunnel":{"state":"connected","rttMs":14},"phone":{},"push":{"ok":false},"turn":{"error":"HTTP 401 Unauthorized"},"checkedAt":1}`))
		default:
			return false
		}
		return true
	})
	was := sAdvOpen["mobileRelay"]
	sAdvOpen["mobileRelay"] = true
	t.Cleanup(func() { sAdvOpen["mobileRelay"] = was })
	st := pageState[mobileRelayState](&sh.a.sw, "mobileRelay")
	sh.until(t, "the page", func() bool { return sh.tt.HasText("Check connection") })
	for _, gone := range []string{"Alma account", "Sign in again", "Sign out"} {
		if sh.tt.HasText(gone) {
			t.Errorf("%q on a self-hosted relay's page", gone)
		}
	}
	sh.click(t, "Check connection")
	sh.until(t, "the probe", func() bool { return sh.tt.HasText("Phone notifications") })
	for _, want := range []string{"Not set up", "TURN (remote screen)", "Failed", "HTTP 401 Unauthorized"} {
		if !sh.tt.HasText(want) {
			t.Errorf("no %q in %q", want, sh.tt.Texts())
		}
	}
	st.showCustomRelay = true
	sh.until(t, "the key row", func() bool { return sh.tt.HasText("Remove") })
	sh.frames(60)
	speechShot(sh, "relay-self-hosted")
	sh.click(t, "Remove")
	if b := <-posted; b["relayToken"] != "" {
		t.Fatalf("posted %v", b)
	}
	sh.until(t, "the key gone", func() bool { return !sh.tt.HasText("Remove") })
}

func TestOfficialRelayProbeShowsOnlyFailures(t *testing.T) {
	probe := `{"relay":{"host":"relay.alma.now","ok":true},"tunnel":{"state":"connected","rttMs":14},"push":{"ok":true},"turn":{"ok":false}}`
	var r api.MobileRelayProbe
	if err := json.Unmarshal([]byte(probe), &r); err != nil {
		t.Fatal(err)
	}
	sh := newSettingsHarnessWith(t, "mobileRelay", 1200, func(w http.ResponseWriter, req *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		if req.URL.Path == "/api/mobile-relay/status" {
			_, _ = w.Write([]byte(`{"enabled":true,"serverUrl":"https://relay.alma.now","hasToken":true,"state":"connected"}`))
			return true
		}
		return false
	})
	was := sAdvOpen["mobileRelay"]
	sAdvOpen["mobileRelay"] = true
	t.Cleanup(func() { sAdvOpen["mobileRelay"] = was })
	pageState[mobileRelayState](&sh.a.sw, "mobileRelay").probe = &r
	sh.until(t, "the probe", func() bool { return sh.tt.HasText("TURN (remote screen)") })
	if sh.tt.HasText("Phone notifications") {
		t.Error("a working push has a row on the Alma relay")
	}
}

// Switched off, a self-hosted relay without a key can be switched on again.
func TestSelfHostedRelayTurnsOnWithoutKey(t *testing.T) {
	posted := make(chan map[string]any, 4)
	sh := newSettingsHarnessWith(t, "mobileRelay", 1200, func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/mobile-relay/enable":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			posted <- b
		case "/api/mobile-relay/status":
		default:
			return false
		}
		_, _ = w.Write([]byte(`{"enabled":false,"serverUrl":"https://relay.example.com","hasToken":false,"state":"disabled"}`))
		return true
	})
	sh.until(t, "the switch", func() bool { return sh.tt.HasText("Use Alma from your phone") })
	if sh.tt.HasText("Alma account") || sh.tt.HasText("Sign in with Google") {
		t.Errorf("an Alma account on a self-hosted relay's page: %q", sh.tt.Texts())
	}
	sh.clickSwitch(t, "Use Alma from your phone")
	sh.frames(20)
	select {
	case b := <-posted:
		if b["serverUrl"] != "https://relay.example.com" {
			t.Fatalf("posted %v", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the switch posted nothing")
	}
}

// Re-typing or keeping the current self-hosted relay address must not hide
// Save for the registration key (Use this relay is disabled when the URL is
// unchanged, so hiding Save left no way to submit the key).
func TestSelfHostedRelayKeySavedWhenSameAddressTyped(t *testing.T) {
	status := map[string]any{"enabled": true, "serverUrl": "https://relay.example.com", "hasToken": false, "state": "error",
		"lastError": "Relay connection closed (4003: Invalid registration key)", "e2eEncryption": true, "autoDeviceName": "Desk",
		"pairingLink": "alma://connect?u=https%3A%2F%2Frelay.example.com&k=4hkhciVxqZqxvLkhouES9u8abcdefghijklmnopqrstu&e2e=1"}
	var mu sync.Mutex
	posted := make(chan map[string]any, 4)
	sh := newSettingsHarnessWith(t, "mobileRelay", 1600, func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/mobile-relay/status":
			_ = json.NewEncoder(w).Encode(status)
		case "/api/mobile-relay/token":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			posted <- b
			status["hasToken"] = true
			status["state"] = "connected"
			status["lastError"] = nil
			_ = json.NewEncoder(w).Encode(status)
		default:
			return false
		}
		return true
	})
	was := sAdvOpen["mobileRelay"]
	sAdvOpen["mobileRelay"] = true
	t.Cleanup(func() { sAdvOpen["mobileRelay"] = was })
	st := pageState[mobileRelayState](&sh.a.sw, "mobileRelay")
	sh.until(t, "the page", func() bool { return sh.tt.HasText("Use this relay") })

	// Type the same URL (with a trailing slash) and a registration key.
	st.customRelayInput = "https://relay.example.com/"
	st.customKeyInput = "my-relay-secret"
	sh.frames(10)

	hint, ok := sh.tt.Find("Use this relay")
	if !ok {
		t.Fatalf("missing Use this relay button: %q", sh.tt.Texts())
	}
	saves := sh.tt.FindAll("Save")
	if len(saves) == 0 || saves[len(saves)-1].Y < hint.Y {
		t.Fatalf("Save button hidden under Use this relay when address matches current relay: %q", sh.tt.Texts())
	}
	save := saves[len(saves)-1]
	sh.tt.ClickAt(save.X+save.W/2, save.Y+save.H/2)
	sh.frames(20)
	select {
	case b := <-posted:
		if b["relayToken"] != "my-relay-secret" {
			t.Fatalf("posted %v, want relayToken=my-relay-secret", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("clicking Save posted nothing")
	}
	sh.until(t, "key cleared", func() bool { return st.customKeyInput == "" && sh.tt.HasText("Remove") })
}

// A self-hosted relay refusing the connection with 4003 / Invalid registration
// key surfaces the key prompt above Advanced without requiring the user to
// expand Advanced first.
func TestSelfHostedRelayRefusedByRegistrationKeyShowsKeyRow(t *testing.T) {
	status := map[string]any{"enabled": true, "serverUrl": "https://relay.example.com", "hasToken": false, "state": "error",
		"lastError": "Relay connection closed (4003: Invalid registration key)", "e2eEncryption": true, "autoDeviceName": "Desk",
		"pairingLink": "alma://connect?u=https%3A%2F%2Frelay.example.com&k=4hkhciVxqZqxvLkhouES9u8abcdefghijklmnopqrstu&e2e=1"}
	sh := newSettingsHarnessWith(t, "mobileRelay", 1200, func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/mobile-relay/status" {
			_ = json.NewEncoder(w).Encode(status)
			return true
		}
		return false
	})
	was := sAdvOpen["mobileRelay"]
	sAdvOpen["mobileRelay"] = false
	t.Cleanup(func() { sAdvOpen["mobileRelay"] = was })
	sh.until(t, "key required prompt", func() bool {
		return sh.tt.HasText("The relay asks for a valid key.") && sh.tt.HasText("Save")
	})
}
