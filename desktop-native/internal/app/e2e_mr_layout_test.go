//go:build e2e

package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestE2EMobileRelayLayout: Remote Access leads with pairing — off and
// signed out (Sign in, Enable), then on with a paired phone (the QR beside
// the install and scan steps, the connection under it), the iPhone app's
// QR, and Advanced open; light and dark. A fake server answers the status.
func TestE2EMobileRelayLayout(t *testing.T) {
	var mu sync.Mutex
	status := map[string]any{"enabled": false, "serverUrl": "https://relay.alma.now", "hasToken": false, "state": "stopped", "autoDeviceName": "HQ"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/mobile-relay/status":
			_ = json.NewEncoder(w).Encode(status)
		case "/api/mobile-relay/enable":
			var in map[string]any
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["lanOnly"] != true || in["serverUrl"] != nil || in["relayToken"] != nil {
				http.Error(w, "expected direct pairing", http.StatusBadRequest)
				return
			}
			status = map[string]any{"enabled": true, "lanOnly": true, "e2eEncryption": true,
				"pairingLink": "alma://connect?k=test&e2e=1&lan=%7B%22port%22%3A23019%2C%22hosts%22%3A%5B%22192.168.1.10%22%5D%7D"}
			_, _ = w.Write([]byte(`{}`))
		case "/api/mobile-relay/e2e":
			http.Error(w, "unexpected e2e toggle", http.StatusBadRequest)
		case "/api/settings":
			_, _ = w.Write([]byte(`{}`))
		case "/api/mobile-relay/probe": // mr_probe.go: a far relay on 1.4.0
			_, _ = w.Write([]byte(`{"relay":{"host":"relay.example.com","ok":true,"dnsMs":31.2,"connectMs":186.4,"tlsMs":379.9,"firstByteMs":192.3,"totalMs":790.1,"status":200,"version":"1.4.0","edition":"node"},` +
				`"tunnel":{"state":"connected","rttMs":204.7},"phone":{"activeTunnels":1,"connectedNow":true},"checkedAt":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.SettingsView, 980, 740)
	tt.SetScale(2)
	a.Connect(srv.URL)
	defer a.Close()
	settle := func(d time.Duration) {
		end := time.Now().Add(d)
		for v := time.Duration(0); v < d || time.Now().Before(end); v += 8 * time.Millisecond {
			select {
			case fn := <-p.ch:
				fn()
			default:
			}
			if a.settingsTree == nil { // the fake has no settings socket
				a.settingsTree = map[string]any{}
			}
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
	}
	a.sw.tab, a.settingsTab = "mobileRelay", "mobileRelay"
	st := pageState[mobileRelayState](&a.sw, "mobileRelay")
	setStatus := func(m map[string]any) {
		mu.Lock()
		status = m
		mu.Unlock()
		st.poll.kick()
		settle(800 * time.Millisecond)
	}
	for _, scheme := range []string{"light", "dark"} {
		tt.SetDark(scheme == "dark")
		a.themeSetting = scheme
		st.appQR, st.pairOpen = "", false
		delete(sAdvOpen, "mobileRelay")
		setStatus(map[string]any{"enabled": false, "serverUrl": "https://relay.alma.now", "hasToken": false, "state": "stopped", "autoDeviceName": "HQ"})
		if _, ok := tt.Find("Sign in with Google"); !ok {
			t.Errorf("%s off: no Sign in", scheme)
		}
		for _, s := range []string{"Use Alma from your phone", "Local network", "Enable local direct", "Self-hosted relay", "Learn more", "Set up with Alma"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s off: no %q", scheme, s)
			}
		}
		tt.Move(1, 1)
		shot(t, tt, scheme+"-mr-off")
		if err := tt.Click("Enable local direct"); err != nil {
			t.Fatal(err)
		}
		settle(800 * time.Millisecond)
		if st.qrImg == nil || st.appQR != "" {
			t.Fatalf("%s: missing direct pairing QR", scheme)
		}
		for _, s := range []string{"Direct connection only · End-to-end encrypted", "End-to-end encryption"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s direct on: no %q", scheme, s)
			}
		}
		if _, ok := tt.Find("Disable"); ok {
			t.Errorf("%s: unexpected duplicate Disable button during direct pairing", scheme)
		}
		if _, ok := tt.Find("Sign in with Google"); ok {
			t.Errorf("%s: unexpected account prompt during direct pairing", scheme)
		}
		sAdvOpen["mobileRelay"] = true
		settle(400 * time.Millisecond)
		for _, s := range []string{"Device name", "Pairing link"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s direct on: no %q", scheme, s)
			}
		}
		for _, s := range []string{"Virtual network address", "Relay connection", "Self-hosted", "Check connection"} {
			if _, ok := tt.Find(s); ok {
				t.Errorf("%s direct on: unexpected %q", scheme, s)
			}
		}
		delete(sAdvOpen, "mobileRelay")
		// The locked E2E switch must not send a toggle request.
		if err := tt.Click("End-to-end encryption"); err != nil {
			t.Fatal(err)
		}
		settle(300 * time.Millisecond)
		if st.err != "" {
			t.Fatalf("%s: locked E2E switch triggered request error: %s", scheme, st.err)
		}
		setStatus(map[string]any{"enabled": true, "lanOnly": true, "e2eEncryption": true, "pairingLink": nil})
		if st.qrImg != nil {
			t.Fatalf("%s: showed unusable pairing code without local addresses", scheme)
		}
		if _, ok := tt.Find("Waiting for network"); !ok {
			t.Errorf("%s direct offline: no Waiting for network", scheme)
		}
		setStatus(map[string]any{"enabled": false, "serverUrl": "https://relay.alma.now", "hasToken": true, "accountEmail": "someone@example.com", "state": "stopped", "autoDeviceName": "HQ"})
		if _, ok := tt.Find("someone@example.com"); !ok {
			t.Errorf("%s off, signed in: no account", scheme)
		}
		if _, ok := tt.Find("Enable local direct"); !ok {
			t.Errorf("%s off, signed in: no Enable local direct", scheme)
		}
		shot(t, tt, scheme+"-mr-off-signed-in")

		seen := time.Now().Add(-40 * time.Minute).UnixMilli()
		setStatus(map[string]any{"enabled": true, "serverUrl": "https://relay.alma.now", "hasToken": true, "accountEmail": "someone@example.com",
			"state": "connected", "e2eEncryption": true, "autoDeviceName": "HQ",
			"pairingLink": "alma://connect?u=https%3A%2F%2Frelay.alma.now&k=4hkhciVxqZqxvLkhouES9u8abcdefghijklmnopqrstu&e2e=1",
			"phones": map[string]any{"connectedNow": false, "lastSeenAt": seen,
				"devices": []any{map[string]any{"id": "p1", "name": "iPhone", "appVersion": "1.69 (202612021014)", "lastSeenAt": seen}}}})
		if st.qrImg == nil {
			t.Fatalf("%s on: no QR", scheme)
		}
		for _, s := range []string{"Phones", "Pair a phone", "Connected · relay.alma.now", "Sign out", "Self-hosted relay", "Learn more", "Set up with Alma", "Continue projects on another computer"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s on: no %q", scheme, s)
			}
		}
		if tt.HasText("Install Alma on your phone") {
			t.Errorf("%s on: the pairing code shows before it is asked for", scheme)
		}
		shot(t, tt, scheme+"-mr-on")
		if err := tt.Click("Pair a phone"); err != nil {
			t.Fatal(err)
		}
		settle(300 * time.Millisecond)
		if err := tt.Click("iPhone"); err != nil {
			t.Fatal(err)
		}
		settle(300 * time.Millisecond)
		if st.appQR != "ios" || st.appQRImg == nil {
			t.Errorf("%s: iPhone QR not shown (%q)", scheme, st.appQR)
		}
		tt.Move(1, 1)
		shot(t, tt, scheme+"-mr-app-qr")
		if err := tt.Click("Show the pairing code"); err != nil {
			t.Fatal(err)
		}
		tt.Scroll(600, 400, 0, 100000)
		settle(800 * time.Millisecond)
		if err := tt.Click("Advanced"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("Continue projects on another computer"); err != nil {
			t.Fatal(err)
		}
		settle(400 * time.Millisecond)
		tt.Scroll(600, 400, 0, 100000)
		settle(1500 * time.Millisecond)
		for _, s := range []string{"Device name", "Virtual network address", "Relay connection", "Self-hosted"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s: Advanced has no %q", scheme, s)
			}
		}
		shot(t, tt, scheme+"-mr-advanced")
		if err := tt.Click("Check connection"); err != nil {
			t.Fatal(err)
		}
		settle(600 * time.Millisecond)
		tt.Scroll(600, 400, 0, 100000)
		settle(400 * time.Millisecond)
		for _, s := range []string{"Relay server", "relay.example.com · 1.4.0", "205 ms", "Phone ↔ relay"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s probe: no %q", scheme, s)
			}
		}
		tt.Move(1, 1)
		shot(t, tt, scheme+"-mr-probe")
		st.probe = nil
		tt.Scroll(600, 400, 0, -100000)
		delete(sAdvOpen, "handoff")
	}
}
